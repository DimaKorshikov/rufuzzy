// Package main builds a C-shared library (`librufuzzy.so` / `librufuzzy.dylib` / `rufuzzy.dll`)
// for in-process Python (ctypes/cffi), PHP FFI, C#, Java Panama FFM, Rust, and C/C++ bindings.
//
// C-ABI Contract (ABIVersion = 1):
//   - Strictly append-only within ABIVersion = 1. Existing symbol names, parameter types,
//     and JSON envelope fields never break backward compatibility.
//   - All returned *C.char pointers are allocated on the C heap and MUST be released by calling
//     rufuzzy_free_str(ptr) (never via external libc.free, ensuring Windows CRT safety).
//   - All fallible functions return self-contained UTF-8 JSON envelopes ({"ok":true,...} or
//     {"ok":false,"error":"..."}) with panic recovery, avoiding process-global error races across threads.
//   - Index handles are thread-safe and immutable once created; concurrent searches and
//     rufuzzy_index_free(handle) are safe without use-after-free.
//
// Build:
//
//	go build -buildmode=c-shared -ldflags="-s -w" -o python/rufuzzy/librufuzzy.so ./capi
package main

/*
#include <stdlib.h>
#include <stdint.h>
*/
import "C"

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"unsafe"

	"github.com/DimaKorshikov/rufuzzy"
)

const (
	capPhonetic         uint64 = 1 << 0
	capScore            uint64 = 1 << 1
	capScoreBatch       uint64 = 1 << 2
	capIndex            uint64 = 1 << 3
	capIndexSaveLoad    uint64 = 1 << 4
	capIndexSearchBatch uint64 = 1 << 5
	capFingerprint      uint64 = 1 << 6

	allCapabilities = capPhonetic | capScore | capScoreBatch | capIndex |
		capIndexSaveLoad | capIndexSearchBatch | capFingerprint

	maxCAPIWorkers = 1024
)

var (
	handlesMu sync.RWMutex
	handles   = map[int64]*rufuzzy.Index{}
	nextID    atomic.Int64
)

func putIndex(idx *rufuzzy.Index) int64 {
	id := nextID.Add(1)
	handlesMu.Lock()
	handles[id] = idx
	handlesMu.Unlock()
	return id
}

func getIndex(id int64) *rufuzzy.Index {
	if id <= 0 {
		return nil
	}
	handlesMu.RLock()
	idx := handles[id]
	handlesMu.RUnlock()
	return idx
}

func deleteIndex(id int64) bool {
	if id <= 0 {
		return false
	}
	handlesMu.Lock()
	_, ok := handles[id]
	if ok {
		delete(handles, id)
	}
	handlesMu.Unlock()
	return ok
}

func jsonCString(v any) *C.char {
	b, err := json.Marshal(v)
	if err != nil {
		return C.CString(`{"ok":false,"error":"json marshal failed"}`)
	}
	return C.CString(string(b))
}

func errCString(msg string) *C.char {
	return jsonCString(map[string]any{
		"ok":    false,
		"error": msg,
	})
}

func withRecover(fn func() *C.char) (res *C.char) {
	defer func() {
		if r := recover(); r != nil {
			res = errCString(fmt.Sprintf("internal panic: %v", r))
		}
	}()
	return fn()
}

func parseProfile(profile string) (rufuzzy.MatchOptions, error) {
	switch strings.ToLower(strings.TrimSpace(profile)) {
	case "", "entity", "default":
		return rufuzzy.DefaultMatchOptions(), nil
	case "product":
		return rufuzzy.ProductMatchOptions(), nil
	default:
		return rufuzzy.MatchOptions{}, fmt.Errorf("unknown profile %q (expected entity or product)", profile)
	}
}

func buildIndexMetaMap(idx *rufuzzy.Index) map[string]any {
	st := idx.Stats()
	return map[string]any{
		"docs":                   st.Docs,
		"arena_bytes":            st.ArenaBytes,
		"posting_bytes":          st.PostingBytes,
		"total_postings":         st.TotalPostings,
		"fingerprint":            idx.Fingerprint(),
		"index_schema_version":   rufuzzy.IndexSchemaVersion,
		"phonetic_rules_version": rufuzzy.PhoneticRulesVersion,
	}
}

//export rufuzzy_abi_version
func rufuzzy_abi_version() C.int {
	return C.int(rufuzzy.ABIVersion)
}

//export rufuzzy_index_schema_version
func rufuzzy_index_schema_version() C.int {
	return C.int(rufuzzy.IndexSchemaVersion)
}

//export rufuzzy_phonetic_rules_version
func rufuzzy_phonetic_rules_version() C.int {
	return C.int(rufuzzy.PhoneticRulesVersion)
}

//export rufuzzy_capabilities
func rufuzzy_capabilities() C.uint64_t {
	return C.uint64_t(allCapabilities)
}

//export rufuzzy_version
func rufuzzy_version() *C.char {
	return C.CString(rufuzzy.Version)
}

//export rufuzzy_version_info_json
func rufuzzy_version_info_json() *C.char {
	return jsonCString(map[string]any{
		"ok":                     true,
		"version":                rufuzzy.Version,
		"abi_version":            rufuzzy.ABIVersion,
		"index_schema_version":   rufuzzy.IndexSchemaVersion,
		"phonetic_rules_version": rufuzzy.PhoneticRulesVersion,
		"capabilities":           allCapabilities,
	})
}

//export rufuzzy_free_str
func rufuzzy_free_str(p *C.char) {
	if p != nil {
		C.free(unsafe.Pointer(p))
	}
}

//export rufuzzy_normalize_json
func rufuzzy_normalize_json(text *C.char, profile *C.char) *C.char {
	return withRecover(func() *C.char {
		if text == nil {
			return errCString("text pointer is null")
		}
		prof := ""
		if profile != nil {
			prof = C.GoString(profile)
		}
		mOpts, err := parseProfile(prof)
		if err != nil {
			return errCString(err.Error())
		}
		raw := C.GoString(text)
		return jsonCString(map[string]any{
			"ok":   true,
			"norm": rufuzzy.NormalizeEntity(raw, mOpts.Normalize),
		})
	})
}

//export rufuzzy_phonetic_json
func rufuzzy_phonetic_json(text *C.char, profile *C.char) *C.char {
	return withRecover(func() *C.char {
		if text == nil {
			return errCString("text pointer is null")
		}
		prof := ""
		if profile != nil {
			prof = C.GoString(profile)
		}
		mOpts, err := parseProfile(prof)
		if err != nil {
			return errCString(err.Error())
		}
		raw := C.GoString(text)
		norm := rufuzzy.NormalizeEntity(raw, mOpts.Normalize)
		cross := rufuzzy.CrossScriptKeysWithOptions(raw, mOpts.Normalize)
		if cross == nil {
			cross = []string{}
		}
		return jsonCString(map[string]any{
			"ok":         true,
			"norm":       norm,
			"ru_meta":    rufuzzy.RuMetaphone(norm),
			"cross_keys": cross,
		})
	})
}

//export rufuzzy_score_json
func rufuzzy_score_json(query *C.char, target *C.char, profile *C.char) *C.char {
	return withRecover(func() *C.char {
		if query == nil || target == nil {
			return errCString("query or target pointer is null")
		}
		prof := ""
		if profile != nil {
			prof = C.GoString(profile)
		}
		mOpts, err := parseProfile(prof)
		if err != nil {
			return errCString(err.Error())
		}
		res := rufuzzy.Score(C.GoString(query), C.GoString(target), mOpts)
		return jsonCString(map[string]any{
			"ok":        true,
			"score":     res.Score,
			"breakdown": res.Breakdown,
		})
	})
}

type scoreBatchReq struct {
	Pairs   []json.RawMessage `json:"pairs"`
	Profile string            `json:"profile"`
	Workers int               `json:"workers"`
}

func parseStrictStringPairs(rawPairs []json.RawMessage) ([][2]string, error) {
	pairs := make([][2]string, len(rawPairs))
	for i, raw := range rawPairs {
		trimmed := strings.TrimSpace(string(raw))
		if len(trimmed) == 0 || trimmed[0] != '[' {
			return nil, fmt.Errorf("pairs[%d]: expected JSON array of exactly 2 strings", i)
		}
		var elems []json.RawMessage
		if err := json.Unmarshal(raw, &elems); err != nil || len(elems) != 2 {
			return nil, fmt.Errorf("pairs[%d]: expected JSON array of exactly 2 strings", i)
		}
		for j := 0; j < 2; j++ {
			et := strings.TrimSpace(string(elems[j]))
			if len(et) == 0 || et[0] != '"' {
				return nil, fmt.Errorf("pairs[%d][%d]: expected JSON string", i, j)
			}
			var s string
			if err := json.Unmarshal(elems[j], &s); err != nil {
				return nil, fmt.Errorf("pairs[%d][%d]: invalid JSON string: %w", i, j, err)
			}
			pairs[i][j] = s
		}
	}
	return pairs, nil
}

//export rufuzzy_score_batch_json
func rufuzzy_score_batch_json(reqJSON *C.char) *C.char {
	return withRecover(func() *C.char {
		if reqJSON == nil {
			return errCString("request JSON pointer is null")
		}
		var req scoreBatchReq
		if err := json.Unmarshal([]byte(C.GoString(reqJSON)), &req); err != nil {
			return errCString("invalid request JSON: " + err.Error())
		}
		pairs, err := parseStrictStringPairs(req.Pairs)
		if err != nil {
			return errCString(err.Error())
		}
		mOpts, err := parseProfile(req.Profile)
		if err != nil {
			return errCString(err.Error())
		}
		if req.Workers < 0 || req.Workers > maxCAPIWorkers {
			return errCString(fmt.Sprintf("workers must be in [0, %d]", maxCAPIWorkers))
		}
		n := len(pairs)
		out := make([]rufuzzy.ScoreResult, n)
		if n == 0 {
			return jsonCString(map[string]any{"ok": true, "results": out})
		}
		workers := req.Workers
		if workers <= 0 {
			workers = runtime.GOMAXPROCS(0)
		}
		if workers > n {
			workers = n
		}
		if workers <= 1 || n < 64 {
			for i, pair := range pairs {
				out[i] = rufuzzy.Score(pair[0], pair[1], mOpts)
			}
		} else {
			var wg sync.WaitGroup
			chunk := (n + workers - 1) / workers
			for w := 0; w < workers; w++ {
				lo := w * chunk
				if lo >= n {
					break
				}
				hi := min(n, lo+chunk)
				wg.Add(1)
				go func(start, end int) {
					defer wg.Done()
					for i := start; i < end; i++ {
						out[i] = rufuzzy.Score(pairs[i][0], pairs[i][1], mOpts)
					}
				}(lo, hi)
			}
			wg.Wait()
		}
		return jsonCString(map[string]any{
			"ok":      true,
			"results": out,
		})
	})
}

type indexBuildReq struct {
	Corpus       []string `json:"corpus"`
	Profile      string   `json:"profile"`
	CandidateCap int      `json:"candidate_cap"`
	MaxPostingDF int      `json:"max_posting_df"`
	MinScore     float64  `json:"min_score"`
}

//export rufuzzy_index_build_json
func rufuzzy_index_build_json(reqJSON *C.char) *C.char {
	return withRecover(func() *C.char {
		if reqJSON == nil {
			return errCString("request JSON pointer is null")
		}
		var req indexBuildReq
		if err := json.Unmarshal([]byte(C.GoString(reqJSON)), &req); err != nil {
			return errCString("invalid request JSON: " + err.Error())
		}
		mOpts, err := parseProfile(req.Profile)
		if err != nil {
			return errCString(err.Error())
		}
		if math.IsNaN(req.MinScore) || math.IsInf(req.MinScore, 0) || req.MinScore < 0 || req.MinScore > 1 {
			return errCString("min_score must be finite in [0, 1]")
		}
		if req.CandidateCap < 0 || req.CandidateCap > math.MaxInt32 ||
			req.MaxPostingDF < 0 || req.MaxPostingDF > math.MaxInt32 {
			return errCString("candidate_cap and max_posting_df must be in [0, 2147483647]")
		}
		mOpts.MinScore = req.MinScore
		idxOpts := rufuzzy.DefaultIndexOptions()
		idxOpts.Match = mOpts
		if req.CandidateCap > 0 {
			idxOpts.CandidateCap = req.CandidateCap
		}
		if req.MaxPostingDF > 0 {
			idxOpts.MaxPostingDF = req.MaxPostingDF
		}
		idx := rufuzzy.BuildIndex(req.Corpus, idxOpts)
		handle := putIndex(idx)
		return jsonCString(map[string]any{
			"ok":     true,
			"handle": handle,
			"meta":   buildIndexMetaMap(idx),
		})
	})
}

//export rufuzzy_index_load_json
func rufuzzy_index_load_json(path *C.char) *C.char {
	return withRecover(func() *C.char {
		if path == nil {
			return errCString("path pointer is null")
		}
		idx, err := rufuzzy.LoadIndex(C.GoString(path))
		if err != nil {
			return errCString(err.Error())
		}
		handle := putIndex(idx)
		return jsonCString(map[string]any{
			"ok":     true,
			"handle": handle,
			"meta":   buildIndexMetaMap(idx),
		})
	})
}

//export rufuzzy_index_save_json
func rufuzzy_index_save_json(handle C.int64_t, path *C.char) *C.char {
	return withRecover(func() *C.char {
		if path == nil {
			return errCString("path pointer is null")
		}
		idx := getIndex(int64(handle))
		if idx == nil {
			return errCString("invalid index handle")
		}
		if err := idx.Save(C.GoString(path)); err != nil {
			return errCString(err.Error())
		}
		return jsonCString(map[string]any{
			"ok":          true,
			"fingerprint": idx.Fingerprint(),
		})
	})
}

//export rufuzzy_index_stats_json
func rufuzzy_index_stats_json(handle C.int64_t) *C.char {
	return withRecover(func() *C.char {
		idx := getIndex(int64(handle))
		if idx == nil {
			return errCString("invalid index handle")
		}
		return jsonCString(map[string]any{
			"ok":          true,
			"len":         idx.Len(),
			"fingerprint": idx.Fingerprint(),
			"stats":       idx.Stats(),
		})
	})
}

type indexSearchReq struct {
	Query    string   `json:"query"`
	TopK     int      `json:"top_k"`
	MinScore *float64 `json:"min_score"`
	Profile  string   `json:"profile"`
}

func resolveIndexEvalOpts(idx *rufuzzy.Index, profile string, minScore *float64) (rufuzzy.MatchOptions, error) {
	evalOpts := idx.Options().Match
	if strings.TrimSpace(profile) != "" {
		mOpts, err := parseProfile(profile)
		if err != nil {
			return rufuzzy.MatchOptions{}, err
		}
		mOpts.MinScore = evalOpts.MinScore
		evalOpts = mOpts
	}
	if minScore != nil {
		ms := *minScore
		if math.IsNaN(ms) || math.IsInf(ms, 0) || ms < 0 || ms > 1 {
			return rufuzzy.MatchOptions{}, fmt.Errorf("min_score must be finite in [0, 1]")
		}
		evalOpts.MinScore = ms
	}
	return evalOpts, nil
}

//export rufuzzy_index_search_json
func rufuzzy_index_search_json(handle C.int64_t, reqJSON *C.char) *C.char {
	return withRecover(func() *C.char {
		if reqJSON == nil {
			return errCString("request JSON pointer is null")
		}
		idx := getIndex(int64(handle))
		if idx == nil {
			return errCString("invalid index handle")
		}
		var req indexSearchReq
		if err := json.Unmarshal([]byte(C.GoString(reqJSON)), &req); err != nil {
			return errCString("invalid request JSON: " + err.Error())
		}
		topK := req.TopK
		if topK == 0 {
			topK = 5
		}
		if topK < 1 || topK > math.MaxInt32 {
			return errCString("top_k must be in [1, 2147483647]")
		}
		evalOpts, err := resolveIndexEvalOpts(idx, req.Profile, req.MinScore)
		if err != nil {
			return errCString(err.Error())
		}
		hits := idx.SearchWithOptions(req.Query, topK, evalOpts)
		if hits == nil {
			hits = []rufuzzy.MatchResult{}
		}
		return jsonCString(map[string]any{
			"ok":   true,
			"hits": hits,
		})
	})
}

type indexSearchBatchReq struct {
	Queries  []string `json:"queries"`
	TopK     int      `json:"top_k"`
	MinScore *float64 `json:"min_score"`
	Workers  int      `json:"workers"`
	Profile  string   `json:"profile"`
}

//export rufuzzy_index_search_batch_json
func rufuzzy_index_search_batch_json(handle C.int64_t, reqJSON *C.char) *C.char {
	return withRecover(func() *C.char {
		if reqJSON == nil {
			return errCString("request JSON pointer is null")
		}
		idx := getIndex(int64(handle))
		if idx == nil {
			return errCString("invalid index handle")
		}
		var req indexSearchBatchReq
		if err := json.Unmarshal([]byte(C.GoString(reqJSON)), &req); err != nil {
			return errCString("invalid request JSON: " + err.Error())
		}
		topK := req.TopK
		if topK == 0 {
			topK = 5
		}
		if topK < 1 || topK > math.MaxInt32 {
			return errCString("top_k must be in [1, 2147483647]")
		}
		if req.Workers < 0 || req.Workers > maxCAPIWorkers {
			return errCString(fmt.Sprintf("workers must be in [0, %d]", maxCAPIWorkers))
		}
		evalOpts, err := resolveIndexEvalOpts(idx, req.Profile, req.MinScore)
		if err != nil {
			return errCString(err.Error())
		}
		batch, err := idx.SearchBatchContext(context.Background(), req.Queries, topK, req.Workers, evalOpts)
		if err != nil {
			return errCString(err.Error())
		}
		if batch == nil {
			batch = [][]rufuzzy.MatchResult{}
		}
		for i := range batch {
			if batch[i] == nil {
				batch[i] = []rufuzzy.MatchResult{}
			}
		}
		return jsonCString(map[string]any{
			"ok":      true,
			"results": batch,
		})
	})
}

//export rufuzzy_index_free
func rufuzzy_index_free(handle C.int64_t) C.int {
	if deleteIndex(int64(handle)) {
		return 1
	}
	return 0
}

func main() {}
