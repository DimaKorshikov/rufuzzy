package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"strings"
	"sync"

	"github.com/DimaKorshikov/rufuzzy"
)

const (
	// WasmAPIVersion is the JS<->WASM bridge contract version (append-only).
	WasmAPIVersion = 1

	maxWasmHandles           = 64
	maxWasmCorpus            = 250_000
	maxWasmBatch             = 10_000
	maxWasmTopK              = 1000
	maxWasmBatchTotalResults = 200_000
	maxWasmJSONBytes         = 32 << 20  // 32 MiB JSON payload cap before decoding
	maxWasmIndexBytes        = 128 << 20 // 128 MiB binary .rfz limit in browser/WASM
)

type wasmEnvelope struct {
	OK    bool   `json:"ok"`
	Data  any    `json:"data,omitempty"`
	Error string `json:"error,omitempty"`
}

type limitedBufferWriter struct {
	buf   bytes.Buffer
	limit int
}

func (w *limitedBufferWriter) Write(p []byte) (int, error) {
	if len(p) > w.limit-w.buf.Len() {
		return 0, fmt.Errorf("serialized index exceeds limit %d bytes", w.limit)
	}
	return w.buf.Write(p)
}

type wasmEngine struct {
	mu      sync.RWMutex
	nextID  int64
	handles map[int64]*rufuzzy.Index
	closed  bool
}

func newWasmEngine() *wasmEngine {
	return &wasmEngine{
		nextID:  1,
		handles: make(map[int64]*rufuzzy.Index),
	}
}

func okJSON(data any) string {
	b, err := json.Marshal(wasmEnvelope{OK: true, Data: data})
	if err != nil {
		return errJSON("marshal error: " + err.Error())
	}
	return string(b)
}

func errJSON(msg string) string {
	b, err := json.Marshal(wasmEnvelope{OK: false, Error: msg})
	if err != nil {
		return `{"ok":false,"error":"internal json error"}`
	}
	return string(b)
}

func withWasmRecover(fn func() string) (res string) {
	defer func() {
		if r := recover(); r != nil {
			res = errJSON(fmt.Sprintf("panic recovered: %v", r))
		}
	}()
	return fn()
}

func parseProfile(profile string) (rufuzzy.MatchOptions, string, error) {
	switch profile {
	case "", "entity":
		return rufuzzy.DefaultMatchOptions(), "entity", nil
	case "product":
		return rufuzzy.ProductMatchOptions(), "product", nil
	default:
		return rufuzzy.MatchOptions{}, "", fmt.Errorf("unknown profile %q (expected \"entity\" or \"product\")", profile)
	}
}

func validateWasmMinScore(minScore float64) error {
	if math.IsNaN(minScore) || math.IsInf(minScore, 0) || minScore < 0 || minScore > 1 {
		return fmt.Errorf("invalid min_score %v (must be finite in [0, 1])", minScore)
	}
	return nil
}

func expectJSONDelim(dec *json.Decoder, want json.Delim) error {
	tok, err := dec.Token()
	if err != nil {
		return err
	}
	d, ok := tok.(json.Delim)
	if !ok || d != want {
		return fmt.Errorf("expected %q", want)
	}
	return nil
}

func expectNoTrailingJSON(dec *json.Decoder) error {
	if _, err := dec.Token(); err != io.EOF {
		if err == nil {
			return errors.New("unexpected trailing JSON data")
		}
		return err
	}
	return nil
}

func parseStrictStringSlice(rawJSON string, maxLen int, field string) ([]string, error) {
	if len(rawJSON) > maxWasmJSONBytes {
		return nil, fmt.Errorf("%s JSON size %d exceeds limit %d bytes", field, len(rawJSON), maxWasmJSONBytes)
	}
	dec := json.NewDecoder(strings.NewReader(rawJSON))
	if err := expectJSONDelim(dec, '['); err != nil {
		return nil, fmt.Errorf("invalid %s JSON: expected array of strings", field)
	}
	out := make([]string, 0, 16)
	for dec.More() {
		if len(out) >= maxLen {
			return nil, fmt.Errorf("%s count exceeds limit %d", field, maxLen)
		}
		tok, err := dec.Token()
		if err != nil {
			return nil, fmt.Errorf("invalid %s JSON at index %d: %w", field, len(out), err)
		}
		s, ok := tok.(string)
		if !ok {
			return nil, fmt.Errorf("%s[%d] must be a string", field, len(out))
		}
		out = append(out, s)
	}
	if err := expectJSONDelim(dec, ']'); err != nil {
		return nil, fmt.Errorf("invalid %s JSON: %w", field, err)
	}
	if err := expectNoTrailingJSON(dec); err != nil {
		return nil, fmt.Errorf("invalid %s JSON: %w", field, err)
	}
	return out, nil
}

func parseStrictPairs(pairsJSON string) ([][2]string, error) {
	if len(pairsJSON) > maxWasmJSONBytes {
		return nil, fmt.Errorf("pairs JSON size %d exceeds limit %d bytes", len(pairsJSON), maxWasmJSONBytes)
	}
	dec := json.NewDecoder(strings.NewReader(pairsJSON))
	if err := expectJSONDelim(dec, '['); err != nil {
		return nil, errors.New("invalid pairs JSON: expected array of [string, string]")
	}
	pairs := make([][2]string, 0, 16)
	for dec.More() {
		if len(pairs) >= maxWasmBatch {
			return nil, fmt.Errorf("pairs count exceeds limit %d", maxWasmBatch)
		}
		idx := len(pairs)
		if err := expectJSONDelim(dec, '['); err != nil {
			return nil, fmt.Errorf("pairs[%d] must be a 2-element array of strings", idx)
		}
		var pair [2]string
		for slot := 0; slot < 2; slot++ {
			if !dec.More() {
				return nil, fmt.Errorf("pairs[%d] must contain exactly 2 strings, got %d", idx, slot)
			}
			tok, err := dec.Token()
			if err != nil {
				return nil, fmt.Errorf("pairs[%d][%d] invalid JSON: %w", idx, slot, err)
			}
			s, ok := tok.(string)
			if !ok {
				return nil, fmt.Errorf("pairs[%d][%d] must be a string", idx, slot)
			}
			pair[slot] = s
		}
		if dec.More() {
			return nil, fmt.Errorf("pairs[%d] must contain exactly 2 strings, got >2", idx)
		}
		if err := expectJSONDelim(dec, ']'); err != nil {
			return nil, fmt.Errorf("pairs[%d] invalid closing bracket: %w", idx, err)
		}
		pairs = append(pairs, pair)
	}
	if err := expectJSONDelim(dec, ']'); err != nil {
		return nil, fmt.Errorf("invalid pairs JSON: %w", err)
	}
	if err := expectNoTrailingJSON(dec); err != nil {
		return nil, fmt.Errorf("invalid pairs JSON: %w", err)
	}
	return pairs, nil
}

func (e *wasmEngine) versionInfoJSON() string {
	return withWasmRecover(func() string {
		info := rufuzzy.GetVersionInfo()
		return okJSON(map[string]any{
			"library_version":         info.Version,
			"wasm_api_version":        WasmAPIVersion,
			"abi_version":             info.ABIVersion,
			"index_schema_version":    info.IndexSchemaVersion,
			"phonetic_rules_version":  info.PhoneticRulesVersion,
			"max_handles":             maxWasmHandles,
			"max_corpus":              maxWasmCorpus,
			"max_batch":               maxWasmBatch,
			"max_top_k":               maxWasmTopK,
			"max_batch_total_results": maxWasmBatchTotalResults,
			"max_json_bytes":          maxWasmJSONBytes,
			"max_index_bytes":         maxWasmIndexBytes,
		})
	})
}

func (e *wasmEngine) normalizeJSON(text, profile string) string {
	return withWasmRecover(func() string {
		opts, prof, err := parseProfile(profile)
		if err != nil {
			return errJSON(err.Error())
		}
		norm := rufuzzy.NormalizeEntity(text, opts.Normalize)
		toks := rufuzzy.Tokenize(text, opts.Normalize)
		if toks == nil {
			toks = []string{}
		}
		return okJSON(map[string]any{
			"profile": prof,
			"norm":    norm,
			"tokens":  toks,
		})
	})
}

func (e *wasmEngine) phoneticJSON(text, profile string) string {
	return withWasmRecover(func() string {
		opts, prof, err := parseProfile(profile)
		if err != nil {
			return errJSON(err.Error())
		}
		cross := rufuzzy.CrossScriptKeysWithOptions(text, opts.Normalize)
		if cross == nil {
			cross = []string{}
		}
		return okJSON(map[string]any{
			"profile":      prof,
			"norm":         rufuzzy.NormalizeEntity(text, opts.Normalize),
			"ru_metaphone": rufuzzy.RuMetaphone(text),
			"cross_keys":   cross,
		})
	})
}

func (e *wasmEngine) scoreJSON(query, target, profile string) string {
	return withWasmRecover(func() string {
		opts, _, err := parseProfile(profile)
		if err != nil {
			return errJSON(err.Error())
		}
		return okJSON(rufuzzy.Score(query, target, opts))
	})
}

func (e *wasmEngine) scoreBatchJSON(pairsJSON, profile string) string {
	return withWasmRecover(func() string {
		opts, _, err := parseProfile(profile)
		if err != nil {
			return errJSON(err.Error())
		}
		pairs, err := parseStrictPairs(pairsJSON)
		if err != nil {
			return errJSON(err.Error())
		}
		out := make([]rufuzzy.ScoreResult, len(pairs))
		for i, p := range pairs {
			out[i] = rufuzzy.Score(p[0], p[1], opts)
		}
		return okJSON(out)
	})
}

func (e *wasmEngine) matchTopKJSON(query, corpusJSON string, topK int, minScore float64, profile string) string {
	return withWasmRecover(func() string {
		opts, _, err := parseProfile(profile)
		if err != nil {
			return errJSON(err.Error())
		}
		if err := validateWasmMinScore(minScore); err != nil {
			return errJSON(err.Error())
		}
		if topK <= 0 || topK > maxWasmTopK {
			return errJSON(fmt.Sprintf("invalid top_k %d (must be in [1, %d])", topK, maxWasmTopK))
		}
		corpus, err := parseStrictStringSlice(corpusJSON, maxWasmCorpus, "corpus")
		if err != nil {
			return errJSON(err.Error())
		}
		opts.MinScore = minScore
		hits := rufuzzy.MatchTopK(query, corpus, topK, opts)
		if hits == nil {
			hits = []rufuzzy.MatchResult{}
		}
		return okJSON(hits)
	})
}

// reserveHandle claims a handle slot BEFORE building/loading an index so hitting maxWasmHandles
// fails immediately without allocating memory for a 65th index.
func (e *wasmEngine) reserveHandle() (int64, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.closed {
		return 0, errors.New("wasm engine is closed")
	}
	if len(e.handles) >= maxWasmHandles {
		return 0, fmt.Errorf("open index handle limit (%d) reached; free unused indexes first", maxWasmHandles)
	}
	id := e.nextID
	e.nextID++
	e.handles[id] = nil
	return id, nil
}

func (e *wasmEngine) commitHandle(id int64, idx *rufuzzy.Index) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.closed {
		delete(e.handles, id)
		return errors.New("wasm engine is closed")
	}
	if _, ok := e.handles[id]; !ok {
		return errors.New("handle reservation cancelled")
	}
	e.handles[id] = idx
	return nil
}

func (e *wasmEngine) cancelHandle(id int64) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if idx, ok := e.handles[id]; ok && idx == nil {
		delete(e.handles, id)
	}
}

func (e *wasmEngine) getIndex(handle int64) (*rufuzzy.Index, error) {
	e.mu.RLock()
	defer e.mu.RUnlock()
	if e.closed {
		return nil, errors.New("wasm engine is closed")
	}
	idx, ok := e.handles[handle]
	if !ok || idx == nil {
		return nil, fmt.Errorf("invalid or freed index handle %d", handle)
	}
	return idx, nil
}

func (e *wasmEngine) buildIndexJSON(corpusJSON, profile string) string {
	return withWasmRecover(func() string {
		matchOpts, _, err := parseProfile(profile)
		if err != nil {
			return errJSON(err.Error())
		}
		handle, err := e.reserveHandle()
		if err != nil {
			return errJSON(err.Error())
		}
		defer e.cancelHandle(handle)

		corpus, err := parseStrictStringSlice(corpusJSON, maxWasmCorpus, "corpus")
		if err != nil {
			return errJSON(err.Error())
		}
		iopts := rufuzzy.DefaultIndexOptions()
		iopts.Match = matchOpts
		idx := rufuzzy.BuildIndex(corpus, iopts)
		if err := e.commitHandle(handle, idx); err != nil {
			return errJSON(err.Error())
		}
		return okJSON(map[string]any{
			"handle":      handle,
			"stats":       idx.Stats(),
			"fingerprint": idx.Fingerprint(),
		})
	})
}

func (e *wasmEngine) loadReservedIndexBytesJSON(handle int64, data []byte) string {
	return withWasmRecover(func() string {
		defer e.cancelHandle(handle)
		if len(data) == 0 {
			return errJSON("empty index buffer")
		}
		if len(data) > maxWasmIndexBytes {
			return errJSON(fmt.Sprintf("index size %d exceeds limit %d bytes", len(data), maxWasmIndexBytes))
		}
		idx, err := rufuzzy.LoadIndexMemory(data)
		if err != nil {
			return errJSON(err.Error())
		}
		if err := e.commitHandle(handle, idx); err != nil {
			return errJSON(err.Error())
		}
		return okJSON(map[string]any{
			"handle":      handle,
			"stats":       idx.Stats(),
			"fingerprint": idx.Fingerprint(),
		})
	})
}

func (e *wasmEngine) loadIndexBytesJSON(data []byte) string {
	return withWasmRecover(func() string {
		if len(data) == 0 {
			return errJSON("empty index buffer")
		}
		if len(data) > maxWasmIndexBytes {
			return errJSON(fmt.Sprintf("index size %d exceeds limit %d bytes", len(data), maxWasmIndexBytes))
		}
		handle, err := e.reserveHandle()
		if err != nil {
			return errJSON(err.Error())
		}
		return e.loadReservedIndexBytesJSON(handle, data)
	})
}

func (e *wasmEngine) saveIndexBytes(handle int64) (out []byte, err error) {
	defer func() {
		if r := recover(); r != nil {
			out = nil
			err = fmt.Errorf("panic recovered: %v", r)
		}
	}()
	idx, err := e.getIndex(handle)
	if err != nil {
		return nil, err
	}
	w := &limitedBufferWriter{limit: maxWasmIndexBytes}
	if _, err := idx.WriteTo(w); err != nil {
		return nil, err
	}
	return w.buf.Bytes(), nil
}

func (e *wasmEngine) searchIndexJSON(handle int64, query string, topK int, minScore float64) string {
	return withWasmRecover(func() string {
		idx, err := e.getIndex(handle)
		if err != nil {
			return errJSON(err.Error())
		}
		if err := validateWasmMinScore(minScore); err != nil {
			return errJSON(err.Error())
		}
		if topK <= 0 || topK > maxWasmTopK {
			return errJSON(fmt.Sprintf("invalid top_k %d (must be in [1, %d])", topK, maxWasmTopK))
		}
		evalOpts := idx.Options().Match
		evalOpts.MinScore = minScore
		hits := idx.SearchWithOptions(query, topK, evalOpts)
		if hits == nil {
			hits = []rufuzzy.MatchResult{}
		}
		return okJSON(hits)
	})
}

func (e *wasmEngine) searchIndexBatchJSON(handle int64, queriesJSON string, topK int, minScore float64) string {
	return withWasmRecover(func() string {
		idx, err := e.getIndex(handle)
		if err != nil {
			return errJSON(err.Error())
		}
		if err := validateWasmMinScore(minScore); err != nil {
			return errJSON(err.Error())
		}
		if topK <= 0 || topK > maxWasmTopK {
			return errJSON(fmt.Sprintf("invalid top_k %d (must be in [1, %d])", topK, maxWasmTopK))
		}
		maxQueries := maxWasmBatch
		budgetCapped := false
		if budgetMax := maxWasmBatchTotalResults / topK; budgetMax < maxQueries {
			maxQueries = budgetMax
			budgetCapped = true
		}
		queries, err := parseStrictStringSlice(queriesJSON, maxQueries, "queries")
		if err != nil {
			if budgetCapped && strings.Contains(err.Error(), "count exceeds limit") {
				return errJSON(fmt.Sprintf("batch output budget exceeded: queries * top_k %d > %d (max %d queries for top_k=%d)", topK, maxWasmBatchTotalResults, maxQueries, topK))
			}
			return errJSON(err.Error())
		}
		if int64(len(queries))*int64(topK) > maxWasmBatchTotalResults {
			return errJSON(fmt.Sprintf("batch output budget exceeded: %d queries * top_k %d > %d", len(queries), topK, maxWasmBatchTotalResults))
		}
		evalOpts := idx.Options().Match
		evalOpts.MinScore = minScore
		out := make([][]rufuzzy.MatchResult, len(queries))
		for i, q := range queries {
			hits := idx.SearchWithOptions(q, topK, evalOpts)
			if hits == nil {
				hits = []rufuzzy.MatchResult{}
			}
			out[i] = hits
		}
		return okJSON(out)
	})
}

func (e *wasmEngine) indexStatsJSON(handle int64) string {
	return withWasmRecover(func() string {
		idx, err := e.getIndex(handle)
		if err != nil {
			return errJSON(err.Error())
		}
		return okJSON(map[string]any{
			"stats":       idx.Stats(),
			"fingerprint": idx.Fingerprint(),
		})
	})
}

func (e *wasmEngine) freeIndex(handle int64) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	idx, ok := e.handles[handle]
	if !ok || idx == nil {
		return fmt.Errorf("invalid or already freed index handle %d", handle)
	}
	delete(e.handles, handle)
	return nil
}

func (e *wasmEngine) freeIndexJSON(handle int64) string {
	return withWasmRecover(func() string {
		if err := e.freeIndex(handle); err != nil {
			return errJSON(err.Error())
		}
		return okJSON(map[string]any{"freed": handle})
	})
}

func (e *wasmEngine) closeAll() int {
	e.mu.Lock()
	defer e.mu.Unlock()
	n := 0
	for _, idx := range e.handles {
		if idx != nil {
			n++
		}
	}
	clear(e.handles)
	e.closed = true
	return n
}
