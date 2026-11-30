package rufuzzy

import (
	"strings"
	"unicode/utf8"
)

// PhoneticOptions configures RuMetaphone phonetic encoding.
type PhoneticOptions struct {
	// AggressiveDevoice folds all voiced/voiceless obstruent pairs (б->п, в->ф, г->к, д->т, ж->ш, з->с)
	// regardless of position. When false, devoicing is applied only word-finally and before voiceless consonants.
	AggressiveDevoice bool
	// DropAdjectiveEnding strips common Russian surname/adjective endings (-овский/-евский/-ский/-цкий)
	// on words longer than 7 runes. Disabled by default to avoid distorting short brands.
	DropAdjectiveEnding bool
}

// DefaultPhoneticOptions returns balanced Russian phonetic options for brand & entity matching.
func DefaultPhoneticOptions() PhoneticOptions {
	return PhoneticOptions{
		AggressiveDevoice: true,
	}
}

var ruVoiceless = map[rune]bool{
	'п': true, 'ф': true, 'к': true, 'т': true, 'ш': true, 'с': true, 'х': true, 'ц': true, 'ч': true, 'щ': true,
}

var ruDevoice = map[rune]rune{
	'б': 'п', 'в': 'ф', 'г': 'к', 'д': 'т', 'ж': 'ш', 'з': 'с',
}

// RuMetaphone returns an improved Russian Metaphone key (word-by-word) based on
// P. Kankovsky (2002) with modern affricate, vowel-reduction, and voicing handling.
// Non-Cyrillic tokens are omitted; use CrossScriptKey for mixed EN/RU entities.
func RuMetaphone(s string) string {
	return RuMetaphoneWithOptions(s, DefaultPhoneticOptions())
}

// RuMetaphoneWithOptions computes the Russian Metaphone key with custom options.
func RuMetaphoneWithOptions(s string, opts PhoneticOptions) string {
	toks := Tokenize(s, DefaultNormalizeOptions())
	if len(toks) == 0 {
		return ""
	}
	parts := make([]string, 0, len(toks))
	for _, tok := range toks {
		code := ruMetaphoneToken(tok, opts)
		if code != "" {
			parts = append(parts, code)
		}
	}
	return strings.Join(parts, " ")
}

func ruMetaphoneToken(tok string, opts PhoneticOptions) string {
	// Keep only Cyrillic letters and digits (if mixed, extract Cyrillic letters)
	var raw []rune
	for _, r := range tok {
		if r == 'ё' {
			r = 'е'
		}
		if r >= 'а' && r <= 'я' {
			if r != 'ъ' && r != 'ь' {
				raw = append(raw, r)
			}
		}
	}
	if len(raw) == 0 {
		return ""
	}

	// 1. Compress adjacent duplicate letters ("аккумулятор" -> "акумулятор")
	s := compressRunes(raw)

	// 2. Optional surname/adjective suffix trimming (strictly measured in runes, not UTF-8 bytes)
	if opts.DropAdjectiveEnding && utf8.RuneCountInString(s) > 7 {
		for _, suf := range []string{"овский", "евский", "ский", "цкий"} {
			if strings.HasSuffix(s, suf) {
				s = s[:len(s)-len(suf)]
				break
			}
		}
	}

	// 3. Consonant clusters, affricates, and silent letters
	replacements := [][2]string{
		{"вств", "ств"},
		{"стн", "сн"},
		{"здн", "зн"},
		{"лнц", "нц"},
		{"рдц", "рц"},
		{"тс", "ц"},
		{"дс", "ц"},
		{"дц", "ц"},
		{"сч", "щ"},
		{"зч", "щ"},
		{"жч", "щ"},
		{"шч", "щ"},
		{"дш", "ч"},
		{"тш", "ч"},
		{"йо", "и"},
		{"ио", "и"},
		{"йе", "и"},
		{"ие", "и"},
		{"йа", "а"},
		{"йу", "у"},
	}
	for _, rep := range replacements {
		s = strings.ReplaceAll(s, rep[0], rep[1])
	}

	// 4. Vowel normalization to 3 acoustic classes:
	//    {о, а} -> А; {е, и, э, ы, я} -> И (unstressed 'я' reduces toward 'и' in Russian, e.g. пятёрочка->питерочка);
	//    {у, ю} -> У; trailing/pre-consonant 'й' dropped (лукойл == лукоил, билайн == билаин).
	rs := []rune(s)
	vbuf := make([]rune, 0, len(rs))
	for i, r := range rs {
		switch r {
		case 'о', 'а':
			vbuf = append(vbuf, 'А')
		case 'я':
			if i == 0 {
				vbuf = append(vbuf, 'А')
			} else {
				vbuf = append(vbuf, 'И')
			}
		case 'е', 'и', 'э', 'ы', 'й':
			vbuf = append(vbuf, 'И')
		case 'у', 'ю':
			vbuf = append(vbuf, 'У')
		default:
			vbuf = append(vbuf, r)
		}
	}

	// 5. Devoicing & sibilant folding (щ -> ш)
	n := len(vbuf)
	for i, r := range vbuf {
		if r == 'щ' {
			vbuf[i] = 'ш'
			continue
		}
		if dv, ok := ruDevoice[r]; ok {
			if opts.AggressiveDevoice || i == n-1 || ruVoiceless[vbuf[i+1]] {
				vbuf[i] = dv
			}
		}
	}

	return strings.ToUpper(compressRunes(vbuf))
}

func compressRunes(rs []rune) string {
	if len(rs) == 0 {
		return ""
	}
	out := make([]rune, 0, len(rs))
	var prev rune
	for i, r := range rs {
		if i > 0 && r == prev {
			continue
		}
		out = append(out, r)
		prev = r
	}
	return string(out)
}
