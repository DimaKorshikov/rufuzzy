package rufuzzy

import (
	"math"
	"sort"
	"strings"
)

// MatchOptions configures hybrid fuzzy + phonetic scoring and safety guards.
type MatchOptions struct {
	// Normalize controls text normalization (defaults to EntityNormalizeOptions).
	Normalize NormalizeOptions
	// Weights controls WeightedDamerau edit costs.
	Weights WeightOptions
	// EnablePhonetic activates the Russian Metaphone similarity signal.
	EnablePhonetic bool
	// EnableCrossScript activates the EN<->RU cross-script phonetic projector.
	EnableCrossScript bool
	// GuardNumbers penalizes pairs whose numeric/model tokens or version modifiers conflict
	// (e.g. "iPhone 14" vs "iPhone 15", "RTX 4060" vs "RTX 4070", "Pro" vs "Pro Max").
	GuardNumbers bool
	// GuardShortEntities prevents short distinct roots (<= 5-7 runes, e.g. "Омск" vs "Томск",
	// "Bosch" vs "Boss", "тверь" vs "дверь", "Dyson" vs "Tyson") from crossing high match thresholds.
	GuardShortEntities bool
	// MinScore filters out results below this threshold in MatchTopK.
	MinScore float64
}

// DefaultMatchOptions returns balanced options for brand, organization, and entity matching.
func DefaultMatchOptions() MatchOptions {
	return MatchOptions{
		Normalize:          EntityNormalizeOptions(),
		Weights:            DefaultWeightOptions(),
		EnablePhonetic:     true,
		EnableCrossScript:  true,
		GuardNumbers:       true,
		GuardShortEntities: true,
	}
}

// ScoreBreakdown exposes individual components contributing to ScoreResult.Score.
type ScoreBreakdown struct {
	Edit            float64 `json:"edit"`
	JaroWinkler     float64 `json:"jaro_winkler"`
	Trigram         float64 `json:"trigram"`
	TokenSort       float64 `json:"token_sort"`
	TokenSet        float64 `json:"token_set"`
	Phonetic        float64 `json:"phonetic"`
	CrossScript     float64 `json:"cross_script"`
	NumericPenalty  float64 `json:"numeric_penalty"`
	ShortPenalty    float64 `json:"short_penalty"`
	CrossScriptPair bool    `json:"cross_script_pair"`
}

// ScoreResult holds the final hybrid similarity in [0, 1] and its explainable breakdown.
type ScoreResult struct {
	Score     float64        `json:"score"`
	Breakdown ScoreBreakdown `json:"breakdown"`
}

// MatchResult represents a ranked candidate returned by MatchTopK.
type MatchResult struct {
	Index     int            `json:"index"`
	Text      string         `json:"text"`
	Score     float64        `json:"score"`
	Breakdown ScoreBreakdown `json:"breakdown"`
}

// Prepared holds precomputed normalized forms, phonetic keys, trigrams, and guard tokens
// so repeated scoring against a fixed corpus avoids redundant parsing and key generation.
type Prepared struct {
	Raw          string
	Norm         string
	Tokens       []string
	SortedNorm   string
	RuMeta       string
	CrossKeys    []string
	Trigrams     map[string]struct{}
	NumTokens    []string
	ModTokens    []string
	RoleTokens   []string
	HasPrepDlya  bool
	HasCyr       bool
	HasLat       bool
	SingleWord   bool
	RuneLen      int
	FirstRune    rune
	SecondRune   rune
	PhonCons     string
}

// Prepare precomputes all signals required by ScorePrepared for a single entity string.
func Prepare(s string, opts MatchOptions) Prepared {
	norm := NormalizeEntity(s, opts.Normalize)
	p := Prepared{
		Raw:  s,
		Norm: norm,
	}
	if norm == "" {
		return p
	}
	p.Tokens = strings.Fields(norm)
	sorted := make([]string, len(p.Tokens))
	copy(sorted, p.Tokens)
	sort.Strings(sorted)
	p.SortedNorm = strings.Join(sorted, " ")

	p.HasCyr = HasCyrillic(norm)
	p.HasLat = HasLatin(norm)
	p.SingleWord = len(p.Tokens) == 1
	rs := []rune(norm)
	p.RuneLen = len(rs)
	if len(rs) > 0 {
		p.FirstRune = rs[0]
	}
	if len(rs) > 1 {
		p.SecondRune = rs[1]
	}
	if p.SingleWord && p.RuneLen <= 8 {
		p.PhonCons = extractPhoneticConsonants(rs)
	}

	if opts.EnablePhonetic && p.HasCyr {
		p.RuMeta = RuMetaphone(norm)
	}
	if opts.EnableCrossScript {
		p.CrossKeys = CrossScriptKeys(s)
	}
	p.Trigrams = extractPaddedTrigrams(norm)

	if opts.GuardNumbers {
		p.NumTokens = ExtractNumericTokens(s)
		p.ModTokens = extractModifiers(p.Tokens)
		p.RoleTokens = extractRoles(p.Tokens)
		p.HasPrepDlya = containsToken(p.Tokens, "для")
	}
	return p
}

var modelModifiers = map[string]struct{}{
	"pro": {}, "max": {}, "plus": {}, "ultra": {}, "ti": {}, "mini": {},
	"lite": {}, "se": {}, "air": {}, "super": {}, "xl": {}, "xxl": {},
}

// distinctRoleTokens are high-signal category/division nouns that distinguish different entities
// sharing the same brand or company stem (e.g. "чехол Samsung" vs "смартфон Samsung",
// "Альфа-Банк" vs "Альфа-Страхование", "Яндекс Такси" vs "Яндекс Еда").
var distinctRoleTokens = map[string]struct{}{
	"чехол": {}, "смартфон": {}, "телефон": {}, "кабель": {}, "зарядка": {}, "стекло": {},
	"аккумулятор": {}, "шуруповерт": {}, "фильтр": {}, "пылесос": {}, "насадка": {}, "шланг": {},
	"банк": {}, "страхование": {}, "нефть": {}, "такси": {}, "еда": {}, "маркет": {}, "экспресс": {},
	"атом": {}, "флот": {}, "сити": {}, "река": {},
}

// Score computes the hybrid similarity between query and target with explainable breakdown.
func Score(query, target string, opts MatchOptions) ScoreResult {
	return ScorePrepared(Prepare(query, opts), Prepare(target, opts), opts)
}

// ScorePrepared computes hybrid similarity between two precomputed Prepared entities.
func ScorePrepared(pa, pb Prepared, opts MatchOptions) ScoreResult {
	if opts.Weights.TranspositionCost <= 0 {
		opts.Weights = DefaultWeightOptions()
	}
	if pa.Norm == "" || pb.Norm == "" {
		return ScoreResult{}
	}
	if pa.Norm == pb.Norm {
		return ScoreResult{
			Score: 1.0,
			Breakdown: ScoreBreakdown{
				Edit: 1.0, JaroWinkler: 1.0, Trigram: 1.0, TokenSort: 1.0, TokenSet: 1.0,
				Phonetic: 1.0, CrossScript: 1.0,
			},
		}
	}

	crossPair := (pa.HasCyr && !pa.HasLat && pb.HasLat && !pb.HasCyr) ||
		(pb.HasCyr && !pb.HasLat && pa.HasLat && !pa.HasCyr) ||
		(pa.HasCyr && pb.HasLat && (!pa.HasLat || !pb.HasCyr)) ||
		(pb.HasCyr && pa.HasLat && (!pb.HasLat || !pa.HasCyr))
	bd := ScoreBreakdown{CrossScriptPair: crossPair}

	if crossPair && opts.EnableCrossScript {
		// Fast path for EN<->RU pairs: surface Cyrillic-vs-Latin edit/trigram overlap is ~0,
		// so evaluate the cross-script phonetic channel directly.
		bd.CrossScript = crossScriptKeysSim(pa.CrossKeys, pb.CrossKeys)
		score := bd.CrossScript
		if opts.GuardNumbers {
			if pen := preparedNumericAndRolePenalty(pa, pb); pen > 0 {
				bd.NumericPenalty = pen
				score *= (1.0 - pen)
			}
		}
		return ScoreResult{Score: clamp01(score), Breakdown: bd}
	}

	// Same-script metrics
	bd.Edit = WeightedDamerau(pa.Norm, pb.Norm, opts.Weights)
	bd.JaroWinkler = JaroWinkler(pa.Norm, pb.Norm)
	bd.Trigram = trigramSetJaccard(pa.Trigrams, pb.Trigrams)
	if pa.SingleWord && pb.SingleWord {
		bd.TokenSort = bd.Edit
		bd.TokenSet = bd.Edit
	} else {
		bd.TokenSort = WeightedDamerau(pa.SortedNorm, pb.SortedNorm, opts.Weights)
		bd.TokenSet = tokenSetRatioFromTokens(pa.Tokens, pb.Tokens, opts.Weights)
	}

	// Russian Metaphone
	if opts.EnablePhonetic && pa.RuMeta != "" && pb.RuMeta != "" {
		if pa.RuMeta == pb.RuMeta {
			bd.Phonetic = 1.0
		} else {
			bd.Phonetic = DamerauSimilarity(pa.RuMeta, pb.RuMeta)
		}
	}

	// Cross-script key similarity also provides a unified consonant-vowel phonetic signal
	if opts.EnableCrossScript {
		bd.CrossScript = crossScriptKeysSim(pa.CrossKeys, pb.CrossKeys)
	}

	surface := math.Max(bd.Edit, bd.TokenSort)
	if len(pa.Tokens) != len(pb.Tokens) && bd.TokenSet > surface {
		if !preparedConflictingRole(pa, pb) {
			surface = 0.35*surface + 0.65*bd.TokenSet
		}
	}

	score := 0.58*surface + 0.17*bd.Trigram + 0.10*bd.JaroWinkler + 0.15*math.Max(bd.Phonetic, bd.CrossScript)
	if bd.Phonetic >= 0.99 {
		if boosted := 0.50*surface + 0.50*bd.Phonetic; boosted > score {
			score = boosted
		}
	} else if bd.Phonetic > surface+0.08 {
		if boosted := 0.55*surface + 0.45*bd.Phonetic; boosted > score {
			score = boosted
		}
	}

	if opts.GuardNumbers {
		if pen := preparedNumericAndRolePenalty(pa, pb); pen > 0 {
			bd.NumericPenalty = pen
			score *= (1.0 - pen)
		}
	}

	if opts.GuardShortEntities {
		if pen := preparedShortEntityPenalty(pa, pb, bd.Phonetic); pen > 0 {
			bd.ShortPenalty = pen
			score *= (1.0 - pen)
		}
	}

	return ScoreResult{Score: clamp01(score), Breakdown: bd}
}

func clamp01(v float64) float64 {
	if v > 1.0 {
		return 1.0
	}
	if v < 0.0 {
		return 0.0
	}
	return v
}

func trigramSetJaccard(ga, gb map[string]struct{}) float64 {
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

func tokenSetRatioFromTokens(ta, tb []string, w WeightOptions) float64 {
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

func preparedNumericAndRolePenalty(pa, pb Prepared) float64 {
	pen := 0.0
	if len(pa.NumTokens) > 0 && len(pb.NumTokens) > 0 {
		if !sameStringSet(pa.NumTokens, pb.NumTokens) {
			pen = math.Max(pen, 0.45)
		}
	} else if (len(pa.NumTokens) > 0) != (len(pb.NumTokens) > 0) {
		pen = math.Max(pen, 0.25)
	}
	if (len(pa.ModTokens) > 0 || len(pb.ModTokens) > 0) && !sameStringSet(pa.ModTokens, pb.ModTokens) {
		pen = math.Max(pen, 0.35)
	}
	if preparedConflictingRole(pa, pb) {
		pen = math.Max(pen, 0.42)
	}
	return pen
}

func preparedConflictingRole(pa, pb Prepared) bool {
	if len(pa.RoleTokens) > 0 && len(pb.RoleTokens) > 0 && !sameStringSet(pa.RoleTokens, pb.RoleTokens) {
		return true
	}
	if pa.HasPrepDlya != pb.HasPrepDlya {
		return true
	}
	return false
}

func extractRoles(toks []string) []string {
	var out []string
	for _, t := range toks {
		if _, ok := distinctRoleTokens[t]; ok {
			out = append(out, t)
			continue
		}
		for role := range distinctRoleTokens {
			if len(t) > len(role)+2 && strings.HasSuffix(t, role) {
				out = append(out, role)
				break
			}
		}
	}
	return out
}

func extractModifiers(toks []string) []string {
	var out []string
	for _, t := range toks {
		if _, ok := modelModifiers[t]; ok {
			out = append(out, t)
		}
	}
	return out
}

func containsToken(toks []string, needle string) bool {
	for _, t := range toks {
		if t == needle {
			return true
		}
	}
	return false
}

func sameStringSet(a, b []string) bool {
	if len(a) == 0 && len(b) == 0 {
		return true
	}
	ma := make(map[string]struct{}, len(a))
	for _, s := range a {
		ma[s] = struct{}{}
	}
	mb := make(map[string]struct{}, len(b))
	for _, s := range b {
		mb[s] = struct{}{}
	}
	if len(ma) != len(mb) {
		return false
	}
	for k := range ma {
		if _, ok := mb[k]; !ok {
			return false
		}
	}
	return true
}

func isWordInitialObstruentSwap(pa, pb Prepared) bool {
	// Word-initial voiced/voiceless consonants do NOT devoice before a vowel or sonorant
	// ("тверь" != "дверь", "дайсон" != "тайсон", "Dyson" != "Tyson", "гора" != "кора"),
	// whereas regressive voicing before another obstruent DOES happen ("сбербанк" == "збербанк").
	if pa.FirstRune == pb.FirstRune || isCyrVowel(pa.FirstRune) || isLatVowel(pa.FirstRune) {
		return false
	}
	if isCyrVowel(pb.FirstRune) || isLatVowel(pb.FirstRune) {
		return false
	}
	// Check if second rune is a vowel or sonorant (в/л/м/н/р/y/l/m/n/r)
	isVoicedContext := func(r rune) bool {
		if isCyrVowel(r) || isLatVowel(r) {
			return true
		}
		switch r {
		case 'в', 'л', 'м', 'н', 'р', 'v', 'l', 'm', 'n', 'r', 'w':
			return true
		}
		return false
	}
	return isVoicedContext(pa.SecondRune) && isVoicedContext(pb.SecondRune)
}

func preparedShortEntityPenalty(pa, pb Prepared, phoneticSim float64) float64 {
	if !pa.SingleWord || !pb.SingleWord {
		return 0.0
	}
	maxL := max(pa.RuneLen, pb.RuneLen)
	minL := min(pa.RuneLen, pb.RuneLen)
	if maxL > 7 {
		return 0.0
	}
	// Word-initial consonant swap before vowel/sonorant ("Dyson"/"Tyson", "дайсон"/"тайсон", "тверь"/"дверь")
	if maxL <= 7 && isWordInitialObstruentSwap(pa, pb) {
		return 0.25
	}
	// Word-initial missing/added consonant on short brand/city ("Karcher"/"Archer", "Омск"/"Томск", "Века"/"Река")
	if minL <= 6 && pa.FirstRune != pb.FirstRune && !isPhoneticPair(pa.FirstRune, pb.FirstRune) {
		return 0.25
	}
	if phoneticSim >= 0.99 {
		return 0.0
	}
	d := DamerauLevenshtein(pa.Norm, pb.Norm)
	if d == 0 {
		return 0.0
	}
	if maxL <= 5 && d >= 1 && pa.PhonCons != pb.PhonCons {
		return 0.28
	}
	if maxL == 6 && d >= 2 && pa.PhonCons != pb.PhonCons {
		return 0.22
	}
	return 0.0
}

func extractPhoneticConsonants(rs []rune) string {
	var b strings.Builder
	var prev rune
	for _, r := range rs {
		if isCyrVowel(r) || isLatVowel(r) || r == 'ъ' || r == 'ь' || r == 'й' {
			continue
		}
		switch r {
		case 'б':
			r = 'п'
		case 'в':
			r = 'ф'
		case 'г':
			r = 'к'
		case 'д':
			r = 'т'
		case 'ж', 'щ':
			r = 'ш'
		case 'з':
			r = 'с'
		case 'b':
			r = 'p'
		case 'v', 'w':
			r = 'f'
		case 'g':
			r = 'k'
		case 'd':
			r = 't'
		case 'z':
			r = 's'
		}
		if r != prev {
			b.WriteRune(r)
			prev = r
		}
	}
	return b.String()
}

// MatchTopK scores query against every item in corpus and returns up to k highest-scoring matches.
// Ties are broken deterministically by ascending corpus index.
// This implementation scores the full corpus for each query.
func MatchTopK(query string, corpus []string, k int, opts MatchOptions) []MatchResult {
	if k <= 0 || len(corpus) == 0 {
		return nil
	}
	pq := Prepare(query, opts)
	all := make([]MatchResult, 0, len(corpus))
	for i, doc := range corpus {
		sr := ScorePrepared(pq, Prepare(doc, opts), opts)
		if sr.Score >= opts.MinScore && sr.Score > 0 {
			all = append(all, MatchResult{
				Index:     i,
				Text:      doc,
				Score:     sr.Score,
				Breakdown: sr.Breakdown,
			})
		}
	}
	sort.Slice(all, func(i, j int) bool {
		if all[i].Score != all[j].Score {
			return all[i].Score > all[j].Score
		}
		return all[i].Index < all[j].Index
	})
	if len(all) > k {
		all = all[:k]
	}
	return all
}
