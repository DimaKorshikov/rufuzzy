package rufuzzy

import (
	"fmt"
	"math"
	"slices"
	"strings"
)

// maxIndexArenaBytes bounds flat arena sizes to signed 32-bit int max (2 GiB - 1) so
// offsets + lengths never overflow uint32 on 64-bit platforms or slice int lengths on 32-bit.
const maxIndexArenaBytes = math.MaxInt32

// docMeta stores fixed-size, pointer-free byte offsets (20 bytes per doc) into flat raw/norm
// arenas so the Go GC scans zero per-document pointers even on 200k+ corpora.
type docMeta struct {
	rawOff  uint32
	rawLen  uint32
	normOff uint32
	normLen uint32
	flags   uint32
}

const (
	docFlagHasCyr       uint32 = 1 << 0
	docFlagHasLat       uint32 = 1 << 1
	docFlagSingleWord   uint32 = 1 << 2
	docFlagHasPrepDlya  uint32 = 1 << 3
	docFlagHasDigit     uint32 = 1 << 4
	docFlagHasGuardHint uint32 = 1 << 5
)

func packDocFlags(hasCyr, hasLat, singleWord, hasPrepDlya, hasDigit, hasGuardHint bool, runeLen int) uint32 {
	var f uint32
	if hasCyr {
		f |= docFlagHasCyr
	}
	if hasLat {
		f |= docFlagHasLat
	}
	if singleWord {
		f |= docFlagSingleWord
	}
	if hasPrepDlya {
		f |= docFlagHasPrepDlya
	}
	if hasDigit {
		f |= docFlagHasDigit
	}
	if hasGuardHint {
		f |= docFlagHasGuardHint
	}
	if runeLen > 0xFFFF {
		runeLen = 0xFFFF
	}
	f |= uint32(runeLen) << 16
	return f
}

// postingEntry maps a 64-bit hashed feature key to a contiguous slice of sorted uint32 docIDs
// inside postingTable.postings. Strictly pointer-free for zero GC scan overhead.
type postingEntry struct {
	hash uint64
	off  uint32
	cnt  uint32
}

// postingTable is an immutable, pointer-free inverted index table stored as a sorted array
// of postingEntry headers plus one flat []uint32 postings array.
type postingTable struct {
	entries  []postingEntry
	postings []uint32
}

func (t *postingTable) lookup(h uint64) []uint32 {
	entries := t.entries
	lo, hi := 0, len(entries)
	for lo < hi {
		mid := int(uint(lo+hi) >> 1)
		if entries[mid].hash < h {
			lo = mid + 1
		} else {
			hi = mid
		}
	}
	if lo < len(entries) && entries[lo].hash == h {
		e := entries[lo]
		return t.postings[e.off : e.off+e.cnt]
	}
	return nil
}

func (t *postingTable) byteSize() int {
	return len(t.entries)*16 + len(t.postings)*4
}

func (t *postingTable) capByteSize64() int64 {
	return int64(cap(t.entries))*16 + int64(cap(t.postings))*4
}

// fnv64Tagged computes a 64-bit FNV-1a hash prefixed with a domain tag byte.
func fnv64Tagged(tag byte, s string) uint64 {
	const (
		offset64 uint64 = 14695981039346656037
		prime64  uint64 = 1099511628211
	)
	h := offset64
	h ^= uint64(tag)
	h *= prime64
	for i := 0; i < len(s); i++ {
		h ^= uint64(s[i])
		h *= prime64
	}
	return h
}

func fnv64TaggedBytes(tag byte, b []byte) uint64 {
	const (
		offset64 uint64 = 14695981039346656037
		prime64  uint64 = 1099511628211
	)
	h := offset64
	h ^= uint64(tag)
	h *= prime64
	for _, c := range b {
		h ^= uint64(c)
		h *= prime64
	}
	return h
}

type hashDoc struct {
	hash uint64
	doc  uint32
}

// buildPostingTablePartitioned constructs a flat, pointer-free postingTable using partitioned
// in-place sorting (4 partitions by top 2 hash bits on large corpora) so peak build RAM stays
// tightly bounded without allocating any Go maps.
func buildPostingTablePartitioned(nDocs int, maxDF int, emitDoc func(docID int, emit func(uint64))) (postingTable, error) {
	if nDocs == 0 {
		return postingTable{}, nil
	}
	parts := 1
	if nDocs >= 20000 {
		parts = 4
	}
	if parts == 1 {
		pairs := make([]hashDoc, 0, min(nDocs*8, 131072))
		for docID := 0; docID < nDocs; docID++ {
			uid := uint32(docID)
			emitDoc(docID, func(h uint64) {
				pairs = append(pairs, hashDoc{hash: h, doc: uid})
			})
		}
		return buildPostingTableFlat(pairs, maxDF)
	}

	var allEntries []postingEntry
	var allPostings []uint32
	var buf []hashDoc

	for p := uint64(0); p < uint64(parts); p++ {
		buf = buf[:0]
		for docID := 0; docID < nDocs; docID++ {
			uid := uint32(docID)
			emitDoc(docID, func(h uint64) {
				if (h >> 62) == p {
					buf = append(buf, hashDoc{hash: h, doc: uid})
				}
			})
		}
		if len(buf) == 0 {
			continue
		}
		sub, err := buildPostingTableFlat(buf, maxDF)
		if err != nil {
			return postingTable{}, err
		}
		if uint64(len(allEntries))+uint64(len(sub.entries)) > uint64(maxIndexArenaBytes/16) ||
			uint64(len(allPostings))+uint64(len(sub.postings)) > uint64(maxIndexArenaBytes/4) {
			return postingTable{}, fmt.Errorf("%w: posting table exceeds addressable index limit", ErrInvalidIndex)
		}
		baseOff := uint32(len(allPostings))
		for i := range sub.entries {
			e := sub.entries[i]
			e.off += baseOff
			allEntries = append(allEntries, e)
		}
		allPostings = append(allPostings, sub.postings...)
	}

	return postingTable{
		entries:  allEntries,
		postings: allPostings,
	}, nil
}

// buildPostingTableFlat constructs a flat, pointer-free postingTable from a slice of (hash, docID)
// pairs using in-place sorting without any large Go maps, keeping build peak RSS tightly bounded.
// Duplicate (hash, docID) pairs are deduplicated during packing, and features exceeding maxDF
// are pruned.
func buildPostingTableFlat(pairs []hashDoc, maxDF int) (postingTable, error) {
	if len(pairs) == 0 {
		return postingTable{}, nil
	}
	slices.SortFunc(pairs, func(a, b hashDoc) int {
		if a.hash < b.hash {
			return -1
		}
		if a.hash > b.hash {
			return 1
		}
		if a.doc < b.doc {
			return -1
		}
		if a.doc > b.doc {
			return 1
		}
		return 0
	})

	// Pass 1: count unique keys & total kept postings (after deduplication and maxDF pruning).
	nKeys := 0
	totalPostings := 0
	for i := 0; i < len(pairs); {
		h := pairs[i].hash
		j := i + 1
		uniq := 1
		prevDoc := pairs[i].doc
		for j < len(pairs) && pairs[j].hash == h {
			if pairs[j].doc != prevDoc {
				uniq++
				prevDoc = pairs[j].doc
			}
			j++
		}
		if maxDF <= 0 || uniq <= maxDF {
			nKeys++
			totalPostings += uniq
		}
		i = j
	}
	if nKeys == 0 {
		return postingTable{}, nil
	}
	if uint64(nKeys) > uint64(maxIndexArenaBytes/16) || uint64(totalPostings) > uint64(maxIndexArenaBytes/4) {
		return postingTable{}, fmt.Errorf("%w: posting table exceeds addressable index limit", ErrInvalidIndex)
	}

	entries := make([]postingEntry, 0, nKeys)
	postings := make([]uint32, 0, totalPostings)

	// Pass 2: pack sorted, deduplicated postings directly into flat slices.
	for i := 0; i < len(pairs); {
		h := pairs[i].hash
		j := i + 1
		uniq := 1
		prevDoc := pairs[i].doc
		for j < len(pairs) && pairs[j].hash == h {
			if pairs[j].doc != prevDoc {
				uniq++
				prevDoc = pairs[j].doc
			}
			j++
		}
		if maxDF <= 0 || uniq <= maxDF {
			off := uint32(len(postings))
			prevDoc = pairs[i].doc
			postings = append(postings, prevDoc)
			for k := i + 1; k < j; k++ {
				if pairs[k].doc != prevDoc {
					prevDoc = pairs[k].doc
					postings = append(postings, prevDoc)
				}
			}
			entries = append(entries, postingEntry{hash: h, off: off, cnt: uint32(uniq)})
		}
		i = j
	}

	return postingTable{
		entries:  entries,
		postings: postings,
	}, nil
}

const (
	tagNormTrigram byte = 1
	tagRuMetaFull  byte = 2
	tagRuMetaWord  byte = 3
	tagCrossFull   byte = 4
	tagCrossWord   byte = 5
	tagCrossGram   byte = 6
	tagCrossShort3 byte = 7
)

// emitNormTrigrams streams padded character 3-gram hashes for a normalized entity string.
func emitNormTrigrams(norm string, emit func(uint64)) {
	if norm == "" {
		return
	}
	var runeBuf [64]rune
	var gramBuf [16]byte
	for len(norm) > 0 {
		sp := strings.IndexByte(norm, ' ')
		var word string
		if sp < 0 {
			word = norm
			norm = ""
		} else {
			word = norm[:sp]
			norm = norm[sp+1:]
		}
		if word == "" {
			continue
		}
		rs := runeBuf[:0]
		rs = append(rs, ' ', ' ')
		for _, r := range word {
			rs = append(rs, r)
		}
		rs = append(rs, ' ')
		for i := 0; i+3 <= len(rs); i++ {
			b := gramBuf[:0]
			b = appendRuneUTF8(b, rs[i])
			b = appendRuneUTF8(b, rs[i+1])
			b = appendRuneUTF8(b, rs[i+2])
			emit(fnv64TaggedBytes(tagNormTrigram, b))
		}
	}
}

func appendRuneUTF8(dst []byte, r rune) []byte {
	var tmp [4]byte
	n := encodeRuneUTF8(tmp[:], r)
	return append(dst, tmp[:n]...)
}

func encodeRuneUTF8(p []byte, r rune) int {
	if r < 0x80 {
		p[0] = byte(r)
		return 1
	}
	if r < 0x800 {
		p[0] = 0xC0 | byte(r>>6)
		p[1] = 0x80 | byte(r&0x3F)
		return 2
	}
	if r < 0x10000 {
		p[0] = 0xE0 | byte(r>>12)
		p[1] = 0x80 | byte((r>>6)&0x3F)
		p[2] = 0x80 | byte(r&0x3F)
		return 3
	}
	p[0] = 0xF0 | byte(r>>18)
	p[1] = 0x80 | byte((r>>12)&0x3F)
	p[2] = 0x80 | byte((r>>6)&0x3F)
	p[3] = 0x80 | byte(r&0x3F)
	return 4
}

// emitRuMetaFeatures emits exact full and per-word Russian Metaphone key hashes.
func emitRuMetaFeatures(ruMeta string, emit func(uint64)) {
	if ruMeta == "" {
		return
	}
	emit(fnv64Tagged(tagRuMetaFull, ruMeta))
	if strings.IndexByte(ruMeta, ' ') < 0 {
		return
	}
	rest := ruMeta
	for len(rest) > 0 {
		sp := strings.IndexByte(rest, ' ')
		var w string
		if sp < 0 {
			w = rest
			rest = ""
		} else {
			w = rest[:sp]
			rest = rest[sp+1:]
		}
		if len(w) >= 2 {
			emit(fnv64Tagged(tagRuMetaWord, w))
		}
	}
}

// emitCrossKeyFeatures emits exact full (space-collapsed) and per-word cross-script key hashes.
// Multi-word names (3+ words) cap full-phrase variants to 2 while keeping per-word keys, saving
// millions of df=1 entries on large organization catalogs without hurting 1-2 word brand recall.
func emitCrossKeyFeatures(keys []string, maxFull int, emitFull func(uint64), emitWord func(uint64)) {
	if len(keys) == 0 {
		return
	}
	limit := len(keys)
	if maxFull > 0 && limit > maxFull {
		limit = maxFull
	}
	if strings.Count(keys[0], " ") >= 2 && limit > 2 {
		limit = 2
	}
	for ki := 0; ki < limit; ki++ {
		k := keys[ki]
		if k == "" {
			continue
		}
		if strings.IndexByte(k, ' ') < 0 {
			emitFull(fnv64Tagged(tagCrossFull, k))
		} else {
			collapsed := strings.ReplaceAll(k, " ", "")
			emitFull(fnv64Tagged(tagCrossFull, collapsed))
			if ki < 2 {
				rest := k
				for len(rest) > 0 {
					sp := strings.IndexByte(rest, ' ')
					var w string
					if sp < 0 {
						w = rest
						rest = ""
					} else {
						w = rest[:sp]
						rest = rest[sp+1:]
					}
					if len(w) >= 2 {
						emitWord(fnv64Tagged(tagCrossWord, w))
					}
				}
			}
		}
	}
}

// emitCrossGramFeatures emits compact phonetic 4-grams (for tokens >= 4 chars) and padded 3-grams
// (for short tokens <= 4 chars) from the top cross-script keys so cross-script queries with edits
// still reach exact reranking with bounded posting size.
func emitCrossGramFeatures(keys []string, maxKeys int, emit func(uint64)) {
	if len(keys) == 0 {
		return
	}
	limit := len(keys)
	if maxKeys > 0 && limit > maxKeys {
		limit = maxKeys
	}
	var gramBuf [16]byte
	var padStack [64]byte
	for ki := 0; ki < limit; ki++ {
		rest := keys[ki]
		for len(rest) > 0 {
			sp := strings.IndexByte(rest, ' ')
			var w string
			if sp < 0 {
				w = rest
				rest = ""
			} else {
				w = rest[:sp]
				rest = rest[sp+1:]
			}
			if len(w) < 2 {
				continue
			}
			if isASCIIString(w) {
				n := len(w)
				var b []byte
				if n+2 <= len(padStack) {
					b = padStack[:0]
				} else {
					b = make([]byte, 0, n+2)
				}
				b = append(b, '^')
				b = append(b, w...)
				b = append(b, '$')
				if n <= 4 {
					for i := 0; i+3 <= len(b); i++ {
						emit(fnv64TaggedBytes(tagCrossShort3, b[i:i+3]))
					}
				}
				if n >= 4 {
					for i := 0; i+4 <= len(b); i++ {
						emit(fnv64TaggedBytes(tagCrossGram, b[i:i+4]))
					}
				}
			} else {
				rs := []rune(w)
				if len(rs) >= 2 && ki == 0 {
					padded := make([]rune, 0, len(rs)+2)
					padded = append(padded, '^')
					padded = append(padded, rs...)
					padded = append(padded, '$')
					for i := 0; i+3 <= len(padded); i++ {
						b := gramBuf[:0]
						b = appendRuneUTF8(b, padded[i])
						b = appendRuneUTF8(b, padded[i+1])
						b = appendRuneUTF8(b, padded[i+2])
						emit(fnv64TaggedBytes(tagCrossShort3, b))
					}
				}
			}
		}
	}
}
