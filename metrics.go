package rufuzzy

import (
	"math"
	"sort"
	"strings"
)

// WeightOptions configures edit costs for WeightedDamerau.
// Each field must be finite and positive in (0, 1]; any zero, negative, or non-finite field
// falls back independently to DefaultWeightOptions() so partial overrides stay well-behaved
// and WeightedDamerau always returns a similarity in [0, 1].
type WeightOptions struct {
	TranspositionCost float64 // adjacent swap cost (default 0.55)
	PhoneticSubCost   float64 // acoustically similar pair substitution cost (default 0.35)
	KeyboardSubCost   float64 // adjacent ЙЦУКЕН / QWERTY key substitution cost (default 0.60)
	DoubleCharCost    float64 // inserting/deleting a repeated adjacent letter (default 0.40)
}

// DefaultWeightOptions returns balanced Russian/EN edit weights.
func DefaultWeightOptions() WeightOptions {
	return WeightOptions{
		TranspositionCost: 0.55,
		PhoneticSubCost:   0.35,
		KeyboardSubCost:   0.60,
		DoubleCharCost:    0.40,
	}
}

func sanitizeWeightCost(v, def float64) float64 {
	if math.IsNaN(v) || math.IsInf(v, 0) || v <= 0 {
		return def
	}
	if v > 1.0 {
		return 1.0
	}
	return v
}

func sanitizeWeightOptions(opts WeightOptions) WeightOptions {
	def := DefaultWeightOptions()
	return WeightOptions{
		TranspositionCost: sanitizeWeightCost(opts.TranspositionCost, def.TranspositionCost),
		PhoneticSubCost:   sanitizeWeightCost(opts.PhoneticSubCost, def.PhoneticSubCost),
		KeyboardSubCost:   sanitizeWeightCost(opts.KeyboardSubCost, def.KeyboardSubCost),
		DoubleCharCost:    sanitizeWeightCost(opts.DoubleCharCost, def.DoubleCharCost),
	}
}

// Levenshtein returns the exact Levenshtein edit distance in runes.
// Uses Myers' 64-bit bit-parallel algorithm when len(a) <= 64 runes.
func Levenshtein(a, b string) int {
	if a == b {
		return 0
	}
	ra := []rune(a)
	rb := []rune(b)
	if len(ra) == 0 {
		return len(rb)
	}
	if len(rb) == 0 {
		return len(ra)
	}
	if len(ra) > len(rb) {
		ra, rb = rb, ra
	}
	if len(ra) <= 64 {
		return myersLevenshtein64(ra, rb)
	}
	return dpLevenshtein(ra, rb)
}

// myersLevenshtein64 computes exact Levenshtein distance in O(len(b)) bit operations for len(a) <= 64.
func myersLevenshtein64(a, b []rune) int {
	m := len(a)
	var peq [256]uint64
	var extraPeq map[rune]uint64
	for i, r := range a {
		bit := uint64(1) << uint(i)
		if r < 256 {
			peq[r] |= bit
		} else {
			if extraPeq == nil {
				extraPeq = make(map[rune]uint64, m)
			}
			extraPeq[r] |= bit
		}
	}

	pv := ^uint64(0)
	var mv uint64
	score := m
	highBit := uint64(1) << uint(m-1)

	for _, r := range b {
		var eq uint64
		if r < 256 {
			eq = peq[r]
		} else if extraPeq != nil {
			eq = extraPeq[r]
		}
		xv := eq | mv
		xh := (((eq & pv) + pv) ^ pv) | eq
		ph := mv | ^(xh | pv)
		mh := pv & xh

		if ph&highBit != 0 {
			score++
		} else if mh&highBit != 0 {
			score--
		}

		ph = (ph << 1) | 1
		mh <<= 1
		pv = mh | ^(xv | ph)
		mv = ph & xv
	}
	return score
}

func dpLevenshtein(a, b []rune) int {
	na, nb := len(a), len(b)
	prev := make([]int, nb+1)
	curr := make([]int, nb+1)
	for j := 0; j <= nb; j++ {
		prev[j] = j
	}
	for i := 1; i <= na; i++ {
		curr[0] = i
		ai := a[i-1]
		for j := 1; j <= nb; j++ {
			cost := 1
			if ai == b[j-1] {
				cost = 0
			}
			v := prev[j] + 1
			if curr[j-1]+1 < v {
				v = curr[j-1] + 1
			}
			if prev[j-1]+cost < v {
				v = prev[j-1] + cost
			}
			curr[j] = v
		}
		prev, curr = curr, prev
	}
	return prev[nb]
}

// LevenshteinSimilarity returns normalized Levenshtein similarity in [0, 1].
func LevenshteinSimilarity(a, b string) float64 {
	if a == b {
		return 1.0
	}
	maxLen := max(len([]rune(a)), len([]rune(b)))
	if maxLen == 0 {
		return 1.0
	}
	return 1.0 - float64(Levenshtein(a, b))/float64(maxLen)
}

func trimCommonAffix(ra, rb []rune) ([]rune, []rune) {
	start := 0
	limit := min(len(ra), len(rb))
	for start < limit && ra[start] == rb[start] {
		start++
	}
	ra = ra[start:]
	rb = rb[start:]
	endA, endB := len(ra), len(rb)
	for endA > 0 && endB > 0 && ra[endA-1] == rb[endB-1] {
		endA--
		endB--
	}
	return ra[:endA], rb[:endB]
}

// OSADistance returns Optimal String Alignment distance (restricted Damerau-Levenshtein).
// DP rows use O(min(na, nb)) space after trimming common affixes; total temporary space
// including rune decoding is O(len(a) + len(b)).
func OSADistance(a, b string) int {
	if a == b {
		return 0
	}
	ra, rb := trimCommonAffix([]rune(a), []rune(b))
	na, nb := len(ra), len(rb)
	if na == 0 {
		return nb
	}
	if nb == 0 {
		return na
	}
	if na < nb {
		ra, rb = rb, ra
		na, nb = nb, na
	}
	prev2 := make([]int, nb+1)
	prev1 := make([]int, nb+1)
	curr := make([]int, nb+1)
	for j := 0; j <= nb; j++ {
		prev1[j] = j
	}
	for i := 1; i <= na; i++ {
		curr[0] = i
		for j := 1; j <= nb; j++ {
			cost := 1
			if ra[i-1] == rb[j-1] {
				cost = 0
			}
			v := min(prev1[j]+1, min(curr[j-1]+1, prev1[j-1]+cost))
			if i > 1 && j > 1 && ra[i-1] == rb[j-2] && ra[i-2] == rb[j-1] {
				if prev2[j-2]+1 < v {
					v = prev2[j-2] + 1
				}
			}
			curr[j] = v
		}
		prev2, prev1, curr = prev1, curr, prev2
	}
	return prev1[nb]
}

// DamerauLevenshtein returns the true (unrestricted) Damerau-Levenshtein distance in runes.
// Common prefixes and suffixes are trimmed before building the Lowrance-Wagner DP table so
// long strings with localized edits stay compact without altering mathematical exactness.
// Use OSADistance when bounded linear DP memory is required on arbitrary long inputs.
func DamerauLevenshtein(a, b string) int {
	if a == b {
		return 0
	}
	var raStack [64]rune
	var rbStack [64]rune
	ra, rb := trimCommonAffix(appendRunesStack(raStack[:0], a), appendRunesStack(rbStack[:0], b))
	na, nb := len(ra), len(rb)
	if na == 0 {
		return nb
	}
	if nb == 0 {
		return na
	}
	maxDist := na + nb
	cols := nb + 2
	if uint64(na+2) > uint64(math.MaxInt)/uint64(cols) {
		panic("rufuzzy: DamerauLevenshtein input size overflows matrix allocation")
	}
	cells := (na + 2) * cols
	var dStack [600]int
	var d []int
	if cells <= len(dStack) {
		d = dStack[:cells]
	} else {
		d = make([]int, cells)
	}
	d[0] = maxDist
	for i := 0; i <= na; i++ {
		d[(i+1)*cols+0] = maxDist
		d[(i+1)*cols+1] = i
	}
	for j := 0; j <= nb; j++ {
		d[0*cols+(j+1)] = maxDist
		d[1*cols+(j+1)] = j
	}

	// Fast stack-allocated alphabet table for ASCII + Cyrillic uppercase/lowercase to avoid
	// heap map allocation on the hot path (e.g. Russian Metaphone comparisons).
	useSmall := true
	for _, r := range ra {
		if dlRuneID(r) < 0 {
			useSmall = false
			break
		}
	}
	if useSmall {
		for _, r := range rb {
			if dlRuneID(r) < 0 {
				useSmall = false
				break
			}
		}
	}
	if useSmall {
		var da [160]int
		for i := 1; i <= na; i++ {
			db := 0
			for j := 1; j <= nb; j++ {
				i1 := da[dlRuneID(rb[j-1])]
				j1 := db
				cost := 1
				if ra[i-1] == rb[j-1] {
					cost = 0
					db = j
				}
				v := d[i*cols+j] + cost
				if ins := d[(i+1)*cols+j] + 1; ins < v {
					v = ins
				}
				if del := d[i*cols+(j+1)] + 1; del < v {
					v = del
				}
				if tr := d[i1*cols+j1] + (i - i1 - 1) + 1 + (j - j1 - 1); tr < v {
					v = tr
				}
				d[(i+1)*cols+(j+1)] = v
			}
			da[dlRuneID(ra[i-1])] = i
		}
		return d[(na+1)*cols+(nb+1)]
	}

	da := make(map[rune]int, na+nb)
	for i := 1; i <= na; i++ {
		db := 0
		for j := 1; j <= nb; j++ {
			i1 := da[rb[j-1]]
			j1 := db
			cost := 1
			if ra[i-1] == rb[j-1] {
				cost = 0
				db = j
			}
			v := d[i*cols+j] + cost
			if ins := d[(i+1)*cols+j] + 1; ins < v {
				v = ins
			}
			if del := d[i*cols+(j+1)] + 1; del < v {
				v = del
			}
			if tr := d[i1*cols+j1] + (i - i1 - 1) + 1 + (j - j1 - 1); tr < v {
				v = tr
			}
			d[(i+1)*cols+(j+1)] = v
		}
		da[ra[i-1]] = i
	}
	return d[(na+1)*cols+(nb+1)]
}

func dlRuneID(r rune) int {
	if r >= 0 && r < 96 {
		return int(r)
	}
	if r >= 'А' && r <= 'я' {
		return 96 + int(r-'А')
	}
	return -1
}

// DamerauSimilarity returns normalized true Damerau-Levenshtein similarity in [0, 1].
func DamerauSimilarity(a, b string) float64 {
	if a == b {
		return 1.0
	}
	maxLen := max(len([]rune(a)), len([]rune(b)))
	if maxLen == 0 {
		return 1.0
	}
	return 1.0 - float64(DamerauLevenshtein(a, b))/float64(maxLen)
}

var phoneticClosePairs = map[[2]rune]bool{
	{'а', 'о'}: true, {'а', 'э'}: true, {'е', 'и'}: true, {'е', 'э'}: true, {'и', 'ы'}: true,
	{'и', 'я'}: true, {'а', 'я'}: true, {'у', 'ю'}: true, {'и', 'й'}: true,
	{'б', 'п'}: true, {'в', 'ф'}: true, {'г', 'к'}: true, {'д', 'т'}: true,
	{'ж', 'ш'}: true, {'з', 'с'}: true, {'ш', 'щ'}: true, {'с', 'ц'}: true,
	{'ч', 'щ'}: true, {'к', 'х'}: true, {'г', 'х'}: true,
	{'a', 'o'}: true, {'e', 'i'}: true, {'o', 'u'}: true, {'i', 'y'}: true,
	{'b', 'p'}: true, {'f', 'v'}: true, {'v', 'w'}: true, {'g', 'k'}: true,
	{'c', 'k'}: true, {'c', 's'}: true, {'d', 't'}: true, {'s', 'z'}: true,
}

var keyboardNeighbors map[[2]rune]bool

// charPairClass is a 3.6 KiB L1-resident lookup table for O(1) phonetic/keyboard cost checks
// inside WeightedDamerau's hot DP loop (0 = default, 1 = phonetic pair, 2 = keyboard neighbor).
var charPairClass [60][60]uint8

func runeToSmallID(r rune) int8 {
	if r >= 'a' && r <= 'z' {
		return int8(r - 'a')
	}
	if r >= 'а' && r <= 'я' {
		return int8(26 + (r - 'а'))
	}
	if r == 'ё' {
		return 58
	}
	return -1
}

func init() {
	keyboardNeighbors = make(map[[2]rune]bool, 256)
	layouts := [][]string{
		{"йцукенгшщзхъ", "фывапролджэ", "ячсмитьбю"},
		{"qwertyuiop", "asdfghjkl", "zxcvbnm"},
	}
	addPair := func(a, b rune) {
		if a > b {
			a, b = b, a
		}
		keyboardNeighbors[[2]rune{a, b}] = true
	}
	for _, rows := range layouts {
		runeRows := make([][]rune, len(rows))
		for r, row := range rows {
			runeRows[r] = []rune(row)
		}
		for r := range runeRows {
			for c := range runeRows[r] {
				ch := runeRows[r][c]
				if c+1 < len(runeRows[r]) {
					addPair(ch, runeRows[r][c+1])
				}
				if r+1 < len(runeRows) {
					if c < len(runeRows[r+1]) {
						addPair(ch, runeRows[r+1][c])
					}
					if c > 0 && c-1 < len(runeRows[r+1]) {
						addPair(ch, runeRows[r+1][c-1])
					}
				}
			}
		}
	}
	for pair := range keyboardNeighbors {
		ia, ib := runeToSmallID(pair[0]), runeToSmallID(pair[1])
		if ia >= 0 && ib >= 0 {
			charPairClass[ia][ib] = 2
			charPairClass[ib][ia] = 2
		}
	}
	for pair := range phoneticClosePairs {
		ia, ib := runeToSmallID(pair[0]), runeToSmallID(pair[1])
		if ia >= 0 && ib >= 0 {
			charPairClass[ia][ib] = 1
			charPairClass[ib][ia] = 1
		}
	}
}

func isPhoneticPair(a, b rune) bool {
	if a > b {
		a, b = b, a
	}
	return phoneticClosePairs[[2]rune{a, b}]
}

func isKeyboardNeighbor(a, b rune) bool {
	if a > b {
		a, b = b, a
	}
	return keyboardNeighbors[[2]rune{a, b}]
}

func appendRunesStack(dst []rune, s string) []rune {
	for _, r := range s {
		dst = append(dst, r)
	}
	return dst
}

// WeightedDamerau returns normalized weighted OSA similarity in [0, 1] using
// Russian/EN phonetic, double-letter, transposition, and ЙЦУКЕН/QWERTY keyboard costs.
func WeightedDamerau(a, b string, opts WeightOptions) float64 {
	if a == b {
		return 1.0
	}
	var raStack [64]rune
	var rbStack [64]rune
	ra := appendRunesStack(raStack[:0], a)
	rb := appendRunesStack(rbStack[:0], b)
	na, nb := len(ra), len(rb)
	if na == 0 || nb == 0 {
		return 0.0
	}
	opts = sanitizeWeightOptions(opts)
	if na < nb {
		ra, rb = rb, ra
		na, nb = nb, na
	}

	var aIDStack [64]int8
	var bIDStack [64]int8
	var aIDs, bIDs []int8
	if na <= len(aIDStack) {
		aIDs = aIDStack[:na]
	} else {
		aIDs = make([]int8, na)
	}
	if nb <= len(bIDStack) {
		bIDs = bIDStack[:nb]
	} else {
		bIDs = make([]int8, nb)
	}
	for i, r := range ra {
		aIDs[i] = runeToSmallID(r)
	}
	for j, r := range rb {
		bIDs[j] = runeToSmallID(r)
	}

	var dpStack [3 * 65]float64
	var prev2, prev1, curr []float64
	rowLen := nb + 1
	if 3*rowLen <= len(dpStack) {
		prev2 = dpStack[0:rowLen]
		prev1 = dpStack[rowLen : 2*rowLen]
		curr = dpStack[2*rowLen : 3*rowLen]
		prev1[0] = 0
	} else {
		prev2 = make([]float64, rowLen)
		prev1 = make([]float64, rowLen)
		curr = make([]float64, rowLen)
	}

	var insStack [64]float64
	var insCosts []float64
	if nb <= len(insStack) {
		insCosts = insStack[:nb]
	} else {
		insCosts = make([]float64, nb)
	}
	for j := 1; j <= nb; j++ {
		cost := 1.0
		if j > 1 && rb[j-1] == rb[j-2] {
			cost = opts.DoubleCharCost
		}
		insCosts[j-1] = cost
		prev1[j] = prev1[j-1] + cost
	}

	for i := 1; i <= na; i++ {
		delCost := 1.0
		if i > 1 && ra[i-1] == ra[i-2] {
			delCost = opts.DoubleCharCost
		}
		curr[0] = prev1[0] + delCost
		ai := ra[i-1]
		aiID := aIDs[i-1]
		var aiPrev rune
		if i > 1 {
			aiPrev = ra[i-2]
		}

		for j := 1; j <= nb; j++ {
			bj := rb[j-1]
			subCost := 1.0
			if ai == bj {
				subCost = 0.0
			} else if aiID >= 0 && bIDs[j-1] >= 0 {
				switch charPairClass[aiID][bIDs[j-1]] {
				case 1:
					subCost = opts.PhoneticSubCost
				case 2:
					subCost = opts.KeyboardSubCost
				}
			}

			v := prev1[j] + delCost
			if ins := curr[j-1] + insCosts[j-1]; ins < v {
				v = ins
			}
			if sub := prev1[j-1] + subCost; sub < v {
				v = sub
			}
			if i > 1 && j > 1 && ai == rb[j-2] && aiPrev == bj {
				if tr := prev2[j-2] + opts.TranspositionCost; tr < v {
					v = tr
				}
			}
			curr[j] = v
		}
		prev2, prev1, curr = prev1, curr, prev2
	}

	maxLen := float64(max(na, nb))
	sim := 1.0 - prev1[nb]/maxLen
	if sim < 0 {
		return 0.0
	}
	if sim > 1 {
		return 1.0
	}
	return sim
}

// JaroWinkler returns the Jaro-Winkler similarity in [0, 1].
func JaroWinkler(a, b string) float64 {
	if a == b {
		return 1.0
	}
	var raStack [64]rune
	var rbStack [64]rune
	ra := appendRunesStack(raStack[:0], a)
	rb := appendRunesStack(rbStack[:0], b)
	na, nb := len(ra), len(rb)
	if na == 0 || nb == 0 {
		return 0.0
	}
	matchDist := max(na, nb)/2 - 1
	if matchDist < 0 {
		matchDist = 0
	}
	var aMatchStack [64]bool
	var bMatchStack [64]bool
	var aMatched, bMatched []bool
	if na <= len(aMatchStack) {
		aMatched = aMatchStack[:na]
	} else {
		aMatched = make([]bool, na)
	}
	if nb <= len(bMatchStack) {
		bMatched = bMatchStack[:nb]
	} else {
		bMatched = make([]bool, nb)
	}
	matches := 0
	for i := 0; i < na; i++ {
		lo := max(0, i-matchDist)
		hi := min(nb-1, i+matchDist)
		for j := lo; j <= hi; j++ {
			if !bMatched[j] && ra[i] == rb[j] {
				aMatched[i] = true
				bMatched[j] = true
				matches++
				break
			}
		}
	}
	if matches == 0 {
		return 0.0
	}
	t := 0
	k := 0
	for i := 0; i < na; i++ {
		if !aMatched[i] {
			continue
		}
		for !bMatched[k] {
			k++
		}
		if ra[i] != rb[k] {
			t++
		}
		k++
	}
	mf := float64(matches)
	jaro := (mf/float64(na) + mf/float64(nb) + (mf-float64(t)/2.0)/mf) / 3.0
	if jaro < 0.7 {
		return jaro
	}
	prefix := 0
	maxP := min(4, min(na, nb))
	for prefix < maxP && ra[prefix] == rb[prefix] {
		prefix++
	}
	return math.Min(1.0, jaro+float64(prefix)*0.1*(1.0-jaro))
}

func extractPaddedTrigrams(s string) map[string]struct{} {
	toks := Tokenize(s, DefaultNormalizeOptions())
	if len(toks) == 0 {
		return nil
	}
	grams := make(map[string]struct{}, len(s))
	for _, tok := range toks {
		rs := []rune("  " + tok + " ")
		for i := 0; i+3 <= len(rs); i++ {
			grams[string(rs[i:i+3])] = struct{}{}
		}
	}
	return grams
}

// TrigramJaccard returns PostgreSQL pg_trgm-compatible padded 3-gram Jaccard similarity in [0, 1].
func TrigramJaccard(a, b string) float64 {
	ga := extractPaddedTrigrams(a)
	gb := extractPaddedTrigrams(b)
	if len(ga) == 0 || len(gb) == 0 {
		return 0.0
	}
	if len(ga) > len(gb) {
		ga, gb = gb, ga
	}
	inter := 0
	for g := range ga {
		if _, ok := gb[g]; ok {
			inter++
		}
	}
	if inter == 0 {
		return 0.0
	}
	return float64(inter) / float64(len(ga)+len(gb)-inter)
}

// TokenSortRatio sorts normalized tokens alphabetically and computes WeightedDamerau similarity.
func TokenSortRatio(a, b string) float64 {
	ta := Tokenize(a, DefaultNormalizeOptions())
	tb := Tokenize(b, DefaultNormalizeOptions())
	if len(ta) == 0 || len(tb) == 0 {
		return 0.0
	}
	sort.Strings(ta)
	sort.Strings(tb)
	return WeightedDamerau(strings.Join(ta, " "), strings.Join(tb, " "), DefaultWeightOptions())
}

// TokenSetRatio computes token-set similarity (intersection + remainders), useful for reordered multi-word names.
func TokenSetRatio(a, b string) float64 {
	ta := Tokenize(a, DefaultNormalizeOptions())
	tb := Tokenize(b, DefaultNormalizeOptions())
	if len(ta) == 0 || len(tb) == 0 {
		return 0.0
	}
	setA := make(map[string]struct{}, len(ta))
	for _, t := range ta {
		setA[t] = struct{}{}
	}
	setB := make(map[string]struct{}, len(tb))
	for _, t := range tb {
		setB[t] = struct{}{}
	}
	var inter, diffA, diffB []string
	for t := range setA {
		if _, ok := setB[t]; ok {
			inter = append(inter, t)
		} else {
			diffA = append(diffA, t)
		}
	}
	for t := range setB {
		if _, ok := setA[t]; !ok {
			diffB = append(diffB, t)
		}
	}
	sort.Strings(inter)
	sort.Strings(diffA)
	sort.Strings(diffB)

	sInter := strings.Join(inter, " ")
	sCombA := strings.TrimSpace(sInter + " " + strings.Join(diffA, " "))
	sCombB := strings.TrimSpace(sInter + " " + strings.Join(diffB, " "))

	w := DefaultWeightOptions()
	best := WeightedDamerau(sCombA, sCombB, w)
	if sInter != "" {
		if s := WeightedDamerau(sInter, sCombA, w); s > best {
			best = s
		}
		if s := WeightedDamerau(sInter, sCombB, w); s > best {
			best = s
		}
	}
	return best
}
