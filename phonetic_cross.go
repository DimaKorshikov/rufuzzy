package rufuzzy

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

// Unified compact ASCII phonetic alphabet shared by Cyrillic and Latin projections:
//   Vowels:     A (а/о/a/o), I (е/ё/и/э/ы/я/e/i/y), U (у/ю/u/oo/ou)
//   Consonants: P (п/б/p/b), F (ф/в/f/v/w/ph), K (к/г/k/g/c-hard/q),
//               T (т/д/t/d/th), S (с/з/s/z/c-soft), Z (ж/ш/щ/sh/sch/zh),
//               C (ц/ч/дж/ch/ts/tz/j/g-soft), H (х/h/kh),
//               L (л/l), M (м/m), N (н/n), R (р/r)
// Digits are preserved verbatim so model numbers stay distinct in keys.

const maxTokenCrossVariants = 8

// CrossScriptKey returns the primary unified EN<->RU phonetic key for s.
func CrossScriptKey(s string) string {
	keys := CrossScriptKeys(s)
	if len(keys) == 0 {
		return ""
	}
	return keys[0]
}

// CrossScriptKeys returns 1..N compact cross-script phonetic keys for s (multi-key projection)
// using entity normalization (strips corporate legal suffixes and web domains).
// Latin brands with ambiguous cross-language pronunciation (e.g. ch in Bosch/Kärcher/Chanel/Chery,
// x in Xiaomi/Electrolux, silent h in Honor/Grohe/Stihl, silent French endings in Peugeot/Renault/Tissot)
// produce a bounded set of alternative phonetic keys without hardcoding any brand names.
func CrossScriptKeys(s string) []string {
	return CrossScriptKeysWithOptions(s, EntityNormalizeOptions())
}

// CrossScriptKeysWithOptions returns 1..N compact cross-script phonetic keys for s respecting
// opts (while keeping raw diacritics prior to phonetic projection so umlauts and háčeks inform sound).
func CrossScriptKeysWithOptions(s string, opts NormalizeOptions) []string {
	toks := tokenizeForCrossScript(s, opts)
	if len(toks) == 0 {
		return nil
	}

	perTok := make([][]string, 0, len(toks))
	for _, tok := range toks {
		vs := crossTokenKeys(tok)
		if len(vs) > 0 {
			perTok = append(perTok, vs)
		}
	}
	if len(perTok) == 0 {
		return nil
	}
	if len(perTok) == 1 {
		return perTok[0]
	}

	// Combine token variants with a strict cap (at most 12 entity-level keys)
	const maxEntityKeys = 12
	combos := []string{""}
	for _, vs := range perTok {
		next := make([]string, 0, min(maxEntityKeys, len(combos)*len(vs)))
		seen := make(map[string]struct{}, maxEntityKeys)
		for _, prefix := range combos {
			for _, v := range vs {
				cand := v
				if prefix != "" {
					cand = prefix + " " + v
				}
				if _, ok := seen[cand]; ok {
					continue
				}
				seen[cand] = struct{}{}
				next = append(next, cand)
				if len(next) >= maxEntityKeys {
					break
				}
			}
			if len(next) >= maxEntityKeys {
				break
			}
		}
		combos = next
	}
	return combos
}

func crossTokenKeys(tok string) []string {
	hasCyr := HasCyrillic(tok)
	hasLat := HasLatin(tok)
	if hasCyr && !hasLat {
		return crossCyrillicToken(tok)
	}
	if hasLat && !hasCyr {
		return crossLatinToken(tok)
	}
	// Pure digits, non-Latin/non-Cyrillic scripts (e.g. CJK), or symbols pass through verbatim
	// as a literal token so non-ASCII scripts are never silently dropped.
	if !hasCyr && !hasLat {
		return []string{tok}
	}
	// Mixed token (e.g. Cyrillic + Latin after homoglyph pass): project both scripts uniformly
	return crossMixedToken(tok)
}

// crossCyrillicPrimary computes the exact primary (index 0) cross-script phonetic key for a
// pure-Cyrillic normalized string in a single allocation-light pass without branching or
// re-tokenizing raw text (used on the same-script Cyrillic reranking hot path).
func crossCyrillicPrimary(norm string) string {
	if norm == "" {
		return ""
	}
	var out [128]byte
	dst := out[:0]
	var runeStack [64]rune

	rest := norm
	firstWord := true
	for len(rest) > 0 {
		sp := strings.IndexByte(rest, ' ')
		var tok string
		if sp < 0 {
			tok = rest
			rest = ""
		} else {
			tok = rest[:sp]
			rest = rest[sp+1:]
		}
		if tok == "" {
			continue
		}
		if !HasCyrillic(tok) {
			if !firstWord {
				dst = append(dst, ' ')
			}
			dst = append(dst, tok...)
			firstWord = false
			continue
		}
		rs := runeStack[:0]
		for _, r := range tok {
			rs = append(rs, r)
		}
		if !firstWord {
			dst = append(dst, ' ')
		}
		wordStart := len(dst)
		var prevRune rune
		hasPrev := false
		writeKey := func(s string) {
			for k := 0; k < len(s); k++ {
				ch := rune(s[k])
				if hasPrev && ch == prevRune && (ch < '0' || ch > '9') {
					continue
				}
				dst = append(dst, byte(ch))
				prevRune = ch
				hasPrev = true
			}
		}

		n := len(rs)
		for i := 0; i < n; i++ {
			r := rs[i]
			if unicode.IsDigit(r) {
				dst = appendRuneUTF8(dst, r)
				prevRune = r
				hasPrev = true
				continue
			}
			if i+1 < n {
				r2 := rs[i+1]
				matched := true
				switch {
				case (r == 'д' && (r2 == 'ж' || r2 == 'з' || r2 == 'с' || r2 == 'ц')) || (r == 'т' && (r2 == 'с' || r2 == 'ч')):
					writeKey("C")
				case r == 'к' && r2 == 'с':
					writeKey("KS")
				case (r == 'с' || r == 'з' || r == 'ж' || r == 'ш') && r2 == 'ч':
					writeKey("Z")
				case (r == 'й' || r == 'и') && (r2 == 'о' || r2 == 'е'):
					writeKey("I")
				case (r == 'а' || r == 'е' || r == 'о' || r == 'э') && r2 == 'й':
					writeKey("AI")
				case (r == 'а' || r == 'о') && r2 == 'у':
					writeKey("AU")
				default:
					matched = false
				}
				if matched {
					i++
					continue
				}
			}
			switch r {
			case 'ъ', 'ь':
			case 'а', 'о':
				writeKey("A")
			case 'я':
				if i == 0 || (i > 0 && (isCyrVowel(rs[i-1]) || rs[i-1] == 'ь' || rs[i-1] == 'ъ')) || (i+1 < n && isCyrVowel(rs[i+1])) {
					writeKey("IA")
				} else {
					writeKey("A")
				}
			case 'е', 'ё', 'и', 'э', 'ы':
				writeKey("I")
			case 'у', 'ю':
				writeKey("U")
			case 'й':
				if i == 0 {
					writeKey("I")
				}
			case 'б', 'п':
				writeKey("P")
			case 'в', 'ф':
				writeKey("F")
			case 'г', 'к':
				writeKey("K")
			case 'д', 'т':
				writeKey("T")
			case 'з', 'с':
				writeKey("S")
			case 'ж', 'ш', 'щ':
				writeKey("Z")
			case 'ц', 'ч':
				writeKey("C")
			case 'х':
				writeKey("H")
			case 'л':
				writeKey("L")
			case 'м':
				writeKey("M")
			case 'н':
				writeKey("N")
			case 'р':
				writeKey("R")
			default:
				if unicode.IsLetter(r) {
					if !hasPrev || r != prevRune {
						dst = appendRuneUTF8(dst, r)
						prevRune = r
						hasPrev = true
					}
				}
			}
		}
		if len(dst) == wordStart && !firstWord {
			dst = dst[:wordStart-1]
		} else if len(dst) > wordStart {
			firstWord = false
		}
	}
	return string(dst)
}

func crossCyrillicToken(tok string) []string {
	rs := []rune(tok)
	branches := []string{""}
	addOpts := func(opts ...string) {
		branches = expandBranches(branches, opts, maxTokenCrossVariants)
	}

	n := len(rs)
	for i := 0; i < n; i++ {
		r := rs[i]
		if unicode.IsDigit(r) {
			addOpts(string(r))
			continue
		}
		// Two-rune Cyrillic clusters
		if i+1 < n {
			pair := string(rs[i : i+2])
			switch pair {
			case "дж", "дз", "дц", "тч":
				addOpts("C")
				i++
				continue
			case "дс", "тс":
				addOpts("C", "TS")
				i++
				continue
			case "кс":
				addOpts("KS")
				i++
				continue
			case "сч", "зч", "жч", "шч":
				addOpts("Z")
				i++
				continue
			case "йо", "ио", "йе", "ие":
				addOpts("I")
				i++
				continue
			case "ай", "ей", "ой", "эй":
				addOpts("AI", "I")
				i++
				continue
			case "ау":
				addOpts("AU")
				i++
				continue
			case "оу":
				addOpts("AU", "A")
				i++
				continue
			}
		}

		switch r {
		case 'ъ', 'ь':
			// silent
		case 'а', 'о':
			addOpts("A")
		case 'я':
			if i > 0 && (rs[i-1] == 'а' || rs[i-1] == 'о') && i < n-1 {
				// Medial -ая-/-оя- ("маяк", "каяк", "рояль") keeps explicit palatal glide IA
				// so "маяк" does not collapse into "MAK" via AA -> A deduplication.
				addOpts("IA")
			} else if i == 0 || (i > 0 && (isCyrVowel(rs[i-1]) || rs[i-1] == 'ь' || rs[i-1] == 'ъ')) || (i+1 < n && isCyrVowel(rs[i+1])) {
				addOpts("IA", "A")
			} else {
				addOpts("A", "IA")
			}
		case 'е', 'ё', 'и', 'э', 'ы':
			addOpts("I")
		case 'у', 'ю':
			addOpts("U")
		case 'й':
			if i == 0 {
				addOpts("I")
			}
		case 'б', 'п':
			addOpts("P")
		case 'в', 'ф':
			addOpts("F")
		case 'г', 'к':
			addOpts("K")
		case 'д', 'т':
			addOpts("T")
		case 'з', 'с':
			addOpts("S")
		case 'ж', 'ш', 'щ':
			addOpts("Z")
		case 'ц', 'ч':
			addOpts("C")
		case 'х':
			if (i == 0 && i+1 < n && unicode.IsDigit(rs[i+1])) || n == 1 {
				addOpts("H", "KS")
			} else {
				addOpts("H")
			}
		case 'л':
			addOpts("L")
		case 'м':
			addOpts("M")
		case 'н':
			addOpts("N")
		case 'р':
			addOpts("R")
		default:
			if unicode.IsLetter(r) {
				addOpts(string(r))
			}
		}
	}

	return dedupCompressed(branches, maxTokenCrossVariants)
}

func isPronounceableEnOnset(c1, c2 rune) bool {
	switch c1 {
	case 'b', 'p', 'f', 'g':
		return c2 == 'l' || c2 == 'r'
	case 'c':
		return c2 == 'h' || c2 == 'l' || c2 == 'r'
	case 'd':
		return c2 == 'r' || c2 == 'w'
	case 'k':
		return c2 == 'h' || c2 == 'n' || c2 == 'r' || c2 == 'l'
	case 's':
		return c2 == 'c' || c2 == 'h' || c2 == 'k' || c2 == 'l' || c2 == 'm' || c2 == 'n' || c2 == 'p' || c2 == 'q' || c2 == 't' || c2 == 'v' || c2 == 'w'
	case 't':
		return c2 == 'h' || c2 == 'r' || c2 == 'w'
	case 'w':
		return c2 == 'h' || c2 == 'r'
	case 'z':
		return c2 == 'h' || c2 == 'v'
	}
	return false
}

func isPronounceableEnCoda(c1, c2 rune) bool {
	if c1 == c2 {
		return c1 == 'l' || c1 == 's' || c1 == 'f' || c1 == 'n' || c1 == 'd' || c1 == 'g' || c1 == 'p' || c1 == 'z'
	}
	switch c1 {
	case 'c':
		return c2 == 'k' || c2 == 't' || c2 == 'h'
	case 'f':
		return c2 == 't'
	case 'l':
		return c2 == 'd' || c2 == 'f' || c2 == 'k' || c2 == 'm' || c2 == 'p' || c2 == 't' || c2 == 's'
	case 'm':
		return c2 == 'p' || c2 == 's'
	case 'n':
		return c2 == 'd' || c2 == 'g' || c2 == 'k' || c2 == 't' || c2 == 's' || c2 == 'c'
	case 'p':
		return c2 == 't' || c2 == 's'
	case 'r':
		return c2 == 'b' || c2 == 'c' || c2 == 'd' || c2 == 'f' || c2 == 'g' || c2 == 'k' || c2 == 'l' || c2 == 'm' || c2 == 'n' || c2 == 'p' || c2 == 's' || c2 == 't'
	case 's':
		return c2 == 'k' || c2 == 'p' || c2 == 't' || c2 == 'h'
	case 't':
		return c2 == 'h' || c2 == 's'
	case 'w':
		return c2 == 'n' || c2 == 'l'
	}
	return false
}

// isLatinAcronym reports whether a short pure-ASCII Latin letter token (2..5 letters)
// has a consonant-only or phonotactically unpronounceable acronym shape (e.g. "rgb", "bbk",
// "tcl", "lcd", "nfc", "cms", "wrx", "dji", "hdmi", "ibm", "usb", "amd", "cpu", "gpu",
// "atx", "ufc", "espn") rather than an ordinary pronounceable word ("cat", "pro", "and", "sky").
func isLatinAcronym(rs []rune) bool {
	n := len(rs)
	if n < 2 || n > 5 {
		return false
	}
	vowels := 0
	vowelIdx := -1
	for i, r := range rs {
		if r < 'a' || r > 'z' {
			return false
		}
		if r == 'a' || r == 'e' || r == 'i' || r == 'o' || r == 'u' || r == 'y' {
			vowels++
			vowelIdx = i
		}
	}
	if vowels == 0 {
		return true
	}
	if vowels > 1 || n < 3 {
		return false
	}
	if vowelIdx == n-1 {
		if n >= 4 {
			if n == 4 {
				s3 := string(rs[:3])
				if s3 == "str" || s3 == "spr" || s3 == "scr" || s3 == "spl" || s3 == "sch" || s3 == "shr" || s3 == "thr" {
					return false
				}
			}
			return true
		}
		return !isPronounceableEnOnset(rs[0], rs[1])
	}
	if vowelIdx == 0 {
		if n == 4 && (rs[3] == 's' || rs[3] == 't' || rs[3] == 'd' || rs[3] == 'h') && isPronounceableEnCoda(rs[1], rs[2]) {
			return false
		}
		if n >= 4 {
			return true
		}
		return !isPronounceableEnCoda(rs[1], rs[2])
	}
	return false
}

// latinLetterSpelledKey returns the compact unified phonetic key of the Russian letter-by-letter
// pronunciation of an ASCII Latin letter ('a'..'z'). Letters whose Russian reading is multi-word
// ('w' -> "дабл-ю") return "" so callers skip spelled expansion.
func latinLetterSpelledKey(r rune) string {
	switch r {
	case 'a':
		return "AI"
	case 'b':
		return "PI"
	case 'c':
		return "SI"
	case 'd':
		return "TI"
	case 'e':
		return "I"
	case 'f':
		return "IF"
	case 'g':
		return "CI"
	case 'h':
		return "AIC"
	case 'i':
		return "AI"
	case 'j':
		return "CI"
	case 'k':
		return "KAI"
	case 'l':
		return "IL"
	case 'm':
		return "IM"
	case 'n':
		return "IN"
	case 'o':
		return "A"
	case 'p':
		return "PI"
	case 'q':
		return "KU"
	case 'r':
		return "IR"
	case 's':
		return "IS"
	case 't':
		return "TI"
	case 'u':
		return "U"
	case 'v':
		return "FI"
	case 'x':
		return "IKS"
	case 'y':
		return "UAI"
	case 'z':
		return "SIT"
	}
	return ""
}

func latinAcronymSpelledKey(rs []rune) string {
	var b strings.Builder
	b.Grow(len(rs) * 3)
	for _, r := range rs {
		k := latinLetterSpelledKey(r)
		if k == "" {
			return ""
		}
		b.WriteString(k)
	}
	return compressASCII(b.String())
}

func crossLatinToken(tok string) []string {
	if tok == "one" {
		return []string{"AN", "FAN", "UAN"}
	}
	rs := []rune(tok)
	branches := []string{""}
	addOpts := func(opts ...string) {
		branches = expandBranches(branches, opts, maxTokenCrossVariants)
	}

	n := len(rs)
	isAcro := isLatinAcronym(rs)
	for i := 0; i < n; i++ {
		r := rs[i]
		if unicode.IsDigit(r) {
			addOpts(string(r))
			continue
		}

		// 4-letter clusters
		if i+3 < n {
			s4 := string(rs[i : i+4])
			switch s4 {
			case "tsch":
				addOpts("C")
				i += 3
				continue
			case "eaux":
				addOpts("A")
				i += 3
				continue
			case "tion", "sion":
				addOpts("ZN", "SN")
				i += 3
				continue
			case "ture":
				// English word-final "-ture" ("Signature" -> Сигнейчер, "Outventure" -> Аутвенчур,
				// "Future" -> Фьючер) vs literal/Germanic "-тур" ("Nature" -> Натура).
				if i+4 == n && n >= 6 {
					addOpts("TUR", "CUR")
					i += 3
					continue
				}
			}
		}

		// 3-letter clusters
		if i+2 < n {
			s3 := string(rs[i : i+3])
			switch s3 {
			case "sch":
				// English/Greek "sch" before vowel (school -> скул, scheme -> ским) vs German "sch" -> Z (Bosch, Scholl)
				if i+3 < n && isLatVowel(rs[i+3]) {
					addOpts("Z", "SK")
				} else {
					addOpts("Z")
				}
				i += 2
				continue
			case "tch", "dge":
				addOpts("C")
				i += 2
				continue
			case "eau":
				addOpts("A")
				i += 2
				continue
			case "igh":
				addOpts("AI")
				i += 2
				continue
			case "oux":
				addOpts("U")
				i += 2
				continue
			case "oeu":
				addOpts("I", "U")
				i += 2
				continue
			}
		}

		// 2-letter clusters
		if i+1 < n {
			s2 := string(rs[i : i+2])
			switch s2 {
			case "sh", "zh":
				addOpts("Z")
				i++
				continue
			case "ch":
				// Context-aware German/French/English/Polish/Italian reading of "ch"
				if i+2 < n && (rs[i+2] == 'r' || rs[i+2] == 'l') {
					addOpts("K", "H")
				} else if i == 0 {
					addOpts("C", "Z", "K", "H")
				} else {
					addOpts("H", "Z", "C", "K")
				}
				i++
				continue
			case "rz":
				// Polish "rz" -> Z (Chorzów -> Хожув) vs literal RS
				addOpts("RS", "Z")
				i++
				continue
			case "ph":
				addOpts("F")
				i++
				continue
			case "th":
				addOpts("T")
				i++
				continue
			case "kh":
				addOpts("H")
				i++
				continue
			case "ck":
				addOpts("K")
				i++
				continue
			case "gh":
				// Italian De'Longhi -> K; English silent gh -> ""
				addOpts("K", "")
				i++
				continue
			case "qu":
				// English "-quire" (Esquire, Squire, Acquire, Require) is always /kw/ (KF).
				// German/Latin Husqvarna/Liqui -> KF; French/Spanish -> K.
				if i+4 < n && rs[i+2] == 'i' && rs[i+3] == 'r' && rs[i+4] == 'e' {
					addOpts("KF")
				} else {
					addOpts("KF", "K")
				}
				i++
				continue
			case "wh":
				addOpts("F", "U")
				i++
				continue
			case "wr":
				// Silent English initial/pre-vocalic 'w' (write, wrap); preserve 'w' in consonant acronyms (wrx, wr).
				if i+2 < n && isLatVowel(rs[i+2]) {
					addOpts("R")
					i++
					continue
				}
			case "kn":
				// Silent English word-initial 'k' (knight -> найт, knit -> нит); keep KN primary for German brands (Knorr, Knauf).
				if i == 0 && i+2 < n && isLatVowel(rs[i+2]) {
					addOpts("KN", "N")
					i++
					continue
				}
			case "ts", "dz", "ds":
				addOpts("C")
				i++
				continue
			case "tz":
				addOpts("C", "TS")
				i++
				continue
			case "dj":
				addOpts("C")
				i++
				continue
			case "dg":
				// English "dg" -> /dʒ/ (C) only before a front vowel (gadget, bridge, budget), not before a/o/u (Edgar).
				if i+2 < n && isFrontVowel(rs[i+2]) {
					addOpts("C")
					i++
					continue
				}
			case "nj":
				// Slavic Gorenje -> N; English/Japanese Ninja -> NC
				addOpts("N", "NC")
				i++
				continue
			case "gn":
				// Romance palatalized "gn" -> /ɲ/ (N) occurs in French/Italian endings (-gne, -gna,
				// -gno, -gnac, -gnon, -gni except Latinate magni-/igni-/signi-), whereas English and
				// international roots ("Magnum", "Magnolia", "Signal", "magnific") pronounce /gn/ (KN).
				romanceGN := false
				if i+3 == n && (rs[i+2] == 'e' || rs[i+2] == 'a' || rs[i+2] == 'o') {
					romanceGN = true
				} else if i+4 == n && ((rs[i+2] == 'a' && (rs[i+3] == 'c' || rs[i+3] == 'n')) || (rs[i+2] == 'o' && rs[i+3] == 'n')) {
					romanceGN = true
				} else if i+2 < n && rs[i+2] == 'i' {
					latMagni := i >= 2 && rs[i-2] == 'm' && rs[i-1] == 'a'
					latIgni := i == 1 && rs[0] == 'i'
					latSigni := i >= 2 && rs[i-2] == 's' && rs[i-1] == 'i'
					if !latMagni && !latIgni && !latSigni {
						romanceGN = true
					}
				}
				if romanceGN {
					addOpts("N", "KN")
				} else {
					addOpts("KN")
				}
				i++
				continue
			case "ng":
				// Word-final "-nge" (range, monge, orange, lounge, change) is always palatalized
				// /ndʒ/ (NC) or French /nʒ/ (NZ), never hard /ŋg/, so keep both NC and NZ in the
				// top 2 keys indexed by crossGramIdx. Before other front vowels (finger, messenger)
				// fall through to n -> N + g -> K|C|Z; elsewhere retain NK (and final/pre-consonantal N).
				if i+3 == n && rs[i+2] == 'e' {
					addOpts("NC", "NZ", "NK")
					i++
					continue
				}
				if !(i+2 < n && isFrontVowel(rs[i+2])) {
					if i+2 == n || (i+2 < n && !isLatVowel(rs[i+2])) {
						addOpts("NK", "N")
					} else {
						addOpts("NK")
					}
					i++
					continue
				}
			case "cs":
				addOpts("KS", "C")
				i++
				continue
			case "cc":
				if !isAcro {
					if i+2 < n && isFrontVowel(rs[i+2]) {
						addOpts("C", "K")
					} else {
						addOpts("K")
					}
					i++
					continue
				}
			case "ee", "ie":
				addOpts("I")
				i++
				continue
			case "ea":
				addOpts("I", "IA")
				i++
				continue
			case "oo", "ou":
				addOpts("U")
				i++
				continue
			case "au":
				addOpts("AU", "A")
				i++
				continue
			case "aw":
				if i+2 == n || !isLatVowel(rs[i+2]) {
					addOpts("AU", "A")
					i++
					continue
				}
			case "eu":
				// Word-initial "eu-" is routinely transcribed as "ев-/эв-" in Russian (Euro -> Евро, Eurasia -> Евразия).
				if i == 0 {
					addOpts("I", "IF", "U")
				} else {
					addOpts("I", "U")
				}
				i++
				continue
			case "ai", "ay", "ei", "ey":
				addOpts("AI", "I")
				i++
				continue
			case "oi", "oy":
				addOpts("A", "AI")
				i++
				continue
			case "ya":
				addOpts("IA", "A")
				i++
				continue
			case "yu":
				addOpts("U")
				i++
				continue
			case "yo":
				addOpts("A", "IA")
				i++
				continue
			case "ye":
				addOpts("I")
				i++
				continue
			case "er":
				// French silent final "-er" occurs in Russian transcription after -i/-y/-g/-ch
				// (Garnier -> Гарнье, Cartier -> Картье, Rocher -> Роше, Roger -> Роже, Berger -> Берже),
				// not in English "-over/-aver/-ever/-iver/-ter/-der/-ser/-ker" (crossover, driver, server).
				if i+2 == n && n >= 5 {
					prev := rs[i-1]
					if prev == 'i' || prev == 'y' || prev == 'g' || (prev == 'h' && i >= 2 && rs[i-2] == 'c') {
						addOpts("IR", "I")
						i++
						continue
					}
				}
			}
		}

		// Single Latin letter (including diacritics)
		switch r {
		case 'ä':
			addOpts("I", "A")
		case 'ö', 'ø':
			addOpts("I", "A")
		case 'ü':
			addOpts("U")
		case 'š', 'ş', 'ș', 'ž', 'ź', 'ż':
			addOpts("Z")
		case 'č', 'ć':
			addOpts("C")
		case 'ß':
			addOpts("S")
		case 'ç':
			addOpts("S")
		case 'ñ', 'ń', 'ņ', 'ň':
			addOpts("N")
		case 'ł', 'ĺ', 'ļ', 'ľ':
			addOpts("L")
		case 'a', 'o', 'á', 'à', 'â', 'ã', 'å', 'ā', 'ă', 'ą', 'ó', 'ò', 'ô', 'õ', 'ō', 'ŏ', 'ő':
			// English/German "a" in open syllable ("Razer" -> Рейзер, "Acer" -> Эйсер)
			if r == 'a' && i+2 < n && !isLatVowel(rs[i+1]) && rs[i+2] == 'e' {
				addOpts("A", "I")
			} else {
				addOpts("A")
			}
		case 'e', 'é', 'è', 'ê', 'ë', 'ē', 'ĕ', 'ė', 'ę', 'ě':
			// Silent final 'e' in English/French words (Nike, Lacoste, Bridgestone, Grohe)
			if r == 'e' && i == n-1 && n >= 4 {
				addOpts("", "I")
			} else {
				addOpts("I")
			}
		case 'i', 'í', 'ì', 'î', 'ï', 'ĩ', 'ī', 'ĭ', 'į', 'ı':
			// Open syllable English 'i' ("Nike" -> Найк, "Michelin" -> Мишлен)
			if r == 'i' && i+2 < n && !isLatVowel(rs[i+1]) && rs[i+2] == 'e' {
				addOpts("I", "AI")
			} else {
				addOpts("I")
			}
		case 'u', 'ú', 'ù', 'û', 'ũ', 'ū', 'ŭ', 'ů', 'ű', 'ų':
			addOpts("U")
		case 'y', 'ý', 'ÿ':
			if i == 0 || i == n-1 {
				addOpts("I")
			} else {
				addOpts("I", "AI")
			}
		case 'b', 'p':
			addOpts("P")
		case 'f', 'v':
			addOpts("F")
		case 'w':
			addOpts("F", "U")
		case 'k', 'q':
			addOpts("K")
		case 'c':
			if i+1 < n && isFrontVowel(rs[i+1]) {
				if rs[i+1] == 'e' && i+2 < n && rs[i+2] == 'r' {
					addOpts("S", "C", "K")
				} else {
					addOpts("S", "C")
				}
			} else if isAcro && !(i == 1 && rs[0] == 's') {
				// Consonant-heavy Latin acronyms (LCD -> лсд, NFC -> нфс, CMS -> смс, CBD -> сбд, DCD -> дсд, JSC),
				// excluding initial "sc..." ("SCMP") where c -> S would merge with the leading S into "SMP".
				addOpts("K", "S")
			} else {
				addOpts("K")
			}
		case 'g', 'ğ', 'ĝ', 'ġ', 'ģ':
			if (i+1 < n && isFrontVowel(rs[i+1])) || isAcro {
				addOpts("K", "C", "Z")
			} else {
				addOpts("K")
			}
		case 'j':
			// English "j" -> C; French "j" -> Z; Spanish "j" (Navojoa) -> H; German/Slavic "j" -> I
			addOpts("C", "Z", "H", "I")
		case 'd', 't', 'đ', 'ð', 'ď', 'ť', 'ţ', 'ț':
			// French silent final 't' occurs in Russian transcription in "-ot" (Peugeot, Tissot, Merlot),
			// "-et" (Piaget, Breguet, Chevrolet, Moët), "-ault"/"-ult" (Renault, Dassault), and
			// "-ent"/"-ant"/"-ont" (Laurent, Dupont, Croissant) — NOT in English/Germanic "-rt" (Bogart,
			// Smart, Walmart), "-it" (WomanHit, Credit, Reddit), "-st" (Brest, Post), "-at", or "-ut".
			silentFinalT := false
			if r == 't' && i == n-1 && n >= 5 {
				prev := rs[i-1]
				prev2 := rs[i-2]
				switch {
				case prev == 'o' || prev == 'e':
					silentFinalT = true
				case prev == 'l' && prev2 == 'u':
					silentFinalT = true
				case prev == 'n' && (prev2 == 'e' || prev2 == 'a' || prev2 == 'o'):
					silentFinalT = true
				}
			}
			if silentFinalT {
				addOpts("T", "")
			} else {
				addOpts("T")
			}
		case 's', 'ś', 'ŝ':
			if i == 0 && i+1 < n && (rs[i+1] == 't' || rs[i+1] == 'p' || rs[i+1] == 'k') {
				// German/Czech initial st-/sp-/sk- (Stihl -> Штиль, Skoda -> Шкода)
				addOpts("S", "Z")
			} else if i == 0 && i+2 < n && rs[i+1] == 'u' && (rs[i+2] == 'g' || rs[i+2] == 'r') {
				// English initial palatalized su- (sugar -> шуга, sure -> шуа)
				addOpts("S", "Z")
			} else if i == n-1 && ((n >= 4 && rs[i-1] == 'e') || (n >= 5 && rs[i-1] == 'i' && (isLatVowel(rs[i-2]) || n == 5))) {
				// French silent final -s in "-es" (Yves -> Ив), vowel+"-is" (Louis -> Луи,
				// Calais -> Кале, Dubois -> Дюбуа, François -> Франсуа), and 5-letter "-is"
				// (Paris -> Пари, Denis -> Дени), while keeping final 's' pronounced in longer
				// Latin/Greek/international "-is" after a consonant (Solaris, Polaris, Genesis,
				// Novartis, Stellantis) so "Солар" != "Solaris" and "Полар" != "Polaris".
				addOpts("S", "")
			} else {
				addOpts("S")
			}
		case 'z':
			addOpts("S", "C")
		case 'x':
			if (i == 0 && i+1 < n && unicode.IsDigit(rs[i+1])) || n == 1 {
				// Alphanumeric model/brand code ("X5" <-> "Х5", "X7" <-> "Х7", "X-Trail" <-> "Х-Трейл")
				addOpts("KS", "H")
			} else if i == 0 && i+1 < n && !isLatVowel(rs[i+1]) {
				// Consonant-following initial x- (Xbox -> хбокс/иксбокс, Xray -> хрей, Xros -> хрос)
				addOpts("KS", "H", "IKS")
			} else if i == 0 {
				// Chinese pinyin initial 'x' (Xiaomi -> Сяоми / Ксяоми / Шаоми)
				addOpts("S", "KS", "Z")
			} else if isAcro {
				// Visual/code acronym x -> H (WRX -> врх, CMX -> смх, ATX -> атх, MTX -> мтх, XL -> хл)
				addOpts("KS", "H")
			} else {
				// Medial and word-final 'x' is pronounced KS (Axios, Lexus, Electrolux, Interfax,
				// Yandex, Phoenix, Max); French silent -eaux/-oux are handled by cluster rules above.
				addOpts("KS")
			}
		case 'h':
			// Silent 'h' occurs word-initially (Honor, Hermes), word-finally (Sarah, Utah),
			// in final "-he" (Grohe), as lengthening 'h' before sonorants l/m/n/r (Stihl, Kohl,
			// Lehmann, Bahnhof), or after a consonant (Liebherr, Sennheiser), except:
			//  - "nh" before non-'e' vowels where compounds/transcriptions pronounce /h/ (Yonhap, WomanHit, Manhattan);
			//  - medial single "dh" where compounds/toponyms pronounce /h/ (HeadHunter, Goldhofer, Eindhoven),
			//    while keeping word-initial "dh" (Dhaka <-> Дакка, Dharwad <-> Дхарвад) and geminate "ddh"
			//    (Buddha <-> Будда) dual-keyed ("H" / "").
			// Intervocalic medial 'h' (VALEHINO, Yamaha) and 'h' before stops (progoroduhta) stay 'H'.
			silentAfterD := i > 0 && rs[i-1] == 'd' && (i == 1 || rs[i-2] == 'd')
			afterConsSilent := i > 0 && !isLatVowel(rs[i-1]) &&
				(rs[i-1] != 'n' || (i+1 < n && rs[i+1] == 'e')) &&
				(rs[i-1] != 'd' || silentAfterD)
			silentH := i == 0 || i == n-1 ||
				(i+1 == n-1 && rs[i+1] == 'e') ||
				afterConsSilent ||
				(i+1 < n && (rs[i+1] == 'l' || rs[i+1] == 'm' || rs[i+1] == 'n' || rs[i+1] == 'r'))
			if silentH {
				addOpts("H", "")
			} else {
				addOpts("H")
			}
		case 'l':
			addOpts("L")
		case 'm':
			addOpts("M")
		case 'n':
			addOpts("N")
		case 'r', 'ř', 'ŕ', 'ŗ':
			addOpts("R")
		default:
			if unicode.IsLetter(r) {
				addOpts(string(r))
			}
		}
	}

	out := dedupCompressed(branches, maxTokenCrossVariants)
	if n == 1 || isAcro {
		if spelled := latinAcronymSpelledKey(rs); spelled != "" {
			if !containsToken(out, spelled) {
				if len(out) < maxTokenCrossVariants {
					out = append(out, spelled)
				} else {
					out[maxTokenCrossVariants-1] = spelled
				}
			}
		}
	}
	return out
}

func crossMixedToken(tok string) []string {
	var b strings.Builder
	for _, r := range tok {
		if isCyrillicRune(r) {
			ks := crossCyrillicToken(string(r))
			if len(ks) > 0 {
				b.WriteString(ks[0])
			}
		} else if isLatinRune(r) {
			ks := crossLatinToken(string(r))
			if len(ks) > 0 {
				b.WriteString(ks[0])
			}
		} else if unicode.IsDigit(r) || unicode.IsLetter(r) {
			b.WriteRune(r)
		}
	}
	res := compressASCII(b.String())
	if res == "" {
		return nil
	}
	return []string{res}
}

func expandBranches(cur []string, opts []string, limit int) []string {
	if len(opts) == 1 {
		o := opts[0]
		if o == "" {
			return cur
		}
		out := make([]string, len(cur))
		for i, c := range cur {
			out[i] = c + o
		}
		return out
	}
	out := make([]string, 0, min(limit, len(cur)*len(opts)))
	seen := make(map[string]struct{}, limit)
	// Breadth-first by option priority so primary combinations always come first
	for _, o := range opts {
		for _, c := range cur {
			cand := c + o
			if _, ok := seen[cand]; ok {
				continue
			}
			seen[cand] = struct{}{}
			out = append(out, cand)
			if len(out) >= limit {
				return out
			}
		}
	}
	return out
}

func dedupCompressed(branches []string, limit int) []string {
	out := make([]string, 0, min(limit, len(branches)))
	seen := make(map[string]struct{}, len(branches))
	for _, br := range branches {
		c := compressASCII(br)
		if c == "" {
			continue
		}
		if _, ok := seen[c]; ok {
			continue
		}
		seen[c] = struct{}{}
		out = append(out, c)
		if len(out) >= limit {
			break
		}
	}
	return out
}

func compressASCII(s string) string {
	if len(s) == 0 {
		return ""
	}
	if isASCIIString(s) {
		b := make([]byte, 0, len(s))
		var prev byte
		for i := 0; i < len(s); i++ {
			ch := s[i]
			if i > 0 && ch == prev && (ch < '0' || ch > '9') {
				continue
			}
			b = append(b, ch)
			prev = ch
		}
		return string(b)
	}
	var b strings.Builder
	b.Grow(len(s))
	var prev rune
	first := true
	for _, r := range s {
		if !first && r == prev && !unicode.IsDigit(r) {
			continue
		}
		b.WriteRune(r)
		prev = r
		first = false
	}
	return b.String()
}

func isCyrVowel(r rune) bool {
	switch r {
	case 'а', 'о', 'у', 'э', 'ы', 'я', 'ё', 'ю', 'е', 'и':
		return true
	}
	return false
}

func isLatVowel(r rune) bool {
	switch r {
	case 'a', 'e', 'i', 'o', 'u', 'y', 'ä', 'ö', 'ü', 'é', 'è', 'ê', 'ë', 'á', 'à', 'â', 'ó', 'ò', 'ô', 'í', 'ì', 'î', 'ú', 'ù', 'û':
		return true
	}
	return false
}

func isFrontVowel(r rune) bool {
	switch r {
	case 'e', 'i', 'y', 'é', 'è', 'ê', 'ë', 'í', 'ì', 'î', 'ï', 'ä', 'ö':
		return true
	}
	return false
}

// CrossScriptSimilarity computes the maximum weighted similarity in [0, 1] across all
// cross-script phonetic key variants of a and b.
func CrossScriptSimilarity(a, b string) float64 {
	return crossScriptKeysSim(CrossScriptKeys(a), CrossScriptKeys(b))
}

// phoneticKeySimilarity compares two compact ASCII phonetic keys where vowel-to-vowel
// mismatches and closely related consonant classes (C/Z, C/S, S/Z, H/K, I/L, M/N) have lower cost.
func phoneticKeySimilarity(a, b string) float64 {
	if a == b {
		if a == "" {
			return 0.0
		}
		return 1.0
	}
	if a == "" || b == "" {
		return 0.0
	}
	// Compare both token-set alignment and joined no-space form (handles "Суши шоп" <-> "Sushishop", "Сиемреап" <-> "Siem Reap")
	if strings.ContainsRune(a, ' ') || strings.ContainsRune(b, ' ') {
		ta := strings.Fields(a)
		tb := strings.Fields(b)
		best := 0.0
		if len(ta) > 1 || len(tb) > 1 {
			best = phoneticTokenSetSim(ta, tb)
		}
		ja := strings.ReplaceAll(a, " ", "")
		jb := strings.ReplaceAll(b, " ", "")
		if s := weightedASCIIKeySim(ja, jb); s > best {
			best = s
		}
		return best
	}
	return weightedASCIIKeySim(a, b)
}

// crossScriptKeysSim compares precomputed cross-script key slices without re-encoding.
func crossScriptKeysSim(ka, kb []string) float64 {
	if len(ka) == 0 || len(kb) == 0 {
		return 0.0
	}
	best := 0.0
	for i, x := range ka {
		if x == "" {
			continue
		}
		for j, y := range kb {
			if y == "" {
				continue
			}
			sim := phoneticKeySimilarity(x, y)
			// Slightly dampen double-fallback matches where both sides had to pick a
			// secondary/relaxed phonetic variant so primary matches strictly rank first.
			if i > 0 && j > 0 {
				sim *= 0.98
			}
			if sim > best {
				best = sim
				if best >= 1.0 {
					return 1.0
				}
			}
		}
	}
	return best
}

const maxPhoneticTokens = 48

func phoneticTokenSetSim(ta, tb []string) float64 {
	if len(ta) == 0 || len(tb) == 0 {
		return 0.0
	}
	// Count total rune mass across ALL tokens before bounding the greedy matching matrix,
	// so differing trailing tokens beyond maxPhoneticTokens can never produce a false 1.0 match.
	totalLen := 0
	for _, x := range ta {
		totalLen += utf8.RuneCountInString(x)
	}
	for _, y := range tb {
		totalLen += utf8.RuneCountInString(y)
	}
	if totalLen == 0 {
		return 0.0
	}
	if len(ta) > maxPhoneticTokens {
		ta = ta[:maxPhoneticTokens]
	}
	if len(tb) > maxPhoneticTokens {
		tb = tb[:maxPhoneticTokens]
	}
	na, nb := len(ta), len(tb)

	var simsStack [64]float64
	var sims []float64
	if na*nb <= len(simsStack) {
		sims = simsStack[:na*nb]
	} else {
		sims = make([]float64, na*nb)
	}
	for i, x := range ta {
		row := i * nb
		for j, y := range tb {
			sims[row+j] = weightedASCIIKeySim(x, y)
		}
	}

	var usedAStack [16]bool
	var usedBStack [16]bool
	var usedA, usedB []bool
	if na <= len(usedAStack) {
		usedA = usedAStack[:na]
	} else {
		usedA = make([]bool, na)
	}
	if nb <= len(usedBStack) {
		usedB = usedBStack[:nb]
	} else {
		usedB = make([]bool, nb)
	}

	pairs := min(na, nb)
	matchedMass := 0.0
	baseMass := 0.0
	for step := 0; step < pairs; step++ {
		bestI, bestJ := -1, -1
		bestSim := -1.0
		bestWeight := -1
		for i := 0; i < na; i++ {
			if usedA[i] {
				continue
			}
			row := i * nb
			for j := 0; j < nb; j++ {
				if usedB[j] {
					continue
				}
				s := sims[row+j]
				w := utf8.RuneCountInString(ta[i]) + utf8.RuneCountInString(tb[j])
				if s > bestSim || (s == bestSim && w > bestWeight) {
					bestSim = s
					bestWeight = w
					bestI = i
					bestJ = j
				}
			}
		}
		if bestI < 0 || bestSim <= 0 {
			break
		}
		usedA[bestI] = true
		usedB[bestJ] = true
		avgLen := 0.5 * float64(bestWeight)
		matchedMass += bestSim * avgLen
		baseMass += avgLen
	}
	if baseMass <= 0 {
		return 0.0
	}
	unmatchedLen := float64(totalLen) - 2.0*baseMass
	if unmatchedLen < 0 {
		unmatchedLen = 0
	}
	const unmatchedPenalty = 0.25
	sim := matchedMass / (baseMass + unmatchedPenalty*unmatchedLen)
	// When one side carries 2+ extra tokens on a 3+ word name (e.g. "Вашингтон" vs
	// "The Washington Post", "Нью-Йорк" vs "The New York Times"), smoothly compress scores
	// above 0.70 so partial subset matches stay below the 0.80 match threshold while
	// preserving full Top-5 retrieval ranking for partial translations and aliases.
	if max(na, nb) >= 3 && max(na, nb)-min(na, nb) >= 2 && sim > 0.70 {
		sim = 0.70 + 0.30*(sim-0.70)
	}
	return sim
}

func isPhonVowel(ch byte) bool {
	return ch == 'A' || ch == 'I' || ch == 'U'
}

func phonSubCost(x, y byte) float64 {
	if x == y {
		return 0.0
	}
	if isPhonVowel(x) && isPhonVowel(y) {
		return 0.35
	}
	// Closely related phonetic classes across languages
	if x > y {
		x, y = y, x
	}
	switch [2]byte{x, y} {
	case [2]byte{'C', 'Z'}, [2]byte{'C', 'S'}, [2]byte{'S', 'Z'},
		[2]byte{'H', 'K'}, [2]byte{'I', 'L'}, [2]byte{'M', 'N'}:
		return 0.45
	}
	return 1.0
}

func phonInsDelCost(ch byte) float64 {
	if isPhonVowel(ch) {
		return 0.55
	}
	return 1.0
}

func isASCIIString(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= 0x80 {
			return false
		}
	}
	return true
}

func weightedASCIIKeySim(a, b string) float64 {
	na, nb := len(a), len(b)
	if na == 0 && nb == 0 {
		return 1.0
	}
	if na == 0 || nb == 0 {
		return 0.0
	}
	// Non-ASCII literal tokens (e.g. CJK) are compared by runes rather than raw UTF-8 bytes.
	if !isASCIIString(a) || !isASCIIString(b) {
		return DamerauSimilarity(a, b)
	}
	if na < nb {
		a, b = b, a
		na, nb = nb, na
	}
	var dpStack [2 * 65]float64
	var prev, curr []float64
	rowLen := nb + 1
	if 2*rowLen <= len(dpStack) {
		prev = dpStack[:rowLen]
		curr = dpStack[rowLen : 2*rowLen]
		prev[0] = 0
	} else {
		prev = make([]float64, rowLen)
		curr = make([]float64, rowLen)
	}
	for j := 1; j <= nb; j++ {
		prev[j] = prev[j-1] + phonInsDelCost(b[j-1])
	}
	for i := 1; i <= na; i++ {
		ca := a[i-1]
		curr[0] = prev[0] + phonInsDelCost(ca)
		for j := 1; j <= nb; j++ {
			cb := b[j-1]
			del := prev[j] + phonInsDelCost(ca)
			ins := curr[j-1] + phonInsDelCost(cb)
			sub := prev[j-1] + phonSubCost(ca, cb)
			v := del
			if ins < v {
				v = ins
			}
			if sub < v {
				v = sub
			}
			curr[j] = v
		}
		prev, curr = curr, prev
	}
	dist := prev[nb]
	// Denominator uses full string length to avoid over-inflating short keys
	maxLen := float64(max(na, nb))
	sim := 1.0 - dist/maxLen
	if sim < 0 {
		return 0.0
	}
	return sim
}
