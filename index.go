package rufuzzy

import (
	"context"
	"fmt"
	"math"
	"runtime"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"unicode/utf8"
	"unsafe"
)

// IndexOptions configures the flat byte-arena inverted index used for fast Top-K retrieval.
type IndexOptions struct {
	// Match configures normalization, phonetic channels, guards, and default MinScore.
	Match MatchOptions
	// CandidateCap bounds how many top-voted candidates undergo exact ScorePrepared reranking.
	// Values <= 0 default to 48 (always expanded to at least k*4 when k is large, capped at index size).
	CandidateCap int
	// MaxPostingDF prunes overly frequent trigram/phonetic-gram posting lists during indexing
	// to bound memory and p99 latency. Values <= 0 default to 2048.
	MaxPostingDF int
	// DisableTrigrams disables the character 3-gram candidate channel.
	DisableTrigrams bool
	// DisablePhoneticIndex disables the Russian Metaphone candidate channel.
	DisablePhoneticIndex bool
	// DisableCrossScriptIndex disables the cross-script EN<->RU key and phonetic-gram channels.
	DisableCrossScriptIndex bool
}

// DefaultIndexOptions returns balanced index options for organizations, brands, and general entities.
func DefaultIndexOptions() IndexOptions {
	return IndexOptions{
		Match:        DefaultMatchOptions(),
		CandidateCap: 48,
	}
}

// ProductIndexOptions returns index options tuned for product titles, SKUs, and specifications.
func ProductIndexOptions() IndexOptions {
	return IndexOptions{
		Match:        ProductMatchOptions(),
		CandidateCap: 48,
	}
}

// IndexStats reports exact memory footprint and posting counts of a built or loaded Index.
type IndexStats struct {
	Docs          int `json:"docs"`
	ArenaBytes    int `json:"arena_bytes"`
	PostingBytes  int `json:"posting_bytes"`
	TrigramKeys   int `json:"trigram_keys"`
	PhoneticKeys  int `json:"phonetic_keys"`
	CrossKeyCount int `json:"cross_key_count"`
	CrossGramKeys int `json:"cross_gram_keys"`
	TotalPostings int `json:"total_postings"`
}

// Index is an immutable, pointer-free byte-arena inverted index supporting concurrent
// Top-K fuzzy + phonetic search without GC scan overhead.
type Index struct {
	opts IndexOptions
	docs []docMeta

	rawArena  []byte
	normArena []byte

	trigramIdx   postingTable
	ruMetaIdx    postingTable
	crossKeyIdx  postingTable
	crossGramIdx postingTable

	scratchPool sync.Pool

	fpOnce sync.Once
	fpHex  string
}

type scoredCand struct {
	id   uint32
	vote uint32
}

type searchScratch struct {
	votes   []uint16
	touched []uint32
	cands   []scoredCand
}

func (idx *Index) initScratchPool() {
	n := len(idx.docs)
	idx.scratchPool = sync.Pool{
		New: func() any {
			return &searchScratch{
				votes:   make([]uint16, n),
				touched: make([]uint32, 0, min(n, 2048)),
				cands:   make([]scoredCand, 0, 128),
			}
		},
	}
}

func effectiveMaxDF(configured int) int {
	if configured > 0 {
		return configured
	}
	return 2048
}

func effectiveCandidateCap(configured, k, nDocs int) int {
	if k > nDocs {
		k = nDocs
	}
	c := int64(configured)
	if c <= 0 {
		c = 48
	}
	if minCap := int64(k) * 4; minCap > c {
		c = minCap
	}
	if c > int64(nDocs) {
		c = int64(nDocs)
	}
	return int(c)
}

func hasAnyGuardHint(tokens []string) bool {
	for _, t := range tokens {
		if _, ok := modelModifiers[t]; ok {
			return true
		}
		if _, ok := cyrModelModifiers[t]; ok {
			return true
		}
		if t == "про" {
			return true
		}
		if len(t) == 1 && t[0] >= 'a' && t[0] <= 'z' {
			return true
		}
		if len(t) == 2 && t[0] >= 'a' && t[0] <= 'z' && t[1] >= 'a' && t[1] <= 'z' &&
			!isLatVowel(rune(t[0])) && !isLatVowel(rune(t[1])) {
			return true
		}
		if _, ok := productAudienceTokens[t]; ok {
			return true
		}
		if _, ok := distinctRoleTokens[t]; ok {
			return true
		}
		if _, ok := canonicalMeasurementUnits[t]; ok {
			return true
		}
		for _, entry := range orgRoleSuffixes {
			if len(t) > len(entry.suffix)+2 && strings.HasSuffix(t, entry.suffix) {
				return true
			}
		}
	}
	return false
}

// BuildIndex builds an immutable flat byte-arena inverted index for corpus.
func BuildIndex(corpus []string, opts IndexOptions) *Index {
	idx, err := buildIndex(context.Background(), corpus, opts)
	if err != nil {
		panic(err.Error())
	}
	return idx
}

// BuildIndexContext builds an immutable flat byte-arena inverted index for corpus while honoring
// context cancellation and returning an error instead of panicking on arena limit overflow.
func BuildIndexContext(ctx context.Context, corpus []string, opts IndexOptions) (*Index, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	return buildIndex(ctx, corpus, opts)
}

// maxHashDocPreallocCap bounds initial []hashDoc preallocation so large or sparse corpora
// never request an unaddressable slice capacity on 32-bit platforms before postings are emitted.
const maxHashDocPreallocCap = 1 << 20 // 1M entries (~12–16 MiB)

// maxHashDocEntriesForArch computes the maximum safe length of a temporary []hashDoc slice
// for a platform with maximum int value maxInt and element size elemBytes (keeping 2x headroom
// so append growth stays below makeslice cap limits). On 32-bit platforms this bounds the
// temporary buffer to ~1 GiB; on 64-bit platforms it avoids rejecting valid corpora whose
// deduplicated/pruned posting tables fit within the canonical 32-bit index format limits.
func maxHashDocEntriesForArch(maxInt, elemBytes uint64) uint64 {
	if elemBytes == 0 || maxInt < elemBytes*2 {
		return 0
	}
	return maxInt / (elemBytes * 2)
}

var maxHashDocTotalEntries = maxHashDocEntriesForArch(uint64(math.MaxInt), uint64(unsafe.Sizeof(hashDoc{})))

func safeHashDocHintCap(docCount, estPerDoc int) int {
	if docCount <= 0 || estPerDoc <= 0 {
		return 0
	}
	est := uint64(docCount) * uint64(estPerDoc)
	if est > maxHashDocPreallocCap {
		return maxHashDocPreallocCap
	}
	return int(est)
}

func buildIndex(ctx context.Context, corpus []string, opts IndexOptions) (*Index, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	opts.Match.Weights = sanitizeWeightOptions(opts.Match.Weights)
	if math.IsNaN(opts.Match.MinScore) || math.IsInf(opts.Match.MinScore, 0) {
		opts.Match.MinScore = 0
	}
	if opts.CandidateCap < 0 {
		opts.CandidateCap = 0
	}
	if opts.MaxPostingDF < 0 {
		opts.MaxPostingDF = 0
	}
	n := len(corpus)
	if uint64(n) > uint64(maxIndexArenaBytes/20) {
		return nil, fmt.Errorf("%w: corpus size exceeds addressable index document limit", ErrInvalidIndex)
	}
	idx := &Index{
		opts: opts,
		docs: make([]docMeta, n),
	}
	if n == 0 {
		idx.initScratchPool()
		return idx, nil
	}

	var rawBytesEst uint64
	for i, s := range corpus {
		if i&4095 == 0 {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
		}
		if uint64(len(s)) > uint64(maxIndexArenaBytes)-rawBytesEst {
			return nil, fmt.Errorf("%w: corpus raw text exceeds 2 GiB addressable index arena limit", ErrInvalidIndex)
		}
		rawBytesEst += uint64(len(s))
	}
	idx.rawArena = make([]byte, 0, int(rawBytesEst))
	idx.normArena = make([]byte, 0, int(rawBytesEst))

	// Pass 1: populate compact pointer-free rawArena, normArena, and 20-byte docMeta headers.
	nonEmptyDocs := 0
	for i, raw := range corpus {
		if i&1023 == 0 {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
		}
		rawOff := uint32(len(idx.rawArena))
		idx.rawArena = append(idx.rawArena, raw...)

		tokens := tokenizeAndCompactModelCodes(raw, opts.Match.Normalize)
		norm := strings.Join(tokens, " ")
		if len(norm) > 0 {
			nonEmptyDocs++
		}
		if uint64(len(norm)) > uint64(maxIndexArenaBytes)-uint64(len(idx.normArena)) {
			return nil, fmt.Errorf("%w: normalized corpus text exceeds 2 GiB addressable index arena limit", ErrInvalidIndex)
		}

		normOff := uint32(len(idx.normArena))
		idx.normArena = append(idx.normArena, norm...)

		hasCyr := HasCyrillic(norm)
		hasLat := HasLatin(norm)
		singleWord := len(tokens) == 1
		hasPrepDlya := containsToken(tokens, "для")
		hasDigit := tokenHasDigit(raw)
		hasGuard := hasPrepDlya || hasAnyGuardHint(tokens) || strings.IndexByte(raw, '(') >= 0
		runeLen := utf8.RuneCountInString(norm)

		idx.docs[i] = docMeta{
			rawOff:  rawOff,
			rawLen:  uint32(len(raw)),
			normOff: normOff,
			normLen: uint32(len(norm)),
			flags:   packDocFlags(hasCyr, hasLat, singleWord, hasPrepDlya, hasDigit, hasGuard, runeLen),
		}
	}

	if err := ctx.Err(); err != nil {
		return nil, err
	}

	// Shrink normArena when normalization heavily reduced size (e.g. whitespace-only inputs)
	// so retained heap capacity stays close to live bytes.
	if cap(idx.normArena) > len(idx.normArena)+4096 {
		if len(idx.normArena) == 0 {
			idx.normArena = nil
		} else {
			compact := make([]byte, len(idx.normArena))
			copy(compact, idx.normArena)
			idx.normArena = compact
		}
	}

	maxDF := effectiveMaxDF(opts.MaxPostingDF)

	// Build each inverted table in parallel chunks (1 feature pass per doc) to keep both
	// build latency (< 2s on 200k) and peak RAM tightly bounded.
	workers := min(runtime.GOMAXPROCS(0), 8)
	if workers < 1 {
		workers = 1
	}
	if n < 2048 {
		workers = 1
	}

	collectParallel := func(estPerDoc int, emitDoc func(docID int, emit func(uint64))) ([]hashDoc, error) {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if nonEmptyDocs == 0 {
			return nil, nil
		}
		if workers == 1 {
			pairs := make([]hashDoc, 0, safeHashDocHintCap(nonEmptyDocs, estPerDoc))
			overflow := false
			for docID := 0; docID < n; docID++ {
				if docID&1023 == 0 {
					if err := ctx.Err(); err != nil {
						return nil, err
					}
				}
				uid := uint32(docID)
				emitDoc(docID, func(h uint64) {
					if overflow {
						return
					}
					if uint64(len(pairs)) >= maxHashDocTotalEntries {
						overflow = true
						return
					}
					pairs = append(pairs, hashDoc{hash: h, doc: uid})
				})
				if overflow {
					return nil, fmt.Errorf("%w: posting count exceeds addressable index limit", ErrInvalidIndex)
				}
			}
			return pairs, nil
		}
		parts := make([][]hashDoc, workers)
		chunk := (n + workers - 1) / workers
		var (
			wg       sync.WaitGroup
			overflow atomic.Bool
		)
		for w := 0; w < workers; w++ {
			lo := w * chunk
			if lo >= n {
				break
			}
			hi := min(n, lo+chunk)
			wg.Add(1)
			go func(wi, start, end int) {
				defer wg.Done()
				hintDocs := min(end-start, nonEmptyDocs)
				local := make([]hashDoc, 0, safeHashDocHintCap(hintDocs, estPerDoc))
				for docID := start; docID < end; docID++ {
					if (docID-start)&1023 == 0 && (ctx.Err() != nil || overflow.Load()) {
						return
					}
					uid := uint32(docID)
					emitDoc(docID, func(h uint64) {
						if overflow.Load() {
							return
						}
						if uint64(len(local)) >= maxHashDocTotalEntries {
							overflow.Store(true)
							return
						}
						local = append(local, hashDoc{hash: h, doc: uid})
					})
					if overflow.Load() {
						return
					}
				}
				parts[wi] = local
			}(w, lo, hi)
		}
		wg.Wait()
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if overflow.Load() {
			return nil, fmt.Errorf("%w: posting count exceeds addressable index limit", ErrInvalidIndex)
		}
		var total uint64
		for _, p := range parts {
			if uint64(len(p)) > maxHashDocTotalEntries-total {
				return nil, fmt.Errorf("%w: posting count exceeds addressable index limit", ErrInvalidIndex)
			}
			total += uint64(len(p))
		}
		merged := make([]hashDoc, 0, int(total))
		for i, p := range parts {
			merged = append(merged, p...)
			parts[i] = nil
		}
		return merged, nil
	}

	if !opts.DisableTrigrams {
		pairs, err := collectParallel(12, func(docID int, emit func(uint64)) {
			d := idx.docs[docID]
			if d.normLen == 0 {
				return
			}
			norm := string(idx.normArena[d.normOff : d.normOff+d.normLen])
			emitNormTrigrams(norm, emit)
		})
		if err != nil {
			return nil, err
		}
		idx.trigramIdx, err = buildPostingTableFlat(pairs, maxDF)
		pairs = nil
		if err != nil {
			return nil, err
		}
	}

	if !opts.DisablePhoneticIndex && opts.Match.EnablePhonetic {
		pairs, err := collectParallel(2, func(docID int, emit func(uint64)) {
			d := idx.docs[docID]
			if d.normLen == 0 || d.flags&docFlagHasCyr == 0 {
				return
			}
			norm := string(idx.normArena[d.normOff : d.normOff+d.normLen])
			emitRuMetaFeatures(RuMetaphone(norm), emit)
		})
		if err != nil {
			return nil, err
		}
		idx.ruMetaIdx, err = buildPostingTableFlat(pairs, maxDF)
		pairs = nil
		if err != nil {
			return nil, err
		}
	}

	if !opts.DisableCrossScriptIndex && opts.Match.EnableCrossScript {
		// Build crossKeyIdx and crossGramIdx sequentially so only one temporary []hashDoc
		// buffer exists at a time, cutting peak build RSS significantly.
		ckPairs, err := collectParallel(3, func(docID int, emit func(uint64)) {
			d := idx.docs[docID]
			if d.normLen == 0 {
				return
			}
			raw := string(idx.rawArena[d.rawOff : d.rawOff+d.rawLen])
			ck := CrossScriptKeysWithOptions(raw, opts.Match.Normalize)
			emitCrossKeyFeatures(ck, 8, emit, emit)
		})
		if err != nil {
			return nil, err
		}
		idx.crossKeyIdx, err = buildPostingTableFlat(ckPairs, maxDF)
		ckPairs = nil
		if err != nil {
			return nil, err
		}

		cgPairs, err := collectParallel(8, func(docID int, emit func(uint64)) {
			d := idx.docs[docID]
			if d.normLen == 0 {
				return
			}
			raw := string(idx.rawArena[d.rawOff : d.rawOff+d.rawLen])
			ck := CrossScriptKeysWithOptions(raw, opts.Match.Normalize)
			emitCrossGramFeatures(ck, 2, emit)
		})
		if err != nil {
			return nil, err
		}
		idx.crossGramIdx, err = buildPostingTableFlat(cgPairs, maxDF)
		cgPairs = nil
		if err != nil {
			return nil, err
		}
	}

	if err := ctx.Err(); err != nil {
		return nil, err
	}

	idx.initScratchPool()
	return idx, nil
}

// Len returns the number of indexed entities.
func (idx *Index) Len() int {
	if idx == nil {
		return 0
	}
	return len(idx.docs)
}

// Options returns a copy of the IndexOptions used to construct this index.
func (idx *Index) Options() IndexOptions {
	if idx == nil {
		return IndexOptions{}
	}
	return idx.opts
}

// Text returns the original text of entity i, or "" if i is out of range.
func (idx *Index) Text(i int) string {
	if idx == nil || i < 0 || i >= len(idx.docs) {
		return ""
	}
	d := idx.docs[i]
	return string(idx.rawArena[d.rawOff : d.rawOff+d.rawLen])
}

// Stats returns exact arena and posting-table memory statistics for the index.
func (idx *Index) Stats() IndexStats {
	if idx == nil {
		return IndexStats{}
	}
	arenaBytes := len(idx.docs)*20 + len(idx.rawArena) + len(idx.normArena)
	postingBytes := idx.trigramIdx.byteSize() + idx.ruMetaIdx.byteSize() + idx.crossKeyIdx.byteSize() + idx.crossGramIdx.byteSize()
	totalPostings := len(idx.trigramIdx.postings) + len(idx.ruMetaIdx.postings) + len(idx.crossKeyIdx.postings) + len(idx.crossGramIdx.postings)
	return IndexStats{
		Docs:          len(idx.docs),
		ArenaBytes:    arenaBytes,
		PostingBytes:  postingBytes,
		TrigramKeys:   len(idx.trigramIdx.entries),
		PhoneticKeys:  len(idx.ruMetaIdx.entries),
		CrossKeyCount: len(idx.crossKeyIdx.entries),
		CrossGramKeys: len(idx.crossGramIdx.entries),
		TotalPostings: totalPostings,
	}
}

// retainedBytes64 computes the actual backing-array capacity retained by the index
// strictly in int64 arithmetic (safe on 32-bit platforms and for Registry memory budgets).
func (idx *Index) retainedBytes64() (arenaCap int64, postingCap int64) {
	if idx == nil {
		return 0, 0
	}
	arenaCap = int64(cap(idx.docs))*20 + int64(cap(idx.rawArena)) + int64(cap(idx.normArena))
	postingCap = idx.trigramIdx.capByteSize64() +
		idx.ruMetaIdx.capByteSize64() +
		idx.crossKeyIdx.capByteSize64() +
		idx.crossGramIdx.capByteSize64()
	return arenaCap, postingCap
}

// prepareDocFromArena reconstructs a lightweight Prepared value directly from the immutable
// raw/norm byte arenas for exact ScorePrepared reranking on the finalist set.
func (idx *Index) prepareDocFromArena(docID int, pq Prepared, evalOpts MatchOptions) Prepared {
	d := idx.docs[docID]
	raw := string(idx.rawArena[d.rawOff : d.rawOff+d.rawLen])
	if evalOpts.Normalize != idx.opts.Match.Normalize {
		return Prepare(raw, evalOpts)
	}

	norm := string(idx.normArena[d.normOff : d.normOff+d.normLen])
	p := Prepared{
		Raw:         raw,
		Norm:        norm,
		HasCyr:      d.flags&docFlagHasCyr != 0,
		HasLat:      d.flags&docFlagHasLat != 0,
		SingleWord:  d.flags&docFlagSingleWord != 0,
		HasPrepDlya: d.flags&docFlagHasPrepDlya != 0,
		RuneLen:     int(d.flags >> 16),
		prepared:    true,
		prepOpts:    evalOpts,
	}
	if norm == "" {
		return p
	}
	// Exact normalized match fast path: since norm == pq.Norm under the same NormalizeOptions,
	// phonetic and cross-script presence matches pq directly without recomputing keys.
	if norm == pq.Norm {
		if evalOpts.EnablePhonetic && p.HasCyr && !p.HasLat && !pq.HasLat {
			p.RuMeta = pq.RuMeta
		}
		if evalOpts.EnableCrossScript {
			p.CrossKeys = pq.CrossKeys
		}
		return p
	}

	crossPair := (pq.HasCyr && !pq.HasLat && p.HasLat && !p.HasCyr) ||
		(p.HasCyr && !p.HasLat && pq.HasLat && !pq.HasCyr) ||
		(pq.HasCyr && p.HasLat && (!pq.HasLat || !p.HasCyr)) ||
		(p.HasCyr && pq.HasLat && (!p.HasLat || !pq.HasCyr))

	if evalOpts.EnableCrossScript {
		// Use the fast Cyrillic primary-key shortcut only when raw has no Latin/diacritic letters
		// and no digits (so stripped Latin legal forms with diacritics such as "Sàrl" or
		// compacted codes always take the exact same CrossScriptKeysWithOptions path as Prepare).
		if !crossPair && p.HasCyr && !p.HasLat && d.flags&docFlagHasDigit == 0 && !HasLatin(raw) {
			if k0 := crossCyrillicPrimary(norm); k0 != "" {
				p.CrossKeys = []string{k0}
			}
		} else {
			p.CrossKeys = CrossScriptKeysWithOptions(raw, evalOpts.Normalize)
		}
	}

	if crossPair && evalOpts.EnableCrossScript {
		if evalOpts.GuardShortEntities && p.SingleWord && len(norm) > 0 {
			r1, s1 := utf8.DecodeRuneInString(norm)
			p.FirstRune = r1
			if s1 < len(norm) {
				p.SecondRune, _ = utf8.DecodeRuneInString(norm[s1:])
			}
		}
		if evalOpts.GuardNumbers && (!p.SingleWord || d.flags&(docFlagHasDigit|docFlagHasGuardHint) != 0) {
			p.Tokens = splitSpacesFast(norm)
			if d.flags&docFlagHasDigit != 0 {
				p.NumTokens = extractNumericTokensForGuard(raw)
				p.UnitTokens = extractQuantityUnits(p.Tokens)
			}
			if d.flags&docFlagHasGuardHint != 0 {
				if len(p.UnitTokens) == 0 {
					p.UnitTokens = extractQuantityUnits(p.Tokens)
				}
				p.ModTokens = extractModifiers(p.Tokens)
				p.RoleTokens = extractRoles(p.Tokens)
			}
		}
		return p
	}

	p.Tokens = splitSpacesFast(norm)
	if !p.SingleWord {
		if tokensAlreadySorted(p.Tokens) {
			p.SortedNorm = norm
		} else {
			sorted := make([]string, len(p.Tokens))
			copy(sorted, p.Tokens)
			sort.Strings(sorted)
			p.SortedNorm = strings.Join(sorted, " ")
		}
	} else {
		p.SortedNorm = norm
	}

	if p.SingleWord && p.RuneLen <= 8 {
		rs := []rune(norm)
		if len(rs) > 0 {
			p.FirstRune = rs[0]
		}
		if len(rs) > 1 {
			p.SecondRune = rs[1]
		}
		p.PhonCons = extractPhoneticConsonants(rs)
	}
	if evalOpts.EnablePhonetic && p.HasCyr && !p.HasLat && !pq.HasLat {
		p.RuMeta = RuMetaphone(norm)
	}
	// Leave p.Trigrams nil so ScorePrepared uses zero-alloc trigramMapAgainstNorm.

	if evalOpts.GuardNumbers && (d.flags&(docFlagHasDigit|docFlagHasGuardHint) != 0) {
		if d.flags&docFlagHasDigit != 0 {
			p.NumTokens = extractNumericTokensForGuard(raw)
			p.UnitTokens = extractQuantityUnits(p.Tokens)
		}
		if d.flags&docFlagHasGuardHint != 0 {
			if len(p.UnitTokens) == 0 {
				p.UnitTokens = extractQuantityUnits(p.Tokens)
			}
			p.ModTokens = extractModifiers(p.Tokens)
			p.RoleTokens = extractRoles(p.Tokens)
		}
	}
	return p
}

func splitSpacesFast(s string) []string {
	if s == "" {
		return nil
	}
	n := 1 + strings.Count(s, " ")
	out := make([]string, 0, n)
	for {
		sp := strings.IndexByte(s, ' ')
		if sp < 0 {
			out = append(out, s)
			return out
		}
		out = append(out, s[:sp])
		s = s[sp+1:]
	}
}

func tokensAlreadySorted(toks []string) bool {
	for i := 1; i < len(toks); i++ {
		if toks[i] < toks[i-1] {
			return false
		}
	}
	return true
}

func dfWeight(df int, base uint16) uint16 {
	switch {
	case df <= 32:
		return base * 3
	case df <= 256:
		return base * 2
	case df <= 1024:
		return base + base/2
	default:
		return base
	}
}

func addVotes(sc *searchScratch, postings []uint32, w uint16) {
	if len(postings) == 0 || w == 0 {
		return
	}
	votes := sc.votes
	for _, id := range postings {
		prev := votes[id]
		if prev == 0 {
			sc.touched = append(sc.touched, id)
		}
		nv := uint32(prev) + uint32(w)
		if nv > 0xFFFF {
			nv = 0xFFFF
		}
		votes[id] = uint16(nv)
	}
}

type weightedPosting struct {
	list []uint32
	w    uint16
}

// scanRarestFirst sorts posting slices by ascending document frequency (rarest first) and
// accumulates votes within workBudget posting reads (always scanning at least minLists rarest
// lists) to keep p99 latency tightly bounded on long multi-word queries.
func scanRarestFirst(sc *searchScratch, lists []weightedPosting, minLists int, workBudget int) {
	if len(lists) == 0 {
		return
	}
	// Insertion sort on small slice (typically 5..40 entries).
	for i := 1; i < len(lists); i++ {
		cur := lists[i]
		j := i - 1
		for j >= 0 && len(lists[j].list) > len(cur.list) {
			lists[j+1] = lists[j]
			j--
		}
		lists[j+1] = cur
	}
	scanned := 0
	for i, wp := range lists {
		if i >= minLists && scanned+len(wp.list) > workBudget {
			break
		}
		addVotes(sc, wp.list, wp.w)
		scanned += len(wp.list)
	}
}

// Search retrieves up to k highest-scoring entities using the index's configured MatchOptions.
// Ties are broken deterministically by ascending document index. Safe for concurrent calls.
func (idx *Index) Search(query string, k int) []MatchResult {
	if idx == nil {
		return nil
	}
	return idx.SearchWithOptions(query, k, idx.opts.Match)
}

// SearchWithOptions retrieves up to k highest-scoring entities using evalOpts for final scoring
// (for example, overriding MinScore or toggling guards per request without rebuilding the index).
// Safe for concurrent calls.
func (idx *Index) SearchWithOptions(query string, k int, evalOpts MatchOptions) []MatchResult {
	res, _ := idx.searchInternal(nil, query, k, evalOpts)
	return res
}

// SearchContext behaves like SearchWithOptions, honoring ctx cancellation/deadlines so HTTP API
// handlers can abort long-running searches cleanly without leaking scratch buffers.
func (idx *Index) SearchContext(ctx context.Context, query string, k int, evalOpts MatchOptions) ([]MatchResult, error) {
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
	}
	return idx.searchInternal(ctx, query, k, evalOpts)
}

func (idx *Index) searchInternal(ctx context.Context, query string, k int, evalOpts MatchOptions) ([]MatchResult, error) {
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
	}
	if idx == nil || k <= 0 || len(idx.docs) == 0 {
		return nil, nil
	}
	if k > len(idx.docs) {
		k = len(idx.docs)
	}
	evalOpts.Weights = sanitizeWeightOptions(evalOpts.Weights)
	pq := Prepare(query, evalOpts)
	if pq.Norm == "" {
		return nil, nil
	}

	qIdx := pq
	if evalOpts.Normalize != idx.opts.Match.Normalize {
		qIdx = Prepare(query, idx.opts.Match)
	}

	sc := idx.scratchPool.Get().(*searchScratch)
	defer func() {
		votes := sc.votes
		for _, id := range sc.touched {
			votes[id] = 0
		}
		sc.touched = sc.touched[:0]
		sc.cands = sc.cands[:0]
		idx.scratchPool.Put(sc)
	}()

	var seenBuf [128]uint64
	seen := seenBuf[:0]
	addUnique := func(h uint64) bool {
		for _, x := range seen {
			if x == h {
				return false
			}
		}
		seen = append(seen, h)
		return true
	}

	var listBuf [64]weightedPosting

	// Channel 1: normalized character 3-grams (rarest-first with work budget).
	if len(idx.trigramIdx.entries) > 0 && qIdx.Norm != "" {
		lists := listBuf[:0]
		emitNormTrigrams(qIdx.Norm, func(h uint64) {
			if !addUnique(h) {
				return
			}
			if postings := idx.trigramIdx.lookup(h); len(postings) > 0 {
				lists = append(lists, weightedPosting{list: postings, w: dfWeight(len(postings), 4)})
			}
		})
		scanRarestFirst(sc, lists, 6, 3000)
	}
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
	}

	// Channel 2: Russian Metaphone full & per-word exact keys.
	if len(idx.ruMetaIdx.entries) > 0 && qIdx.RuMeta != "" {
		seen = seen[:0]
		addVotes(sc, idx.ruMetaIdx.lookup(fnv64Tagged(tagRuMetaFull, qIdx.RuMeta)), 48)
		if strings.IndexByte(qIdx.RuMeta, ' ') >= 0 {
			lists := listBuf[:0]
			for _, w := range strings.Fields(qIdx.RuMeta) {
				if len(w) < 2 {
					continue
				}
				h := fnv64Tagged(tagRuMetaWord, w)
				if !addUnique(h) {
					continue
				}
				if postings := idx.ruMetaIdx.lookup(h); len(postings) > 0 {
					lists = append(lists, weightedPosting{list: postings, w: dfWeight(len(postings), 12)})
				}
			}
			scanRarestFirst(sc, lists, 4, 2000)
		}
	}
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
	}

	// Channel 3: exact full & per-word cross-script phonetic keys.
	if len(idx.crossKeyIdx.entries) > 0 && len(qIdx.CrossKeys) > 0 {
		seen = seen[:0]
		wordLists := listBuf[:0]
		emitCrossKeyFeatures(
			qIdx.CrossKeys,
			8,
			func(h uint64) {
				if !addUnique(h) {
					return
				}
				if postings := idx.crossKeyIdx.lookup(h); len(postings) > 0 {
					addVotes(sc, postings, 64)
				}
			},
			func(h uint64) {
				if !addUnique(h) {
					return
				}
				if postings := idx.crossKeyIdx.lookup(h); len(postings) > 0 {
					wordLists = append(wordLists, weightedPosting{list: postings, w: dfWeight(len(postings), 14)})
				}
			},
		)
		scanRarestFirst(sc, wordLists, 4, 2000)
	}
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
	}

	// Channel 4: cross-script phonetic 3/4-grams (rarest-first with work budget).
	if len(idx.crossGramIdx.entries) > 0 && len(qIdx.CrossKeys) > 0 {
		seen = seen[:0]
		lists := listBuf[:0]
		emitCrossGramFeatures(qIdx.CrossKeys, 2, func(h uint64) {
			if !addUnique(h) {
				return
			}
			if postings := idx.crossGramIdx.lookup(h); len(postings) > 0 {
				lists = append(lists, weightedPosting{list: postings, w: dfWeight(len(postings), 3)})
			}
		})
		scanRarestFirst(sc, lists, 5, 2500)
	}

	if len(sc.touched) == 0 {
		return nil, nil
	}

	capN := effectiveCandidateCap(idx.opts.CandidateCap, k, len(idx.docs))
	cands := sc.cands[:0]
	votes := sc.votes
	if len(sc.touched) <= capN {
		for _, id := range sc.touched {
			cands = append(cands, scoredCand{id: id, vote: uint32(votes[id])})
		}
	} else {
		for _, id := range sc.touched {
			c := scoredCand{id: id, vote: uint32(votes[id])}
			if len(cands) < capN {
				cands = append(cands, c)
				candHeapUp(cands, len(cands)-1)
			} else if candBetter(c, cands[0]) {
				cands[0] = c
				candHeapDown(cands, 0)
			}
		}
	}
	sc.cands = cands

	results := make([]MatchResult, 0, min(len(cands), k))
	for i, c := range cands {
		if ctx != nil && i&7 == 0 {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
		}
		docID := int(c.id)
		pd := idx.prepareDocFromArena(docID, pq, evalOpts)
		sr := ScorePrepared(pq, pd, evalOpts)
		if sr.Score >= evalOpts.MinScore && sr.Score > 0 {
			results = append(results, MatchResult{
				Index:     docID,
				Text:      pd.Raw,
				Score:     sr.Score,
				Breakdown: sr.Breakdown,
			})
		}
	}

	sort.Slice(results, func(i, j int) bool {
		if results[i].Score != results[j].Score {
			return results[i].Score > results[j].Score
		}
		return results[i].Index < results[j].Index
	})
	if len(results) > k {
		results = results[:k]
	}
	return results, nil
}

func candBetter(a, b scoredCand) bool {
	if a.vote != b.vote {
		return a.vote > b.vote
	}
	return a.id < b.id
}

func candHeapUp(h []scoredCand, i int) {
	for i > 0 {
		p := (i - 1) / 2
		if !candBetter(h[p], h[i]) {
			break
		}
		h[p], h[i] = h[i], h[p]
		i = p
	}
}

func candHeapDown(h []scoredCand, i int) {
	n := len(h)
	for {
		l := 2*i + 1
		if l >= n {
			break
		}
		worst := l
		if r := l + 1; r < n && candBetter(h[worst], h[r]) {
			worst = r
		}
		if !candBetter(h[i], h[worst]) {
			break
		}
		h[i], h[worst] = h[worst], h[i]
		i = worst
	}
}

// SearchBatch executes Search across queries in parallel using up to workers goroutines
// while preserving the exact input query order. If workers <= 0, runtime.GOMAXPROCS(0) is used.
func (idx *Index) SearchBatch(queries []string, k int, workers int) [][]MatchResult {
	if idx == nil {
		if len(queries) == 0 {
			return nil
		}
		return make([][]MatchResult, len(queries))
	}
	res, _ := idx.SearchBatchContext(context.Background(), queries, k, workers, idx.opts.Match)
	return res
}

// SearchBatchContext executes SearchContext across queries in parallel using up to workers
// goroutines while preserving input order and aborting promptly when ctx is canceled or times out.
func (idx *Index) SearchBatchContext(ctx context.Context, queries []string, k, workers int, evalOpts MatchOptions) ([][]MatchResult, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	n := len(queries)
	if n == 0 {
		return nil, nil
	}
	out := make([][]MatchResult, n)
	if idx == nil || k <= 0 || len(idx.docs) == 0 {
		return out, nil
	}
	if workers <= 0 {
		workers = runtime.GOMAXPROCS(0)
	}
	if workers < 1 {
		workers = 1
	}
	if workers > n {
		workers = n
	}
	if workers == 1 {
		for i, q := range queries {
			hits, err := idx.searchInternal(ctx, q, k, evalOpts)
			if err != nil {
				return nil, err
			}
			out[i] = hits
		}
		return out, nil
	}

	var wg sync.WaitGroup
	var errOnce sync.Once
	var firstErr error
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
				if err := ctx.Err(); err != nil {
					errOnce.Do(func() { firstErr = err })
					return
				}
				hits, err := idx.searchInternal(ctx, queries[i], k, evalOpts)
				if err != nil {
					errOnce.Do(func() { firstErr = err })
					return
				}
				out[i] = hits
			}
		}(lo, hi)
	}
	wg.Wait()
	if firstErr != nil {
		return nil, firstErr
	}
	return out, nil
}
