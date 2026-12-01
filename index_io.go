package rufuzzy

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
)

var (
	// ErrInvalidIndex indicates that input bytes are not a well-formed rufuzzy index file.
	ErrInvalidIndex = errors.New("rufuzzy: invalid index format")
	// ErrCorruptedIndex indicates a SHA-256 checksum mismatch or out-of-bounds offset/table corruption.
	ErrCorruptedIndex = errors.New("rufuzzy: corrupted index checksum or section bounds")
	// ErrIncompatibleSchema indicates that the index file uses an unsupported IndexSchemaVersion.
	ErrIncompatibleSchema = errors.New("rufuzzy: incompatible index schema version")
	// ErrIncompatiblePhoneticRules indicates that the index was built with a different PhoneticRulesVersion.
	ErrIncompatiblePhoneticRules = errors.New("rufuzzy: incompatible phonetic rules version")
)

var indexFileMagic = [8]byte{'R', 'F', 'Z', 'I', 'D', 'X', 0x01, 0x00}

const (
	indexHeaderSize    = 128
	indexSectionCount  = 11
	indexSectionRecSz  = 16
	indexPreambleSize  = indexHeaderSize + indexSectionCount*indexSectionRecSz // 304 bytes
	indexHeaderHashOff = 96
)

const (
	idxOptKeepYo uint32 = 1 << iota
	idxOptFoldDiacritics
	idxOptFixHomoglyphs
	idxOptStripLegalSuffixes
	idxOptStripDomainSuffixes
	idxOptEnablePhonetic
	idxOptEnableCrossScript
	idxOptGuardNumbers
	idxOptGuardShortEntities
	idxOptDisableTrigrams
	idxOptDisablePhoneticIndex
	idxOptDisableCrossScriptIndex
)

const idxOptKnownMask uint32 = idxOptKeepYo |
	idxOptFoldDiacritics |
	idxOptFixHomoglyphs |
	idxOptStripLegalSuffixes |
	idxOptStripDomainSuffixes |
	idxOptEnablePhonetic |
	idxOptEnableCrossScript |
	idxOptGuardNumbers |
	idxOptGuardShortEntities |
	idxOptDisableTrigrams |
	idxOptDisablePhoneticIndex |
	idxOptDisableCrossScriptIndex

func packIndexOptionFlags(opts IndexOptions) uint32 {
	var f uint32
	if opts.Match.Normalize.KeepYo {
		f |= idxOptKeepYo
	}
	if opts.Match.Normalize.FoldDiacritics {
		f |= idxOptFoldDiacritics
	}
	if opts.Match.Normalize.FixHomoglyphs {
		f |= idxOptFixHomoglyphs
	}
	if opts.Match.Normalize.StripLegalSuffixes {
		f |= idxOptStripLegalSuffixes
	}
	if opts.Match.Normalize.StripDomainSuffixes {
		f |= idxOptStripDomainSuffixes
	}
	if opts.Match.EnablePhonetic {
		f |= idxOptEnablePhonetic
	}
	if opts.Match.EnableCrossScript {
		f |= idxOptEnableCrossScript
	}
	if opts.Match.GuardNumbers {
		f |= idxOptGuardNumbers
	}
	if opts.Match.GuardShortEntities {
		f |= idxOptGuardShortEntities
	}
	if opts.DisableTrigrams {
		f |= idxOptDisableTrigrams
	}
	if opts.DisablePhoneticIndex {
		f |= idxOptDisablePhoneticIndex
	}
	if opts.DisableCrossScriptIndex {
		f |= idxOptDisableCrossScriptIndex
	}
	return f
}

func unpackIndexOptionFlags(f uint32, candCap, maxDF uint32, w WeightOptions, minScore float64) IndexOptions {
	return IndexOptions{
		Match: MatchOptions{
			Normalize: NormalizeOptions{
				KeepYo:              f&idxOptKeepYo != 0,
				FoldDiacritics:      f&idxOptFoldDiacritics != 0,
				FixHomoglyphs:       f&idxOptFixHomoglyphs != 0,
				StripLegalSuffixes:  f&idxOptStripLegalSuffixes != 0,
				StripDomainSuffixes: f&idxOptStripDomainSuffixes != 0,
			},
			Weights:            sanitizeWeightOptions(w),
			EnablePhonetic:     f&idxOptEnablePhonetic != 0,
			EnableCrossScript:  f&idxOptEnableCrossScript != 0,
			GuardNumbers:       f&idxOptGuardNumbers != 0,
			GuardShortEntities: f&idxOptGuardShortEntities != 0,
			MinScore:           minScore,
		},
		CandidateCap:            int(candCap),
		MaxPostingDF:            int(maxDF),
		DisableTrigrams:         f&idxOptDisableTrigrams != 0,
		DisablePhoneticIndex:    f&idxOptDisablePhoneticIndex != 0,
		DisableCrossScriptIndex: f&idxOptDisableCrossScriptIndex != 0,
	}
}

type sectionDesc struct {
	off uint64
	len uint64
}

func buildHeaderAndHash(idx *Index) ([indexHeaderSize]byte, [indexSectionCount * indexSectionRecSz]byte, error) {
	var header [indexHeaderSize]byte
	var secTable [indexSectionCount * indexSectionRecSz]byte
	if idx == nil {
		return header, secTable, fmt.Errorf("%w: nil index", ErrInvalidIndex)
	}
	if uint64(len(idx.docs)) > uint64(maxIndexArenaBytes/20) {
		return header, secTable, fmt.Errorf("%w: document count exceeds addressable limit", ErrInvalidIndex)
	}
	if uint64(len(idx.rawArena)) > maxIndexArenaBytes || uint64(len(idx.normArena)) > maxIndexArenaBytes {
		return header, secTable, fmt.Errorf("%w: arena exceeds addressable limit", ErrInvalidIndex)
	}
	for _, pt := range []*postingTable{&idx.trigramIdx, &idx.ruMetaIdx, &idx.crossKeyIdx, &idx.crossGramIdx} {
		if uint64(len(pt.entries)) > uint64(maxIndexArenaBytes/16) || uint64(len(pt.postings)) > uint64(maxIndexArenaBytes/4) {
			return header, secTable, fmt.Errorf("%w: posting table exceeds addressable limit", ErrInvalidIndex)
		}
	}
	if idx.opts.CandidateCap < 0 || uint64(idx.opts.CandidateCap) > math.MaxInt32 ||
		idx.opts.MaxPostingDF < 0 || uint64(idx.opts.MaxPostingDF) > math.MaxInt32 {
		return header, secTable, fmt.Errorf("%w: index options out of 32-bit range", ErrInvalidIndex)
	}

	sectionLens := [indexSectionCount]uint64{
		uint64(len(idx.docs)) * 20,
		uint64(len(idx.rawArena)),
		uint64(len(idx.normArena)),
		uint64(len(idx.trigramIdx.entries)) * 16,
		uint64(len(idx.trigramIdx.postings)) * 4,
		uint64(len(idx.ruMetaIdx.entries)) * 16,
		uint64(len(idx.ruMetaIdx.postings)) * 4,
		uint64(len(idx.crossKeyIdx.entries)) * 16,
		uint64(len(idx.crossKeyIdx.postings)) * 4,
		uint64(len(idx.crossGramIdx.entries)) * 16,
		uint64(len(idx.crossGramIdx.postings)) * 4,
	}

	var sections [indexSectionCount]sectionDesc
	curOff := uint64(indexPreambleSize)
	for i := 0; i < indexSectionCount; i++ {
		sections[i] = sectionDesc{off: curOff, len: sectionLens[i]}
		if sectionLens[i] > math.MaxUint64-curOff {
			return header, secTable, fmt.Errorf("%w: index byte size overflow", ErrInvalidIndex)
		}
		curOff += sectionLens[i]
	}

	copy(header[0:8], indexFileMagic[:])
	binary.LittleEndian.PutUint32(header[8:12], uint32(IndexSchemaVersion))
	binary.LittleEndian.PutUint32(header[12:16], uint32(PhoneticRulesVersion))
	binary.LittleEndian.PutUint32(header[16:20], packIndexOptionFlags(idx.opts))
	binary.LittleEndian.PutUint32(header[20:24], uint32(idx.opts.CandidateCap))
	binary.LittleEndian.PutUint32(header[24:28], uint32(idx.opts.MaxPostingDF))
	binary.LittleEndian.PutUint32(header[28:32], uint32(len(idx.docs)))

	wt := sanitizeWeightOptions(idx.opts.Match.Weights)
	minScore := idx.opts.Match.MinScore
	if math.IsNaN(minScore) || math.IsInf(minScore, 0) {
		minScore = 0
	}
	binary.LittleEndian.PutUint64(header[32:40], math.Float64bits(wt.TranspositionCost))
	binary.LittleEndian.PutUint64(header[40:48], math.Float64bits(wt.PhoneticSubCost))
	binary.LittleEndian.PutUint64(header[48:56], math.Float64bits(wt.KeyboardSubCost))
	binary.LittleEndian.PutUint64(header[56:64], math.Float64bits(wt.DoubleCharCost))
	binary.LittleEndian.PutUint64(header[64:72], math.Float64bits(minScore))
	// Bytes [72:96] stay zero (reserved).

	for i, s := range sections {
		base := i * indexSectionRecSz
		binary.LittleEndian.PutUint64(secTable[base:base+8], s.off)
		binary.LittleEndian.PutUint64(secTable[base+8:base+16], s.len)
	}

	h := sha256.New()
	_, _ = h.Write(header[:indexHeaderHashOff])
	_, _ = h.Write(secTable[:])
	if _, err := writeAllSections(h, idx); err != nil {
		return header, secTable, err
	}
	copy(header[indexHeaderHashOff:indexHeaderSize], h.Sum(nil))
	return header, secTable, nil
}

// Fingerprint returns the deterministic 64-character hex SHA-256 checksum of the index's
// canonical binary representation (header, schema/rules versions, options, arenas, and postings).
// For indexes loaded from .rfz files, Fingerprint is O(1) and matches the file checksum bit-for-bit.
func (idx *Index) Fingerprint() string {
	if idx == nil {
		return ""
	}
	idx.fpOnce.Do(func() {
		if idx.fpHex != "" {
			return
		}
		hdr, _, err := buildHeaderAndHash(idx)
		if err != nil {
			return
		}
		idx.fpHex = hex.EncodeToString(hdr[indexHeaderHashOff:indexHeaderSize])
	})
	return idx.fpHex
}

// WriteTo serializes the index into a canonical, self-verifying binary stream (IndexSchemaVersion=1)
// with a SHA-256 integrity checksum covering both header metadata and all arena/posting sections.
func (idx *Index) WriteTo(w io.Writer) (int64, error) {
	header, secTable, err := buildHeaderAndHash(idx)
	if err != nil {
		return 0, err
	}

	var total int64
	n1, err := w.Write(header[:])
	total += int64(n1)
	if err != nil {
		return total, err
	}
	n2, err := w.Write(secTable[:])
	total += int64(n2)
	if err != nil {
		return total, err
	}
	n3, err := writeAllSections(w, idx)
	total += n3
	return total, err
}

func writeAllSections(w io.Writer, idx *Index) (int64, error) {
	var total int64
	var buf [4096]byte

	// Section 0: docs (20 bytes each)
	b := buf[:0]
	for _, d := range idx.docs {
		if len(b)+20 > len(buf) {
			n, err := w.Write(b)
			total += int64(n)
			if err != nil {
				return total, err
			}
			b = buf[:0]
		}
		b = binary.LittleEndian.AppendUint32(b, d.rawOff)
		b = binary.LittleEndian.AppendUint32(b, d.rawLen)
		b = binary.LittleEndian.AppendUint32(b, d.normOff)
		b = binary.LittleEndian.AppendUint32(b, d.normLen)
		b = binary.LittleEndian.AppendUint32(b, d.flags)
	}
	if len(b) > 0 {
		n, err := w.Write(b)
		total += int64(n)
		if err != nil {
			return total, err
		}
	}

	// Sections 1 & 2: rawArena and normArena
	if len(idx.rawArena) > 0 {
		n, err := w.Write(idx.rawArena)
		total += int64(n)
		if err != nil {
			return total, err
		}
	}
	if len(idx.normArena) > 0 {
		n, err := w.Write(idx.normArena)
		total += int64(n)
		if err != nil {
			return total, err
		}
	}

	// Sections 3..10: posting tables
	for _, pt := range []*postingTable{&idx.trigramIdx, &idx.ruMetaIdx, &idx.crossKeyIdx, &idx.crossGramIdx} {
		n, err := writePostingTable(w, pt, buf[:])
		total += n
		if err != nil {
			return total, err
		}
	}
	return total, nil
}

func writePostingTable(w io.Writer, pt *postingTable, scratch []byte) (int64, error) {
	var total int64
	b := scratch[:0]
	for _, e := range pt.entries {
		if len(b)+16 > len(scratch) {
			n, err := w.Write(b)
			total += int64(n)
			if err != nil {
				return total, err
			}
			b = scratch[:0]
		}
		b = binary.LittleEndian.AppendUint64(b, e.hash)
		b = binary.LittleEndian.AppendUint32(b, e.off)
		b = binary.LittleEndian.AppendUint32(b, e.cnt)
	}
	if len(b) > 0 {
		n, err := w.Write(b)
		total += int64(n)
		if err != nil {
			return total, err
		}
	}

	b = scratch[:0]
	for _, id := range pt.postings {
		if len(b)+4 > len(scratch) {
			n, err := w.Write(b)
			total += int64(n)
			if err != nil {
				return total, err
			}
			b = scratch[:0]
		}
		b = binary.LittleEndian.AppendUint32(b, id)
	}
	if len(b) > 0 {
		n, err := w.Write(b)
		total += int64(n)
		if err != nil {
			return total, err
		}
	}
	return total, nil
}

// Save atomically writes the index to path (temp file in the same directory -> fsync -> rename).
func (idx *Index) Save(path string) error {
	if idx == nil {
		return fmt.Errorf("%w: nil index", ErrInvalidIndex)
	}
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, ".rufuzzy-index-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpName)
		}
	}()

	bw := bufio.NewWriterSize(tmp, 256*1024)
	if _, err := idx.WriteTo(bw); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := bw.Flush(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		return err
	}
	cleanup = false
	return nil
}

// LoadIndex reads, verifies (magic, schema/rules versions, SHA-256, and all section/offset bounds
// BEFORE allocating arenas), and loads a serialized rufuzzy index from disk using bounded streaming
// I/O so peak RSS stays close to the final arena size without buffering a duplicate copy of the file.
func LoadIndex(path string) (*Index, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return LoadIndexFile(f)
}

// LoadIndexFile reads, verifies, and loads a serialized rufuzzy index from an already-opened
// *os.File starting at offset 0, using the same bounded two-pass streaming validation as LoadIndex.
func LoadIndexFile(f *os.File) (*Index, error) {
	if f == nil {
		return nil, fmt.Errorf("%w: nil file", ErrInvalidIndex)
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return nil, err
	}

	fi, err := f.Stat()
	if err != nil {
		return nil, err
	}
	fileSize := fi.Size()
	if fileSize < indexPreambleSize {
		return nil, fmt.Errorf("%w: file too short (%d bytes)", ErrInvalidIndex, fileSize)
	}
	totalLen := uint64(fileSize)

	var preamble [indexPreambleSize]byte
	if _, err := io.ReadFull(f, preamble[:]); err != nil {
		return nil, fmt.Errorf("%w: failed to read preamble: %v", ErrInvalidIndex, err)
	}
	meta, sections, err := parseAndValidatePreamble(preamble[:], totalLen)
	if err != nil {
		return nil, err
	}

	// Pass 1 (zero arena allocations): stream-verify SHA-256 and validate every docMeta offset
	// and posting entry/docID directly from a fixed 64 KiB read buffer.
	br := bufio.NewReaderSize(f, 64*1024)
	h1 := sha256.New()
	_, _ = h1.Write(preamble[:indexHeaderHashOff])
	_, _ = h1.Write(preamble[indexHeaderSize:])
	tr := io.TeeReader(br, h1)

	if err := validateDocsStream(tr, meta.docsCount, sections[1].len, sections[2].len); err != nil {
		return nil, err
	}
	if _, err := io.CopyN(io.Discard, tr, int64(sections[1].len+sections[2].len)); err != nil {
		return nil, fmt.Errorf("%w: truncated arena sections", ErrCorruptedIndex)
	}
	for i := 3; i < indexSectionCount; i += 2 {
		if err := validatePostingStream(tr, sections[i].len, sections[i+1].len, meta.docsCount); err != nil {
			return nil, err
		}
	}
	// Ensure no unexpected extra bytes exist beyond totalLen.
	var extra [1]byte
	if n, _ := tr.Read(extra[:]); n > 0 {
		return nil, fmt.Errorf("%w: file grew during load", ErrCorruptedIndex)
	}
	if !bytes.Equal(h1.Sum(nil), meta.expectedHash[:]) {
		return nil, fmt.Errorf("%w: SHA-256 mismatch", ErrCorruptedIndex)
	}

	// Pass 2: rewind and decode directly into owned immutable arenas while re-hashing every byte
	// to guard against concurrent file modification (TOCTOU).
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return nil, err
	}
	br.Reset(f)
	var preamble2 [indexPreambleSize]byte
	if _, err := io.ReadFull(br, preamble2[:]); err != nil {
		return nil, fmt.Errorf("%w: failed to re-read preamble", ErrCorruptedIndex)
	}
	if !bytes.Equal(preamble[:], preamble2[:]) {
		return nil, fmt.Errorf("%w: index file modified during load", ErrCorruptedIndex)
	}

	h2 := sha256.New()
	_, _ = h2.Write(preamble2[:indexHeaderHashOff])
	_, _ = h2.Write(preamble2[indexHeaderSize:])
	tr2 := io.TeeReader(br, h2)

	idx := &Index{
		opts:      meta.opts,
		docs:      make([]docMeta, meta.docsCount),
		rawArena:  make([]byte, sections[1].len),
		normArena: make([]byte, sections[2].len),
	}
	if err := readDocsStream(tr2, idx.docs, sections[1].len, sections[2].len); err != nil {
		return nil, err
	}
	if _, err := io.ReadFull(tr2, idx.rawArena); err != nil {
		return nil, fmt.Errorf("%w: truncated rawArena", ErrCorruptedIndex)
	}
	if _, err := io.ReadFull(tr2, idx.normArena); err != nil {
		return nil, fmt.Errorf("%w: truncated normArena", ErrCorruptedIndex)
	}
	var ptErr error
	if idx.trigramIdx, ptErr = readPostingStream(tr2, sections[3].len, sections[4].len, meta.docsCount); ptErr != nil {
		return nil, ptErr
	}
	if idx.ruMetaIdx, ptErr = readPostingStream(tr2, sections[5].len, sections[6].len, meta.docsCount); ptErr != nil {
		return nil, ptErr
	}
	if idx.crossKeyIdx, ptErr = readPostingStream(tr2, sections[7].len, sections[8].len, meta.docsCount); ptErr != nil {
		return nil, ptErr
	}
	if idx.crossGramIdx, ptErr = readPostingStream(tr2, sections[9].len, sections[10].len, meta.docsCount); ptErr != nil {
		return nil, ptErr
	}
	if n, _ := tr2.Read(extra[:]); n > 0 {
		return nil, fmt.Errorf("%w: file grew during load", ErrCorruptedIndex)
	}
	if !bytes.Equal(h2.Sum(nil), meta.expectedHash[:]) {
		return nil, fmt.Errorf("%w: index file modified during load (SHA-256 mismatch)", ErrCorruptedIndex)
	}

	idx.fpHex = hex.EncodeToString(meta.expectedHash[:])
	idx.fpOnce.Do(func() {})
	idx.initScratchPool()
	return idx, nil
}

type parsedPreamble struct {
	opts         IndexOptions
	docsCount    uint32
	expectedHash [32]byte
}

func parseAndValidatePreamble(preamble []byte, totalLen uint64) (parsedPreamble, [indexSectionCount]sectionDesc, error) {
	var res parsedPreamble
	var sections [indexSectionCount]sectionDesc

	if len(preamble) < indexPreambleSize {
		return res, sections, fmt.Errorf("%w: preamble too short", ErrInvalidIndex)
	}
	if !bytes.Equal(preamble[0:8], indexFileMagic[:]) {
		return res, sections, fmt.Errorf("%w: bad magic header", ErrInvalidIndex)
	}

	schemaVer := binary.LittleEndian.Uint32(preamble[8:12])
	if int(schemaVer) != IndexSchemaVersion {
		return res, sections, fmt.Errorf("%w: file has schema %d, engine supports %d",
			ErrIncompatibleSchema, schemaVer, IndexSchemaVersion)
	}

	rulesVer := binary.LittleEndian.Uint32(preamble[12:16])
	if int(rulesVer) != PhoneticRulesVersion {
		return res, sections, fmt.Errorf("%w: file has phonetic_rules %d, engine supports %d",
			ErrIncompatiblePhoneticRules, rulesVer, PhoneticRulesVersion)
	}

	optFlags := binary.LittleEndian.Uint32(preamble[16:20])
	if optFlags&^idxOptKnownMask != 0 {
		return res, sections, fmt.Errorf("%w: unknown option flags 0x%x", ErrIncompatibleSchema, optFlags)
	}
	for _, b := range preamble[72:indexHeaderHashOff] {
		if b != 0 {
			return res, sections, fmt.Errorf("%w: non-zero reserved header bytes", ErrInvalidIndex)
		}
	}

	candCap := binary.LittleEndian.Uint32(preamble[20:24])
	maxDF := binary.LittleEndian.Uint32(preamble[24:28])
	docsCount := binary.LittleEndian.Uint32(preamble[28:32])
	if uint64(candCap) > uint64(math.MaxInt32) || uint64(maxDF) > uint64(math.MaxInt32) {
		return res, sections, fmt.Errorf("%w: header option exceeds platform int limit", ErrCorruptedIndex)
	}
	if uint64(docsCount) > uint64(maxIndexArenaBytes/20) {
		return res, sections, fmt.Errorf("%w: docs count exceeds platform limit", ErrCorruptedIndex)
	}

	wt := WeightOptions{
		TranspositionCost: math.Float64frombits(binary.LittleEndian.Uint64(preamble[32:40])),
		PhoneticSubCost:   math.Float64frombits(binary.LittleEndian.Uint64(preamble[40:48])),
		KeyboardSubCost:   math.Float64frombits(binary.LittleEndian.Uint64(preamble[48:56])),
		DoubleCharCost:    math.Float64frombits(binary.LittleEndian.Uint64(preamble[56:64])),
	}
	if math.IsNaN(wt.TranspositionCost) || math.IsInf(wt.TranspositionCost, 0) ||
		math.IsNaN(wt.PhoneticSubCost) || math.IsInf(wt.PhoneticSubCost, 0) ||
		math.IsNaN(wt.KeyboardSubCost) || math.IsInf(wt.KeyboardSubCost, 0) ||
		math.IsNaN(wt.DoubleCharCost) || math.IsInf(wt.DoubleCharCost, 0) {
		return res, sections, fmt.Errorf("%w: non-finite weight option", ErrCorruptedIndex)
	}
	minScore := math.Float64frombits(binary.LittleEndian.Uint64(preamble[64:72]))
	if math.IsNaN(minScore) || math.IsInf(minScore, 0) {
		return res, sections, fmt.Errorf("%w: non-finite min_score", ErrCorruptedIndex)
	}

	expectedOff := uint64(indexPreambleSize)
	for i := 0; i < indexSectionCount; i++ {
		base := indexHeaderSize + i*indexSectionRecSz
		off := binary.LittleEndian.Uint64(preamble[base : base+8])
		slen := binary.LittleEndian.Uint64(preamble[base+8 : base+16])
		if off != expectedOff || slen > totalLen-off {
			return res, sections, fmt.Errorf("%w: invalid section %d bounds (off=%d len=%d total=%d)",
				ErrCorruptedIndex, i, off, slen, totalLen)
		}
		sections[i] = sectionDesc{off: off, len: slen}
		expectedOff = off + slen
	}
	if expectedOff != totalLen {
		return res, sections, fmt.Errorf("%w: unexpected trailing bytes (%d vs %d)", ErrCorruptedIndex, expectedOff, totalLen)
	}

	if sections[0].len != uint64(docsCount)*20 {
		return res, sections, fmt.Errorf("%w: docs section length mismatch", ErrCorruptedIndex)
	}
	if sections[1].len > maxIndexArenaBytes || sections[2].len > maxIndexArenaBytes {
		return res, sections, fmt.Errorf("%w: arena exceeds 2 GiB addressable size", ErrCorruptedIndex)
	}
	for i := 3; i < indexSectionCount; i += 2 {
		if sections[i].len%16 != 0 || sections[i+1].len%4 != 0 {
			return res, sections, fmt.Errorf("%w: unaligned posting table section %d", ErrCorruptedIndex, i)
		}
		if sections[i].len > maxIndexArenaBytes || sections[i+1].len > maxIndexArenaBytes {
			return res, sections, fmt.Errorf("%w: posting section %d exceeds addressable size", ErrCorruptedIndex, i)
		}
	}

	res.opts = unpackIndexOptionFlags(optFlags, candCap, maxDF, wt, minScore)
	res.docsCount = docsCount
	copy(res.expectedHash[:], preamble[indexHeaderHashOff:indexHeaderSize])
	return res, sections, nil
}

func validateDocsStream(r io.Reader, docsCount uint32, rawLenTotal, normLenTotal uint64) error {
	var buf [20 * 2048]byte
	rem := uint64(docsCount)
	idx := uint64(0)
	for rem > 0 {
		batch := min(rem, uint64(2048))
		chunk := buf[:batch*20]
		if _, err := io.ReadFull(r, chunk); err != nil {
			return fmt.Errorf("%w: truncated docs section", ErrCorruptedIndex)
		}
		for i := uint64(0); i < batch; i++ {
			p := i * 20
			rOff := uint64(binary.LittleEndian.Uint32(chunk[p : p+4]))
			rLen := uint64(binary.LittleEndian.Uint32(chunk[p+4 : p+8]))
			nOff := uint64(binary.LittleEndian.Uint32(chunk[p+8 : p+12]))
			nLen := uint64(binary.LittleEndian.Uint32(chunk[p+12 : p+16]))
			flags := binary.LittleEndian.Uint32(chunk[p+16 : p+20])
			if flags&0x0000FFC0 != 0 || rOff > rawLenTotal || rLen > rawLenTotal-rOff || nOff > normLenTotal || nLen > normLenTotal-nOff {
				return fmt.Errorf("%w: doc %d offset/flags invalid", ErrCorruptedIndex, idx+i)
			}
		}
		idx += batch
		rem -= batch
	}
	return nil
}

func readDocsStream(r io.Reader, dst []docMeta, rawLenTotal, normLenTotal uint64) error {
	var buf [20 * 2048]byte
	rem := len(dst)
	pos := 0
	for rem > 0 {
		batch := min(rem, 2048)
		chunk := buf[:batch*20]
		if _, err := io.ReadFull(r, chunk); err != nil {
			return fmt.Errorf("%w: truncated docs section", ErrCorruptedIndex)
		}
		for i := 0; i < batch; i++ {
			p := i * 20
			d := docMeta{
				rawOff:  binary.LittleEndian.Uint32(chunk[p : p+4]),
				rawLen:  binary.LittleEndian.Uint32(chunk[p+4 : p+8]),
				normOff: binary.LittleEndian.Uint32(chunk[p+8 : p+12]),
				normLen: binary.LittleEndian.Uint32(chunk[p+12 : p+16]),
				flags:   binary.LittleEndian.Uint32(chunk[p+16 : p+20]),
			}
			if d.flags&0x0000FFC0 != 0 ||
				uint64(d.rawOff) > rawLenTotal || uint64(d.rawLen) > rawLenTotal-uint64(d.rawOff) ||
				uint64(d.normOff) > normLenTotal || uint64(d.normLen) > normLenTotal-uint64(d.normOff) {
				return fmt.Errorf("%w: doc %d offset/flags invalid", ErrCorruptedIndex, pos+i)
			}
			dst[pos+i] = d
		}
		pos += batch
		rem -= batch
	}
	return nil
}

func validatePostingStream(r io.Reader, entryBytesLen, postBytesLen uint64, docsCount uint32) error {
	nEntries := entryBytesLen / 16
	nPostings := postBytesLen / 4
	var eBuf [16 * 2048]byte
	var prevHash uint64
	rem := nEntries
	seen := uint64(0)
	for rem > 0 {
		batch := min(rem, uint64(2048))
		chunk := eBuf[:batch*16]
		if _, err := io.ReadFull(r, chunk); err != nil {
			return fmt.Errorf("%w: truncated posting entries", ErrCorruptedIndex)
		}
		for i := uint64(0); i < batch; i++ {
			p := i * 16
			h := binary.LittleEndian.Uint64(chunk[p : p+8])
			off := uint64(binary.LittleEndian.Uint32(chunk[p+8 : p+12]))
			cnt := uint64(binary.LittleEndian.Uint32(chunk[p+12 : p+16]))
			if seen+i > 0 && h <= prevHash {
				return fmt.Errorf("%w: unsorted or duplicate posting entry hash", ErrCorruptedIndex)
			}
			prevHash = h
			if off > nPostings || cnt > nPostings-off {
				return fmt.Errorf("%w: posting entry out of bounds", ErrCorruptedIndex)
			}
		}
		seen += batch
		rem -= batch
	}

	var pBuf [4 * 8192]byte
	remP := nPostings
	for remP > 0 {
		batch := min(remP, uint64(8192))
		chunk := pBuf[:batch*4]
		if _, err := io.ReadFull(r, chunk); err != nil {
			return fmt.Errorf("%w: truncated postings", ErrCorruptedIndex)
		}
		for i := uint64(0); i < batch; i++ {
			id := binary.LittleEndian.Uint32(chunk[i*4 : i*4+4])
			if id >= docsCount {
				return fmt.Errorf("%w: posting docID %d >= docsCount %d", ErrCorruptedIndex, id, docsCount)
			}
		}
		remP -= batch
	}
	return nil
}

func readPostingStream(r io.Reader, entryBytesLen, postBytesLen uint64, docsCount uint32) (postingTable, error) {
	nEntries := int(entryBytesLen / 16)
	nPostings := int(postBytesLen / 4)
	if nEntries == 0 && nPostings == 0 {
		return postingTable{}, nil
	}
	entries := make([]postingEntry, nEntries)
	var eBuf [16 * 2048]byte
	var prevHash uint64
	pos := 0
	for pos < nEntries {
		batch := min(nEntries-pos, 2048)
		chunk := eBuf[:batch*16]
		if _, err := io.ReadFull(r, chunk); err != nil {
			return postingTable{}, fmt.Errorf("%w: truncated posting entries", ErrCorruptedIndex)
		}
		for i := 0; i < batch; i++ {
			p := i * 16
			e := postingEntry{
				hash: binary.LittleEndian.Uint64(chunk[p : p+8]),
				off:  binary.LittleEndian.Uint32(chunk[p+8 : p+12]),
				cnt:  binary.LittleEndian.Uint32(chunk[p+12 : p+16]),
			}
			if pos+i > 0 && e.hash <= prevHash {
				return postingTable{}, fmt.Errorf("%w: unsorted posting hash", ErrCorruptedIndex)
			}
			prevHash = e.hash
			if uint64(e.off) > uint64(nPostings) || uint64(e.cnt) > uint64(nPostings)-uint64(e.off) {
				return postingTable{}, fmt.Errorf("%w: posting entry out of bounds", ErrCorruptedIndex)
			}
			entries[pos+i] = e
		}
		pos += batch
	}

	postings := make([]uint32, nPostings)
	var pBuf [4 * 8192]byte
	posP := 0
	for posP < nPostings {
		batch := min(nPostings-posP, 8192)
		chunk := pBuf[:batch*4]
		if _, err := io.ReadFull(r, chunk); err != nil {
			return postingTable{}, fmt.Errorf("%w: truncated postings", ErrCorruptedIndex)
		}
		for i := 0; i < batch; i++ {
			id := binary.LittleEndian.Uint32(chunk[i*4 : i*4+4])
			if id >= docsCount {
				return postingTable{}, fmt.Errorf("%w: posting docID out of bounds", ErrCorruptedIndex)
			}
			postings[posP+i] = id
		}
		posP += batch
	}
	return postingTable{entries: entries, postings: postings}, nil
}

// LoadIndexMemory verifies and loads a serialized rufuzzy index from an in-memory byte slice.
// All headers, versions, SHA-256 checksum, and section/offset bounds are validated BEFORE
// allocating index arenas or posting tables. The returned Index owns copies of its arenas,
// so callers may freely mutate or reuse data afterward.
func LoadIndexMemory(data []byte) (*Index, error) {
	if len(data) < indexPreambleSize {
		return nil, fmt.Errorf("%w: file too short (%d bytes)", ErrInvalidIndex, len(data))
	}
	meta, sections, err := parseAndValidatePreamble(data[:indexPreambleSize], uint64(len(data)))
	if err != nil {
		return nil, err
	}

	// Verify full SHA-256 integrity BEFORE parsing or allocating any payload structures.
	h := sha256.New()
	_, _ = h.Write(data[:indexHeaderHashOff])
	_, _ = h.Write(data[indexHeaderSize:])
	if !bytes.Equal(h.Sum(nil), meta.expectedHash[:]) {
		return nil, fmt.Errorf("%w: SHA-256 mismatch", ErrCorruptedIndex)
	}

	docsCount := meta.docsCount
	rawLenTotal := sections[1].len
	normLenTotal := sections[2].len

	// Pre-validate every docMeta offset, reserved flag bits, and posting entry/docID before allocating.
	docBytes := data[sections[0].off : sections[0].off+sections[0].len]
	for i := uint64(0); i < uint64(docsCount); i++ {
		p := i * 20
		rOff := uint64(binary.LittleEndian.Uint32(docBytes[p : p+4]))
		rLen := uint64(binary.LittleEndian.Uint32(docBytes[p+4 : p+8]))
		nOff := uint64(binary.LittleEndian.Uint32(docBytes[p+8 : p+12]))
		nLen := uint64(binary.LittleEndian.Uint32(docBytes[p+12 : p+16]))
		flags := binary.LittleEndian.Uint32(docBytes[p+16 : p+20])
		if flags&0x0000FFC0 != 0 {
			return nil, fmt.Errorf("%w: doc %d has unknown flag bits", ErrCorruptedIndex, i)
		}
		if rOff > rawLenTotal || rLen > rawLenTotal-rOff || nOff > normLenTotal || nLen > normLenTotal-nOff {
			return nil, fmt.Errorf("%w: doc %d arena offset out of bounds", ErrCorruptedIndex, i)
		}
	}
	for i := 3; i < indexSectionCount; i += 2 {
		if err := validatePostingSection(
			data[sections[i].off:sections[i].off+sections[i].len],
			data[sections[i+1].off:sections[i+1].off+sections[i+1].len],
			docsCount,
		); err != nil {
			return nil, err
		}
	}

	// All integrity and bounds checks passed — now decode cleanly into owned immutable slices.
	idx := &Index{
		opts:      meta.opts,
		docs:      make([]docMeta, int(docsCount)),
		rawArena:  make([]byte, int(rawLenTotal)),
		normArena: make([]byte, int(normLenTotal)),
	}
	for i := uint64(0); i < uint64(docsCount); i++ {
		p := i * 20
		idx.docs[i] = docMeta{
			rawOff:  binary.LittleEndian.Uint32(docBytes[p : p+4]),
			rawLen:  binary.LittleEndian.Uint32(docBytes[p+4 : p+8]),
			normOff: binary.LittleEndian.Uint32(docBytes[p+8 : p+12]),
			normLen: binary.LittleEndian.Uint32(docBytes[p+12 : p+16]),
			flags:   binary.LittleEndian.Uint32(docBytes[p+16 : p+20]),
		}
	}
	copy(idx.rawArena, data[sections[1].off:sections[1].off+sections[1].len])
	copy(idx.normArena, data[sections[2].off:sections[2].off+sections[2].len])

	idx.trigramIdx = decodePostingSection(data[sections[3].off:sections[3].off+sections[3].len], data[sections[4].off:sections[4].off+sections[4].len])
	idx.ruMetaIdx = decodePostingSection(data[sections[5].off:sections[5].off+sections[5].len], data[sections[6].off:sections[6].off+sections[6].len])
	idx.crossKeyIdx = decodePostingSection(data[sections[7].off:sections[7].off+sections[7].len], data[sections[8].off:sections[8].off+sections[8].len])
	idx.crossGramIdx = decodePostingSection(data[sections[9].off:sections[9].off+sections[9].len], data[sections[10].off:sections[10].off+sections[10].len])

	idx.fpHex = hex.EncodeToString(meta.expectedHash[:])
	idx.fpOnce.Do(func() {})
	idx.initScratchPool()
	return idx, nil
}

func validatePostingSection(entryBytes, postBytes []byte, docsCount uint32) error {
	nEntries := len(entryBytes) / 16
	nPostings := uint64(len(postBytes) / 4)
	var prevHash uint64
	for i := 0; i < nEntries; i++ {
		p := i * 16
		h := binary.LittleEndian.Uint64(entryBytes[p : p+8])
		off := uint64(binary.LittleEndian.Uint32(entryBytes[p+8 : p+12]))
		cnt := uint64(binary.LittleEndian.Uint32(entryBytes[p+12 : p+16]))
		if i > 0 && h <= prevHash {
			return fmt.Errorf("%w: unsorted or duplicate posting entry hash", ErrCorruptedIndex)
		}
		prevHash = h
		if off > nPostings || cnt > nPostings-off {
			return fmt.Errorf("%w: posting entry %d out of bounds", ErrCorruptedIndex, i)
		}
	}
	for i := uint64(0); i < nPostings; i++ {
		p := i * 4
		id := binary.LittleEndian.Uint32(postBytes[p : p+4])
		if id >= docsCount {
			return fmt.Errorf("%w: posting docID %d >= docsCount %d", ErrCorruptedIndex, id, docsCount)
		}
	}
	return nil
}

func decodePostingSection(entryBytes, postBytes []byte) postingTable {
	nEntries := len(entryBytes) / 16
	nPostings := len(postBytes) / 4
	if nEntries == 0 && nPostings == 0 {
		return postingTable{}
	}
	entries := make([]postingEntry, nEntries)
	for i := 0; i < nEntries; i++ {
		p := i * 16
		entries[i] = postingEntry{
			hash: binary.LittleEndian.Uint64(entryBytes[p : p+8]),
			off:  binary.LittleEndian.Uint32(entryBytes[p+8 : p+12]),
			cnt:  binary.LittleEndian.Uint32(entryBytes[p+12 : p+16]),
		}
	}
	postings := make([]uint32, nPostings)
	for i := 0; i < nPostings; i++ {
		p := i * 4
		postings[i] = binary.LittleEndian.Uint32(postBytes[p : p+4])
	}
	return postingTable{
		entries:  entries,
		postings: postings,
	}
}
