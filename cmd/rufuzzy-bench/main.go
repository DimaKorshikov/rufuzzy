package main

import (
	"bufio"
	"encoding/json"
	"flag"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/DimaKorshikov/rufuzzy"
)

type pairRow struct {
	Label  int
	Slice  string
	Query  string
	Target string
	Note   string
}

type sliceStat struct {
	N          int     `json:"n"`
	RecallAt1  float64 `json:"recall_at_1"`
	RecallAt5  float64 `json:"recall_at_5"`
	RecallAt10 float64 `json:"recall_at_10"`
	MRR        float64 `json:"mrr"`
	rawR5      int
}

type retrievalRes struct {
	CorpusSize int                  `json:"corpus_size"`
	BuildMS    float64              `json:"build_ms"`
	Slices     map[string]sliceStat `json:"slices"`
	Overall    sliceStat            `json:"overall"`
}

type bestF1 struct {
	F1        float64 `json:"f1"`
	Threshold float64 `json:"threshold"`
	Precision float64 `json:"precision"`
	Recall    float64 `json:"recall"`
	FPR       float64 `json:"fpr"`
}

type pairwiseRes struct {
	PosN                  int     `json:"pos_n"`
	NegN                  int     `json:"neg_n"`
	ROCAUC                float64 `json:"roc_auc"`
	FPAt080               int     `json:"fp_at_080"`
	FPRAt080              float64 `json:"fpr_at_080"`
	FPRAt070              float64 `json:"fpr_at_070"`
	Best                  bestF1  `json:"best"`
	FPR080ShortConfusable float64 `json:"fpr_080_short_confusable,omitempty"`
	FPR080NumericAndRole  float64 `json:"fpr_080_numeric_and_role,omitempty"`
}

func loadGolden(path string) ([]pairRow, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var out []pairRow
	sc := bufio.NewScanner(f)
	headerSkipped := false
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if !headerSkipped && strings.HasPrefix(line, "label\t") {
			headerSkipped = true
			continue
		}
		p := strings.Split(line, "\t")
		if len(p) >= 5 {
			lbl := 0
			if p[0] == "1" {
				lbl = 1
			}
			out = append(out, pairRow{Label: lbl, Slice: p[1], Query: strings.TrimSpace(p[2]), Target: strings.TrimSpace(p[3]), Note: strings.TrimSpace(p[4])})
		}
	}
	return out, sc.Err()
}

func loadWikidata(path string) ([]pairRow, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var out []pairRow
	sc := bufio.NewScanner(f)
	first := true
	for sc.Scan() {
		if first {
			first = false
			continue
		}
		p := strings.Split(sc.Text(), "\t")
		if len(p) >= 5 {
			out = append(out, pairRow{Label: 1, Slice: p[1], Query: p[3], Target: p[4], Note: p[2]})
		}
	}
	return out, sc.Err()
}

func loadWikidataHN(path string) ([]pairRow, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var out []pairRow
	sc := bufio.NewScanner(f)
	first := true
	for sc.Scan() {
		if first {
			first = false
			continue
		}
		p := strings.Split(sc.Text(), "\t")
		if len(p) >= 4 {
			out = append(out, pairRow{Label: 0, Slice: "hard_negative", Query: p[2], Target: p[3]})
		}
	}
	return out, sc.Err()
}

func round1(x float64) float64 { return math.Round(x*10) / 10.0 }
func round3(x float64) float64 { return math.Round(x*1000) / 1000.0 }
func round4(x float64) float64 { return math.Round(x*10000) / 10000.0 }

func evalRetrieval(corpus []string, queries []pairRow, opts rufuzzy.MatchOptions, showMisses int) retrievalRes {
	targetIDs := make(map[string]map[int]bool, len(corpus))
	for i, doc := range corpus {
		low := strings.ToLower(doc)
		if targetIDs[low] == nil {
			targetIDs[low] = make(map[int]bool)
		}
		targetIDs[low][i] = true
	}

	t0 := time.Now()
	docs := make([]rufuzzy.Prepared, len(corpus))
	for i, doc := range corpus {
		docs[i] = rufuzzy.Prepare(doc, opts)
	}
	buildMS := float64(time.Since(t0).Microseconds()) / 1000.0

	ranks := make([]int, len(queries))
	top1ID := make([]int, len(queries))
	top1Sc := make([]float64, len(queries))

	workers := runtime.GOMAXPROCS(0)
	if workers < 1 {
		workers = 1
	}
	var wg sync.WaitGroup
	chunk := (len(queries) + workers - 1) / workers
	for w := 0; w < workers; w++ {
		lo := w * chunk
		if lo >= len(queries) {
			break
		}
		hi := min(len(queries), lo+chunk)
		wg.Add(1)
		go func(start, end int) {
			defer wg.Done()
			type hit struct {
				id int
				sc float64
			}
			hits := make([]hit, 0, len(docs))
			for qi := start; qi < end; qi++ {
				row := queries[qi]
				pq := rufuzzy.Prepare(row.Query, opts)
				gold := targetIDs[strings.ToLower(row.Target)]
				hits = hits[:0]
				for i := range docs {
					sc := rufuzzy.ScorePrepared(pq, docs[i], opts).Score
					if sc > 0 {
						hits = append(hits, hit{id: i, sc: sc})
					}
				}
				sort.Slice(hits, func(i, j int) bool {
					if hits[i].sc != hits[j].sc {
						return hits[i].sc > hits[j].sc
					}
					return hits[i].id < hits[j].id
				})
				if len(hits) > 0 {
					top1ID[qi] = hits[0].id
					top1Sc[qi] = hits[0].sc
				}
				lim := min(10, len(hits))
				for pos := 0; pos < lim; pos++ {
					if gold[hits[pos].id] {
						ranks[qi] = pos + 1
						break
					}
				}
			}
		}(lo, hi)
	}
	wg.Wait()

	type acc struct {
		n, r1, r5, r10 int
		mrr            float64
	}
	bySlice := make(map[string]*acc)
	missesPrinted := 0

	for qi, row := range queries {
		st := bySlice[row.Slice]
		if st == nil {
			st = &acc{}
			bySlice[row.Slice] = st
		}
		st.n++
		rank := ranks[qi]
		if rank == 1 {
			st.r1++
		}
		if rank >= 1 && rank <= 5 {
			st.r5++
		}
		if rank >= 1 && rank <= 10 {
			st.r10++
		}
		if rank > 0 {
			st.mrr += 1.0 / float64(rank)
		} else if showMisses > 0 && missesPrinted < showMisses {
			missesPrinted++
			goldSc := rufuzzy.Score(row.Query, row.Target, opts).Score
			fmt.Fprintf(os.Stderr, "  [MISS %s] %q -> want %q (sc=%.3f, keysQ=%v, keysT=%v) | top1=%s=%.3f\n",
				row.Slice, row.Query, row.Target, goldSc, rufuzzy.CrossScriptKeys(row.Query), rufuzzy.CrossScriptKeys(row.Target), corpus[top1ID[qi]], top1Sc[qi])
		}
	}

	slicesOut := make(map[string]sliceStat, len(bySlice))
	var totN, totR1, totR5, totR10 int
	var totMRR float64
	for sl, st := range bySlice {
		n := float64(max(1, st.n))
		slicesOut[sl] = sliceStat{
			N:          st.n,
			RecallAt1:  round1(100 * float64(st.r1) / n),
			RecallAt5:  round1(100 * float64(st.r5) / n),
			RecallAt10: round1(100 * float64(st.r10) / n),
			MRR:        round3(st.mrr / n),
		}
		totN += st.n
		totR1 += st.r1
		totR5 += st.r5
		totR10 += st.r10
		totMRR += st.mrr
	}
	tn := float64(max(1, totN))
	return retrievalRes{
		CorpusSize: len(corpus),
		BuildMS:    round3(buildMS),
		Slices:     slicesOut,
		Overall: sliceStat{
			N:          totN,
			RecallAt1:  round1(100 * float64(totR1) / tn),
			RecallAt5:  round1(100 * float64(totR5) / tn),
			RecallAt10: round1(100 * float64(totR10) / tn),
			MRR:        round3(totMRR / tn),
			rawR5:      totR5,
		},
	}
}

func computeAUC(yTrue []int, yScore []float64) float64 {
	type pair struct {
		sc float64
		y  int
	}
	arr := make([]pair, len(yTrue))
	nPos := 0
	for i := range yTrue {
		arr[i] = pair{sc: yScore[i], y: yTrue[i]}
		if yTrue[i] == 1 {
			nPos++
		}
	}
	nNeg := len(yTrue) - nPos
	if nPos == 0 || nNeg == 0 {
		return 0
	}
	sort.Slice(arr, func(i, j int) bool { return arr[i].sc < arr[j].sc })
	rankSum := 0.0
	for i := 0; i < len(arr); {
		j := i + 1
		for j < len(arr) && arr[j].sc == arr[i].sc {
			j++
		}
		avgRank := float64(i+1+j) / 2.0
		for k := i; k < j; k++ {
			if arr[k].y == 1 {
				rankSum += avgRank
			}
		}
		i = j
	}
	u := rankSum - float64(nPos*(nPos+1))/2.0
	return round4(u / float64(nPos*nNeg))
}

func evalPairwise(pos, neg []pairRow, opts rufuzzy.MatchOptions, showFP bool) pairwiseRes {
	yTrue := make([]int, 0, len(pos)+len(neg))
	yScore := make([]float64, 0, len(pos)+len(neg))
	for _, r := range pos {
		yTrue = append(yTrue, 1)
		yScore = append(yScore, rufuzzy.Score(r.Query, r.Target, opts).Score)
	}
	var negScores []float64
	var shortN, shortFP, numN, numFP int
	for _, r := range neg {
		sr := rufuzzy.Score(r.Query, r.Target, opts)
		yTrue = append(yTrue, 0)
		yScore = append(yScore, sr.Score)
		negScores = append(negScores, sr.Score)
		if showFP && sr.Score >= 0.80 {
			fmt.Fprintf(os.Stderr, "  [FP>=0.80 %s] %q vs %q -> %.3f (bd=%+v)\n", r.Note, r.Query, r.Target, sr.Score, sr.Breakdown)
		}
		if strings.HasPrefix(r.Note, "short_") || strings.HasPrefix(r.Note, "brand_") {
			shortN++
			if sr.Score >= 0.80 {
				shortFP++
			}
		} else if strings.HasPrefix(r.Note, "numeric_") || strings.HasPrefix(r.Note, "org_") || strings.HasPrefix(r.Note, "role_") {
			numN++
			if sr.Score >= 0.80 {
				numFP++
			}
		}
	}

	fp80, fp70 := 0, 0
	for _, s := range negScores {
		if s >= 0.80 {
			fp80++
		}
		if s >= 0.70 {
			fp70++
		}
	}
	best := bestF1{FPR: 100.0}
	bestFrac := -1.0
	for step := 5; step < 100; step += 2 {
		thr := float64(step) / 100.0
		tp, fp := 0, 0
		for i, y := range yTrue {
			if yScore[i] >= thr {
				if y == 1 {
					tp++
				} else {
					fp++
				}
			}
		}
		prec := float64(tp) / float64(max(1, tp+fp))
		rec := float64(tp) / float64(max(1, len(pos)))
		f1 := 0.0
		if prec+rec > 0 {
			f1 = 2 * prec * rec / (prec + rec)
		}
		if f1 > bestFrac {
			bestFrac = f1
			best = bestF1{
				F1:        round1(100 * f1),
				Threshold: thr,
				Precision: round1(100 * prec),
				Recall:    round1(100 * rec),
				FPR:       round1(100 * float64(fp) / float64(max(1, len(neg)))),
			}
		}
	}

	out := pairwiseRes{
		PosN:     len(pos),
		NegN:     len(neg),
		ROCAUC:   computeAUC(yTrue, yScore),
		FPAt080:  fp80,
		FPRAt080: round1(100 * float64(fp80) / float64(max(1, len(neg)))),
		FPRAt070: round1(100 * float64(fp70) / float64(max(1, len(neg)))),
		Best:     best,
	}
	if shortN > 0 {
		out.FPR080ShortConfusable = round1(100 * float64(shortFP) / float64(shortN))
	}
	if numN > 0 {
		out.FPR080NumericAndRole = round1(100 * float64(numFP) / float64(numN))
	}
	return out
}

func procStatusMB(field string) float64 {
	b, err := os.ReadFile("/proc/self/status")
	if err != nil {
		return 0
	}
	for _, ln := range strings.Split(string(b), "\n") {
		if strings.HasPrefix(ln, field) {
			fields := strings.Fields(ln)
			if len(fields) >= 2 {
				kb, err := strconv.ParseFloat(fields[1], 64)
				if err == nil {
					return round1(kb / 1024.0)
				}
			}
		}
	}
	return 0
}

func percentileFloat(sorted []float64, pct float64) float64 {
	if len(sorted) == 0 {
		return 0
	}
	k := float64(len(sorted)-1) * (pct / 100.0)
	lo := int(math.Floor(k))
	hi := int(math.Ceil(k))
	if lo == hi {
		return sorted[lo]
	}
	return sorted[lo] + (sorted[hi]-sorted[lo])*(k-float64(lo))
}

func round2(x float64) float64 { return math.Round(x*100) / 100.0 }

func evalIndexedRetrieval(corpus []string, queries []pairRow, idxOpts rufuzzy.IndexOptions) retrievalRes {
	targetIDs := make(map[string]map[int]bool, len(corpus))
	for i, doc := range corpus {
		low := strings.ToLower(doc)
		if targetIDs[low] == nil {
			targetIDs[low] = make(map[int]bool)
		}
		targetIDs[low][i] = true
	}

	t0 := time.Now()
	idx := rufuzzy.BuildIndex(corpus, idxOpts)
	buildMS := float64(time.Since(t0).Microseconds()) / 1000.0

	qTexts := make([]string, len(queries))
	for i, r := range queries {
		qTexts[i] = r.Query
	}
	batch := idx.SearchBatch(qTexts, 10, 0)

	type acc struct {
		n, r1, r5, r10 int
		mrr            float64
	}
	bySlice := make(map[string]*acc)
	for qi, row := range queries {
		st := bySlice[row.Slice]
		if st == nil {
			st = &acc{}
			bySlice[row.Slice] = st
		}
		st.n++
		gold := targetIDs[strings.ToLower(row.Target)]
		rank := 0
		for pos, hit := range batch[qi] {
			if gold[hit.Index] {
				rank = pos + 1
				break
			}
		}
		if rank == 1 {
			st.r1++
		}
		if rank >= 1 && rank <= 5 {
			st.r5++
		}
		if rank >= 1 && rank <= 10 {
			st.r10++
		}
		if rank > 0 {
			st.mrr += 1.0 / float64(rank)
		}
	}

	slicesOut := make(map[string]sliceStat, len(bySlice))
	var totN, totR1, totR5, totR10 int
	var totMRR float64
	for sl, st := range bySlice {
		n := float64(max(1, st.n))
		slicesOut[sl] = sliceStat{
			N:          st.n,
			RecallAt1:  round1(100 * float64(st.r1) / n),
			RecallAt5:  round1(100 * float64(st.r5) / n),
			RecallAt10: round1(100 * float64(st.r10) / n),
			MRR:        round3(st.mrr / n),
		}
		totN += st.n
		totR1 += st.r1
		totR5 += st.r5
		totR10 += st.r10
		totMRR += st.mrr
	}
	tn := float64(max(1, totN))
	return retrievalRes{
		CorpusSize: len(corpus),
		BuildMS:    round3(buildMS),
		Slices:     slicesOut,
		Overall: sliceStat{
			N:          totN,
			RecallAt1:  round1(100 * float64(totR1) / tn),
			RecallAt5:  round1(100 * float64(totR5) / tn),
			RecallAt10: round1(100 * float64(totR10) / tn),
			MRR:        round3(totMRR / tn),
			rawR5:      totR5,
		},
	}
}

type scaleQueryRow struct {
	ExpectedID   int
	ExpectedText string
	Query        string
}

func loadScaleQueriesTSV(path string) ([]scaleQueryRow, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var out []scaleQueryRow
	sc := bufio.NewScanner(f)
	buf := make([]byte, 0, 64*1024)
	sc.Buffer(buf, 1024*1024)
	for sc.Scan() {
		parts := strings.SplitN(sc.Text(), "\t", 3)
		if len(parts) < 3 {
			continue
		}
		id, _ := strconv.Atoi(parts[0])
		out = append(out, scaleQueryRow{
			ExpectedID:   id,
			ExpectedText: strings.ToLower(strings.TrimSpace(parts[1])),
			Query:        parts[2],
		})
	}
	return out, sc.Err()
}

func loadCatalogLimit(path string, limit int) ([]string, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	out := make([]string, 0, limit)
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		s := strings.TrimSpace(sc.Text())
		if s == "" {
			continue
		}
		out = append(out, s)
		if limit > 0 && len(out) >= limit {
			break
		}
	}
	return out, sc.Err()
}

func runScaleBuild(catalogPath string, catalogSize int, indexOut string) {
	corpus, err := loadCatalogLimit(catalogPath, catalogSize)
	if err != nil {
		fmt.Fprintf(os.Stderr, "load catalog: %v\n", err)
		os.Exit(1)
	}
	t0 := time.Now()
	idx := rufuzzy.BuildIndex(corpus, rufuzzy.DefaultIndexOptions())
	buildMS := float64(time.Since(t0).Microseconds()) / 1000.0

	tSave := time.Now()
	if err := idx.Save(indexOut); err != nil {
		fmt.Fprintf(os.Stderr, "save index: %v\n", err)
		os.Exit(1)
	}
	saveMS := float64(time.Since(tSave).Microseconds()) / 1000.0
	fi, _ := os.Stat(indexOut)
	fileMB := 0.0
	if fi != nil {
		fileMB = round2(float64(fi.Size()) / 1e6)
	}
	st := idx.Stats()
	res := map[string]any{
		"catalog_size":      len(corpus),
		"build_ms":          round1(buildMS),
		"save_ms":           round1(saveMS),
		"file_mb":           fileMB,
		"arena_mb":          round2(float64(st.ArenaBytes) / 1e6),
		"posting_mb":        round2(float64(st.PostingBytes) / 1e6),
		"total_postings":    st.TotalPostings,
		"build_peak_rss_mb": procStatusMB("VmHWM:"),
	}
	enc := json.NewEncoder(os.Stdout)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(res)
}

func runScaleLoad(indexPath, queriesPath string, batchMode bool) {
	queries, err := loadScaleQueriesTSV(queriesPath)
	if err != nil || len(queries) == 0 {
		fmt.Fprintf(os.Stderr, "load queries: %v\n", err)
		os.Exit(1)
	}

	t0 := time.Now()
	idx, err := rufuzzy.LoadIndex(indexPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "load index: %v\n", err)
		os.Exit(1)
	}
	loadMS := float64(time.Since(t0).Microseconds()) / 1000.0
	baseRSS := procStatusMB("VmRSS:")
	loadPeakRSS := procStatusMB("VmHWM:")
	if loadPeakRSS < baseRSS {
		loadPeakRSS = baseRSS
	}

	st := idx.Stats()
	if batchMode {
		qTexts := make([]string, len(queries))
		for i, q := range queries {
			qTexts[i] = q.Query
		}
		// Warm-up
		_ = idx.SearchBatch(qTexts[:min(4, len(qTexts))], 5, 0)
		tAll := time.Now()
		batch := idx.SearchBatch(qTexts, 5, 0)
		dtS := time.Since(tAll).Seconds()
		nonEmpty := 0
		hits5 := 0
		for i, hits := range batch {
			if len(hits) > 0 {
				nonEmpty++
			}
			for _, h := range hits {
				if h.Index == queries[i].ExpectedID || strings.ToLower(h.Text) == queries[i].ExpectedText {
					hits5++
					break
				}
			}
		}
		peakRSS := max(procStatusMB("VmHWM:"), baseRSS)
		res := map[string]any{
			"key":           "rufuzzy_v02_batch",
			"model":         fmt.Sprintf("rufuzzy %s Index batch (%d cores)", rufuzzy.Version, runtime.GOMAXPROCS(0)),
			"catalog_size":  idx.Len(),
			"n_queries":     len(queries),
			"load_ms":       round1(loadMS),
			"base_rss_mb":   baseRSS,
			"peak_rss_mb":   peakRSS,
			"arena_mb":      round2(float64(st.ArenaBytes) / 1e6),
			"posting_mb":    round2(float64(st.PostingBytes) / 1e6),
			"p50_ms":        nil,
			"p99_ms":        nil,
			"mean_ms":       round2(dtS * 1000.0 / float64(len(queries))),
			"qps":           round1(float64(len(queries)) / math.Max(1e-9, dtS)),
			"non_empty_pct": round1(100.0 * float64(nonEmpty) / float64(len(queries))),
			"top5_hit_pct":  round1(100.0 * float64(hits5) / float64(len(queries))),
		}
		enc := json.NewEncoder(os.Stdout)
		enc.SetEscapeHTML(false)
		_ = enc.Encode(res)
		return
	}

	// Single-thread latency benchmark (record cold first query, then measure all N queries).
	tFirst := time.Now()
	_ = idx.Search(queries[0].Query, 5)
	firstQueryMS := float64(time.Since(tFirst).Microseconds()) / 1000.0

	lats := make([]float64, len(queries))
	nonEmpty := 0
	hits5 := 0
	tAll := time.Now()
	for i, q := range queries {
		tq := time.Now()
		hits := idx.Search(q.Query, 5)
		lats[i] = float64(time.Since(tq).Microseconds()) / 1000.0
		if len(hits) > 0 {
			nonEmpty++
		}
		for _, h := range hits {
			if h.Index == q.ExpectedID || strings.ToLower(h.Text) == q.ExpectedText {
				hits5++
				break
			}
		}
	}
	dtS := time.Since(tAll).Seconds()
	sort.Float64s(lats)
	peakRSS := max(procStatusMB("VmHWM:"), baseRSS)

	res := map[string]any{
		"key":               "rufuzzy_v01",
		"model":             fmt.Sprintf("rufuzzy %s Index (Go stdlib)", rufuzzy.Version),
		"catalog_size":      idx.Len(),
		"n_queries":         len(queries),
		"load_ms":           round1(loadMS),
		"first_query_ms":    round2(firstQueryMS),
		"base_rss_mb":       baseRSS,
		"load_peak_rss_mb":  loadPeakRSS,
		"peak_rss_mb":       peakRSS,
		"arena_mb":          round2(float64(st.ArenaBytes) / 1e6),
		"posting_mb":        round2(float64(st.PostingBytes) / 1e6),
		"p50_ms":            round2(percentileFloat(lats, 50)),
		"p99_ms":            round2(percentileFloat(lats, 99)),
		"mean_ms":           round2(dtS * 1000.0 / float64(len(queries))),
		"qps":               round1(float64(len(queries)) / math.Max(1e-9, dtS)),
		"non_empty_pct":     round1(100.0 * float64(nonEmpty) / float64(len(queries))),
		"top5_hit_pct":      round1(100.0 * float64(hits5) / float64(len(queries))),
	}
	enc := json.NewEncoder(os.Stdout)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(res)
}

func main() {
	mode := flag.String("mode", "quality", "benchmark mode: quality | scale-build | scale-load | scale-batch")
	split := flag.String("wikidata-split", "dev", "wikidata split to evaluate: dev | test | none")
	misses := flag.Int("show-misses", 0, "print up to N retrieval misses to stderr")
	showFP := flag.Bool("show-fp", false, "print hard-negative FP>=0.80 to stderr")
	catalogPath := flag.String("catalog", filepath.Join("benchmarks", "data", "yandex_geo_orgs_200k.txt"), "catalog file for scale-build")
	catalogSize := flag.Int("catalog-size", 200000, "catalog size for scale-build")
	indexOut := flag.String("index-out", "", "output .rfz index path for scale-build")
	indexIn := flag.String("index-in", "", "input .rfz index path for scale-load/scale-batch")
	queriesIn := flag.String("queries-in", "", "input queries TSV for scale-load/scale-batch")
	flag.Parse()

	switch *mode {
	case "scale-build":
		runScaleBuild(*catalogPath, *catalogSize, *indexOut)
		return
	case "scale-load":
		runScaleLoad(*indexIn, *queriesIn, false)
		return
	case "scale-batch":
		runScaleLoad(*indexIn, *queriesIn, true)
		return
	}

	opts := rufuzzy.DefaultMatchOptions()
	idxOpts := rufuzzy.DefaultIndexOptions()
	golden, err := loadGolden(filepath.Join("tests", "golden", "golden_pairs.tsv"))
	if err != nil {
		fmt.Fprintf(os.Stderr, "load golden: %v\n", err)
		os.Exit(1)
	}
	var posG, negG []pairRow
	seenDoc := make(map[string]bool)
	var goldenCorpus []string
	for _, r := range golden {
		if r.Label == 1 {
			posG = append(posG, r)
		} else {
			negG = append(negG, r)
		}
		for _, txt := range []string{r.Target, func() string {
			if r.Label == 0 {
				return r.Query
			}
			return ""
		}()} {
			if txt != "" {
				low := strings.ToLower(txt)
				if !seenDoc[low] {
					seenDoc[low] = true
					goldenCorpus = append(goldenCorpus, txt)
				}
			}
		}
	}

	gRet := evalRetrieval(goldenCorpus, posG, opts, *misses)
	gIdxRet := evalIndexedRetrieval(goldenCorpus, posG, idxOpts)
	gPair := evalPairwise(posG, negG, opts, *showFP)

	indexParity := map[string]any{
		"golden": map[string]any{
			"brute_r5":       gRet.Overall.RecallAt5,
			"index_r5":       gIdxRet.Overall.RecallAt5,
			"delta_pp":       round1(100 * float64(gIdxRet.Overall.rawR5-gRet.Overall.rawR5) / float64(max(1, gRet.Overall.N))),
			"index_r1":       gIdxRet.Overall.RecallAt1,
			"index_cross_r5": gIdxRet.Slices["cross_script"].RecallAt5,
		},
	}

	res := map[string]any{
		"key":              "rufuzzy_v01",
		"model":            "rufuzzy " + rufuzzy.Version + " (Go stdlib)",
		"type":             "Индекс на байтовых аренах + фонетика EN↔RU + взвешенный Damerau (Go, MIT)",
		"license":          "MIT",
		"indexed":          true,
		"golden_retrieval": gRet,
		"golden_pairwise":  gPair,
		"index_vs_brute":   indexParity,
	}

	if *split == "dev" || *split == "test" {
		wdPath := filepath.Join("benchmarks", "data", fmt.Sprintf("wikidata_%s_pairs.tsv", *split))
		wdPairs, err := loadWikidata(wdPath)
		if err != nil || len(wdPairs) == 0 {
			fmt.Fprintf(os.Stderr, "missing or empty Wikidata split %s: %v\n", wdPath, err)
			os.Exit(1)
		}
		var wdCross, wdCrossRev, wdAlias []pairRow
		enSet := make(map[string]bool)
		ruSet := make(map[string]bool)
		for _, r := range wdPairs {
			if r.Slice == "cross_en_ru" {
				r.Slice = r.Note // group retrieval results by Wikidata entity kind
				wdCross = append(wdCross, r)
				wdCrossRev = append(wdCrossRev, pairRow{Label: 1, Slice: r.Note, Query: r.Target, Target: r.Query, Note: r.Note})
				enSet[r.Target] = true
				ruSet[r.Query] = true
			} else if r.Slice == "ru_alias" {
				wdAlias = append(wdAlias, r)
				ruSet[r.Target] = true
			}
		}
		enCorpus := make([]string, 0, len(enSet))
		for s := range enSet {
			enCorpus = append(enCorpus, s)
		}
		sort.Strings(enCorpus)
		ruCorpus := make([]string, 0, len(ruSet))
		for s := range ruSet {
			ruCorpus = append(ruCorpus, s)
		}
		sort.Strings(ruCorpus)

		crossRet := evalRetrieval(enCorpus, wdCross, opts, *misses)
		crossIdxRet := evalIndexedRetrieval(enCorpus, wdCross, idxOpts)
		revIdxRet := evalIndexedRetrieval(ruCorpus, wdCrossRev, idxOpts)
		var aliasRet, aliasIdxRet *retrievalRes
		if len(wdAlias) > 0 {
			ar := evalRetrieval(ruCorpus, wdAlias, opts, 0)
			aliasRet = &ar
			air := evalIndexedRetrieval(ruCorpus, wdAlias, idxOpts)
			aliasIdxRet = &air
		}

		indexParity["wikidata_ru_to_en"] = map[string]any{
			"n":        crossRet.Overall.N,
			"brute_r1": crossRet.Overall.RecallAt1,
			"brute_r5": crossRet.Overall.RecallAt5,
			"index_r1": crossIdxRet.Overall.RecallAt1,
			"index_r5": crossIdxRet.Overall.RecallAt5,
			"delta_pp": round1(100 * float64(crossIdxRet.Overall.rawR5-crossRet.Overall.rawR5) / float64(max(1, crossRet.Overall.N))),
		}
		indexParity["wikidata_en_to_ru"] = map[string]any{
			"n":        revIdxRet.Overall.N,
			"index_r1": revIdxRet.Overall.RecallAt1,
			"index_r5": revIdxRet.Overall.RecallAt5,
		}
		if aliasRet != nil && aliasIdxRet != nil {
			indexParity["wikidata_ru_to_ru"] = map[string]any{
				"n":        aliasRet.Overall.N,
				"brute_r5": aliasRet.Overall.RecallAt5,
				"index_r5": aliasIdxRet.Overall.RecallAt5,
				"delta_pp": round1(100 * float64(aliasIdxRet.Overall.rawR5-aliasRet.Overall.rawR5) / float64(max(1, aliasRet.Overall.N))),
			}
		}

		wdObj := map[string]any{
			"cross_en_ru": map[string]any{
				"n":            crossRet.Overall.N,
				"recall_at_1":  crossRet.Overall.RecallAt1,
				"recall_at_5":  crossRet.Overall.RecallAt5,
				"recall_at_10": crossRet.Overall.RecallAt10,
				"mrr":          crossRet.Overall.MRR,
				"corpus_size":  len(enCorpus),
			},
			"cross_by_kind":  crossRet.Slices,
			"sampled_subset": false,
		}
		if aliasRet != nil {
			wdObj["ru_alias"] = map[string]any{
				"n":            aliasRet.Overall.N,
				"recall_at_1":  aliasRet.Overall.RecallAt1,
				"recall_at_5":  aliasRet.Overall.RecallAt5,
				"recall_at_10": aliasRet.Overall.RecallAt10,
				"mrr":          aliasRet.Overall.MRR,
				"corpus_size":  len(ruCorpus),
			}
		}
		if *split == "test" {
			hnPath := filepath.Join("benchmarks", "data", "wikidata_test_hard_negatives.tsv")
			hns, err := loadWikidataHN(hnPath)
			if err != nil || len(hns) == 0 {
				fmt.Fprintf(os.Stderr, "missing or empty negatives %s: %v\n", hnPath, err)
				os.Exit(1)
			}
			capPos := min(400, len(wdCross))
			capNeg := min(400, len(hns))
			wdObj["pairwise"] = evalPairwise(wdCross[:capPos], hns[:capNeg], opts, false)
		}
		res["wikidata_"+*split] = wdObj
	}

	enc := json.NewEncoder(os.Stdout)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(res)
}
