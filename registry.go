package rufuzzy

import (
	"context"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

var (
	// ErrIndexNotFound is returned when a named index does not exist in a Registry.
	ErrIndexNotFound = errors.New("rufuzzy: index not found")
	// ErrInvalidIndexName is returned when an index name violates safe identifier rules.
	ErrInvalidIndexName = errors.New("rufuzzy: invalid index name")
	// ErrRegistryLimitExceeded is returned when registering an index would exceed MaxIndexes or MaxTotalArenaBytes.
	ErrRegistryLimitExceeded = errors.New("rufuzzy: registry resource limit exceeded")
	// ErrInputLimitExceeded is returned when query length, batch size, topK, or minScore violates Registry limits.
	ErrInputLimitExceeded = errors.New("rufuzzy: search input limit exceeded")
)

// IndexMeta describes a registered index for HTTP API introspection, caching (ETag), and auditing.
type IndexMeta struct {
	Name                 string    `json:"name"`
	Fingerprint          string    `json:"fingerprint"`
	Docs                 int       `json:"docs"`
	ArenaBytes           int64     `json:"arena_bytes"`
	PostingBytes         int64     `json:"posting_bytes"`
	TotalPostings        int       `json:"total_postings"`
	IndexSchemaVersion   int       `json:"index_schema_version"`
	PhoneticRulesVersion int       `json:"phonetic_rules_version"`
	LoadedAt             time.Time `json:"loaded_at"`
}

// RegistryOptions configures capacity and per-request safety bounds for a multi-tenant Registry.
type RegistryOptions struct {
	// MaxIndexes caps the number of simultaneously loaded named indexes (<= 0 defaults to 256).
	MaxIndexes int
	// MaxTotalArenaBytes caps total arena + posting bytes across all loaded indexes (<= 0 defaults to 2 GiB).
	MaxTotalArenaBytes int64
	// MaxQueryRunes caps single query length in Unicode runes (<= 0 defaults to 512).
	MaxQueryRunes int
	// MaxBatchSize caps queries per SearchBatch call (<= 0 defaults to 50000).
	MaxBatchSize int
	// MaxTopK caps k per Search / SearchBatch call (<= 0 defaults to 100).
	MaxTopK int
}

// DefaultRegistryOptions returns safe defaults suitable for a multi-project API server
// serving hundreds of named catalogs.
func DefaultRegistryOptions() RegistryOptions {
	return RegistryOptions{
		MaxIndexes:         256,
		MaxTotalArenaBytes: 2 << 30, // 2 GiB
		MaxQueryRunes:      512,
		MaxBatchSize:       50_000,
		MaxTopK:            100,
	}
}

// RegistryStats reports aggregate memory and catalog counts across all registered indexes.
type RegistryStats struct {
	Indexes            int   `json:"indexes"`
	TotalDocs          int64 `json:"total_docs"`
	TotalArenaBytes    int64 `json:"total_arena_bytes"`
	TotalPostingBytes  int64 `json:"total_posting_bytes"`
	TotalBytes         int64 `json:"total_bytes"`
	MaxIndexes         int   `json:"max_indexes"`
	MaxTotalArenaBytes int64 `json:"max_total_arena_bytes"`
}

type registryEntry struct {
	idx   *Index
	meta  IndexMeta
	bytes int64
}

// Registry manages a concurrent, bounded set of named immutable Indexes with lock-free reads
// during search and atomic hot-reload (Register / LoadAndRegister) for multi-project API servers.
type Registry struct {
	opts RegistryOptions

	mu         sync.RWMutex
	entries    map[string]registryEntry
	totalBytes int64
}

// NewRegistry creates a new Registry with validated safety bounds.
func NewRegistry(opts RegistryOptions) *Registry {
	def := DefaultRegistryOptions()
	if opts.MaxIndexes <= 0 {
		opts.MaxIndexes = def.MaxIndexes
	}
	if opts.MaxTotalArenaBytes <= 0 {
		opts.MaxTotalArenaBytes = def.MaxTotalArenaBytes
	}
	if opts.MaxQueryRunes <= 0 {
		opts.MaxQueryRunes = def.MaxQueryRunes
	}
	if opts.MaxBatchSize <= 0 {
		opts.MaxBatchSize = def.MaxBatchSize
	}
	if opts.MaxTopK <= 0 {
		opts.MaxTopK = def.MaxTopK
	}
	return &Registry{
		opts:    opts,
		entries: make(map[string]registryEntry),
	}
}

// ValidateIndexName checks that name is a safe URL/filename-friendly identifier:
// 1..64 ASCII characters matching [a-zA-Z0-9][a-zA-Z0-9._-]* without "..".
func ValidateIndexName(name string) error {
	if len(name) == 0 || len(name) > 64 {
		return fmt.Errorf("%w: length must be 1..64", ErrInvalidIndexName)
	}
	if strings.Contains(name, "..") {
		return fmt.Errorf("%w: must not contain '..'", ErrInvalidIndexName)
	}
	for i := 0; i < len(name); i++ {
		ch := name[i]
		isAlphaNum := (ch >= 'a' && ch <= 'z') || (ch >= 'A' && ch <= 'Z') || (ch >= '0' && ch <= '9')
		if i == 0 {
			if !isAlphaNum {
				return fmt.Errorf("%w: must start with ASCII letter or digit", ErrInvalidIndexName)
			}
			continue
		}
		if !isAlphaNum && ch != '_' && ch != '-' && ch != '.' {
			return fmt.Errorf("%w: invalid character %q", ErrInvalidIndexName, ch)
		}
	}
	return nil
}

func validateMinScore(ms float64) error {
	if math.IsNaN(ms) || math.IsInf(ms, 0) || ms < 0 || ms > 1 {
		return fmt.Errorf("%w: min_score (%v) must be finite in [0, 1]", ErrInputLimitExceeded, ms)
	}
	return nil
}

// Register atomically registers or hot-replaces an immutable Index under name.
// If an index with the same name already exists, its previous byte footprint is credited
// against MaxTotalArenaBytes before checking capacity so hot-reloading does not spuriously fail.
func (r *Registry) Register(name string, idx *Index) (IndexMeta, error) {
	return r.registerContext(context.Background(), name, idx)
}

func (r *Registry) registerContext(ctx context.Context, name string, idx *Index) (IndexMeta, error) {
	if r == nil {
		return IndexMeta{}, fmt.Errorf("%w: nil registry", ErrInvalidIndex)
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return IndexMeta{}, err
	}
	if err := ValidateIndexName(name); err != nil {
		return IndexMeta{}, err
	}
	if idx == nil {
		return IndexMeta{}, fmt.Errorf("%w: nil index", ErrInvalidIndex)
	}
	if err := validateMinScore(idx.Options().Match.MinScore); err != nil {
		return IndexMeta{}, err
	}

	// Compute retained backing-array capacity (strictly int64) and SHA-256 fingerprint outside the lock.
	st := idx.Stats()
	arenaCap, postingCap := idx.retainedBytes64()
	if arenaCap < 0 || postingCap < 0 || arenaCap > math.MaxInt64-postingCap {
		return IndexMeta{}, fmt.Errorf("%w: index retained byte size overflows int64", ErrRegistryLimitExceeded)
	}
	fp := idx.Fingerprint()
	if fp == "" {
		return IndexMeta{}, fmt.Errorf("%w: index options/size outside canonical format limits", ErrInvalidIndex)
	}
	if err := ctx.Err(); err != nil {
		return IndexMeta{}, err
	}
	newBytes := arenaCap + postingCap
	meta := IndexMeta{
		Name:                 name,
		Fingerprint:          fp,
		Docs:                 st.Docs,
		ArenaBytes:           arenaCap,
		PostingBytes:         postingCap,
		TotalPostings:        st.TotalPostings,
		IndexSchemaVersion:   IndexSchemaVersion,
		PhoneticRulesVersion: PhoneticRulesVersion,
		LoadedAt:             time.Now().UTC(),
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	// Final cancellation check under r.mu so a cancelled BuildAndRegisterContext
	// never mutates entries/totalBytes even if ctx expired while computing SHA-256 or waiting for r.mu.
	if err := ctx.Err(); err != nil {
		return IndexMeta{}, err
	}

	old, exists := r.entries[name]
	if !exists && len(r.entries) >= r.opts.MaxIndexes {
		return IndexMeta{}, fmt.Errorf("%w: max indexes (%d) reached", ErrRegistryLimitExceeded, r.opts.MaxIndexes)
	}
	baseTotal := r.totalBytes - old.bytes
	if baseTotal < 0 {
		baseTotal = 0
	}
	if newBytes > r.opts.MaxTotalArenaBytes-baseTotal {
		return IndexMeta{}, fmt.Errorf("%w: index bytes (%d) exceed remaining budget (%d)",
			ErrRegistryLimitExceeded, newBytes, r.opts.MaxTotalArenaBytes-baseTotal)
	}
	projected := baseTotal + newBytes

	r.entries[name] = registryEntry{
		idx:   idx,
		meta:  meta,
		bytes: newBytes,
	}
	r.totalBytes = projected
	return meta, nil
}

// BuildAndRegister builds a new Index from corpus outside the registry lock and atomically
// registers or replaces name.
func (r *Registry) BuildAndRegister(name string, corpus []string, opts IndexOptions) (IndexMeta, error) {
	return r.BuildAndRegisterContext(context.Background(), name, corpus, opts)
}

// BuildAndRegisterContext builds a new Index from corpus outside the registry lock while honoring
// context cancellation, then atomically registers or replaces name. If ctx is cancelled at any point
// up to acquiring the registry lock, any previously registered index under name remains untouched.
func (r *Registry) BuildAndRegisterContext(ctx context.Context, name string, corpus []string, opts IndexOptions) (IndexMeta, error) {
	if r == nil {
		return IndexMeta{}, fmt.Errorf("%w: nil registry", ErrInvalidIndex)
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ValidateIndexName(name); err != nil {
		return IndexMeta{}, err
	}
	if err := validateMinScore(opts.Match.MinScore); err != nil {
		return IndexMeta{}, err
	}
	idx, err := BuildIndexContext(ctx, corpus, opts)
	if err != nil {
		return IndexMeta{}, err
	}
	return r.registerContext(ctx, name, idx)
}

// LoadAndRegister loads and SHA-256-verifies a .rfz index from path outside the registry lock
// and atomically registers or hot-replaces name. If loading fails or limits are exceeded,
// any previously registered index under name remains untouched.
func (r *Registry) LoadAndRegister(name, path string) (IndexMeta, error) {
	if r == nil {
		return IndexMeta{}, fmt.Errorf("%w: nil registry", ErrInvalidIndex)
	}
	if err := ValidateIndexName(name); err != nil {
		return IndexMeta{}, err
	}
	idx, err := LoadIndex(path)
	if err != nil {
		return IndexMeta{}, err
	}
	return r.Register(name, idx)
}

// LoadDir scans dir (non-recursively) in sorted filename order and loads every non-hidden regular
// *.rfz file (including symlinks to regular files) using the filename without ".rfz" as the index name.
// Subdirectories (including symlinks to directories), hidden entries (starting with "."), and non-.rfz
// files are skipped. On Unix, files are opened once with O_NONBLOCK and verified via f.Stat() before
// passing the same descriptor to LoadIndexFile, preventing FIFO stalls and TOCTOU swaps.
// Returns metadata for all indexes loaded before completion (or before the first error).
func (r *Registry) LoadDir(dir string) ([]IndexMeta, error) {
	if r == nil {
		return nil, fmt.Errorf("%w: nil registry", ErrInvalidIndex)
	}
	if strings.TrimSpace(dir) == "" {
		return nil, fmt.Errorf("%w: empty directory path", ErrInvalidIndex)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	loaded := make([]IndexMeta, 0, len(entries))
	for _, ent := range entries {
		fname := ent.Name()
		if ent.IsDir() || strings.HasPrefix(fname, ".") || !strings.HasSuffix(fname, ".rfz") {
			continue
		}
		fullPath := filepath.Join(dir, fname)
		f, err := openRegularReadOnlyNoBlock(fullPath)
		if errors.Is(err, errSkipNonRegularDir) {
			continue
		}
		if err != nil {
			return loaded, fmt.Errorf("load dir %q: %w", fname, err)
		}
		name := strings.TrimSuffix(fname, ".rfz")
		if err := ValidateIndexName(name); err != nil {
			_ = f.Close()
			return loaded, fmt.Errorf("load dir %q: %w", fname, err)
		}
		idx, err := LoadIndexFile(f)
		_ = f.Close()
		if err != nil {
			return loaded, fmt.Errorf("load dir %q: %w", fname, err)
		}
		meta, err := r.Register(name, idx)
		if err != nil {
			return loaded, fmt.Errorf("load dir %q: %w", fname, err)
		}
		loaded = append(loaded, meta)
	}
	return loaded, nil
}

// Get returns the immutable Index and metadata registered under name.
func (r *Registry) Get(name string) (*Index, IndexMeta, bool) {
	if r == nil {
		return nil, IndexMeta{}, false
	}
	r.mu.RLock()
	ent, ok := r.entries[name]
	r.mu.RUnlock()
	if !ok {
		return nil, IndexMeta{}, false
	}
	return ent.idx, ent.meta, true
}

// Delete removes name from the registry and releases its accounted byte budget.
// In-flight readers holding a previously retrieved *Index continue unaffected.
func (r *Registry) Delete(name string) bool {
	if r == nil {
		return false
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	ent, ok := r.entries[name]
	if !ok {
		return false
	}
	delete(r.entries, name)
	r.totalBytes -= ent.bytes
	if r.totalBytes < 0 {
		r.totalBytes = 0
	}
	return true
}

// List returns metadata snapshots for all registered indexes sorted lexicographically by name.
func (r *Registry) List() []IndexMeta {
	if r == nil {
		return nil
	}
	r.mu.RLock()
	out := make([]IndexMeta, 0, len(r.entries))
	for _, ent := range r.entries {
		out = append(out, ent.meta)
	}
	r.mu.RUnlock()
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// Stats returns aggregate resource usage across all registered indexes.
func (r *Registry) Stats() RegistryStats {
	if r == nil {
		return RegistryStats{}
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	st := RegistryStats{
		Indexes:            len(r.entries),
		TotalBytes:         r.totalBytes,
		MaxIndexes:         r.opts.MaxIndexes,
		MaxTotalArenaBytes: r.opts.MaxTotalArenaBytes,
	}
	for _, ent := range r.entries {
		st.TotalDocs += int64(ent.meta.Docs)
		st.TotalArenaBytes += ent.meta.ArenaBytes
		st.TotalPostingBytes += ent.meta.PostingBytes
	}
	return st
}

// Close removes all entries from the registry.
func (r *Registry) Close() {
	if r == nil {
		return
	}
	r.mu.Lock()
	r.entries = make(map[string]registryEntry)
	r.totalBytes = 0
	r.mu.Unlock()
}

func (r *Registry) resolveSearchParams(name string, k int, opts *MatchOptions) (*Index, MatchOptions, error) {
	if r == nil {
		return nil, MatchOptions{}, ErrIndexNotFound
	}
	if err := ValidateIndexName(name); err != nil {
		return nil, MatchOptions{}, err
	}
	if k < 1 || k > r.opts.MaxTopK {
		return nil, MatchOptions{}, fmt.Errorf("%w: top_k=%d outside [1, %d]", ErrInputLimitExceeded, k, r.opts.MaxTopK)
	}
	idx, _, ok := r.Get(name)
	if !ok {
		return nil, MatchOptions{}, fmt.Errorf("%w: %q", ErrIndexNotFound, name)
	}
	evalOpts := idx.Options().Match
	if opts != nil {
		evalOpts = *opts
	}
	if err := validateMinScore(evalOpts.MinScore); err != nil {
		return nil, MatchOptions{}, err
	}
	return idx, evalOpts, nil
}

// Search runs a single context-aware Top-K query against the named index while enforcing
// Registry input limits (MaxQueryRunes, MaxTopK, finite MinScore).
func (r *Registry) Search(ctx context.Context, name, query string, k int, opts *MatchOptions) ([]MatchResult, error) {
	if r == nil {
		return nil, ErrIndexNotFound
	}
	if utf8.RuneCountInString(query) > r.opts.MaxQueryRunes {
		return nil, fmt.Errorf("%w: query exceeds %d runes", ErrInputLimitExceeded, r.opts.MaxQueryRunes)
	}
	idx, evalOpts, err := r.resolveSearchParams(name, k, opts)
	if err != nil {
		return nil, err
	}
	return idx.SearchContext(ctx, query, k, evalOpts)
}

// SearchBatch runs a context-aware parallel Top-K batch against the named index while enforcing
// Registry input limits (MaxBatchSize, MaxQueryRunes, MaxTopK, finite MinScore).
func (r *Registry) SearchBatch(ctx context.Context, name string, queries []string, k, workers int, opts *MatchOptions) ([][]MatchResult, error) {
	if r == nil {
		return nil, ErrIndexNotFound
	}
	if len(queries) > r.opts.MaxBatchSize {
		return nil, fmt.Errorf("%w: batch size %d exceeds max %d", ErrInputLimitExceeded, len(queries), r.opts.MaxBatchSize)
	}
	for i, q := range queries {
		if utf8.RuneCountInString(q) > r.opts.MaxQueryRunes {
			return nil, fmt.Errorf("%w: query[%d] exceeds %d runes", ErrInputLimitExceeded, i, r.opts.MaxQueryRunes)
		}
	}
	idx, evalOpts, err := r.resolveSearchParams(name, k, opts)
	if err != nil {
		return nil, err
	}
	return idx.SearchBatchContext(ctx, queries, k, workers, evalOpts)
}
