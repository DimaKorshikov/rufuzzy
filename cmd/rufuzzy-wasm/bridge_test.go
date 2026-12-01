package main

import (
	"encoding/json"
	"math"
	"strings"
	"sync"
	"testing"

	"github.com/DimaKorshikov/rufuzzy"
)

func decodeEnvelope(t *testing.T, raw string) wasmEnvelope {
	t.Helper()
	var env wasmEnvelope
	if err := json.Unmarshal([]byte(raw), &env); err != nil {
		t.Fatalf("invalid JSON envelope %q: %v", raw, err)
	}
	return env
}

func TestWasmBridgeParityAndLifecycle(t *testing.T) {
	eng := newWasmEngine()

	// Version info
	verEnv := decodeEnvelope(t, eng.versionInfoJSON())
	if !verEnv.OK {
		t.Fatalf("versionInfo failed: %s", verEnv.Error)
	}
	verMap := verEnv.Data.(map[string]any)
	if verMap["library_version"] != rufuzzy.Version {
		t.Fatalf("version = %v, want %s", verMap["library_version"], rufuzzy.Version)
	}
	if int(verMap["phonetic_rules_version"].(float64)) != rufuzzy.PhoneticRulesVersion {
		t.Fatalf("phonetic_rules_version = %v, want %d", verMap["phonetic_rules_version"], rufuzzy.PhoneticRulesVersion)
	}

	// Normalize & Phonetic
	normEnv := decodeEnvelope(t, eng.normalizeJSON(`ООО «Ромашка»`, "entity"))
	if !normEnv.OK || normEnv.Data.(map[string]any)["norm"] != "ромашка" {
		t.Fatalf("normalize unexpected: %+v", normEnv)
	}
	phonEnv := decodeEnvelope(t, eng.phoneticJSON("Xiaomi", "entity"))
	if !phonEnv.OK {
		t.Fatalf("phonetic failed: %s", phonEnv.Error)
	}

	// Score parity with Go core (entity + product + v4 rules)
	for _, tc := range []struct {
		q, tgt, prof string
	}{
		{"ксяоми", "Xiaomi", "entity"},
		{"ниндзя", "Ninja", "entity"},
		{"Bort BWS-900", "Bort BWS900", "product"},
		{"DeWalt DWE-560K", "DeWalt DWE560K", "product"},
		{"Омск", "Томск", "entity"},
	} {
		env := decodeEnvelope(t, eng.scoreJSON(tc.q, tc.tgt, tc.prof))
		if !env.OK {
			t.Fatalf("score(%q, %q) failed: %s", tc.q, tc.tgt, env.Error)
		}
		got := env.Data.(map[string]any)["score"].(float64)
		opts := rufuzzy.DefaultMatchOptions()
		if tc.prof == "product" {
			opts = rufuzzy.ProductMatchOptions()
		}
		want := rufuzzy.Score(tc.q, tc.tgt, opts).Score
		if math.Abs(got-want) > 1e-12 {
			t.Errorf("score parity mismatch for (%q, %q, %s): wasm=%.12f go=%.12f", tc.q, tc.tgt, tc.prof, got, want)
		}
	}

	// ScoreBatch strict pairs
	batchEnv := decodeEnvelope(t, eng.scoreBatchJSON(`[["ксяоми","Xiaomi"],["Bort BWS-900","Bort BWS900"]]`, "product"))
	if !batchEnv.OK {
		t.Fatalf("scoreBatch failed: %s", batchEnv.Error)
	}
	if len(batchEnv.Data.([]any)) != 2 {
		t.Fatalf("scoreBatch len = %d, want 2", len(batchEnv.Data.([]any)))
	}

	// BuildIndex -> Search -> SearchBatch -> SaveIndexBytes -> LoadIndexBytes -> Search parity -> Free
	corpusJSON := `["Xiaomi","Grundfos","Kärcher","DeWalt DWE560K","Bort BWS900","Samsung"]`
	buildEnv := decodeEnvelope(t, eng.buildIndexJSON(corpusJSON, "product"))
	if !buildEnv.OK {
		t.Fatalf("buildIndex failed: %s", buildEnv.Error)
	}
	buildData := buildEnv.Data.(map[string]any)
	h1 := int64(buildData["handle"].(float64))
	fp1 := buildData["fingerprint"].(string)
	if len(fp1) != 64 {
		t.Fatalf("expected 64-hex fingerprint, got %q", fp1)
	}

	searchEnv := decodeEnvelope(t, eng.searchIndexJSON(h1, "DeWalt DWE-560K", 3, 0.5))
	if !searchEnv.OK {
		t.Fatalf("searchIndex failed: %s", searchEnv.Error)
	}
	hits := searchEnv.Data.([]any)
	if len(hits) == 0 || hits[0].(map[string]any)["text"] != "DeWalt DWE560K" {
		t.Fatalf("unexpected search hits: %+v", hits)
	}

	sbEnv := decodeEnvelope(t, eng.searchIndexBatchJSON(h1, `["ксяоми","Bort BWS-900"]`, 2, 0.0))
	if !sbEnv.OK {
		t.Fatalf("searchIndexBatch failed: %s", sbEnv.Error)
	}
	sbRows := sbEnv.Data.([]any)
	if len(sbRows) != 2 {
		t.Fatalf("searchIndexBatch rows = %d, want 2", len(sbRows))
	}

	rawBytes, err := eng.saveIndexBytes(h1)
	if err != nil {
		t.Fatalf("saveIndexBytes failed: %v", err)
	}
	loadEnv := decodeEnvelope(t, eng.loadIndexBytesJSON(rawBytes))
	if !loadEnv.OK {
		t.Fatalf("loadIndexBytes failed: %s", loadEnv.Error)
	}
	loadData := loadEnv.Data.(map[string]any)
	h2 := int64(loadData["handle"].(float64))
	if loadData["fingerprint"].(string) != fp1 {
		t.Fatalf("loaded fingerprint %q != built %q", loadData["fingerprint"], fp1)
	}

	searchEnv2 := decodeEnvelope(t, eng.searchIndexJSON(h2, "DeWalt DWE-560K", 3, 0.5))
	if !searchEnv2.OK {
		t.Fatalf("searchIndex(loaded) failed: %s", searchEnv2.Error)
	}
	if searchEnv2.Data.([]any)[0].(map[string]any)["text"] != "DeWalt DWE560K" {
		t.Fatalf("loaded index hit mismatch: %+v", searchEnv2.Data)
	}

	if env := decodeEnvelope(t, eng.freeIndexJSON(h1)); !env.OK {
		t.Fatalf("freeIndex(h1) failed: %s", env.Error)
	}
	if env := decodeEnvelope(t, eng.freeIndexJSON(h1)); env.OK {
		t.Fatalf("double freeIndex(h1) unexpectedly succeeded")
	}
	if env := decodeEnvelope(t, eng.searchIndexJSON(h1, "Xiaomi", 1, 0)); env.OK {
		t.Fatalf("search on freed handle unexpectedly succeeded")
	}

	if freed := eng.closeAll(); freed != 1 {
		t.Fatalf("closeAll freed %d handles, want 1", freed)
	}
	if env := decodeEnvelope(t, eng.buildIndexJSON(`["Xiaomi"]`, "entity")); env.OK {
		t.Fatalf("buildIndex after closeAll unexpectedly succeeded")
	}
}

func TestWasmBridgeValidationAndLimits(t *testing.T) {
	eng := newWasmEngine()

	// Invalid profile
	if env := decodeEnvelope(t, eng.scoreJSON("a", "b", "unknown")); env.OK {
		t.Fatal("expected error for unknown profile")
	}
	// Invalid pairs shape
	if env := decodeEnvelope(t, eng.scoreBatchJSON(`[["only_one"]]`, "entity")); env.OK || !strings.Contains(env.Error, "pairs[0]") {
		t.Fatalf("expected strict pairs error, got %+v", env)
	}
	if env := decodeEnvelope(t, eng.scoreBatchJSON(`[["a", 123]]`, "entity")); env.OK {
		t.Fatal("expected error for non-string pair element")
	}
	// Invalid MinScore (NaN, Inf, <0, >1)
	for _, bad := range []float64{math.NaN(), math.Inf(1), -0.1, 1.1} {
		if env := decodeEnvelope(t, eng.matchTopKJSON("a", `["a"]`, 1, bad, "entity")); env.OK {
			t.Fatalf("expected error for minScore=%v", bad)
		}
	}
	// Invalid topK
	if env := decodeEnvelope(t, eng.matchTopKJSON("a", `["a"]`, 0, 0, "entity")); env.OK {
		t.Fatal("expected error for topK=0")
	}
	if env := decodeEnvelope(t, eng.matchTopKJSON("a", `["a"]`, maxWasmTopK+1, 0, "entity")); env.OK {
		t.Fatal("expected error for topK > max")
	}
	// Strict JSON validation: reject null and non-strings in pairs, corpus, and queries
	if env := decodeEnvelope(t, eng.scoreBatchJSON(`[[null, "a"]]`, "entity")); env.OK || !strings.Contains(env.Error, "pairs[0][0]") {
		t.Fatalf("expected error for null in scoreBatch pairs, got %+v", env)
	}
	if env := decodeEnvelope(t, eng.scoreBatchJSON(`[["a", null]]`, "entity")); env.OK || !strings.Contains(env.Error, "pairs[0][1]") {
		t.Fatalf("expected error for null in scoreBatch pairs[0][1], got %+v", env)
	}
	if env := decodeEnvelope(t, eng.matchTopKJSON("a", `["ok", null]`, 1, 0, "entity")); env.OK || !strings.Contains(env.Error, "corpus[1]") {
		t.Fatalf("expected error for null in matchTopK corpus, got %+v", env)
	}
	if env := decodeEnvelope(t, eng.buildIndexJSON(`["ok", null]`, "entity")); env.OK || !strings.Contains(env.Error, "corpus[1]") {
		t.Fatalf("expected error for null in buildIndex corpus, got %+v", env)
	}
	if env := decodeEnvelope(t, eng.buildIndexJSON(`null`, "entity")); env.OK {
		t.Fatalf("expected error for null corpus JSON, got %+v", env)
	}

	// Streaming JSON parser checks: stop early on count/pair overflow, reject trailing garbage and broken syntax
	if _, err := parseStrictStringSlice(`["a","b","c","d",INVALID_NEVER_READ]`, 3, "items"); err == nil || !strings.Contains(err.Error(), "exceeds limit 3") {
		t.Fatalf("expected early streaming limit error before invalid tail, got %v", err)
	}
	if _, err := parseStrictStringSlice(`["a","b"] 123`, 10, "items"); err == nil || !strings.Contains(err.Error(), "trailing") {
		t.Fatalf("expected trailing JSON error for string slice, got %v", err)
	}
	if _, err := parseStrictStringSlice(`["a","b"] trailing`, 10, "items"); err == nil {
		t.Fatal("expected error for non-JSON trailing bytes")
	}
	if _, err := parseStrictStringSlice(`["a"`, 10, "items"); err == nil {
		t.Fatal("expected error for unclosed string slice")
	}
	if env := decodeEnvelope(t, eng.scoreBatchJSON(`[["a","b","c",INVALID_NEVER_READ]]`, "entity")); env.OK || !strings.Contains(env.Error, "got >2") {
		t.Fatalf("expected early >2 pair length error before invalid tail, got %+v", env)
	}
	if env := decodeEnvelope(t, eng.scoreBatchJSON(`[["a","b"]] 123`, "entity")); env.OK || !strings.Contains(env.Error, "trailing") {
		t.Fatalf("expected trailing JSON error for pairs, got %+v", env)
	}
	if env := decodeEnvelope(t, eng.scoreBatchJSON(`[null]`, "entity")); env.OK || !strings.Contains(env.Error, "pairs[0]") {
		t.Fatalf("expected pairs[0] shape error for [null], got %+v", env)
	}

	// Verify batch output budget (len(queries) * topK > maxWasmBatchTotalResults) stops streaming early
	hTmpEnv := decodeEnvelope(t, eng.buildIndexJSON(`["Xiaomi"]`, "entity"))
	if !hTmpEnv.OK {
		t.Fatalf("build temp index failed: %s", hTmpEnv.Error)
	}
	hTmp := int64(hTmpEnv.Data.(map[string]any)["handle"].(float64))
	if env := decodeEnvelope(t, eng.searchIndexBatchJSON(hTmp, `["Xiaomi", null]`, 1, 0)); env.OK || !strings.Contains(env.Error, "queries[1]") {
		t.Fatalf("expected error for null in searchIndexBatch queries, got %+v", env)
	}
	manyQ := `["` + strings.Repeat(`a","`, 200) + `a",INVALID_NEVER_READ]` // 201st query exceeds 200,000 / 1000 = 200 budget before reading tail
	if env := decodeEnvelope(t, eng.searchIndexBatchJSON(hTmp, manyQ, 1000, 0)); env.OK || !strings.Contains(env.Error, "budget") {
		t.Fatalf("expected early batch output budget error, got %+v", env)
	}
	_ = eng.freeIndexJSON(hTmp)

	// Limited writer must fail before exceeding cap
	lw := &limitedBufferWriter{limit: 8}
	if _, err := lw.Write([]byte("12345")); err != nil {
		t.Fatalf("unexpected write error: %v", err)
	}
	if _, err := lw.Write([]byte("6789")); err == nil {
		t.Fatal("expected limitedBufferWriter to fail on overflow")
	}

	// Corrupted index bytes
	if env := decodeEnvelope(t, eng.loadIndexBytesJSON([]byte("not-a-valid-rfz"))); env.OK {
		t.Fatal("expected error for corrupted index bytes")
	}
	// Empty index bytes
	if env := decodeEnvelope(t, eng.loadIndexBytesJSON(nil)); env.OK {
		t.Fatal("expected error for empty index bytes")
	}
	// Concurrent handle safety under -race
	var wg sync.WaitGroup
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			env := decodeEnvelope(t, eng.buildIndexJSON(`["Xiaomi","Samsung"]`, "entity"))
			if !env.OK {
				return
			}
			h := int64(env.Data.(map[string]any)["handle"].(float64))
			_ = eng.searchIndexJSON(h, "сяоми", 2, 0.0)
			_ = eng.indexStatsJSON(h)
			_ = eng.freeIndexJSON(h)
		}()
	}
	wg.Wait()

	// Handle cap enforcement (both buildIndex and pre-copy reserveHandle + loadReservedIndexBytes)
	var ids []int64
	for i := 0; i < maxWasmHandles; i++ {
		env := decodeEnvelope(t, eng.buildIndexJSON(`["Xiaomi"]`, "entity"))
		if !env.OK {
			t.Fatalf("build #%d failed unexpectedly: %s", i, env.Error)
		}
		ids = append(ids, int64(env.Data.(map[string]any)["handle"].(float64)))
	}
	if env := decodeEnvelope(t, eng.buildIndexJSON(`["Xiaomi"]`, "entity")); env.OK {
		t.Fatal("expected handle limit error on buildIndex")
	}
	if _, err := eng.reserveHandle(); err == nil {
		t.Fatal("expected reserveHandle to fail before allocating bytes when handle cap is reached")
	}
	if env := decodeEnvelope(t, eng.loadIndexBytesJSON([]byte("not-a-valid-rfz"))); env.OK || !strings.Contains(env.Error, "handle limit") {
		t.Fatalf("expected handle limit error on loadIndexBytesJSON, got %+v", env)
	}
	// Free one slot, verify failed loadReservedIndexBytesJSON releases the reservation cleanly
	_ = eng.freeIndexJSON(ids[0])
	ids = ids[1:]
	hRes, err := eng.reserveHandle()
	if err != nil {
		t.Fatalf("reserveHandle after freeing 1 slot failed: %v", err)
	}
	if env := decodeEnvelope(t, eng.loadReservedIndexBytesJSON(hRes, []byte("corrupted"))); env.OK {
		t.Fatal("expected corrupted index error")
	}
	// Slot must be released after error so a new build succeeds
	if env := decodeEnvelope(t, eng.buildIndexJSON(`["Xiaomi"]`, "entity")); !env.OK {
		t.Fatalf("expected reservation cleanup after failed loadReservedIndexBytesJSON, got %s", env.Error)
	} else {
		ids = append(ids, int64(env.Data.(map[string]any)["handle"].(float64)))
	}
	for _, id := range ids {
		_ = eng.freeIndexJSON(id)
	}
}
