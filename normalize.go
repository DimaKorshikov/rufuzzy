package rufuzzy

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

// NormalizeOptions configures entity normalization prior to phonetic encoding or scoring.
// The zero value performs lowercasing and 'ё'->'е' folding only, without fixing homoglyphs,
// folding diacritics, or stripping legal/domain suffixes.
type NormalizeOptions struct {
	// KeepYo preserves Cyrillic 'ё' instead of folding it to 'е'.
	KeepYo bool
	// FixHomoglyphs repairs mixed Latin/Cyrillic homoglyphs inside a single token
	// while protecting standard Roman+Cyrillic sub-indices (e.g. "Iа", "IIб").
	FixHomoglyphs bool
	// FoldDiacritics folds Latin diacritics and umlauts (ä->a, ö->o, ü->u, é->e, ß->ss, etc.).
	FoldDiacritics bool
	// StripLegalSuffixes removes common RU/EN/DE/FR organizational legal forms
	// (ООО, АО, ПАО, ИП, ГК, ТД, Ltd, LLC, Inc, GmbH, etc., plus trailing 2-letter
	// corporate forms such as AG/SA/KG when preceded by a non-numeric entity token).
	StripLegalSuffixes bool
	// StripDomainSuffixes removes trailing web domain suffixes (.ru, .ру, .com, .рф).
	StripDomainSuffixes bool
}

// DefaultNormalizeOptions returns conservative normalization without stripping legal suffixes.
func DefaultNormalizeOptions() NormalizeOptions {
	return NormalizeOptions{
		FixHomoglyphs:  true,
		FoldDiacritics: true,
	}
}

// ProductNormalizeOptions returns normalization tuned for product titles, SKUs, and model names
// (preserves legal-looking tokens such as "kg", "ag", "co" that can denote units or specs).
func ProductNormalizeOptions() NormalizeOptions {
	return NormalizeOptions{
		FixHomoglyphs:       true,
		FoldDiacritics:      true,
		StripLegalSuffixes:  false,
		StripDomainSuffixes: true,
	}
}

// EntityNormalizeOptions returns normalization tuned for brands and organizations.
func EntityNormalizeOptions() NormalizeOptions {
	return NormalizeOptions{
		FixHomoglyphs:       true,
		FoldDiacritics:      true,
		StripLegalSuffixes:  true,
		StripDomainSuffixes: true,
	}
}

// legalSuffixes contains unambiguous corporate legal forms stripped from any token position
// when at least one other token remains.
var legalSuffixes = map[string]struct{}{
	// Russian organizational & corporate forms (excluding ambiguous tokens like "пк")
	"ооо": {}, "оао": {}, "зао": {}, "пао": {}, "ао": {}, "ип": {},
	"гк": {}, "тд": {}, "нк": {}, "гмк": {}, "стд": {}, "нпо": {},
	"нии": {}, "фгуп": {}, "муп": {}, "ано": {}, "чп": {}, "тоо": {},
	"кфх": {}, "снт": {}, "тсж": {}, "жск": {},
	// International corporate legal forms
	"ltd": {}, "limited": {}, "llc": {}, "inc": {}, "incorporated": {},
	"corp": {}, "corporation": {}, "gmbh": {}, "company": {},
	"sas": {}, "sarl": {}, "spa": {}, "srl": {}, "oyj": {},
	"asa": {}, "plc": {}, "llp": {}, "kgaa": {}, "ohg": {}, "pte": {},
	"fzco": {}, "fze": {},
}

// trailingLegalSuffixes contains short 2-letter corporate forms that may collide with units
// or ordinary words (e.g. "5 kg"). They are stripped only from the end of a multi-token name
// when the preceding token contains no digits and at least one alphabetic token remains.
var trailingLegalSuffixes = map[string]struct{}{
	"ag": {}, "co": {}, "kg": {}, "bv": {}, "nv": {}, "sa": {},
	"oy": {}, "ab": {}, "as": {}, "lp": {}, "ug": {}, "од": {},
}

var domainSuffixes = []string{
	".ру", ".ru", ".рф", ".su", ".by", ".kz",
	".com", ".net", ".org", ".tv", ".io", ".me", ".fm", ".ai", ".info", ".biz",
}

var latToCyrHomoglyph = map[rune]rune{
	'a': 'а', 'c': 'с', 'e': 'е', 'h': 'н', 'k': 'к',
	'm': 'м', 'o': 'о', 'p': 'р', 't': 'т', 'x': 'х', 'y': 'у',
}

var cyrToLatHomoglyph = map[rune]rune{
	'а': 'a', 'с': 'c', 'е': 'e', 'н': 'h', 'к': 'k',
	'м': 'm', 'о': 'o', 'р': 'p', 'т': 't', 'х': 'x', 'у': 'y',
}

func isCyrillicRune(r rune) bool {
	return (r >= 'а' && r <= 'я') || r == 'ё' || (r >= 'А' && r <= 'Я') || r == 'Ё'
}

func isLatinRune(r rune) bool {
	return (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') ||
		(r >= 0x00C0 && r <= 0x024F && r != 0x00D7 && r != 0x00F7)
}

// HasCyrillic reports whether s contains at least one Cyrillic letter.
func HasCyrillic(s string) bool {
	for _, r := range s {
		if isCyrillicRune(r) {
			return true
		}
	}
	return false
}

// HasLatin reports whether s contains at least one Latin letter (including Latin diacritics).
func HasLatin(s string) bool {
	for _, r := range s {
		if isLatinRune(r) {
			return true
		}
	}
	return false
}

// IsCrossScriptPair reports whether one string is predominantly Cyrillic and the other is Latin.
func IsCrossScriptPair(a, b string) bool {
	aCyr, aLat := HasCyrillic(a), HasLatin(a)
	bCyr, bLat := HasCyrillic(b), HasLatin(b)
	return (aCyr && !aLat && bLat && !bCyr) || (bCyr && !bLat && aLat && !aCyr) ||
		(aCyr && bLat && (!aLat || !bCyr)) || (bCyr && aLat && (!bLat || !aCyr))
}

func isRomanCyrSubindex(token string) bool {
	rs := []rune(token)
	if len(rs) < 2 || len(rs) > 5 {
		return false
	}
	last := rs[len(rs)-1]
	if last < 'а' || last > 'я' {
		return false
	}
	for _, r := range rs[:len(rs)-1] {
		switch r {
		case 'I', 'V', 'X':
		default:
			return false
		}
	}
	return true
}

func fixTokenHomoglyphs(orig string) string {
	if isRomanCyrSubindex(orig) {
		return orig
	}
	lower := strings.ToLower(orig)
	rs := []rune(lower)
	var cyrCount, latCount int
	for _, r := range rs {
		if isCyrillicRune(r) {
			cyrCount++
		} else if isLatinRune(r) {
			latCount++
		}
	}
	if cyrCount == 0 || latCount == 0 {
		return lower
	}
	allLatHomoglyph := true
	allCyrHomoglyph := true
	for _, r := range rs {
		if isLatinRune(r) {
			if _, ok := latToCyrHomoglyph[r]; !ok {
				allLatHomoglyph = false
			}
		} else if isCyrillicRune(r) {
			if _, ok := cyrToLatHomoglyph[r]; !ok {
				allCyrHomoglyph = false
			}
		}
	}
	// If only one side consists purely of homoglyphs, the other side has unique script letters
	// (e.g. "рrо" has unique Latin 'r' -> repair to Latin "pro"; "5cм" has unique Cyrillic 'м' -> "5см").
	toCyr := false
	if allLatHomoglyph && !allCyrHomoglyph {
		toCyr = true
	} else if allCyrHomoglyph && !allLatHomoglyph {
		toCyr = false
	} else if allLatHomoglyph && allCyrHomoglyph {
		toCyr = cyrCount >= latCount
	} else {
		return lower
	}
	if toCyr {
		for i, r := range rs {
			if rep, ok := latToCyrHomoglyph[r]; ok {
				rs[i] = rep
			}
		}
		return string(rs)
	}
	for i, r := range rs {
		if rep, ok := cyrToLatHomoglyph[r]; ok {
			rs[i] = rep
		}
	}
	return string(rs)
}

func foldLatinDiacritic(r rune) string {
	switch r {
	case 'á', 'à', 'â', 'ã', 'å', 'ā', 'ă', 'ą', 'ä':
		return "a"
	case 'é', 'è', 'ê', 'ë', 'ē', 'ĕ', 'ė', 'ę', 'ě':
		return "e"
	case 'í', 'ì', 'î', 'ï', 'ĩ', 'ī', 'ĭ', 'į', 'ı':
		return "i"
	case 'ó', 'ò', 'ô', 'õ', 'ø', 'ō', 'ŏ', 'ő', 'ö':
		return "o"
	case 'ú', 'ù', 'û', 'ü', 'ũ', 'ū', 'ŭ', 'ů', 'ű', 'ų':
		return "u"
	case 'ý', 'ÿ':
		return "y"
	case 'ç', 'ć', 'ĉ', 'ċ', 'č':
		return "c"
	case 'ñ', 'ń', 'ņ', 'ň':
		return "n"
	case 'ł', 'ĺ', 'ļ', 'ľ':
		return "l"
	case 'ß':
		return "ss"
	case 'ś', 'ŝ', 'ş', 'š', 'ș':
		return "s"
	case 'ź', 'ż', 'ž':
		return "z"
	case 'ğ', 'ĝ', 'ġ', 'ģ':
		return "g"
	case 'đ', 'ð', 'ď':
		return "d"
	case 'ř', 'ŕ', 'ŗ':
		return "r"
	case 'ť', 'ţ', 'ț':
		return "t"
	case 'æ':
		return "ae"
	case 'œ':
		return "oe"
	default:
		return string(r)
	}
}

func foldStringDiacritics(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		if r < 128 || isCyrillicRune(r) {
			b.WriteRune(r)
		} else {
			b.WriteString(foldLatinDiacritic(r))
		}
	}
	return b.String()
}

func isDirectHyphen(r rune) bool {
	switch r {
	case '-', '\u2010', '\u2011', '\u2013', '\u2014':
		return true
	default:
		return false
	}
}

// nfdComposeMap recomposes NFD (base letter + combining Mn mark) into the canonical NFC
// precomposed rune for all Latin/Cyrillic characters with phonetic or diacritic handling,
// keeping NFC and NFD inputs identical while eliding standalone stress marks (e.g. U+0301 on Russian vowels).
var nfdComposeMap = map[[2]rune]rune{
	{'a', '\u0300'}: 'à', {'e', '\u0300'}: 'è', {'i', '\u0300'}: 'ì', {'o', '\u0300'}: 'ò', {'u', '\u0300'}: 'ù',
	{'a', '\u0301'}: 'á', {'c', '\u0301'}: 'ć', {'e', '\u0301'}: 'é', {'i', '\u0301'}: 'í', {'l', '\u0301'}: 'ĺ',
	{'n', '\u0301'}: 'ń', {'o', '\u0301'}: 'ó', {'r', '\u0301'}: 'ŕ', {'s', '\u0301'}: 'ś', {'u', '\u0301'}: 'ú',
	{'y', '\u0301'}: 'ý', {'z', '\u0301'}: 'ź',
	{'a', '\u0302'}: 'â', {'c', '\u0302'}: 'ĉ', {'e', '\u0302'}: 'ê', {'g', '\u0302'}: 'ĝ', {'i', '\u0302'}: 'î',
	{'o', '\u0302'}: 'ô', {'s', '\u0302'}: 'ŝ', {'u', '\u0302'}: 'û',
	{'a', '\u0303'}: 'ã', {'i', '\u0303'}: 'ĩ', {'n', '\u0303'}: 'ñ', {'o', '\u0303'}: 'õ', {'u', '\u0303'}: 'ũ',
	{'a', '\u0304'}: 'ā', {'e', '\u0304'}: 'ē', {'i', '\u0304'}: 'ī', {'o', '\u0304'}: 'ō', {'u', '\u0304'}: 'ū',
	{'a', '\u0306'}: 'ă', {'e', '\u0306'}: 'ĕ', {'g', '\u0306'}: 'ğ', {'i', '\u0306'}: 'ĭ', {'o', '\u0306'}: 'ŏ',
	{'u', '\u0306'}: 'ŭ', {'и', '\u0306'}: 'й',
	{'c', '\u0307'}: 'ċ', {'e', '\u0307'}: 'ė', {'g', '\u0307'}: 'ġ', {'z', '\u0307'}: 'ż',
	{'a', '\u0308'}: 'ä', {'e', '\u0308'}: 'ë', {'i', '\u0308'}: 'ï', {'o', '\u0308'}: 'ö', {'u', '\u0308'}: 'ü',
	{'y', '\u0308'}: 'ÿ', {'е', '\u0308'}: 'ё',
	{'a', '\u030a'}: 'å', {'u', '\u030a'}: 'ů',
	{'o', '\u030b'}: 'ő', {'u', '\u030b'}: 'ű',
	{'c', '\u030c'}: 'č', {'d', '\u030c'}: 'ď', {'e', '\u030c'}: 'ě', {'l', '\u030c'}: 'ľ', {'n', '\u030c'}: 'ň',
	{'r', '\u030c'}: 'ř', {'s', '\u030c'}: 'š', {'t', '\u030c'}: 'ť', {'z', '\u030c'}: 'ž',
	{'s', '\u0326'}: 'ș', {'t', '\u0326'}: 'ț',
	{'c', '\u0327'}: 'ç', {'g', '\u0327'}: 'ģ', {'l', '\u0327'}: 'ļ', {'n', '\u0327'}: 'ņ', {'r', '\u0327'}: 'ŗ',
	{'s', '\u0327'}: 'ş', {'t', '\u0327'}: 'ţ',
	{'a', '\u0328'}: 'ą', {'e', '\u0328'}: 'ę', {'i', '\u0328'}: 'į', {'u', '\u0328'}: 'ų',
}

// splitRawTokens splits s into alphanumeric tokens while preserving inner slashes/dots
// in numeric dimensions/specs (e.g., "205/55", "2.0") and brand abbreviations ("м.видео").
func splitRawTokens(s string, stripDomains bool) []string {
	tokens, _ := splitRawTokensWithHyphen(s, stripDomains)
	return tokens
}

// splitRawTokensWithHyphen works like splitRawTokens and additionally reports, for each
// returned token i, whether it was separated from token i-1 by a single direct hyphen/dash
// without surrounding spaces (e.g. "S-24V" -> hyphenBefore[1]=true, "K 220V" -> false).
func splitRawTokensWithHyphen(s string, stripDomains bool) ([]string, []bool) {
	var tokens []string
	var hyphenBefore []bool
	var cur []rune
	rs := []rune(s)
	n := len(rs)

	justFlushed := false
	sepCount := 0
	sepHyphen := false
	curHyphenBefore := false

	flush := func() {
		if len(cur) == 0 {
			return
		}
		tok := string(cur)
		cur = cur[:0]
		hb := curHyphenBefore
		curHyphenBefore = false
		if stripDomains {
			low := strings.ToLower(tok)
			for _, dom := range domainSuffixes {
				if strings.HasSuffix(low, dom) && utf8.RuneCountInString(low[:len(low)-len(dom)]) >= 2 {
					tok = tok[:len(tok)-len(dom)]
					break
				}
			}
		}
		// Keep dotted numeric specs like "2.0" and slash dimensions like "205/55";
		// fold brand apostrophes and single-letter dot prefixes ("м.видео" -> "мвидео", "l'oreal" -> "loreal").
		tok = strings.Trim(tok, ".-/'’`")
		if tok != "" {
			tokens = append(tokens, tok)
			hyphenBefore = append(hyphenBefore, hb)
			justFlushed = true
			sepCount = 0
			sepHyphen = true
		} else {
			justFlushed = false
			sepCount = 0
			sepHyphen = false
		}
	}

	for i := 0; i < n; i++ {
		r := rs[i]
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			if len(cur) == 0 {
				curHyphenBefore = justFlushed && sepCount == 1 && sepHyphen
			}
			cur = append(cur, r)
			continue
		}
		// Recompose NFD combining marks (unicode.Mn) into precomposed NFC letters so phonetically
		// significant diacritics ("C\u030Capek" == "Čapek", "S\u030Ckoda" == "Škoda", "и\u0306" == "й")
		// match NFC identically, while standalone stress marks ("Кристиа\u0301н") do not split tokens.
		if unicode.Is(unicode.Mn, r) && len(cur) > 0 && unicode.IsLetter(cur[len(cur)-1]) {
			prev := cur[len(cur)-1]
			if comp, ok := nfdComposeMap[[2]rune{unicode.ToLower(prev), r}]; ok {
				if unicode.IsUpper(prev) {
					comp = unicode.ToUpper(comp)
				}
				cur[len(cur)-1] = comp
			}
			continue
		}
		// Preserve apostrophe inside brand names ("L'Oréal", "De'Longhi") by eliding it
		if (r == '\'' || r == '’' || r == '`') && len(cur) > 0 && i+1 < n && unicode.IsLetter(rs[i+1]) {
			continue
		}
		// Preserve decimal/version dot between digits ("2.0", "3.0") or domain suffix (".ru")
		if r == '.' && len(cur) > 0 && i+1 < n {
			prev := cur[len(cur)-1]
			next := rs[i+1]
			if unicode.IsDigit(prev) && unicode.IsDigit(next) {
				cur = append(cur, r)
				continue
			}
			// Preserve ".ru" / ".ру" / ".su" / ".com" so stripDomains can strip it cleanly
			if stripDomains && (unicode.IsLetter(prev) || unicode.IsDigit(prev)) && unicode.IsLetter(next) {
				rest := strings.ToLower(string(rs[i:]))
				isDom := false
				for _, dom := range domainSuffixes {
					if rest == dom {
						isDom = true
						break
					}
					if strings.HasPrefix(rest, dom) {
						tail := rest[len(dom):]
						after, afterSize := utf8.DecodeRuneInString(tail)
						if !unicode.IsLetter(after) && !unicode.IsDigit(after) {
							if after != '.' {
								isDom = true
								break
							}
							// Allow sentence-ending period ("KrasnodarMedia.su." / "KrasnodarMedia.su. Далее"),
							// while keeping interior segments of multi-part domains ("foo.ru.com") intact.
							if len(tail) == afterSize {
								isDom = true
								break
							}
							nextAfterDot, _ := utf8.DecodeRuneInString(tail[afterSize:])
							if !unicode.IsLetter(nextAfterDot) && !unicode.IsDigit(nextAfterDot) {
								isDom = true
								break
							}
						}
					}
				}
				if isDom {
					cur = append(cur, r)
					continue
				}
			}
			// Brand prefix like "М.Видео" -> join single Cyrillic/Latin letter + dot + word
			if len(cur) == 1 && unicode.IsLetter(prev) && unicode.IsLetter(next) {
				continue
			}
		}
		// Preserve slash between digits ("205/55", "8/256")
		if r == '/' && len(cur) > 0 && i+1 < n && unicode.IsDigit(cur[len(cur)-1]) && unicode.IsDigit(rs[i+1]) {
			cur = append(cur, r)
			continue
		}
		flush()
		sepCount++
		if !isDirectHyphen(r) {
			sepHyphen = false
		}
	}
	flush()
	return tokens, hyphenBefore
}

// multiCharMeasurementUnits lists unambiguous multi-character SI/IT unit suffixes that can
// safely be separated from an attached leading number during tokenization ("5kg" -> "5 kg",
// "16гб" -> "16 гб", "200мл" -> "200 мл") without affecting single-letter brand/model codes
// such as "3M", "5G", or "A4".
var multiCharMeasurementUnits = map[string]struct{}{
	"кг": {}, "kg": {}, "гр": {}, "мг": {}, "mg": {},
	"мл": {}, "ml": {}, "мм": {}, "mm": {}, "см": {}, "cm": {},
	"вт": {}, "квт": {}, "kw": {}, "мач": {}, "mah": {},
	"гб": {}, "gb": {}, "мб": {}, "mb": {}, "тб": {}, "tb": {},
	"гц": {}, "hz": {}, "мгц": {}, "mhz": {}, "ггц": {}, "ghz": {},
}

func splitAttachedMultiCharUnit(tok string) (num, unit string, ok bool) {
	i := 0
	hasDigit := false
	for i < len(tok) {
		ch := tok[i]
		if ch >= '0' && ch <= '9' {
			hasDigit = true
			i++
		} else if (ch == '.' || ch == '/') && hasDigit {
			i++
		} else {
			break
		}
	}
	if !hasDigit || i == len(tok) {
		return "", "", false
	}
	suffix := tok[i:]
	if _, exists := multiCharMeasurementUnits[suffix]; exists {
		return tok[:i], suffix, true
	}
	return "", "", false
}

// Tokenize normalizes s and returns its canonical tokens.
func Tokenize(s string, opts NormalizeOptions) []string {
	out, _ := tokenizeWithHyphen(s, opts)
	return out
}

// tokenizeForCrossScript tokenizes s while preserving raw diacritics on entity words so
// umlauts and háčeks inform phonetic projection, while still stripping legal forms whose
// diacritic-folded spelling matches legalSuffixes/trailingLegalSuffixes when opts.FoldDiacritics
// and opts.StripLegalSuffixes are enabled (e.g. "Газпрон Sàrl" -> "газпрон", matching Tokenize).
func tokenizeForCrossScript(s string, opts NormalizeOptions) []string {
	foldLegal := opts.FoldDiacritics
	raw, rawHyphen := splitRawTokensWithHyphen(s, opts.StripDomainSuffixes)
	if len(raw) == 0 {
		return nil
	}
	out := make([]string, 0, len(raw))
	hyphs := make([]bool, 0, len(raw))
	droppedPrev := false
	for i, tok := range raw {
		if opts.FixHomoglyphs {
			tok = fixTokenHomoglyphs(tok)
		} else {
			tok = strings.ToLower(tok)
		}
		if !opts.KeepYo {
			tok = strings.ReplaceAll(tok, "ё", "е")
		}
		if tok != "" {
			hb := rawHyphen[i] && !droppedPrev && len(out) > 0
			out = append(out, tok)
			hyphs = append(hyphs, hb)
			droppedPrev = false
		} else {
			droppedPrev = true
		}
	}
	if opts.StripLegalSuffixes && len(out) > 1 {
		out, _ = stripLegalTokensWithHyphenFold(out, hyphs, foldLegal)
	}
	return out
}

func tokenizeWithHyphen(s string, opts NormalizeOptions) ([]string, []bool) {
	raw, rawHyphen := splitRawTokensWithHyphen(s, opts.StripDomainSuffixes)
	if len(raw) == 0 {
		return nil, nil
	}
	out := make([]string, 0, len(raw))
	hyphs := make([]bool, 0, len(raw))
	droppedPrev := false
	for i, tok := range raw {
		if opts.FixHomoglyphs {
			tok = fixTokenHomoglyphs(tok)
		} else {
			tok = strings.ToLower(tok)
		}
		if !opts.KeepYo {
			tok = strings.ReplaceAll(tok, "ё", "е")
		}
		if opts.FoldDiacritics {
			tok = foldStringDiacritics(tok)
		}
		if tok != "" {
			hb := rawHyphen[i] && !droppedPrev && len(out) > 0
			out = append(out, tok)
			hyphs = append(hyphs, hb)
			droppedPrev = false
		} else {
			droppedPrev = true
		}
	}
	if opts.StripLegalSuffixes && len(out) > 1 {
		out, hyphs = stripLegalTokensWithHyphenFold(out, hyphs, false)
	}
	return out, hyphs
}

func tokenHasDigit(s string) bool {
	for _, r := range s {
		if unicode.IsDigit(r) {
			return true
		}
	}
	return false
}

func tokenHasLetter(s string) bool {
	for _, r := range s {
		if unicode.IsLetter(r) {
			return true
		}
	}
	return false
}

func stripLegalTokensWithHyphenFold(toks []string, hyphs []bool, foldLegal bool) ([]string, []bool) {
	legalKey := func(tok string) string {
		if foldLegal {
			return foldStringDiacritics(tok)
		}
		return tok
	}
	cur := make([]string, len(toks))
	copy(cur, toks)
	curH := make([]bool, len(hyphs))
	copy(curH, hyphs)

	// 0. Strip compound Free-Zone corporate forms ("FZ-LLC", "FZ-CO", "FZ CO") before trailing
	// stripping removes "co" alone, leaving model tokens like "Yamaha FZ" and bare "FZ-CO" intact.
	if len(cur) > 2 {
		filtered := make([]string, 0, len(cur))
		filteredH := make([]bool, 0, len(cur))
		droppedPrev := false
		for i := 0; i < len(cur); i++ {
			if i+1 < len(cur) && legalKey(cur[i]) == "fz" {
				nextK := legalKey(cur[i+1])
				if nextK == "llc" || nextK == "co" {
					droppedPrev = true
					i++
					continue
				}
			}
			hb := curH[i] && !droppedPrev && len(filtered) > 0
			filtered = append(filtered, cur[i])
			filteredH = append(filteredH, hb)
			droppedPrev = false
		}
		hasAlpha := false
		for _, t := range filtered {
			if tokenHasLetter(t) {
				hasAlpha = true
				break
			}
		}
		if hasAlpha && len(filtered) < len(cur) {
			cur = filtered
			curH = filteredH
		}
	}

	// 1. Iteratively strip trailing ambiguous 2-letter legal forms (e.g. "Bosch GmbH & Co. KG",
	// "Siemens AG") only when preceded by a non-numeric token and an alphabetic token remains.
	for len(cur) > 1 {
		last := legalKey(cur[len(cur)-1])
		if _, isTrail := trailingLegalSuffixes[last]; !isTrail {
			break
		}
		prev := cur[len(cur)-2]
		if tokenHasDigit(prev) {
			break
		}
		hasAlphaPrefix := false
		for _, t := range cur[:len(cur)-1] {
			if tokenHasLetter(t) {
				hasAlphaPrefix = true
				break
			}
		}
		if !hasAlphaPrefix {
			break
		}
		cur = cur[:len(cur)-1]
		curH = curH[:len(curH)-1]
	}

	// 2. Strip unambiguous legal forms from any position, preserving at least one token.
	if len(cur) > 1 {
		filtered := make([]string, 0, len(cur))
		filteredH := make([]bool, 0, len(cur))
		droppedPrev := false
		for i, tok := range cur {
			_, isLegal := legalSuffixes[legalKey(tok)]
			if !isLegal {
				hb := curH[i] && !droppedPrev && len(filtered) > 0
				filtered = append(filtered, tok)
				filteredH = append(filteredH, hb)
				droppedPrev = false
			} else {
				droppedPrev = true
			}
		}
		if len(filtered) > 0 {
			cur = filtered
			curH = filteredH
		}
	}

	// 3. One final trailing pass for forms revealed after stripping middle tokens (e.g. "Co. Ltd.").
	for len(cur) > 1 {
		last := legalKey(cur[len(cur)-1])
		if _, isTrail := trailingLegalSuffixes[last]; !isTrail {
			break
		}
		if tokenHasDigit(cur[len(cur)-2]) {
			break
		}
		cur = cur[:len(cur)-1]
		curH = curH[:len(curH)-1]
	}
	return cur, curH
}

// Normalize applies DefaultNormalizeOptions and returns space-joined tokens.
func Normalize(s string) string {
	return NormalizeEntity(s, DefaultNormalizeOptions())
}

// NormalizeEntity normalizes s according to opts and returns space-joined tokens.
func NormalizeEntity(s string, opts NormalizeOptions) string {
	return strings.Join(Tokenize(s, opts), " ")
}

// ExtractNumericTokens returns normalized tokens containing digits (models, generations, specs)
// such as "14", "4060", "205/55", "2.0", "s23", "k5", "12v", "ddr4", "m3".
func ExtractNumericTokens(s string) []string {
	toks := Tokenize(s, DefaultNormalizeOptions())
	var nums []string
	for _, tok := range toks {
		hasDigit := false
		for _, r := range tok {
			if unicode.IsDigit(r) {
				hasDigit = true
				break
			}
		}
		if hasDigit {
			// Normalize Cyrillic model prefix + digits (e.g. "к5" -> "k5", "м3" -> "m3")
			rs := []rune(tok)
			for i, r := range rs {
				if rep, ok := cyrToLatHomoglyph[r]; ok {
					rs[i] = rep
				}
			}
			nums = append(nums, string(rs))
		}
	}
	return nums
}
