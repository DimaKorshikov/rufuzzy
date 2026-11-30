package main

import (
	"bufio"
	"encoding/csv"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/DimaKorshikov/rufuzzy"
)

func main() {
	os.Exit(run(os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
}

func run(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		printUsage(stderr)
		return 2
	}
	switch args[0] {
	case "-h", "--help", "help":
		printUsage(stdout)
		return 0
	case "version":
		return cmdVersion(args[1:], stdout, stderr)
	case "phonetic":
		return cmdPhonetic(args[1:], stdout, stderr)
	case "distance":
		return cmdDistance(args[1:], stdout, stderr)
	case "score":
		return cmdScore(args[1:], stdout, stderr)
	case "index":
		return cmdIndex(args[1:], stderr)
	case "match":
		return cmdMatch(args[1:], stdin, stdout, stderr)
	default:
		fmt.Fprintf(stderr, "rufuzzy: unknown command %q\n\n", args[0])
		printUsage(stderr)
		return 2
	}
}

func printUsage(w io.Writer) {
	fmt.Fprintln(w, `rufuzzy — Russian & cross-script (EN<->RU) phonetic and indexed fuzzy matching CLI

Usage:
  rufuzzy <command> [flags] [args]

Commands:
  version   Print engine, ABI, index schema, and phonetic rules versions
  phonetic  Compute normalized text, RuMetaphone, and EN<->RU cross-script keys
  distance  Compute string edit/similarity metrics between two strings
  score     Compute hybrid similarity score and explainable breakdown for a pair
  index     Build and atomically save a binary byte-arena index (.rfz) from a corpus file
  match     Stream Top-K matching over TSV/CSV/stdin against a saved index or corpus file

Run "rufuzzy <command> --help" for command-specific flags.`)
}

func selectMatchOptions(profile string) (rufuzzy.MatchOptions, error) {
	switch strings.ToLower(strings.TrimSpace(profile)) {
	case "", "entity", "default":
		return rufuzzy.DefaultMatchOptions(), nil
	case "product":
		return rufuzzy.ProductMatchOptions(), nil
	default:
		return rufuzzy.MatchOptions{}, fmt.Errorf("unknown profile %q (expected entity or product)", profile)
	}
}

const maxCLIWorkers = 1024

var errOutputStopped = errors.New("output writer stopped")

// afterLoadIndexHook is an optional test hook invoked after loading the index/corpus
// and before opening --out, allowing deterministic TOCTOU rename regression tests.
var afterLoadIndexHook func()

func checkOutputNotSameAsInputs(outPath string, inputPaths ...string) error {
	if outPath == "" {
		return nil
	}
	outInfo, err := os.Stat(outPath)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	for _, inPath := range inputPaths {
		if inPath == "" {
			continue
		}
		inInfo, err := os.Stat(inPath)
		if err != nil {
			continue
		}
		if os.SameFile(outInfo, inInfo) {
			return fmt.Errorf("output path %q refers to the same file as input %q", outPath, inPath)
		}
	}
	return nil
}

func cmdVersion(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("version", flag.ContinueOnError)
	fs.SetOutput(stderr)
	asJSON := fs.Bool("json", false, "output as JSON")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	var err error
	if *asJSON {
		err = json.NewEncoder(stdout).Encode(map[string]any{
			"version":                rufuzzy.Version,
			"abi_version":            rufuzzy.ABIVersion,
			"index_schema_version":   rufuzzy.IndexSchemaVersion,
			"phonetic_rules_version": rufuzzy.PhoneticRulesVersion,
		})
	} else {
		_, err = fmt.Fprintf(stdout, "rufuzzy %s (abi=%d, index_schema=%d, phonetic_rules=%d)\n",
			rufuzzy.Version, rufuzzy.ABIVersion, rufuzzy.IndexSchemaVersion, rufuzzy.PhoneticRulesVersion)
	}
	if err != nil {
		fmt.Fprintf(stderr, "rufuzzy version: write output: %v\n", err)
		return 1
	}
	return 0
}

func cmdPhonetic(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("phonetic", flag.ContinueOnError)
	fs.SetOutput(stderr)
	profile := fs.String("profile", "entity", "normalization profile: entity or product")
	asJSON := fs.Bool("json", false, "output as JSON")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if fs.NArg() == 0 {
		fmt.Fprintln(stderr, "usage: rufuzzy phonetic [--profile entity|product] [--json] <text>...")
		return 2
	}
	mOpts, err := selectMatchOptions(*profile)
	if err != nil {
		fmt.Fprintf(stderr, "rufuzzy phonetic: %v\n", err)
		return 2
	}
	text := strings.Join(fs.Args(), " ")
	norm := rufuzzy.NormalizeEntity(text, mOpts.Normalize)
	ruMeta := rufuzzy.RuMetaphone(norm)
	cross := rufuzzy.CrossScriptKeysWithOptions(text, mOpts.Normalize)

	if *asJSON {
		err = json.NewEncoder(stdout).Encode(map[string]any{
			"input":      text,
			"norm":       norm,
			"ru_meta":    ruMeta,
			"cross_keys": cross,
		})
	} else {
		_, err = fmt.Fprintf(stdout, "input\t%s\nnorm\t%s\nru_meta\t%s\ncross\t%s\n",
			text, norm, ruMeta, strings.Join(cross, ","))
	}
	if err != nil {
		fmt.Fprintf(stderr, "rufuzzy phonetic: write output: %v\n", err)
		return 1
	}
	return 0
}

func cmdDistance(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("distance", flag.ContinueOnError)
	fs.SetOutput(stderr)
	metric := fs.String("metric", "dl", "metric: dl, osa, lev, weighted, jw, trigram, tokensort, tokenset")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if fs.NArg() != 2 {
		fmt.Fprintln(stderr, "usage: rufuzzy distance [--metric dl|osa|lev|weighted|jw|trigram|tokensort|tokenset] <a> <b>")
		return 2
	}
	a, b := fs.Arg(0), fs.Arg(1)
	var err error
	switch strings.ToLower(*metric) {
	case "dl", "damerau":
		_, err = fmt.Fprintf(stdout, "%d\n", rufuzzy.DamerauLevenshtein(a, b))
	case "osa":
		_, err = fmt.Fprintf(stdout, "%d\n", rufuzzy.OSADistance(a, b))
	case "lev", "levenshtein":
		_, err = fmt.Fprintf(stdout, "%d\n", rufuzzy.Levenshtein(a, b))
	case "weighted":
		_, err = fmt.Fprintf(stdout, "%.6f\n", rufuzzy.WeightedDamerau(a, b, rufuzzy.DefaultWeightOptions()))
	case "jw":
		_, err = fmt.Fprintf(stdout, "%.6f\n", rufuzzy.JaroWinkler(a, b))
	case "trigram":
		_, err = fmt.Fprintf(stdout, "%.6f\n", rufuzzy.TrigramJaccard(a, b))
	case "tokensort":
		_, err = fmt.Fprintf(stdout, "%.6f\n", rufuzzy.TokenSortRatio(a, b))
	case "tokenset":
		_, err = fmt.Fprintf(stdout, "%.6f\n", rufuzzy.TokenSetRatio(a, b))
	default:
		fmt.Fprintf(stderr, "rufuzzy distance: unknown metric %q\n", *metric)
		return 2
	}
	if err != nil {
		fmt.Fprintf(stderr, "rufuzzy distance: write output: %v\n", err)
		return 1
	}
	return 0
}

func cmdScore(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("score", flag.ContinueOnError)
	fs.SetOutput(stderr)
	profile := fs.String("profile", "entity", "matching profile: entity or product")
	asJSON := fs.Bool("json", false, "output full breakdown as JSON")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if fs.NArg() != 2 {
		fmt.Fprintln(stderr, "usage: rufuzzy score [--profile entity|product] [--json] <query> <target>")
		return 2
	}
	mOpts, err := selectMatchOptions(*profile)
	if err != nil {
		fmt.Fprintf(stderr, "rufuzzy score: %v\n", err)
		return 2
	}
	res := rufuzzy.Score(fs.Arg(0), fs.Arg(1), mOpts)
	if *asJSON {
		err = json.NewEncoder(stdout).Encode(res)
	} else {
		bd := res.Breakdown
		_, err = fmt.Fprintf(stdout, "%.4f\tedit=%.3f\tjw=%.3f\ttri=%.3f\tphon=%.3f\tcross=%.3f\tnum_pen=%.2f\tshort_pen=%.2f\n",
			res.Score, bd.Edit, bd.JaroWinkler, bd.Trigram, bd.Phonetic, bd.CrossScript, bd.NumericPenalty, bd.ShortPenalty)
	}
	if err != nil {
		fmt.Fprintf(stderr, "rufuzzy score: write output: %v\n", err)
		return 1
	}
	return 0
}

func readCorpusLines(path string, col int, delim rune, useCSV, hasHeader bool) ([]string, os.FileInfo, error) {
	if col < 1 {
		return nil, nil, fmt.Errorf("--col must be >= 1, got %d", col)
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, nil, err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return nil, nil, err
	}

	var out []string
	if useCSV {
		r := csv.NewReader(bufio.NewReaderSize(f, 256*1024))
		r.Comma = delim
		r.FieldsPerRecord = -1
		first := true
		for {
			rec, err := r.Read()
			if errors.Is(err, io.EOF) {
				break
			}
			if err != nil {
				return nil, nil, err
			}
			if first && hasHeader {
				first = false
				continue
			}
			first = false
			if col-1 < len(rec) {
				out = append(out, strings.TrimSpace(rec[col-1]))
			} else {
				out = append(out, "")
			}
		}
		return out, fi, nil
	}

	br := bufio.NewReaderSize(f, 256*1024)
	sep := string(delim)
	first := true
	for {
		line, err := br.ReadString('\n')
		if err != nil && !errors.Is(err, io.EOF) {
			return nil, nil, err
		}
		if len(line) == 0 && errors.Is(err, io.EOF) {
			break
		}
		line = strings.TrimRight(line, "\r\n")
		if first && hasHeader {
			first = false
			if errors.Is(err, io.EOF) {
				break
			}
			continue
		}
		first = false
		if line == "" {
			if errors.Is(err, io.EOF) {
				break
			}
			continue
		}
		if col == 1 && delim == '\t' && !strings.Contains(line, "\t") {
			out = append(out, strings.TrimSpace(line))
		} else {
			parts := strings.Split(line, sep)
			if col-1 < len(parts) {
				out = append(out, strings.TrimSpace(parts[col-1]))
			} else {
				out = append(out, "")
			}
		}
		if errors.Is(err, io.EOF) {
			break
		}
	}
	return out, fi, nil
}

func parseDelim(s string) (rune, error) {
	switch s {
	case "", `\t`, "\t":
		return '\t', nil
	case ",":
		return ',', nil
	case ";":
		return ';', nil
	case "|":
		return '|', nil
	default:
		rs := []rune(s)
		if len(rs) != 1 {
			return 0, fmt.Errorf("delimiter must be a single character (got %q)", s)
		}
		return rs[0], nil
	}
}

func cmdIndex(args []string, stderr io.Writer) int {
	fs := flag.NewFlagSet("index", flag.ContinueOnError)
	fs.SetOutput(stderr)
	inPath := fs.String("in", "", "input corpus file (one entity per line or delimited table)")
	outPath := fs.String("out", "", "output binary index file (.rfz)")
	col := fs.Int("col", 1, "1-based text column in input file")
	delimStr := fs.String("delim", "\t", "field delimiter (default tab)")
	asCSV := fs.Bool("csv", false, "parse input using RFC 4180 CSV rules")
	header := fs.Bool("header", false, "skip first header row")
	profile := fs.String("profile", "entity", "normalization profile: entity or product")
	maxDF := fs.Int("max-df", 0, "maximum posting list DF (0 = default 2048)")
	candCap := fs.Int("candidate-cap", 0, "candidate shortlist cap (0 = default 48)")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if *inPath == "" || *outPath == "" {
		fmt.Fprintln(stderr, "usage: rufuzzy index --in <corpus.tsv> --out <index.rfz> [--col 1] [--header] [--profile entity|product]")
		return 2
	}
	delim, err := parseDelim(*delimStr)
	if err != nil {
		fmt.Fprintf(stderr, "rufuzzy index: %v\n", err)
		return 2
	}
	mOpts, err := selectMatchOptions(*profile)
	if err != nil {
		fmt.Fprintf(stderr, "rufuzzy index: %v\n", err)
		return 2
	}
	if *maxDF < 0 || *candCap < 0 || *maxDF > math.MaxInt32 || *candCap > math.MaxInt32 {
		fmt.Fprintln(stderr, "rufuzzy index: --max-df and --candidate-cap must be in [0, 2147483647]")
		return 2
	}
	if err := checkOutputNotSameAsInputs(*outPath, *inPath); err != nil {
		fmt.Fprintf(stderr, "rufuzzy index: %v\n", err)
		return 2
	}

	t0 := time.Now()
	corpus, _, err := readCorpusLines(*inPath, *col, delim, *asCSV || delim == ',', *header)
	if err != nil {
		fmt.Fprintf(stderr, "rufuzzy index: read corpus: %v\n", err)
		return 1
	}

	idxOpts := rufuzzy.DefaultIndexOptions()
	idxOpts.Match = mOpts
	if *maxDF > 0 {
		idxOpts.MaxPostingDF = *maxDF
	}
	if *candCap > 0 {
		idxOpts.CandidateCap = *candCap
	}

	idx := rufuzzy.BuildIndex(corpus, idxOpts)
	buildMS := float64(time.Since(t0).Microseconds()) / 1000.0

	if dir := filepath.Dir(*outPath); dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			fmt.Fprintf(stderr, "rufuzzy index: create output dir: %v\n", err)
			return 1
		}
	}
	tSave := time.Now()
	if err := idx.Save(*outPath); err != nil {
		fmt.Fprintf(stderr, "rufuzzy index: save: %v\n", err)
		return 1
	}
	saveMS := float64(time.Since(tSave).Microseconds()) / 1000.0
	fi, _ := os.Stat(*outPath)
	fileBytes := int64(0)
	if fi != nil {
		fileBytes = fi.Size()
	}
	st := idx.Stats()
	fmt.Fprintf(stderr, "[rufuzzy index] docs=%d build=%.1fms save=%.1fms arena=%.2fMB postings=%.2fMB file=%.2fMB out=%s\n",
		st.Docs, buildMS, saveMS, float64(st.ArenaBytes)/1e6, float64(st.PostingBytes)/1e6, float64(fileBytes)/1e6, *outPath)
	return 0
}

type matchJob struct {
	seq   int
	query string
	raw   string
}

type matchOut struct {
	seq  int
	job  matchJob
	hits []rufuzzy.MatchResult
}

func cmdMatch(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("match", flag.ContinueOnError)
	fs.SetOutput(stderr)
	indexPath := fs.String("index", "", "path to prebuilt .rfz binary index")
	corpusPath := fs.String("corpus", "", "path to corpus file (builds index in memory if --index is not set)")
	inPath := fs.String("in", "", "input queries file (default: stdin)")
	outPath := fs.String("out", "", "output file (default: stdout)")
	col := fs.Int("col", 1, "1-based query column in input")
	corpusCol := fs.Int("corpus-col", 1, "1-based text column in --corpus file")
	delimStr := fs.String("delim", "\t", "field delimiter (default tab)")
	asCSV := fs.Bool("csv", false, "parse input as CSV")
	header := fs.Bool("header", false, "input has header row")
	corpusHeader := fs.Bool("corpus-header", false, "--corpus file has header row")
	topK := fs.Int("top", 5, "number of top matches per query")
	minScore := fs.Float64("min-score", 0.0, "minimum similarity threshold in [0, 1]")
	workers := fs.Int("workers", 0, "parallel worker goroutines (0 = GOMAXPROCS)")
	profile := fs.String("profile", "entity", "profile when building from --corpus: entity or product")
	format := fs.String("format", "tsv", "output format: tsv or json")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if (*indexPath == "" && *corpusPath == "") || (*indexPath != "" && *corpusPath != "") {
		fmt.Fprintln(stderr, "rufuzzy match: specify exactly one of --index or --corpus")
		return 2
	}
	if *col < 1 || *corpusCol < 1 || *topK < 1 || *topK > math.MaxInt32 ||
		math.IsNaN(*minScore) || math.IsInf(*minScore, 0) || *minScore < 0 || *minScore > 1 {
		fmt.Fprintln(stderr, "rufuzzy match: invalid --col, --corpus-col, --top, or --min-score")
		return 2
	}
	if *workers < 0 || *workers > maxCLIWorkers {
		fmt.Fprintf(stderr, "rufuzzy match: --workers must be in [0, %d]\n", maxCLIWorkers)
		return 2
	}
	if *format != "tsv" && *format != "json" {
		fmt.Fprintf(stderr, "rufuzzy match: unknown --format %q (expected tsv or json)\n", *format)
		return 2
	}
	delim, err := parseDelim(*delimStr)
	if err != nil {
		fmt.Fprintf(stderr, "rufuzzy match: %v\n", err)
		return 2
	}
	if err := checkOutputNotSameAsInputs(*outPath, *inPath, *indexPath, *corpusPath); err != nil {
		fmt.Fprintf(stderr, "rufuzzy match: %v\n", err)
		return 2
	}
	if *outPath != "" && *inPath == "" {
		if f, ok := stdin.(*os.File); ok {
			if inInfo, err := f.Stat(); err == nil && inInfo.Mode().IsRegular() {
				if outInfo, err := os.Stat(*outPath); err == nil && os.SameFile(outInfo, inInfo) {
					fmt.Fprintf(stderr, "rufuzzy match: output path %q refers to the same file as stdin\n", *outPath)
					return 2
				}
			}
		}
	}

	var idx *rufuzzy.Index
	var inputInfos []os.FileInfo
	if *indexPath != "" {
		// Load directly from the opened file descriptor whose FileInfo is retained for
		// os.SameFile verification before truncating --out (eliminates rename TOCTOU).
		idxFile, err := os.Open(*indexPath)
		if err != nil {
			fmt.Fprintf(stderr, "rufuzzy match: open index: %v\n", err)
			return 1
		}
		defer idxFile.Close()
		idxInfo, err := idxFile.Stat()
		if err != nil {
			fmt.Fprintf(stderr, "rufuzzy match: stat index: %v\n", err)
			return 1
		}
		inputInfos = append(inputInfos, idxInfo)

		idx, err = rufuzzy.LoadIndexFile(idxFile)
		if err != nil {
			fmt.Fprintf(stderr, "rufuzzy match: load index: %v\n", err)
			return 1
		}
	} else {
		mOpts, err := selectMatchOptions(*profile)
		if err != nil {
			fmt.Fprintf(stderr, "rufuzzy match: %v\n", err)
			return 2
		}
		corpus, corpusInfo, err := readCorpusLines(*corpusPath, *corpusCol, delim, *asCSV || delim == ',', *corpusHeader)
		if err != nil {
			fmt.Fprintf(stderr, "rufuzzy match: read corpus: %v\n", err)
			return 1
		}
		inputInfos = append(inputInfos, corpusInfo)
		idxOpts := rufuzzy.DefaultIndexOptions()
		idxOpts.Match = mOpts
		idx = rufuzzy.BuildIndex(corpus, idxOpts)
	}
	if afterLoadIndexHook != nil {
		afterLoadIndexHook()
	}

	evalOpts := idx.Options().Match
	evalOpts.MinScore = *minScore

	var in io.Reader = stdin
	var inFile *os.File
	if *inPath != "" {
		f, err := os.Open(*inPath)
		if err != nil {
			fmt.Fprintf(stderr, "rufuzzy match: open input: %v\n", err)
			return 1
		}
		inFile = f
		defer func() {
			if inFile != nil {
				_ = inFile.Close()
			}
		}()
		fi, err := f.Stat()
		if err != nil {
			fmt.Fprintf(stderr, "rufuzzy match: stat input: %v\n", err)
			return 1
		}
		inputInfos = append(inputInfos, fi)
		in = f
	} else if f, ok := stdin.(*os.File); ok {
		fi, err := f.Stat()
		if err != nil {
			fmt.Fprintf(stderr, "rufuzzy match: stat stdin: %v\n", err)
			return 1
		}
		if fi.Mode().IsRegular() {
			inputInfos = append(inputInfos, fi)
		}
	}

	var out io.Writer = stdout
	var outFile *os.File
	if *outPath != "" {
		// Open without O_TRUNC first, verify the open file descriptor against all input
		// descriptors/paths via os.SameFile, and only then truncate — eliminates TOCTOU.
		f, err := os.OpenFile(*outPath, os.O_WRONLY|os.O_CREATE, 0o666)
		if err != nil {
			fmt.Fprintf(stderr, "rufuzzy match: create output: %v\n", err)
			return 1
		}
		outInfo, err := f.Stat()
		if err != nil {
			_ = f.Close()
			fmt.Fprintf(stderr, "rufuzzy match: stat output: %v\n", err)
			return 1
		}
		for _, inInfo := range inputInfos {
			if os.SameFile(outInfo, inInfo) {
				_ = f.Close()
				fmt.Fprintf(stderr, "rufuzzy match: output path %q refers to the same file as an input\n", *outPath)
				return 2
			}
		}
		if outInfo.Mode().IsRegular() {
			if err := f.Truncate(0); err != nil {
				_ = f.Close()
				fmt.Fprintf(stderr, "rufuzzy match: truncate output: %v\n", err)
				return 1
			}
			if _, err := f.Seek(0, io.SeekStart); err != nil {
				_ = f.Close()
				fmt.Fprintf(stderr, "rufuzzy match: seek output: %v\n", err)
				return 1
			}
		}
		outFile = f
		defer func() {
			if outFile != nil {
				_ = outFile.Close()
			}
		}()
		out = f
	}
	bw := bufio.NewWriterSize(out, 256*1024)

	nWorkers := *workers
	if nWorkers <= 0 {
		nWorkers = runtime.GOMAXPROCS(0)
	}
	if nWorkers < 1 {
		nWorkers = 1
	}
	if nWorkers > maxCLIWorkers {
		nWorkers = maxCLIWorkers
	}

	// Bounded task queues and reorder window preserve strict input order while decoupling
	// blocking input reads from dispatch so output write errors abort immediately even if
	// stdin remains open without EOF.
	linesCh := make(chan matchJob, nWorkers*2)
	jobs := make(chan matchJob, nWorkers*2)
	results := make(chan matchOut, nWorkers*2)
	windowSem := make(chan struct{}, nWorkers*4)
	stopCh := make(chan struct{})
	var stopOnce sync.Once
	signalStop := func() {
		stopOnce.Do(func() { close(stopCh) })
	}

	var workerWG sync.WaitGroup
	for w := 0; w < nWorkers; w++ {
		workerWG.Add(1)
		go func() {
			defer workerWG.Done()
			for j := range jobs {
				select {
				case <-stopCh:
					results <- matchOut{seq: j.seq, job: j}
				default:
					hits := idx.SearchWithOptions(j.query, *topK, evalOpts)
					results <- matchOut{seq: j.seq, job: j, hits: hits}
				}
			}
		}()
	}

	go func() {
		workerWG.Wait()
		close(results)
	}()

	var writeErr error
	writerDone := make(chan struct{})
	go func() {
		defer close(writerDone)
		if *format == "tsv" && *header {
			if _, err := fmt.Fprintln(bw, "query\trank\tdoc_index\tmatch\tscore"); err != nil {
				writeErr = err
				signalStop()
			}
		}
		pending := make(map[int]matchOut, nWorkers*4)
		nextSeq := 0
		for res := range results {
			pending[res.seq] = res
			for {
				item, ok := pending[nextSeq]
				if !ok {
					break
				}
				delete(pending, nextSeq)
				<-windowSem
				nextSeq++
				if writeErr != nil {
					continue
				}
				if err := writeMatchOutput(bw, *format, item); err != nil {
					writeErr = err
					signalStop()
				}
			}
		}
	}()

	readerDone := make(chan error, 1)
	go func() {
		defer close(linesCh)
		err := streamQueries(in, *col, delim, *asCSV || delim == ',', *header, stopCh, func(seq int, query, raw string) error {
			select {
			case <-stopCh:
				return errOutputStopped
			case linesCh <- matchJob{seq: seq, query: query, raw: raw}:
				return nil
			}
		})
		readerDone <- err
	}()

dispatchLoop:
	for {
		select {
		case <-stopCh:
			break dispatchLoop
		case j, ok := <-linesCh:
			if !ok {
				break dispatchLoop
			}
			select {
			case <-stopCh:
				break dispatchLoop
			case windowSem <- struct{}{}:
			}
			select {
			case <-stopCh:
				<-windowSem
				break dispatchLoop
			case jobs <- j:
			}
		}
	}
	close(jobs)
	<-writerDone

	var readErr error
	stoppedByWrite := false
	select {
	case <-stopCh:
		stoppedByWrite = true
	default:
	}
	if inFile != nil {
		_ = inFile.Close()
		inFile = nil
		readErr = <-readerDone
	} else if !stoppedByWrite {
		readErr = <-readerDone
	}

	if flushErr := bw.Flush(); flushErr != nil && writeErr == nil {
		writeErr = flushErr
	}
	if outFile != nil {
		if closeErr := outFile.Close(); closeErr != nil && writeErr == nil {
			writeErr = closeErr
		}
		outFile = nil
	}
	if writeErr != nil {
		fmt.Fprintf(stderr, "rufuzzy match: write output: %v\n", writeErr)
		return 1
	}
	if readErr != nil && !errors.Is(readErr, errOutputStopped) {
		fmt.Fprintf(stderr, "rufuzzy match: read input: %v\n", readErr)
		return 1
	}
	return 0
}

func streamQueries(r io.Reader, col int, delim rune, useCSV, hasHeader bool, stopCh <-chan struct{}, emit func(seq int, query, raw string) error) error {
	seq := 0
	if useCSV {
		cr := csv.NewReader(bufio.NewReaderSize(r, 256*1024))
		cr.Comma = delim
		cr.FieldsPerRecord = -1
		first := true
		for {
			select {
			case <-stopCh:
				return errOutputStopped
			default:
			}
			rec, err := cr.Read()
			if errors.Is(err, io.EOF) {
				return nil
			}
			if err != nil {
				return err
			}
			if first && hasHeader {
				first = false
				continue
			}
			first = false
			q := ""
			if col-1 < len(rec) {
				q = strings.TrimSpace(rec[col-1])
			}
			if err := emit(seq, q, strings.Join(rec, string(delim))); err != nil {
				return err
			}
			seq++
		}
	}

	br := bufio.NewReaderSize(r, 256*1024)
	sep := string(delim)
	first := true
	for {
		select {
		case <-stopCh:
			return errOutputStopped
		default:
		}
		line, err := br.ReadString('\n')
		if err != nil && !errors.Is(err, io.EOF) {
			return err
		}
		if len(line) == 0 && errors.Is(err, io.EOF) {
			return nil
		}
		line = strings.TrimRight(line, "\r\n")
		if first && hasHeader {
			first = false
			if errors.Is(err, io.EOF) {
				return nil
			}
			continue
		}
		first = false
		if line == "" {
			if errors.Is(err, io.EOF) {
				return nil
			}
			continue
		}
		q := ""
		if col == 1 && delim == '\t' && !strings.Contains(line, "\t") {
			q = strings.TrimSpace(line)
		} else {
			parts := strings.Split(line, sep)
			if col-1 < len(parts) {
				q = strings.TrimSpace(parts[col-1])
			}
		}
		if err := emit(seq, q, line); err != nil {
			return err
		}
		seq++
		if errors.Is(err, io.EOF) {
			return nil
		}
	}
}

func sanitizeTSVField(s string) string {
	return strings.NewReplacer("\t", " ", "\r", " ", "\n", " ").Replace(s)
}

func writeMatchOutput(w io.Writer, format string, item matchOut) error {
	if format == "json" {
		b, err := json.Marshal(map[string]any{
			"query":   item.job.query,
			"matches": item.hits,
		})
		if err != nil {
			return err
		}
		_, err = w.Write(append(b, '\n'))
		return err
	}
	qClean := sanitizeTSVField(item.job.query)
	if len(item.hits) == 0 {
		_, err := fmt.Fprintf(w, "%s\t0\t-1\t\t0.0000\n", qClean)
		return err
	}
	for rank, h := range item.hits {
		if _, err := fmt.Fprintf(w, "%s\t%d\t%d\t%s\t%.4f\n",
			qClean, rank+1, h.Index, sanitizeTSVField(h.Text), h.Score); err != nil {
			return err
		}
	}
	return nil
}
