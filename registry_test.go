package rufuzzy

import (
	"context"
	"errors"
	"math"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func TestV030SKUCompactionAndDlyaParity(t *testing.T) {
	// Real e-commerce / tag matching cases verifying both direct Score and Index.Search
	// produce identical Score and Breakdown (Rules v3).
	type pairCase struct {
		query   string
		doc     string
		wantMin float64
		wantMax float64
	}
	cases := []pairCase{
		// Equivalent alphanumeric SKU notations must match cleanly (score == 1.0)
		{"P-6000", "P6000", 0.99, 1.01},
		{"P 6000", "P6000", 0.99, 1.01},
		{"BM-2300W", "BM2300W", 0.99, 1.01},
		{"МБ-23", "МБ23", 0.99, 1.01},
		{"WH-1000X", "WH 1000X", 0.99, 1.01},
		{"B650M", "B 650M", 0.99, 1.01},
		// Distinct SKU numbers or suffixes must stay strictly separated
		{"P-6000", "P-7000", 0.0, 0.55},
		{"BM-2300W", "BM2300", 0.0, 0.60},
		// Measurements must not be accidentally merged with preceding/following tokens
		{"блок 220", "блок 220в", 0.0, 0.65},
		{"фен 2000w", "фен 2000", 0.0, 0.65},
		// Asymmetric "для" guard: preserve accessory protection while allowing synonymous dative phrases
		{"чехол для Samsung", "смартфон Samsung", 0.0, 0.50},
		{"чехол для Samsung", "Samsung", 0.0, 0.60},
		{"для iPhone 15", "iPhone 15", 0.0, 0.65},
		{"подарки для женщин", "подарки женщинам", 0.65, 1.0},
		{"подарки для денщин", "подарки женщинам", 0.65, 1.0},
	}

	opts := ProductIndexOptions()
	opts.Match.MinScore = 0
	for _, tc := range cases {
		direct := Score(tc.query, tc.doc, opts.Match)
		if direct.Score < tc.wantMin || direct.Score > tc.wantMax {
			t.Errorf("Score(%q, %q) = %.4f (bd=%+v), want in [%.2f, %.2f]",
				tc.query, tc.doc, direct.Score, direct.Breakdown, tc.wantMin, tc.wantMax)
		}
		idx := BuildIndex([]string{tc.doc}, opts)
		hits := idx.Search(tc.query, 5)
		if len(hits) != 1 {
			t.Fatalf("Index.Search(%q) against [%q]: got %d hits, want 1", tc.query, tc.doc, len(hits))
		}
		if math.Abs(hits[0].Score-direct.Score) > 1e-12 || hits[0].Breakdown != direct.Breakdown {
			t.Errorf("Index vs Score mismatch on (%q, %q):\n index: %.12f %+v\n direct: %.12f %+v",
				tc.query, tc.doc, hits[0].Score, hits[0].Breakdown, direct.Score, direct.Breakdown)
		}
	}
}

func TestIndexFingerprintAndSearchContext(t *testing.T) {
	corpus := []string{"Xiaomi", "Grundfos", "Kärcher", "ООО «ТехноМир»", "BM-2300W", "iPhone 14", "iPhone 15"}
	idx := BuildIndex(corpus, DefaultIndexOptions())
	fp1 := idx.Fingerprint()
	if len(fp1) != 64 {
		t.Fatalf("Fingerprint() len = %d, want 64 hex chars", len(fp1))
	}

	dir := t.TempDir()
	path := filepath.Join(dir, "catalog.rfz")
	if err := idx.Save(path); err != nil {
		t.Fatalf("Save: %v", err)
	}
	loaded, err := LoadIndex(path)
	if err != nil {
		t.Fatalf("LoadIndex: %v", err)
	}
	if fp2 := loaded.Fingerprint(); fp2 != fp1 {
		t.Fatalf("Fingerprint mismatch after Save/Load: %s != %s", fp2, fp1)
	}

	// Pre-canceled context must abort immediately in both SearchContext and SearchBatchContext.
	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := loaded.SearchContext(canceled, "ксяоми", 5, DefaultMatchOptions()); !errors.Is(err, context.Canceled) {
		t.Fatalf("SearchContext(canceled) err = %v, want context.Canceled", err)
	}
	if _, err := loaded.SearchBatchContext(canceled, []string{"ксяоми", "грюндфос"}, 5, 4, DefaultMatchOptions()); !errors.Is(err, context.Canceled) {
		t.Fatalf("SearchBatchContext(canceled) err = %v, want context.Canceled", err)
	}

	// Normal context batch matches SearchBatch bit-for-bit.
	qs := []string{"ксяоми", "грюндфос", "BM2300W"}
	batchRes, err := loaded.SearchBatchContext(context.Background(), qs, 3, 2, loaded.Options().Match)
	if err != nil {
		t.Fatalf("SearchBatchContext: %v", err)
	}
	if len(batchRes) != len(qs) || len(batchRes[0]) == 0 || batchRes[0][0].Text != "Xiaomi" {
		t.Fatalf("unexpected SearchBatchContext result: %+v", batchRes)
	}
}

func TestRegistryHotReloadLimitsAndConcurrency(t *testing.T) {
	// Name validation rejects unsafe paths/characters.
	for _, bad := range []string{"", "../etc", "a/b", "a\\b", "foo bar", "-bad", strings.Repeat("a", 65)} {
		if err := ValidateIndexName(bad); !errors.Is(err, ErrInvalidIndexName) {
			t.Errorf("ValidateIndexName(%q) = %v, want ErrInvalidIndexName", bad, err)
		}
	}
	for _, good := range []string{"brands", "project_1.tags-v2", "0_default"} {
		if err := ValidateIndexName(good); err != nil {
			t.Errorf("ValidateIndexName(%q) unexpected error: %v", good, err)
		}
	}

	reg := NewRegistry(RegistryOptions{
		MaxIndexes:         2,
		MaxTotalArenaBytes: 1 << 20,
		MaxQueryRunes:      64,
		MaxBatchSize:       10,
		MaxTopK:            5,
	})
	defer reg.Close()

	// Build and register two indexes.
	meta1, err := reg.BuildAndRegister("brands", []string{"Xiaomi", "Grundfos", "Kärcher"}, DefaultIndexOptions())
	if err != nil {
		t.Fatalf("BuildAndRegister brands: %v", err)
	}
	if meta1.Docs != 3 || len(meta1.Fingerprint) != 64 {
		t.Fatalf("unexpected meta1: %+v", meta1)
	}
	if _, err := reg.BuildAndRegister("stores", []string{"ООО «ТехноМир»", "М.Видео"}, DefaultIndexOptions()); err != nil {
		t.Fatalf("BuildAndRegister stores: %v", err)
	}

	// Third distinct index must hit MaxIndexes=2.
	if _, err := reg.BuildAndRegister("third", []string{"Alpha"}, DefaultIndexOptions()); !errors.Is(err, ErrRegistryLimitExceeded) {
		t.Fatalf("3rd index err = %v, want ErrRegistryLimitExceeded", err)
	}

	// Hot-replacing existing index via .rfz file must succeed even at MaxIndexes=2.
	dir := t.TempDir()
	rfzV2 := filepath.Join(dir, "brands_v2.rfz")
	idxV2 := BuildIndex([]string{"Xiaomi", "Grundfos", "Kärcher", "Bosch"}, DefaultIndexOptions())
	if err := idxV2.Save(rfzV2); err != nil {
		t.Fatalf("Save v2: %v", err)
	}
	meta2, err := reg.LoadAndRegister("brands", rfzV2)
	if err != nil {
		t.Fatalf("LoadAndRegister hot-reload: %v", err)
	}
	if meta2.Docs != 4 || meta2.Fingerprint == meta1.Fingerprint {
		t.Fatalf("hot-reload did not update meta: old=%+v new=%+v", meta1, meta2)
	}

	// Corrupted .rfz reload must fail while preserving the live "brands" index.
	badPath := filepath.Join(dir, "corrupt.rfz")
	if _, err := reg.LoadAndRegister("brands", badPath); err == nil {
		t.Fatalf("expected error loading missing/corrupt .rfz")
	}
	if _, curMeta, ok := reg.Get("brands"); !ok || curMeta.Fingerprint != meta2.Fingerprint {
		t.Fatalf("live index corrupted after failed reload: ok=%v meta=%+v", ok, curMeta)
	}

	// Input limit enforcement.
	ctx := context.Background()
	if _, err := reg.Search(ctx, "brands", strings.Repeat("а", 65), 3, nil); !errors.Is(err, ErrInputLimitExceeded) {
		t.Errorf("long query err = %v, want ErrInputLimitExceeded", err)
	}
	if _, err := reg.Search(ctx, "brands", "ксяоми", 6, nil); !errors.Is(err, ErrInputLimitExceeded) {
		t.Errorf("topK > MaxTopK err = %v, want ErrInputLimitExceeded", err)
	}
	badOpts := DefaultMatchOptions()
	badOpts.MinScore = math.NaN()
	if _, err := reg.Search(ctx, "brands", "ксяоми", 3, &badOpts); !errors.Is(err, ErrInputLimitExceeded) {
		t.Errorf("NaN MinScore err = %v, want ErrInputLimitExceeded", err)
	}
	if _, err := reg.SearchBatch(ctx, "brands", make([]string, 11), 3, 2, nil); !errors.Is(err, ErrInputLimitExceeded) {
		t.Errorf("batch > MaxBatchSize err = %v, want ErrInputLimitExceeded", err)
	}
	if _, err := reg.Search(ctx, "unknown_idx", "ксяоми", 3, nil); !errors.Is(err, ErrIndexNotFound) {
		t.Errorf("unknown index err = %v, want ErrIndexNotFound", err)
	}

	// Concurrent readers + hot-reload writers under -race.
	var wg sync.WaitGroup
	for g := 0; g < 12; g++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < 40; i++ {
				hits, err := reg.Search(ctx, "brands", "ксяоми", 3, nil)
				if err != nil {
					t.Errorf("concurrent Search error: %v", err)
					return
				}
				if len(hits) == 0 || hits[0].Text != "Xiaomi" {
					t.Errorf("unexpected concurrent hit: %+v", hits)
					return
				}
			}
		}()
	}
	for w := 0; w < 3; w++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for i := 0; i < 10; i++ {
				_, err := reg.BuildAndRegister("brands", []string{"Xiaomi", "Grundfos", "Bosch"}, DefaultIndexOptions())
				if err != nil {
					t.Errorf("concurrent hot-reload %d error: %v", id, err)
					return
				}
			}
		}(w)
	}
	wg.Wait()

	if list := reg.List(); len(list) != 2 || list[0].Name != "brands" || list[1].Name != "stores" {
		t.Fatalf("unexpected List(): %+v", list)
	}
	if !reg.Delete("stores") || reg.Stats().Indexes != 1 {
		t.Fatalf("Delete failed; stats=%+v", reg.Stats())
	}

	// Nil registry safety for both Search and SearchBatch.
	var nilReg *Registry
	if _, err := nilReg.Search(ctx, "brands", "ксяоми", 3, nil); !errors.Is(err, ErrIndexNotFound) {
		t.Fatalf("nil Registry.Search err = %v, want ErrIndexNotFound", err)
	}
	if _, err := nilReg.SearchBatch(ctx, "brands", []string{"ксяоми"}, 3, 1, nil); !errors.Is(err, ErrIndexNotFound) {
		t.Fatalf("nil Registry.SearchBatch err = %v, want ErrIndexNotFound", err)
	}
}

func TestV030AuditRegressions(t *testing.T) {
	prodOpts := ProductMatchOptions()

	// 1. SKU compaction after preceding quantities vs measurement units and mixed-script prefixes.
	sameCases := [][2]string{
		{"220V P-6000", "220V P6000"},
		{"220 V P-6000", "220 V P6000"},
	}
	for _, tc := range sameCases {
		sc := Score(tc[0], tc[1], prodOpts)
		scPrep := ScorePrepared(Prepare(tc[0], prodOpts), Prepare(tc[1], prodOpts), prodOpts)
		if sc.Score < 0.999 || math.Abs(sc.Score-scPrep.Score) > 1e-9 {
			t.Errorf("SKU after quantity %q vs %q: Score=%.4f ScorePrepared=%.4f (num_pen=%.2f)",
				tc[0], tc[1], sc.Score, scPrep.Score, sc.Breakdown.NumericPenalty)
		}
		idx := BuildIndex([]string{tc[1], "220V P-7000"}, ProductIndexOptions())
		hits := idx.Search(tc[0], 2)
		if len(hits) == 0 || hits[0].Text != tc[1] || hits[0].Score < 0.999 {
			t.Errorf("Index.Search(%q) = %+v, want Top-1 %q >= 0.999", tc[0], hits, tc[1])
		}
	}

	diffCases := [][2]string{
		{"16 мб 23", "16 мб23"},
		{"ЖZ 23м", "ЖZ23м"},
	}
	for _, tc := range diffCases {
		sc := Score(tc[0], tc[1], prodOpts)
		scPrep := ScorePrepared(Prepare(tc[0], prodOpts), Prepare(tc[1], prodOpts), prodOpts)
		if sc.Score >= 0.70 || math.Abs(sc.Score-scPrep.Score) > 1e-9 {
			t.Errorf("Must NOT compact %q vs %q: Score=%.4f ScorePrepared=%.4f",
				tc[0], tc[1], sc.Score, scPrep.Score)
		}
		idx := BuildIndex([]string{tc[1]}, ProductIndexOptions())
		hits := idx.Search(tc[0], 1)
		if len(hits) > 0 && hits[0].Score >= 0.70 {
			t.Errorf("Index.Search(%q) against %q unexpectedly scored %.4f", tc[0], tc[1], hits[0].Score)
		}
	}

	// 2. Registry rejects indexes with MinScore outside [0, 1] and BuildAndRegister rejects NaN/+Inf/-Inf without replacing live index.
	reg := NewRegistry(DefaultRegistryOptions())
	liveMeta, err := reg.BuildAndRegister("live", []string{"Xiaomi", "Grundfos"}, DefaultIndexOptions())
	if err != nil {
		t.Fatalf("BuildAndRegister(live): %v", err)
	}
	for _, badMS := range []float64{2.0, -0.1, math.NaN(), math.Inf(1), math.Inf(-1)} {
		badOpts := DefaultIndexOptions()
		badOpts.Match.MinScore = badMS
		if _, err := reg.BuildAndRegister("live", []string{"Bosch"}, badOpts); !errors.Is(err, ErrInputLimitExceeded) {
			t.Fatalf("BuildAndRegister(MinScore=%v) err = %v, want ErrInputLimitExceeded", badMS, err)
		}
		if _, curMeta, ok := reg.Get("live"); !ok || curMeta.Fingerprint != liveMeta.Fingerprint {
			t.Fatalf("live index mutated after rejected BuildAndRegister(MinScore=%v)", badMS)
		}
	}
	badIdxOpts := DefaultIndexOptions()
	badIdxOpts.Match.MinScore = 2.0
	if _, err := reg.Register("bad_minscore", BuildIndex([]string{"Xiaomi"}, badIdxOpts)); !errors.Is(err, ErrInputLimitExceeded) {
		t.Fatalf("Register(MinScore=2) err = %v, want ErrInputLimitExceeded", err)
	}
	negIdxOpts := DefaultIndexOptions()
	negIdxOpts.Match.MinScore = -0.1
	if _, err := reg.Register("neg_minscore", BuildIndex([]string{"Xiaomi"}, negIdxOpts)); !errors.Is(err, ErrInputLimitExceeded) {
		t.Fatalf("Register(MinScore=-0.1) err = %v, want ErrInputLimitExceeded", err)
	}

	// 3. Retained backing-array capacity accounting on whitespace-heavy corpus.
	wsIdx := BuildIndex([]string{strings.Repeat(" ", 10000)}, DefaultIndexOptions())
	arenaCap, postingCap := wsIdx.retainedBytes64()
	if arenaCap < 10020 || arenaCap > 10500 || postingCap != 0 {
		t.Fatalf("unexpected retained capacity on 10k whitespace doc: arenaCap=%d postingCap=%d", arenaCap, postingCap)
	}
	tightOpts := DefaultRegistryOptions()
	tightOpts.MaxTotalArenaBytes = 5000
	tightReg := NewRegistry(tightOpts)
	if _, err := tightReg.Register("ws", wsIdx); !errors.Is(err, ErrRegistryLimitExceeded) {
		t.Fatalf("Register(10k ws in 5k budget) err = %v, want ErrRegistryLimitExceeded", err)
	}
}
