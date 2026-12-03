package rufuzzy

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"path/filepath"
	"runtime"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"unsafe"
)

func TestCrossCyrillicPrimaryMatchesCrossScriptKeys(t *testing.T) {
	samples := []string{
		"ООО «ТехноМир»",
		"Казахстанская фондовая биржа",
		"Сбербанк",
		"Пятёрочка",
		"Яндекс Такси",
		"Грюндфос 200",
		"Подшипник",
		"Аэрофлот",
		"Ксяоми",
		"Омск",
		"Московский государственный университет",
		"Децкий мир 14",
	}
	opts := EntityNormalizeOptions()
	for _, s := range samples {
		norm := NormalizeEntity(s, opts)
		wantKeys := CrossScriptKeysWithOptions(s, opts)
		want := ""
		if len(wantKeys) > 0 {
			want = wantKeys[0]
		}
		got := crossCyrillicPrimary(norm)
		if got != want {
			t.Errorf("crossCyrillicPrimary(%q) = %q, want %q (from %q)", norm, got, want, s)
		}
	}
}

func TestIndexSearchMatchesBruteForceAndGuards(t *testing.T) {
	corpus := []string{
		"Xiaomi",
		"Grundfos",
		"Kärcher",
		"Bosch",
		"Boss",
		"Leroy Merlin",
		"Kazakhstan Stock Exchange",
		"ООО «ТехноМир»",
		"ПАО Сбербанк",
		"iPhone 14",
		"iPhone 15",
		"iPhone SE",
		"iPhone",
		"Омск",
		"Томск",
		"Дайсон",
		"Tyson",
		"Dyson",
		"5 kg",
		"5",
		"ПК Альфа",
		"Альфа",
		"Подшипник",
		"Молоко",
		"Siemens AG",
		"Bosch GmbH & Co. KG",
		"Alpha",
		"Alpha", // duplicate entry for deterministic tie-breaking
	}

	opts := DefaultIndexOptions()
	idx := BuildIndex(corpus, opts)
	if idx.Len() != len(corpus) {
		t.Fatalf("idx.Len() = %d, want %d", idx.Len(), len(corpus))
	}
	if idx.Text(0) != "Xiaomi" || idx.Text(-1) != "" || idx.Text(len(corpus)) != "" {
		t.Fatalf("unexpected idx.Text bounds behavior")
	}
	st := idx.Stats()
	if st.Docs != len(corpus) || st.ArenaBytes <= 0 || st.PostingBytes <= 0 || st.TotalPostings <= 0 {
		t.Fatalf("unexpected IndexStats: %+v", st)
	}

	queries := []string{
		"ксяоми",
		"грюндфос",
		"керхер",
		"леруа мерлен",
		"Казахстанская фондовая биржа",
		"Техномир ГК",
		"збербанк",
		"пачипник",
		"малако",
		"iPhone 14",
		"iPhone SE",
		"Омск",
		"Дайсон",
		"Siemens",
		"Alpha",
	}

	for _, q := range queries {
		got := idx.Search(q, 5)
		want := MatchTopK(q, corpus, 5, opts.Match)
		if len(got) == 0 || len(want) == 0 {
			t.Fatalf("query %q returned empty: got=%d want=%d", q, len(got), len(want))
		}
		if got[0].Index != want[0].Index || math.Abs(got[0].Score-want[0].Score) > 1e-9 {
			t.Errorf("query %q top1 mismatch: got=(%d %q %.6f) want=(%d %q %.6f)",
				q, got[0].Index, got[0].Text, got[0].Score, want[0].Index, want[0].Text, want[0].Score)
		}
		// Verify exact score equality against MatchTopK for every returned candidate.
		for _, h := range got {
			ref := Score(q, corpus[h.Index], opts.Match)
			if math.Abs(h.Score-ref.Score) > 1e-9 {
				t.Errorf("query %q doc %d (%q) score %.9f != Score() %.9f", q, h.Index, h.Text, h.Score, ref.Score)
			}
		}
	}

	// Tie-breaking for equal Score=1.0 hits ("Альфа" at 21 via EN<->RU key, "Alpha" at 26 and 27).
	alphaHits := idx.Search("Alpha", 5)
	if len(alphaHits) < 3 || alphaHits[0].Index != 21 || alphaHits[1].Index != 26 || alphaHits[2].Index != 27 {
		t.Errorf("deterministic tie-breaking failed: %+v", alphaHits)
	}

	// ProductIndexOptions preserves "kg" and distinguishes "5 kg" vs "5" while matching "5kg" / "5 кг".
	prodIdx := BuildIndex([]string{"5 kg", "5", "16 gb", "16 mb", "Siemens AG 5 kg"}, ProductIndexOptions())
	hits5kg := prodIdx.Search("5кг", 2)
	if len(hits5kg) == 0 || hits5kg[0].Text != "5 kg" || hits5kg[0].Score < 0.90 {
		t.Errorf("ProductIndex Search(5кг) = %+v, want top1 '5 kg' >= 0.90", hits5kg)
	}
	if len(hits5kg) > 1 && hits5kg[1].Text == "5" && hits5kg[1].Score >= 0.80 {
		t.Errorf("ProductIndex Search(5кг) falsely matched '5' at %.3f", hits5kg[1].Score)
	}

	// Edge cases: k <= 0, empty query, emoji query, nil/empty index.
	if got := idx.Search("Xiaomi", 0); got != nil {
		t.Errorf("Search(k=0) = %v, want nil", got)
	}
	if got := idx.Search("", 5); got != nil {
		t.Errorf("Search(empty) = %v, want nil", got)
	}
	if got := idx.Search("🔥🔥🔥", 5); got != nil {
		t.Errorf("Search(emoji) = %v, want nil", got)
	}
	emptyIdx := BuildIndex(nil, opts)
	if emptyIdx.Len() != 0 || emptyIdx.Search("Xiaomi", 5) != nil {
		t.Errorf("empty index should return nil")
	}
	var nilIdx *Index
	if nilIdx.Len() != 0 || nilIdx.Search("Xiaomi", 5) != nil || nilIdx.SearchBatch([]string{"a"}, 5, 2)[0] != nil {
		t.Errorf("nil index should behave safely")
	}
}

func TestIndexSearchWithOptionsAndConcurrency(t *testing.T) {
	corpus := []string{"Xiaomi", "Grundfos", "ПК Альфа", "Альфа", "5 kg", "5", "iPhone 14", "iPhone 15", "Омск", "Томск"}
	idx := BuildIndex(corpus, DefaultIndexOptions())

	// Overriding MinScore and toggling GuardNumbers per request.
	strict := DefaultMatchOptions()
	strict.MinScore = 0.95
	hitsStrict := idx.SearchWithOptions("ксяоми", 5, strict)
	if len(hitsStrict) != 1 || hitsStrict[0].Text != "Xiaomi" {
		t.Errorf("SearchWithOptions(MinScore=0.95) = %+v, want only Xiaomi", hitsStrict)
	}

	noGuard := DefaultMatchOptions()
	noGuard.GuardNumbers = false
	hitsNoGuard := idx.SearchWithOptions("ПК Альфа", 5, noGuard)
	for _, h := range hitsNoGuard {
		ref := Score("ПК Альфа", corpus[h.Index], noGuard)
		if math.Abs(h.Score-ref.Score) > 1e-9 {
			t.Errorf("SearchWithOptions(GuardNumbers=false) doc %q got %.6f != %.6f", h.Text, h.Score, ref.Score)
		}
	}

	// Concurrent Search + SearchBatch under -race.
	queries := []string{"ксяоми", "грюндфос", "ПК Альфа", "iPhone 14", "омск", "5 кг"}
	var wg sync.WaitGroup
	for g := 0; g < 16; g++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for iter := 0; iter < 50; iter++ {
				q := queries[(id+iter)%len(queries)]
				res := idx.Search(q, 3)
				if len(res) == 0 {
					t.Errorf("goroutine %d got empty result for %q", id, q)
				}
			}
			batch := idx.SearchBatch(queries, 3, 4)
			if len(batch) != len(queries) {
				t.Errorf("batch len = %d, want %d", len(batch), len(queries))
			}
			for i, b := range batch {
				single := idx.Search(queries[i], 3)
				if len(b) != len(single) || (len(b) > 0 && (b[0].Index != single[0].Index || b[0].Score != single[0].Score)) {
					t.Errorf("SearchBatch[%d] mismatch against Search", i)
				}
			}
		}(g)
	}
	wg.Wait()
}

func resignIndexChecksum(raw []byte) {
	h := sha256.New()
	_, _ = h.Write(raw[:indexHeaderHashOff])
	_, _ = h.Write(raw[indexHeaderSize:])
	copy(raw[indexHeaderHashOff:indexHeaderSize], h.Sum(nil))
}

func TestIndexSaveLoadAndCorruptionValidation(t *testing.T) {
	corpus := []string{
		"Xiaomi", "Grundfos", "Kärcher", "ООО «ТехноМир»", "ПАО Сбербанк",
		"Казахстанская фондовая биржа", "iPhone 14", "iPhone 15", "5 kg", "ПК Альфа",
		"Alpha", "Alpha",
	}
	opts := DefaultIndexOptions()
	opts.Match.MinScore = 0.25
	orig := BuildIndex(corpus, opts)

	// 1. Atomic Save + LoadIndex round-trip.
	dir := t.TempDir()
	idxPath := filepath.Join(dir, "entities.rfz")
	if err := orig.Save(idxPath); err != nil {
		t.Fatalf("Save failed: %v", err)
	}
	loaded, err := LoadIndex(idxPath)
	if err != nil {
		t.Fatalf("LoadIndex failed: %v", err)
	}
	if loaded.Len() != orig.Len() || loaded.Stats() != orig.Stats() || loaded.Options() != orig.Options() {
		t.Fatalf("loaded metadata mismatch:\n got: len=%d stats=%+v opts=%+v\nwant: len=%d stats=%+v opts=%+v",
			loaded.Len(), loaded.Stats(), loaded.Options(), orig.Len(), orig.Stats(), orig.Options())
	}

	// Verify exact bit-for-bit ranking & score identity before and after Save/Load.
	checkQueries := []string{"ксяоми", "грюндфос", "Техномир", "збербанк", "Alpha", "iPhone 14"}
	for _, q := range checkQueries {
		a := orig.Search(q, 5)
		b := loaded.Search(q, 5)
		if len(a) != len(b) {
			t.Fatalf("query %q result len mismatch: %d vs %d", q, len(a), len(b))
		}
		for i := range a {
			if a[i] != b[i] {
				t.Errorf("query %q hit[%d] mismatch:\n orig=%+v\n load=%+v", q, i, a[i], b[i])
			}
		}
	}

	// 2. Empty index round-trip.
	var emptyBuf bytes.Buffer
	emptyIdx := BuildIndex(nil, DefaultIndexOptions())
	if _, err := emptyIdx.WriteTo(&emptyBuf); err != nil {
		t.Fatalf("WriteTo(empty) failed: %v", err)
	}
	loadedEmpty, err := LoadIndexMemory(emptyBuf.Bytes())
	if err != nil || loadedEmpty.Len() != 0 {
		t.Fatalf("LoadIndexMemory(empty) err=%v len=%d", err, loadedEmpty.Len())
	}

	// 3. Caller mutating backing byte slice after LoadIndexMemory must not corrupt loaded index.
	var buf bytes.Buffer
	if _, err := orig.WriteTo(&buf); err != nil {
		t.Fatalf("WriteTo failed: %v", err)
	}
	wire := append([]byte(nil), buf.Bytes()...)
	memIdx, err := LoadIndexMemory(wire)
	if err != nil {
		t.Fatalf("LoadIndexMemory failed: %v", err)
	}
	for i := range wire {
		wire[i] = 0xFF
	}
	if got := memIdx.Search("ксяоми", 1); len(got) != 1 || got[0].Text != "Xiaomi" {
		t.Fatalf("LoadIndexMemory did not isolate backing slice: %+v", got)
	}

	// 4. Corruption & version incompatibility checks (all validated before allocating).
	good := buf.Bytes()

	t.Run("truncated", func(t *testing.T) {
		if _, err := LoadIndexMemory(good[:100]); !errors.Is(err, ErrInvalidIndex) {
			t.Errorf("got %v, want ErrInvalidIndex", err)
		}
		if _, err := LoadIndexMemory(good[:len(good)-1]); !errors.Is(err, ErrCorruptedIndex) {
			t.Errorf("got %v, want ErrCorruptedIndex", err)
		}
	})

	t.Run("bad_magic", func(t *testing.T) {
		bad := append([]byte(nil), good...)
		bad[0] = 'X'
		if _, err := LoadIndexMemory(bad); !errors.Is(err, ErrInvalidIndex) {
			t.Errorf("got %v, want ErrInvalidIndex", err)
		}
	})

	t.Run("incompatible_schema", func(t *testing.T) {
		bad := append([]byte(nil), good...)
		binary.LittleEndian.PutUint32(bad[8:12], uint32(IndexSchemaVersion+1))
		resignIndexChecksum(bad)
		if _, err := LoadIndexMemory(bad); !errors.Is(err, ErrIncompatibleSchema) {
			t.Errorf("got %v, want ErrIncompatibleSchema", err)
		}
	})

	t.Run("incompatible_phonetic_rules", func(t *testing.T) {
		bad := append([]byte(nil), good...)
		binary.LittleEndian.PutUint32(bad[12:16], uint32(PhoneticRulesVersion+1))
		resignIndexChecksum(bad)
		if _, err := LoadIndexMemory(bad); !errors.Is(err, ErrIncompatiblePhoneticRules) {
			t.Errorf("got %v, want ErrIncompatiblePhoneticRules", err)
		}
	})

	t.Run("checksum_mismatch", func(t *testing.T) {
		bad := append([]byte(nil), good...)
		bad[len(bad)-1] ^= 0x01
		if _, err := LoadIndexMemory(bad); !errors.Is(err, ErrCorruptedIndex) {
			t.Errorf("got %v, want ErrCorruptedIndex", err)
		}
	})

	t.Run("corrupted_doc_offset_with_valid_sha", func(t *testing.T) {
		bad := append([]byte(nil), good...)
		// Corrupt first doc's rawOff (section 0 starts at offset indexPreambleSize = 304).
		binary.LittleEndian.PutUint32(bad[indexPreambleSize:indexPreambleSize+4], 0xFFFFFFFF)
		resignIndexChecksum(bad)
		if _, err := LoadIndexMemory(bad); !errors.Is(err, ErrCorruptedIndex) {
			t.Errorf("got %v, want ErrCorruptedIndex", err)
		}
	})

	t.Run("corrupted_posting_docid_with_valid_sha", func(t *testing.T) {
		bad := append([]byte(nil), good...)
		// Section 4 is trigram postings.
		sec4Off := binary.LittleEndian.Uint64(bad[indexHeaderSize+4*indexSectionRecSz : indexHeaderSize+4*indexSectionRecSz+8])
		sec4Len := binary.LittleEndian.Uint64(bad[indexHeaderSize+4*indexSectionRecSz+8 : indexHeaderSize+4*indexSectionRecSz+16])
		if sec4Len < 4 {
			t.Fatalf("expected non-empty trigram postings")
		}
		binary.LittleEndian.PutUint32(bad[sec4Off:sec4Off+4], uint32(len(corpus)+5))
		resignIndexChecksum(bad)
		if _, err := LoadIndexMemory(bad); !errors.Is(err, ErrCorruptedIndex) {
			t.Errorf("got %v, want ErrCorruptedIndex", err)
		}
	})

	t.Run("corrupted_section_bounds_with_valid_sha", func(t *testing.T) {
		bad := append([]byte(nil), good...)
		binary.LittleEndian.PutUint64(bad[indexHeaderSize+8:indexHeaderSize+16], 1<<62)
		resignIndexChecksum(bad)
		if _, err := LoadIndexMemory(bad); !errors.Is(err, ErrCorruptedIndex) {
			t.Errorf("got %v, want ErrCorruptedIndex", err)
		}
	})
}

func TestIndexAuditRegressions(t *testing.T) {
	// P1 #2: non-ASCII Unicode digits (e.g. Arabic-Indic '١' U+0661) must produce the exact
	// same Score, Breakdown, and threshold filtering in Index.Search as in direct Score.
	t.Run("non_ascii_digit_parity_with_score", func(t *testing.T) {
		query := "модель номер"
		doc := "модель ١"
		opts := DefaultIndexOptions()
		opts.Match.MinScore = 0.44
		idx := BuildIndex([]string{doc}, opts)

		directNoThresh := Score(query, doc, DefaultMatchOptions())
		hitsNoThresh := idx.SearchWithOptions(query, 5, DefaultMatchOptions())
		if len(hitsNoThresh) != 1 {
			t.Fatalf("expected 1 hit without threshold, got %d", len(hitsNoThresh))
		}
		if math.Abs(hitsNoThresh[0].Score-directNoThresh.Score) > 1e-12 {
			t.Fatalf("score mismatch: index=%.12f direct=%.12f", hitsNoThresh[0].Score, directNoThresh.Score)
		}
		if hitsNoThresh[0].Breakdown != directNoThresh.Breakdown {
			t.Fatalf("breakdown mismatch:\n index=%+v\n direct=%+v", hitsNoThresh[0].Breakdown, directNoThresh.Breakdown)
		}

		// With MinScore = 0.44 both Score and Index.Search must make the exact same pass/reject decision.
		directPassed := directNoThresh.Score >= opts.Match.MinScore
		hitsWithThresh := idx.Search(query, 5)
		indexPassed := len(hitsWithThresh) > 0
		if directPassed != indexPassed {
			t.Fatalf("threshold decision diverged at MinScore=%.2f: directPassed=%v (score=%.6f), indexPassed=%v",
				opts.Match.MinScore, directPassed, directNoThresh.Score, indexPassed)
		}
	})

	// P1 #3 (round 2) & P1 #1/#2 (round 3): numeric/punctuated tokens, attached units ("220в"),
	// and decimal+attached units ("1.5кг") must produce identical Score, Breakdown, and threshold
	// decisions between direct Score and Index.Search.
	t.Run("numeric_punctuation_and_attached_unit_parity_with_score", func(t *testing.T) {
		cases := []struct {
			query     string
			doc       string
			threshold float64
		}{
			{"модель 15", "модель 1.5", 0.80},
			{"шина 20555", "шина 205/55", 0.80},
			{"серия 16-32", "серия 1632", 0.80},
			{"блок 220", "блок 220в", 0.80},
			{"модель 15кг", "модель 1.5кг", 0.80},
		}
		for _, tc := range cases {
			opts := DefaultIndexOptions()
			opts.Match.MinScore = 0
			idx := BuildIndex([]string{tc.doc}, opts)
			direct := Score(tc.query, tc.doc, DefaultMatchOptions())
			hits := idx.Search(tc.query, 5)
			if len(hits) != 1 {
				t.Fatalf("pair %q vs %q: expected 1 hit, got %d", tc.query, tc.doc, len(hits))
			}
			if math.Abs(hits[0].Score-direct.Score) > 1e-12 || hits[0].Breakdown != direct.Breakdown {
				t.Fatalf("pair %q vs %q mismatch:\n index: score=%.12f bd=%+v\n direct: score=%.12f bd=%+v",
					tc.query, tc.doc, hits[0].Score, hits[0].Breakdown, direct.Score, direct.Breakdown)
			}
			tOpts := DefaultMatchOptions()
			tOpts.MinScore = tc.threshold
			tHits := idx.SearchWithOptions(tc.query, 5, tOpts)
			if (direct.Score >= tc.threshold) != (len(tHits) > 0) {
				t.Fatalf("pair %q vs %q threshold %.2f diverged: direct=%.4f, indexHits=%d",
					tc.query, tc.doc, tc.threshold, direct.Score, len(tHits))
			}
		}
	})

	// P1 #4: extreme positive k (e.g. math.MaxInt) must not overflow or panic.
	t.Run("extreme_k_no_panic", func(t *testing.T) {
		idx := BuildIndex([]string{"Xiaomi", "Альфа", "Grundfos"}, DefaultIndexOptions())
		hits := idx.Search("Alpha", math.MaxInt)
		if len(hits) == 0 || len(hits) > idx.Len() {
			t.Fatalf("unexpected hits len=%d for k=math.MaxInt", len(hits))
		}
	})

	// P1 #3: WriteTo must reject 64-bit options outside the 32-bit binary format range
	// instead of silently truncating them (32-bit-safe compilation).
	t.Run("write_rejects_out_of_range_options", func(t *testing.T) {
		if strconv.IntSize <= 32 {
			t.Skip("64-bit int required to exceed MaxInt32")
		}
		over32 := int64(math.MaxInt32) + 1
		opts := DefaultIndexOptions()
		opts.CandidateCap = int(over32)
		idx := BuildIndex([]string{"Xiaomi"}, opts)
		var buf bytes.Buffer
		if _, err := idx.WriteTo(&buf); !errors.Is(err, ErrInvalidIndex) {
			t.Fatalf("WriteTo(CandidateCap > MaxInt32) err = %v, want ErrInvalidIndex", err)
		}

		opts2 := DefaultIndexOptions()
		opts2.MaxPostingDF = int(over32)
		idx2 := BuildIndex([]string{"Xiaomi"}, opts2)
		buf.Reset()
		if _, err := idx2.WriteTo(&buf); !errors.Is(err, ErrInvalidIndex) {
			t.Fatalf("WriteTo(MaxPostingDF > MaxInt32) err = %v, want ErrInvalidIndex", err)
		}
	})
}

func TestBuildIndexContext(t *testing.T) {
	corpus := []string{"Xiaomi", "Grundfos", "ASUS RT-AX53U", "DeWalt DWE560K", "ООО «Сбербанк»"}

	// 1. Pre-cancelled context must fail immediately without building.
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	if idx, err := BuildIndexContext(cancelled, corpus, DefaultIndexOptions()); !errors.Is(err, context.Canceled) || idx != nil {
		t.Fatalf("BuildIndexContext(cancelled) = (%v, %v), want (nil, context.Canceled)", idx, err)
	}

	// 2. Nil context falls back to background and produces bit-exact Fingerprint parity with BuildIndex.
	idxNil, err := BuildIndexContext(nil, corpus, ProductIndexOptions())
	if err != nil {
		t.Fatalf("BuildIndexContext(nil): %v", err)
	}
	idxRef := BuildIndex(corpus, ProductIndexOptions())
	if idxNil.Fingerprint() != idxRef.Fingerprint() {
		t.Fatalf("Fingerprint mismatch: BuildIndexContext=%s BuildIndex=%s", idxNil.Fingerprint(), idxRef.Fingerprint())
	}

	// 3. Deterministic mid-build cancellation across Pass 0 (byte count), Pass 1 (normalization),
	// parallel collectParallel workers (cancelAt=16 past the 13 pre-worker checks for 8000 docs),
	// and later table-building stages (cancelAt=24).
	large := make([]string, 8000)
	for i := range large {
		large[i] = fmt.Sprintf("ООО «Компания Бренд %d Модель RT-AX%dU»", i, 100+i%900)
	}
	t.Run("mid_build_cancellation", func(t *testing.T) {
		if runtime.GOMAXPROCS(0) < 2 {
			prev := runtime.GOMAXPROCS(2)
			defer runtime.GOMAXPROCS(prev)
		}
		for _, cancelAt := range []int32{3, 8, 16, 24} {
			midCtx := &cancelAfterNErrCtx{Context: context.Background(), cancelAt: cancelAt}
			idxMid, errMid := BuildIndexContext(midCtx, large, DefaultIndexOptions())
			if !errors.Is(errMid, context.Canceled) || idxMid != nil {
				t.Fatalf("BuildIndexContext(cancelAt=%d) = (%v, %v), want (nil, context.Canceled) (calls=%d)",
					cancelAt, idxMid, errMid, midCtx.calls.Load())
			}
			if midCtx.calls.Load() < cancelAt {
				t.Fatalf("BuildIndexContext(cancelAt=%d) exited too early at %d ctx.Err() checks", cancelAt, midCtx.calls.Load())
			}
		}
	})

	// 4. Preallocation hint and architecture-dependent temporary buffer bounds (32-bit vs 64-bit).
	if got := safeHashDocHintCap(0, 12); got != 0 {
		t.Fatalf("safeHashDocHintCap(0, 12) = %d, want 0", got)
	}
	if got := safeHashDocHintCap(30_000_000, 12); got != maxHashDocPreallocCap {
		t.Fatalf("safeHashDocHintCap(30_000_000, 12) = %d, want %d", got, maxHashDocPreallocCap)
	}
	lim32Compact := maxHashDocEntriesForArch(math.MaxInt32, 12)
	if lim32Compact != math.MaxInt32/24 || lim32Compact*12*2 > math.MaxInt32 {
		t.Fatalf("maxHashDocEntriesForArch(32-bit, 12B) = %d, want %d safely within MaxInt32", lim32Compact, math.MaxInt32/24)
	}
	lim32Aligned16 := maxHashDocEntriesForArch(math.MaxInt32, 16)
	if lim32Aligned16 != math.MaxInt32/32 || lim32Aligned16*16*2 > math.MaxInt32 {
		t.Fatalf("maxHashDocEntriesForArch(32-bit, 16B) = %d, want %d safely within MaxInt32", lim32Aligned16, math.MaxInt32/32)
	}
	lim64 := maxHashDocEntriesForArch(math.MaxInt64, 16)
	if lim64 <= 100_000_000 {
		t.Fatalf("maxHashDocEntriesForArch(amd64) = %d, must allow large >100M temporary posting slices", lim64)
	}
	wantArch := maxHashDocEntriesForArch(uint64(math.MaxInt), uint64(unsafe.Sizeof(hashDoc{})))
	if maxHashDocTotalEntries != wantArch {
		t.Fatalf("maxHashDocTotalEntries = %d, want %d", maxHashDocTotalEntries, wantArch)
	}
	// Building an index of empty strings skips temporary hashDoc allocations completely.
	emptyIdx, err := BuildIndexContext(context.Background(), make([]string, 4096), DefaultIndexOptions())
	if err != nil || emptyIdx.Len() != 4096 || emptyIdx.Stats().TotalPostings != 0 {
		t.Fatalf("BuildIndexContext(empty strings) = (%v, %v), want 4096 docs, 0 postings", emptyIdx, err)
	}
}

type cancelAfterNErrCtx struct {
	context.Context
	cancelAt int32
	calls    atomic.Int32
}

func (c *cancelAfterNErrCtx) Err() error {
	if c.calls.Add(1) >= c.cancelAt {
		return context.Canceled
	}
	return nil
}
