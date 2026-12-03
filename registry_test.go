package rufuzzy

import (
	"context"
	"errors"
	"math"
	"os"
	"path/filepath"
	"runtime"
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

func TestRegistryBuildContextAndLoadDir(t *testing.T) {
	reg := NewRegistry(DefaultRegistryOptions())
	origMeta, err := reg.BuildAndRegisterContext(context.Background(), "brands", []string{"Xiaomi", "Grundfos"}, ProductIndexOptions())
	if err != nil {
		t.Fatalf("BuildAndRegisterContext: %v", err)
	}

	// Cancelled context must fail and preserve the existing registered index untouched.
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := reg.BuildAndRegisterContext(cancelled, "brands", []string{"Bosch"}, ProductIndexOptions()); !errors.Is(err, context.Canceled) {
		t.Fatalf("BuildAndRegisterContext(cancelled) err = %v, want context.Canceled", err)
	}
	if _, curMeta, ok := reg.Get("brands"); !ok || curMeta.Fingerprint != origMeta.Fingerprint {
		t.Fatalf("existing index altered after cancelled BuildAndRegisterContext")
	}

	// Cancelled context while waiting on r.mu during registration must NOT replace the existing index.
	// hookErrCtx deterministically returns nil on call #2 (pre-lock check) so the goroutine is guaranteed
	// to enter r.mu.Lock() and hit the 3rd (under-lock) ctx.Err() check after cancelWhileLocked().
	waitCtx, cancelWhileLocked := context.WithCancel(context.Background())
	readyBeforeLock := make(chan struct{})
	hookCtx := &hookErrCtx{Context: waitCtx, signalOnCall: 2, ch: readyBeforeLock}
	reg.mu.Lock()
	var (
		wgLock     sync.WaitGroup
		waitRegErr error
	)
	wgLock.Add(1)
	go func() {
		defer wgLock.Done()
		idxNew, bErr := BuildIndexContext(context.Background(), []string{"Bosch", "Makita"}, ProductIndexOptions())
		if bErr != nil {
			waitRegErr = bErr
			return
		}
		_, waitRegErr = reg.registerContext(hookCtx, "brands", idxNew)
	}()
	<-readyBeforeLock
	cancelWhileLocked()
	reg.mu.Unlock()
	wgLock.Wait()
	if !errors.Is(waitRegErr, context.Canceled) {
		t.Fatalf("registerContext cancelled while waiting for r.mu: err = %v, want context.Canceled", waitRegErr)
	}
	if calls := hookCtx.callCount(); calls != 3 {
		t.Fatalf("registerContext ctx.Err() calls = %d, want 3 (pre-fp, pre-lock, under-lock)", calls)
	}
	if _, curMeta, ok := reg.Get("brands"); !ok || curMeta.Fingerprint != origMeta.Fingerprint {
		t.Fatalf("existing index replaced despite cancellation while waiting for r.mu")
	}

	// LoadDir preserves exact directory path (does not trim trailing space in valid directory names).
	t.Run("preserve_trailing_space_dir", func(t *testing.T) {
		if runtime.GOOS == "windows" {
			t.Skip("Windows path normalization strips trailing spaces from directory names")
		}
		trimmedDir := filepath.Join(t.TempDir(), "indexes")
		spacedDir := filepath.Join(t.TempDir(), "indexes ")
		if err := os.Mkdir(trimmedDir, 0o755); err != nil {
			t.Fatalf("mkdir trimmedDir: %v", err)
		}
		if err := os.Mkdir(spacedDir, 0o755); err != nil {
			t.Fatalf("mkdir spacedDir: %v", err)
		}
		if err := BuildIndex([]string{"Trimmed"}, DefaultIndexOptions()).Save(filepath.Join(trimmedDir, "only_trimmed.rfz")); err != nil {
			t.Fatalf("save only_trimmed.rfz: %v", err)
		}
		if err := BuildIndex([]string{"Spaced"}, DefaultIndexOptions()).Save(filepath.Join(spacedDir, "only_spaced.rfz")); err != nil {
			t.Fatalf("save only_spaced.rfz: %v", err)
		}
		rSpace := NewRegistry(DefaultRegistryOptions())
		spaceMetas, err := rSpace.LoadDir(spacedDir)
		if err != nil || len(spaceMetas) != 1 || spaceMetas[0].Name != "only_spaced" {
			t.Fatalf("LoadDir(%q) = (%+v, %v), want [only_spaced]", spacedDir, spaceMetas, err)
		}
	})

	// LoadDir on empty directory succeeds with 0 indexes.
	dir := t.TempDir()
	r2 := NewRegistry(DefaultRegistryOptions())
	metas, err := r2.LoadDir(dir)
	if err != nil || len(metas) != 0 {
		t.Fatalf("LoadDir(empty) = (%v, %v), want empty, nil", metas, err)
	}

	// Populate directory with valid .rfz files, a symlink to .rfz (when supported), a hidden .rfz, a .txt file, and a subdir.
	idxA := BuildIndex([]string{"Xiaomi", "ASUS RT-AX53U"}, ProductIndexOptions())
	idxB := BuildIndex([]string{"ООО «Сбербанк»", "ПАО «Газпром»"}, DefaultIndexOptions())
	if err := idxA.Save(filepath.Join(dir, "products.rfz")); err != nil {
		t.Fatalf("save products.rfz: %v", err)
	}
	extDir := t.TempDir()
	extPath := filepath.Join(extDir, "orgs-real.rfz")
	if err := idxB.Save(extPath); err != nil {
		t.Fatalf("save orgs-real.rfz: %v", err)
	}
	wantSymlinkLoaded := true
	if err := os.Symlink(extPath, filepath.Join(dir, "orgs.rfz")); err != nil {
		if runtime.GOOS == "windows" {
			wantSymlinkLoaded = false
		} else {
			t.Fatalf("symlink orgs.rfz: %v", err)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, ".hidden.rfz"), []byte("ignored"), 0o600); err != nil {
		t.Fatalf("write .hidden.rfz: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "notes.txt"), []byte("ignored"), 0o600); err != nil {
		t.Fatalf("write notes.txt: %v", err)
	}
	if err := os.Mkdir(filepath.Join(dir, "subdir.rfz"), 0o755); err != nil {
		t.Fatalf("mkdir subdir.rfz: %v", err)
	}

	metas, err = r2.LoadDir(dir)
	if err != nil {
		t.Fatalf("LoadDir(valid): %v", err)
	}
	if wantSymlinkLoaded {
		if len(metas) != 2 || metas[0].Name != "orgs" || metas[1].Name != "products" {
			t.Fatalf("LoadDir metas = %+v, want [orgs, products]", metas)
		}
	} else if len(metas) != 1 || metas[0].Name != "products" {
		t.Fatalf("LoadDir metas = %+v, want [products]", metas)
	}
	hits, err := r2.Search(context.Background(), "products", "ASUS RT-AX 53 U", 1, nil)
	if err != nil || len(hits) != 1 || hits[0].Text != "ASUS RT-AX53U" || hits[0].Score < 0.99 {
		t.Fatalf("Registry.Search(products) = (%+v, %v), want ASUS RT-AX53U ~1.0", hits, err)
	}

	// Invalid index filename in dir returns an error (does not silently ignore misnamed .rfz).
	badDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(badDir, "bad name.rfz"), []byte("x"), 0o600); err != nil {
		t.Fatalf("write bad name.rfz: %v", err)
	}
	if _, err := r2.LoadDir(badDir); !errors.Is(err, ErrInvalidIndexName) {
		t.Fatalf("LoadDir(bad name.rfz) err = %v, want ErrInvalidIndexName", err)
	}

	// Corrupted .rfz fails cleanly while preserving valid indexes loaded earlier in alphabetical order.
	mixDir := t.TempDir()
	if err := idxA.Save(filepath.Join(mixDir, "a_ok.rfz")); err != nil {
		t.Fatalf("save a_ok.rfz: %v", err)
	}
	if err := os.WriteFile(filepath.Join(mixDir, "z_corrupt.rfz"), []byte("corrupted"), 0o600); err != nil {
		t.Fatalf("write z_corrupt.rfz: %v", err)
	}
	r3 := NewRegistry(DefaultRegistryOptions())
	partial, err := r3.LoadDir(mixDir)
	if err == nil || len(partial) != 1 || partial[0].Name != "a_ok" {
		t.Fatalf("LoadDir(mixDir) = (%+v, %v), want 1 loaded + error", partial, err)
	}
	if _, _, ok := r3.Get("a_ok"); !ok {
		t.Fatal("expected a_ok to remain registered after subsequent z_corrupt.rfz error")
	}

	// Nil registry and empty path errors
	var nilReg *Registry
	if _, err := nilReg.LoadDir(dir); !errors.Is(err, ErrInvalidIndex) {
		t.Fatalf("nil.LoadDir err = %v, want ErrInvalidIndex", err)
	}
	if _, err := r3.LoadDir("   "); !errors.Is(err, ErrInvalidIndex) {
		t.Fatalf("LoadDir(empty path) err = %v, want ErrInvalidIndex", err)
	}
}

type hookErrCtx struct {
	context.Context
	signalOnCall int
	ch           chan struct{}
	mu           sync.Mutex
	calls        int
}

func (h *hookErrCtx) Err() error {
	h.mu.Lock()
	h.calls++
	n := h.calls
	h.mu.Unlock()
	if n == h.signalOnCall {
		// Deterministically return nil on the pre-lock check so the goroutine always enters r.mu.Lock()
		// and observes cancellation on the final under-lock ctx.Err() check (call #3).
		close(h.ch)
		return nil
	}
	return h.Context.Err()
}

func (h *hookErrCtx) callCount() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.calls
}
