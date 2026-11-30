package main

import (
	"bufio"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sort"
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

func round1(x float64) float64 { return float64(int(x*10+0.5)) / 10.0 }
func round3(x float64) float64 { return float64(int(x*1000+0.5)) / 1000.0 }
func round4(x float64) float64 { return float64(int(x*10000+0.5)) / 10000.0 }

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

func main() {
	split := flag.String("wikidata-split", "dev", "wikidata split to evaluate: dev | test | none")
	misses := flag.Int("show-misses", 0, "print up to N retrieval misses to stderr")
	showFP := flag.Bool("show-fp", false, "print hard-negative FP>=0.80 to stderr")
	flag.Parse()

	opts := rufuzzy.DefaultMatchOptions()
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
	gPair := evalPairwise(posG, negG, opts, *showFP)

	res := map[string]any{
		"key":              "rufuzzy_v01",
		"model":            "rufuzzy " + rufuzzy.Version + " (Go stdlib)",
		"type":             "Фонетика EN↔RU + взвешенный Damerau + защита моделей (Go, MIT)",
		"license":          "MIT",
		"indexed":          false,
		"golden_retrieval": gRet,
		"golden_pairwise":  gPair,
	}

	if *split == "dev" || *split == "test" {
		wdPath := filepath.Join("benchmarks", "data", fmt.Sprintf("wikidata_%s_pairs.tsv", *split))
		wdPairs, err := loadWikidata(wdPath)
		if err != nil || len(wdPairs) == 0 {
			fmt.Fprintf(os.Stderr, "missing or empty Wikidata split %s: %v\n", wdPath, err)
			os.Exit(1)
		}
		var wdCross, wdAlias []pairRow
		enSet := make(map[string]bool)
		ruSet := make(map[string]bool)
		for _, r := range wdPairs {
			if r.Slice == "cross_en_ru" {
				r.Slice = r.Note // group retrieval results by Wikidata entity kind
				wdCross = append(wdCross, r)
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
		var aliasRet *retrievalRes
		if len(wdAlias) > 0 {
			ar := evalRetrieval(ruCorpus, wdAlias, opts, 0)
			aliasRet = &ar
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
