package main

import (
	"bufio"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/DimaKorshikov/rufuzzy"
	"github.com/agnivade/levenshtein"
	"github.com/lithammer/fuzzysearch/fuzzy"
	sfuzzy "github.com/sahilm/fuzzy"
)

type queryRow struct {
	ExpID   int
	ExpText string
	Query   string
}

func loadCatalog(path string, limit int) ([]string, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var out []string
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		if s := strings.TrimSpace(sc.Text()); s != "" {
			out = append(out, s)
			if len(out) >= limit {
				break
			}
		}
	}
	return out, sc.Err()
}

func buildQueries(catalog []string, n int) []queryRow {
	step := max(1, len(catalog)/n)
	out := make([]queryRow, 0, n)
	for i := 0; i < n; i++ {
		id := (i*step + 17) % len(catalog)
		base := catalog[id]
		rs := []rune(base)
		var q string
		switch i % 5 {
		case 0:
			if len(rs) > 5 {
				pos := len(rs) / 2
				q = string(append(append([]rune{}, rs[:pos]...), rs[pos+1:]...))
			} else {
				q = base
			}
		case 1:
			if len(rs) > 5 {
				pos := len(rs) / 2
				cp := append([]rune{}, rs...)
				cp[pos-1], cp[pos] = cp[pos], cp[pos-1]
				q = string(cp)
			} else {
				q = base
			}
		case 2:
			q = "ООО «" + base + "»"
		case 3:
			q = strings.Replace(strings.Replace(base, "о", "а", 1), "е", "и", 1)
		default:
			q = base
		}
		out = append(out, queryRow{ExpID: id, ExpText: strings.ToLower(base), Query: q})
	}
	return out
}

func percentile(sorted []float64, p float64) float64 {
	if len(sorted) == 0 {
		return 0
	}
	k := float64(len(sorted)-1) * (p / 100.0)
	lo, hi := int(math.Floor(k)), int(math.Ceil(k))
	if lo == hi {
		return sorted[lo]
	}
	return sorted[lo] + (sorted[hi]-sorted[lo])*(k-float64(lo))
}

func benchPairNS(iters int, fn func()) float64 {
	// Warmup
	for i := 0; i < 1000; i++ {
		fn()
	}
	t0 := time.Now()
	for i := 0; i < iters; i++ {
		fn()
	}
	return math.Round(float64(time.Since(t0).Nanoseconds()) / float64(iters))
}

func main() {
	root := filepath.Join("..", "..")
	catalogPath := filepath.Join(root, "benchmarks", "data", "yandex_geo_orgs_200k.txt")
	rawCatalogBytes, err := os.ReadFile(catalogPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "read catalog: %v\n", err)
		os.Exit(1)
	}
	catHash := sha256.Sum256(rawCatalogBytes)
	catalogSHA := hex.EncodeToString(catHash[:])
	catalog, err := loadCatalog(catalogPath, 200000)
	if err != nil {
		fmt.Fprintf(os.Stderr, "load catalog: %v\n", err)
		os.Exit(1)
	}
	lowCatalog := make([]string, len(catalog))
	for i, s := range catalog {
		lowCatalog[i] = strings.ToLower(s)
	}
	queries := buildQueries(catalog, 100)

	// 1. Pairwise latency (ns/op) on typical Russian organization/brand pair
	const pairIters = 100000
	a, b := "подшипник", "пачипник"
	var sink int
	var fsink float64

	nsRufuzzyLev := benchPairNS(pairIters, func() { sink += rufuzzy.Levenshtein(a, b) })
	nsRufuzzyScore := benchPairNS(pairIters/5, func() { fsink += rufuzzy.Score("ксяоми", "Xiaomi", rufuzzy.DefaultMatchOptions()).Score })
	nsAgnivade := benchPairNS(pairIters, func() { sink += levenshtein.ComputeDistance(a, b) })
	nsLithammer := benchPairNS(pairIters, func() { sink += fuzzy.LevenshteinDistance(a, b) })
	nsSahilm := benchPairNS(pairIters, func() {
		m := sfuzzy.Find(a, []string{b})
		sink += len(m)
	})
	_ = sink
	_ = fsink

	// 2. 200k Top-5 search latency (p50/p99), measured QPS from series wall time, & Top-5 hit rate on the same fixed query pool
	// 2a. rufuzzy Index (all 100 queries)
	idx := rufuzzy.BuildIndex(catalog, rufuzzy.DefaultIndexOptions())
	_ = idx.Search(queries[0].Query, 5)
	ruLats := make([]float64, len(queries))
	ruHit := 0
	tRuAll := time.Now()
	for i, qr := range queries {
		t0 := time.Now()
		hits := idx.Search(qr.Query, 5)
		ruLats[i] = float64(time.Since(t0).Microseconds()) / 1000.0
		for _, h := range hits {
			if h.Index == qr.ExpID || strings.ToLower(h.Text) == qr.ExpText {
				ruHit++
				break
			}
		}
	}
	ruWallS := time.Since(tRuAll).Seconds()
	sort.Float64s(ruLats)

	// 2b. agnivade/levenshtein linear scan (first 30 queries of the same pool)
	const linN = 30
	agLats := make([]float64, linN)
	agHit := 0
	tAgAll := time.Now()
	for i := 0; i < linN; i++ {
		qr := queries[i]
		qLow := strings.ToLower(qr.Query)
		t0 := time.Now()
		type hit struct {
			id   int
			dist int
		}
		var top [5]hit
		for k := range top {
			top[k] = hit{id: -1, dist: 1 << 30}
		}
		for docID, doc := range lowCatalog {
			d := levenshtein.ComputeDistance(qLow, doc)
			if d < top[4].dist {
				top[4] = hit{id: docID, dist: d}
				for p := 4; p > 0 && top[p].dist < top[p-1].dist; p-- {
					top[p], top[p-1] = top[p-1], top[p]
				}
			}
		}
		agLats[i] = float64(time.Since(t0).Microseconds()) / 1000.0
		for _, h := range top {
			if h.id == qr.ExpID || (h.id >= 0 && lowCatalog[h.id] == qr.ExpText) {
				agHit++
				break
			}
		}
	}
	agWallS := time.Since(tAgAll).Seconds()
	sort.Float64s(agLats)

	// 2c. lithammer/fuzzysearch RankFindNormalizedFold (subsequence-based ranker, all 100 queries)
	liLats := make([]float64, len(queries))
	liHit := 0
	tLiAll := time.Now()
	for i, qr := range queries {
		t0 := time.Now()
		matches := fuzzy.RankFindNormalizedFold(qr.Query, catalog)
		sort.Sort(matches)
		liLats[i] = float64(time.Since(t0).Microseconds()) / 1000.0
		lim := min(5, len(matches))
		for p := 0; p < lim; p++ {
			if matches[p].OriginalIndex == qr.ExpID || strings.ToLower(matches[p].Target) == qr.ExpText {
				liHit++
				break
			}
		}
	}
	liWallS := time.Since(tLiAll).Seconds()
	sort.Float64s(liLats)

	// 2d. sahilm/fuzzy Find (subsequence matcher, all 100 queries)
	saLats := make([]float64, len(queries))
	saHit := 0
	tSaAll := time.Now()
	for i, qr := range queries {
		t0 := time.Now()
		matches := sfuzzy.Find(strings.ToLower(qr.Query), lowCatalog)
		saLats[i] = float64(time.Since(t0).Microseconds()) / 1000.0
		lim := min(5, len(matches))
		for p := 0; p < lim; p++ {
			if matches[p].Index == qr.ExpID || lowCatalog[matches[p].Index] == qr.ExpText {
				saHit++
				break
			}
		}
	}
	saWallS := time.Since(tSaAll).Seconds()
	sort.Float64s(saLats)

	round1 := func(x float64) float64 { return math.Round(x*10) / 10.0 }
	round2 := func(x float64) float64 { return math.Round(x*100) / 100.0 }

	out := map[string]any{
		"rufuzzy_version": rufuzzy.Version,
		"catalog_sha256":  catalogSHA,
		"catalog_size":    len(catalog),
		"rows": []map[string]any{
			{
				"name":         "rufuzzy " + rufuzzy.Version + " (Index + Levenshtein)",
				"kind":         "Байтовый индекс + фонетика EN↔RU + Myers u64",
				"pair_ns":      nsRufuzzyLev,
				"score_ns":     nsRufuzzyScore,
				"n_queries":    len(queries),
				"p50_200k_ms":  round2(percentile(ruLats, 50)),
				"p99_200k_ms":  round2(percentile(ruLats, 99)),
				"mean_200k_ms": round2(ruWallS * 1000.0 / float64(len(queries))),
				"qps":          round1(float64(len(queries)) / math.Max(1e-9, ruWallS)),
				"top5_hit_pct": round1(100.0 * float64(ruHit) / float64(len(queries))),
				"cross_script": "Да (90.7% Index / 91.6% полный)",
			},
			{
				"name":         "agnivade/levenshtein v1.2.1",
				"kind":         "Линейный перебор Levenshtein O(N)",
				"pair_ns":      nsAgnivade,
				"n_queries":    linN,
				"p50_200k_ms":  round2(percentile(agLats, 50)),
				"p99_200k_ms":  round2(percentile(agLats, 99)),
				"mean_200k_ms": round2(agWallS * 1000.0 / float64(linN)),
				"qps":          round1(float64(linN) / math.Max(1e-9, agWallS)),
				"top5_hit_pct": round1(100.0 * float64(agHit) / float64(linN)),
				"cross_script": "Нет",
			},
			{
				"name":         "lithammer/fuzzysearch v1.1.8",
				"kind":         "Подпоследовательность (subsequence) O(N)",
				"pair_ns":      nsLithammer,
				"n_queries":    len(queries),
				"p50_200k_ms":  round2(percentile(liLats, 50)),
				"p99_200k_ms":  round2(percentile(liLats, 99)),
				"mean_200k_ms": round2(liWallS * 1000.0 / float64(len(queries))),
				"qps":          round1(float64(len(queries)) / math.Max(1e-9, liWallS)),
				"top5_hit_pct": round1(100.0 * float64(liHit) / float64(len(queries))),
				"cross_script": "Нет",
			},
			{
				"name":         "sahilm/fuzzy v0.1.1",
				"kind":         "Подпоследовательность (VSCode-стиль) O(N)",
				"pair_ns":      nsSahilm,
				"n_queries":    len(queries),
				"p50_200k_ms":  round2(percentile(saLats, 50)),
				"p99_200k_ms":  round2(percentile(saLats, 99)),
				"mean_200k_ms": round2(saWallS * 1000.0 / float64(len(queries))),
				"qps":          round1(float64(len(queries)) / math.Max(1e-9, saWallS)),
				"top5_hit_pct": round1(100.0 * float64(saHit) / float64(len(queries))),
				"cross_script": "Нет",
			},
		},
	}
	enc := json.NewEncoder(os.Stdout)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	_ = enc.Encode(out)
}
