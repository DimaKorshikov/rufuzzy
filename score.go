package rufuzzy

import (
	"math"
	"sort"
	"strings"
)

// MatchOptions configures hybrid fuzzy + phonetic scoring and safety guards.
// The zero value enables basic surface metrics only (phonetic channels, cross-script projection,
// and model/short-entity guards are disabled, and Normalize uses NormalizeOptions{} — lowercasing
// and 'ё'->'е' folding). Use DefaultMatchOptions() for brands/organizations or
// ProductMatchOptions() for product titles and SKUs.
type MatchOptions struct {
	// Normalize controls text normalization (use EntityNormalizeOptions() or ProductNormalizeOptions()).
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
	// GuardShortEntities prevents short distinct roots (<= 7 runes, e.g. "Омск" vs "Томск",
	// "Bosch" vs "Boss", "тверь" vs "дверь", "Dyson" vs "Tyson", "Дайсон" vs "Tyson")
	// from crossing high match thresholds.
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

// ProductMatchOptions returns options tuned for product titles, SKUs, and specifications
// (preserves legal-looking tokens such as "kg", "ag", "co" that can represent units or codes).
func ProductMatchOptions() MatchOptions {
	opts := DefaultMatchOptions()
	opts.Normalize = ProductNormalizeOptions()
	return opts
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
//
// Prepared values are safe for concurrent read-only use across goroutines provided callers
// do not mutate the exported slice or map fields after creation.
type Prepared struct {
	Raw          string
	Norm         string
	Tokens       []string
	SortedNorm   string
	RuMeta       string
	CrossKeys    []string
	Trigrams     map[string]struct{}
	NumTokens    []string
	UnitTokens   []string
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

	prepared bool
	prepOpts MatchOptions
}

// Prepare precomputes all signals required by ScorePrepared for a single entity string.
func Prepare(s string, opts MatchOptions) Prepared {
	tokens := tokenizeAndCompactModelCodes(s, opts.Normalize)
	norm := strings.Join(tokens, " ")
	p := Prepared{
		Raw:      s,
		Norm:     norm,
		prepared: true,
		prepOpts: opts,
	}
	if norm == "" {
		return p
	}
	p.Tokens = tokens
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
		p.CrossKeys = CrossScriptKeysWithOptions(s, opts.Normalize)
	}
	p.Trigrams = extractPaddedTrigrams(norm)

	if opts.GuardNumbers {
		p.NumTokens = extractNumericTokensForGuard(s)
		p.UnitTokens = extractQuantityUnits(p.Tokens)
		p.ModTokens = extractModifiers(p.Tokens)
		p.RoleTokens = extractRoles(p.Tokens)
		p.HasPrepDlya = containsToken(p.Tokens, "для")
	}
	return p
}

func ensurePrepared(p Prepared, opts MatchOptions) Prepared {
	if !p.prepared {
		if p.Raw != "" {
			return Prepare(p.Raw, opts)
		}
		return p
	}
	if p.prepOpts.Normalize != opts.Normalize ||
		(opts.EnablePhonetic && !p.prepOpts.EnablePhonetic) ||
		(opts.EnableCrossScript && !p.prepOpts.EnableCrossScript) ||
		(opts.GuardNumbers && !p.prepOpts.GuardNumbers) {
		return Prepare(p.Raw, opts)
	}
	return p
}

var modelModifiers = map[string]struct{}{
	"pro": {}, "max": {}, "plus": {}, "ultra": {}, "ti": {}, "mini": {},
	"lite": {}, "se": {}, "air": {}, "super": {}, "xl": {}, "xxl": {},
}

// productCategoryTokens denote canonical product/device categories that alter entity identity
// even when present on only one side (e.g. "ПК Альфа" vs "Альфа", "Планшеты Samsung Galaxy A"
// vs "Samsung Galaxy", "чехол Samsung" vs "Samsung").
var productCategoryTokens = map[string]struct{}{
	"чехол": {}, "смартфон": {}, "телефон": {}, "планшет": {}, "кабель": {}, "зарядка": {},
	"стекло": {}, "пленка": {}, "аккумулятор": {}, "шуруповерт": {}, "фильтр": {}, "пылесос": {},
	"насадка": {}, "шланг": {}, "пк": {}, "ноутбук": {}, "монитор": {}, "принтер": {},
	"наушники": {}, "часы": {}, "телевизор": {}, "роутер": {}, "клавиатура": {}, "колонка": {},
	"холодильник": {}, "ремешок": {}, "сумка": {}, "рюкзак": {}, "держатель": {}, "подставка": {},
	"адаптер": {}, "пульт": {},
}

// distinctRoleTokens maps high-signal Russian category/division nouns (singular and plural)
// to a canonical role key so singular/plural forms ("планшет" / "планшеты", "чехол" / "чехлы")
// match without conflict while different or asymmetric categories remain distinct.
// English category equivalents live in enCategoryEquivalents and are reconciled per pair.
var distinctRoleTokens = map[string]string{
	"чехол": "чехол", "чехлы": "чехол",
	"смартфон": "смартфон", "смартфоны": "смартфон",
	"телефон": "телефон", "телефоны": "телефон",
	"планшет": "планшет", "планшеты": "планшет",
	"кабель": "кабель", "кабели": "кабель",
	"зарядка": "зарядка", "зарядки": "зарядка",
	"стекло": "стекло", "стекла": "стекло",
	"пленка": "пленка", "пленки": "пленка",
	"аккумулятор": "аккумулятор", "аккумуляторы": "аккумулятор",
	"шуруповерт": "шуруповерт", "шуруповерты": "шуруповерт",
	"фильтр": "фильтр", "фильтры": "фильтр",
	"пылесос": "пылесос", "пылесосы": "пылесос",
	"насадка": "насадка", "насадки": "насадка",
	"шланг": "шланг", "шланги": "шланг",
	"пк": "пк",
	"ноутбук": "ноутбук", "ноутбуки": "ноутбук",
	"монитор": "монитор", "мониторы": "монитор",
	"принтер": "принтер", "принтеры": "принтер",
	"наушник": "наушники", "наушники": "наушники",
	"часы": "часы", "смартчасы": "часы",
	"телевизор": "телевизор", "телевизоры": "телевизор",
	"роутер": "роутер", "роутеры": "роутер",
	"клавиатура": "клавиатура", "клавиатуры": "клавиатура",
	"колонка": "колонка", "колонки": "колонка",
	"холодильник": "холодильник", "холодильники": "холодильник",
	"ремешок": "ремешок", "ремешки": "ремешок",
	"сумка": "сумка", "сумки": "сумка",
	"рюкзак": "рюкзак", "рюкзаки": "рюкзак",
	"держатель": "держатель", "держатели": "держатель",
	"подставка": "подставка", "подставки": "подставка",
	"адаптер": "адаптер", "адаптеры": "адаптер",
	"пульт": "пульт", "пульты": "пульт",
	"банк": "банк", "страхование": "страхование", "нефть": "нефть",
	"такси": "такси", "еда": "еда", "маркет": "маркет", "экспресс": "экспресс",
	"атом": "атом", "флот": "флот", "сити": "сити", "река": "река",
}

// enCategoryEquivalents maps English product category words to their canonical Russian
// categories ONLY for neutralizing asymmetric category penalties when the opposite side
// explicitly carries that Russian category (e.g. "Samsung monitor" <-> "Samsung монитор",
// "Canon printer" <-> "Canon принтер", "Apple watch" <-> "Apple часы"). Keeping them out of
// distinctRoleTokens avoids penalizing English brand/media names transliterated into Russian
// (e.g. "Tricolor TV" <-> "Триколор ТВ", "Cable & Wireless", "Christian Science Monitor").
var enCategoryEquivalents = map[string]string{
	"case": "чехол", "cases": "чехол", "cover": "чехол", "covers": "чехол",
	"smartphone": "смартфон", "smartphones": "смартфон",
	"phone": "телефон", "phones": "телефон",
	"tablet": "планшет", "tablets": "планшет",
	"cable": "кабель", "cables": "кабель",
	"charger": "зарядка", "chargers": "зарядка",
	"glass": "стекло",
	"film": "пленка",
	"battery": "аккумулятор", "batteries": "аккумулятор",
	"drill": "шуруповерт", "drills": "шуруповерт",
	"filter": "фильтр", "filters": "фильтр",
	"vacuum": "пылесос",
	"nozzle": "насадка", "nozzles": "насадка",
	"hose": "шланг", "hoses": "шланг",
	"pc": "пк",
	"laptop": "ноутбук", "laptops": "ноутбук", "notebook": "ноутбук", "notebooks": "ноутбук",
	"monitor": "монитор", "monitors": "монитор",
	"printer": "принтер", "printers": "принтер",
	"headphone": "наушники", "headphones": "наушники", "earbuds": "наушники", "earphones": "наушники",
	"watch": "часы", "watches": "часы", "smartwatch": "часы",
	"tv": "телевизор", "television": "телевизор",
	"router": "роутер", "routers": "роутер",
	"keyboard": "клавиатура", "keyboards": "клавиатура",
	"speaker": "колонка", "speakers": "колонка",
	"fridge": "холодильник", "refrigerator": "холодильник",
	"strap": "ремешок", "straps": "ремешок",
	"bag": "сумка", "bags": "сумка",
	"backpack": "рюкзак", "backpacks": "рюкзак",
	"holder": "держатель", "holders": "держатель",
	"stand": "подставка", "stands": "подставка",
	"adapter": "адаптер", "adapters": "адаптер",
	"remote": "пульт", "remotes": "пульт",
}

// orgRoleSuffixes are Russian compound-organization division suffixes matched at the end
// of fused names (e.g. "Сбербанк", "АльфаСтрахование", "Роснефть", "Росатом", "Аэрофлот").
var orgRoleSuffixes = []string{
	"банк", "страхование", "нефть", "такси", "еда", "маркет", "экспресс", "атом", "флот", "сити", "река",
}

// canonicalMeasurementUnits maps SI/IT measurement unit tokens (Cyrillic and Latin)
// to a shared canonical key so equivalent specs ("5 kg" vs "5 кг", "16 gb" vs "16 гб")
// match without penalty, while mismatched or swapped specs ("5 kg" vs "5", "5 kg 10 g" vs "10 kg 5 g")
// are penalized.
var canonicalMeasurementUnits = map[string]string{
	"кг": "kg", "kg": "kg",
	"г": "g", "гр": "g", "g": "g",
	"мг": "mg", "mg": "mg",
	"л": "l", "l": "l",
	"мл": "ml", "ml": "ml",
	"мм": "mm", "mm": "mm",
	"см": "cm", "cm": "cm",
	"м": "m", "m": "m",
	"вт": "w", "w": "w",
	"квт": "kw", "kw": "kw",
	"в": "v", "v": "v",
	"а": "a", "a": "a",
	"мач": "mah", "mah": "mah",
	"гб": "gb", "gb": "gb",
	"мб": "mb", "mb": "mb",
	"тб": "tb", "tb": "tb",
	"гц": "hz", "hz": "hz",
	"мгц": "mhz", "mhz": "mhz",
	"ггц": "ghz", "ghz": "ghz",
}

// Score computes the hybrid similarity between query and target with explainable breakdown.
func Score(query, target string, opts MatchOptions) ScoreResult {
	return ScorePrepared(Prepare(query, opts), Prepare(target, opts), opts)
}

// ScorePrepared computes hybrid similarity between two precomputed Prepared entities.
// If pa or pb were prepared with incompatible MatchOptions (e.g. a required signal was disabled
// during Prepare), ScorePrepared transparently recomputes a local copy without mutating inputs.
func ScorePrepared(pa, pb Prepared, opts MatchOptions) ScoreResult {
	opts.Weights = sanitizeWeightOptions(opts.Weights)
	pa = ensurePrepared(pa, opts)
	pb = ensurePrepared(pb, opts)
	if pa.Norm == "" || pb.Norm == "" {
		return ScoreResult{}
	}
	if pa.Norm == pb.Norm {
		bd := ScoreBreakdown{
			Edit: 1.0, JaroWinkler: 1.0, Trigram: 1.0, TokenSort: 1.0, TokenSet: 1.0,
		}
		if opts.EnablePhonetic && pa.RuMeta != "" && pb.RuMeta != "" {
			bd.Phonetic = 1.0
		}
		if opts.EnableCrossScript && len(pa.CrossKeys) > 0 && len(pb.CrossKeys) > 0 {
			bd.CrossScript = 1.0
		}
		return ScoreResult{Score: 1.0, Breakdown: bd}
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
			pen := preparedNumericAndRolePenalty(pa, pb)
			if hasAsymmetricProductCategory(pa, pb) {
				pen = math.Max(pen, 0.30)
			}
			if pen > 0 {
				bd.NumericPenalty = pen
				score *= (1.0 - pen)
			}
		}
		if opts.GuardShortEntities {
			if pen := preparedCrossShortEntityPenalty(pa, pb); pen > 0 {
				bd.ShortPenalty = pen
				score *= (1.0 - pen)
			}
		}
		return ScoreResult{Score: clamp01(score), Breakdown: bd}
	}

	// Same-script metrics
	bd.Edit = WeightedDamerau(pa.Norm, pb.Norm, opts.Weights)
	bd.JaroWinkler = JaroWinkler(pa.Norm, pb.Norm)
	if pa.Trigrams != nil && pb.Trigrams != nil {
		bd.Trigram = trigramSetJaccard(pa.Trigrams, pb.Trigrams)
	} else if pa.Trigrams != nil {
		bd.Trigram = trigramMapAgainstNorm(pa.Trigrams, pb.Norm)
	} else if pb.Trigrams != nil {
		bd.Trigram = trigramMapAgainstNorm(pb.Trigrams, pa.Norm)
	} else {
		bd.Trigram = trigramSetJaccard(extractPaddedTrigrams(pa.Norm), extractPaddedTrigrams(pb.Norm))
	}
	if pa.SingleWord && pb.SingleWord {
		bd.TokenSort = bd.Edit
		bd.TokenSet = bd.Edit
	} else {
		if pa.SortedNorm == pa.Norm && pb.SortedNorm == pb.Norm {
			bd.TokenSort = bd.Edit
		} else {
			bd.TokenSort = WeightedDamerau(pa.SortedNorm, pb.SortedNorm, opts.Weights)
		}
		bd.TokenSet = tokenSetRatioFromTokens(pa.Tokens, pb.Tokens, opts.Weights, bd.TokenSort)
	}

	// Russian Metaphone
	if opts.EnablePhonetic && pa.RuMeta != "" && pb.RuMeta != "" {
		if pa.RuMeta == pb.RuMeta {
			bd.Phonetic = 1.0
		} else {
			bd.Phonetic = DamerauSimilarity(pa.RuMeta, pb.RuMeta)
		}
	}

	// Cross-script key similarity also provides a unified consonant-vowel phonetic signal.
	// On same-script pairs, compare the collapsed primary phonetic keys directly so long
	// multi-word same-script names avoid redundant O(tokens^2) matrix matching while preserving
	// full cross-script phonetic matching on EN<->RU pairs above.
	if opts.EnableCrossScript && len(pa.CrossKeys) > 0 && len(pb.CrossKeys) > 0 {
		ka0, kb0 := pa.CrossKeys[0], pb.CrossKeys[0]
		if ka0 == kb0 && ka0 != "" {
			bd.CrossScript = 1.0
		} else {
			ja := strings.ReplaceAll(ka0, " ", "")
			jb := strings.ReplaceAll(kb0, " ", "")
			bd.CrossScript = weightedASCIIKeySim(ja, jb)
		}
	}

	surface := math.Max(bd.Edit, bd.TokenSort)
	if len(pa.Tokens) != len(pb.Tokens) && bd.TokenSet > surface {
		if !opts.GuardNumbers || (!preparedConflictingRole(pa, pb) && !hasAsymmetricProductCategory(pa, pb) && !hasRoleOrgExtraQualifier(pa, pb)) {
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

// trigramMapAgainstNorm computes exact padded-trigram Jaccard between precomputed map ga and
// normalized string normB without allocating a Go map for normB (used in Index reranking).
func trigramMapAgainstNorm(ga map[string]struct{}, normB string) float64 {
	if len(ga) == 0 || normB == "" {
		return 0.0
	}
	if len(normB) > 96 {
		return trigramSetJaccard(ga, extractPaddedTrigrams(normB))
	}
	var seenHashes [128]uint64
	seen := seenHashes[:0]
	var runeBuf [64]rune
	var gramBuf [16]byte
	inter := 0
	uniqB := 0

	rest := normB
	for len(rest) > 0 {
		sp := strings.IndexByte(rest, ' ')
		var word string
		if sp < 0 {
			word = rest
			rest = ""
		} else {
			word = rest[:sp]
			rest = rest[sp+1:]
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
			h := fnv64TaggedBytes(tagNormTrigram, b)
			dup := false
			for _, x := range seen {
				if x == h {
					dup = true
					break
				}
			}
			if dup {
				continue
			}
			seen = append(seen, h)
			uniqB++
			if _, ok := ga[string(b)]; ok {
				inter++
			}
		}
	}
	if inter == 0 || uniqB == 0 {
		return 0.0
	}
	return float64(inter) / float64(len(ga)+uniqB-inter)
}

func tokenSetRatioFromTokens(ta, tb []string, w WeightOptions, tokenSortHint float64) float64 {
	if len(ta) == 0 || len(tb) == 0 {
		return 0.0
	}
	// Stack-allocated dedup & intersection for typical entity token counts (<= 16 tokens).
	var interStack, diffAStack, diffBStack [16]string
	var uniqAStack, uniqBStack [16]string
	uniqA := uniqAStack[:0]
	for _, t := range ta {
		if !containsToken(uniqA, t) {
			uniqA = append(uniqA, t)
		}
	}
	uniqB := uniqBStack[:0]
	for _, t := range tb {
		if !containsToken(uniqB, t) {
			uniqB = append(uniqB, t)
		}
	}
	inter := interStack[:0]
	diffA := diffAStack[:0]
	for _, t := range uniqA {
		if containsToken(uniqB, t) {
			inter = append(inter, t)
		} else {
			diffA = append(diffA, t)
		}
	}
	diffB := diffBStack[:0]
	for _, t := range uniqB {
		if !containsToken(uniqA, t) {
			diffB = append(diffB, t)
		}
	}

	// Fast paths avoiding redundant WeightedDamerau calls:
	// - Identical unique token sets -> 1.0
	// - Zero shared tokens and no duplicate tokens -> sCombA == SortedNorm(A), sCombB == SortedNorm(B)
	if len(diffA) == 0 && len(diffB) == 0 {
		return 1.0
	}
	if len(inter) == 0 && len(uniqA) == len(ta) && len(uniqB) == len(tb) && tokenSortHint >= 0 {
		return tokenSortHint
	}

	sort.Strings(inter)
	sort.Strings(diffA)
	sort.Strings(diffB)

	sInter := strings.Join(inter, " ")
	sCombA := sInter
	if len(diffA) > 0 {
		if sCombA != "" {
			sCombA += " " + strings.Join(diffA, " ")
		} else {
			sCombA = strings.Join(diffA, " ")
		}
	}
	sCombB := sInter
	if len(diffB) > 0 {
		if sCombB != "" {
			sCombB += " " + strings.Join(diffB, " ")
		} else {
			sCombB = strings.Join(diffB, " ")
		}
	}

	best := WeightedDamerau(sCombA, sCombB, w)
	if sInter != "" {
		if len(diffA) == 0 {
			return 1.0
		}
		if s := WeightedDamerau(sInter, sCombA, w); s > best {
			best = s
		}
		if len(diffB) == 0 {
			return 1.0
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
	if (len(pa.UnitTokens) > 0 || len(pb.UnitTokens) > 0) && !sameStringSet(pa.UnitTokens, pb.UnitTokens) {
		pen = math.Max(pen, 0.35)
	}
	if (len(pa.ModTokens) > 0 || len(pb.ModTokens) > 0) && !sameStringSet(pa.ModTokens, pb.ModTokens) {
		pen = math.Max(pen, 0.35)
	}
	if preparedConflictingRole(pa, pb) {
		pen = math.Max(pen, 0.42)
	}
	return pen
}

// hasRoleOrgExtraQualifier prevents TokenSet from inflating asymmetric subsidiary/division names
// that already carry a role noun (e.g. "СберСтрахование" vs "СберСтрахование жизни"),
// while still allowing harmless repetition of the same role noun ("Газпромбанк" vs "банк Газпромбанк").
func hasRoleOrgExtraQualifier(pa, pb Prepared) bool {
	if len(pa.RoleTokens) == 0 || len(pb.RoleTokens) == 0 {
		return false
	}
	if len(pa.Tokens) == len(pb.Tokens) || (len(pa.Tokens) != 1 && len(pb.Tokens) != 1) {
		return false
	}
	single, multi := pa.Tokens[0], pb.Tokens
	singleRoles := pa.RoleTokens
	if len(pb.Tokens) == 1 {
		single, multi = pb.Tokens[0], pa.Tokens
		singleRoles = pb.RoleTokens
	}
	matched := false
	hasExtraSubstantial := false
	for _, tok := range multi {
		if tok == single {
			matched = true
			continue
		}
		if containsToken(singleRoles, tok) {
			continue
		}
		if len([]rune(tok)) >= 4 {
			hasExtraSubstantial = true
		}
	}
	return matched && hasExtraSubstantial
}

func hasAsymmetricProductCategory(pa, pb Prepared) bool {
	var ca, cb []string
	for _, r := range pa.RoleTokens {
		if _, ok := productCategoryTokens[r]; ok {
			ca = append(ca, r)
		}
	}
	for _, r := range pb.RoleTokens {
		if _, ok := productCategoryTokens[r]; ok {
			cb = append(cb, r)
		}
	}
	if len(ca) == 0 && len(cb) == 0 {
		return false
	}
	if sameStringSet(ca, cb) {
		return false
	}
	relevant := make([]string, 0, len(ca)+len(cb))
	relevant = append(relevant, ca...)
	relevant = append(relevant, cb...)
	effA := augmentRolesWithEnEquivalents(pa, ca, relevant)
	effB := augmentRolesWithEnEquivalents(pb, cb, relevant)
	return !sameStringSet(effA, effB)
}

// augmentRolesWithEnEquivalents adds canonical roles from enCategoryEquivalents found in p's
// normalized tokens ONLY when that canonical role is already present in relevant (the union of
// RoleTokens across the compared pair). This keeps role matching symmetric and prevents shared
// English brand/media tokens ("Apple Watch", "Smart TV") from introducing spurious mismatches
// while reconciling mixed-script compounds ("Apple Watch adapter" <-> "Apple Watch адаптер",
// "кабель-адаптер" <-> "кабель-adapter").
func augmentRolesWithEnEquivalents(p Prepared, base, relevant []string) []string {
	if len(relevant) == 0 {
		return base
	}
	toks := p.Tokens
	if len(toks) == 0 && p.Norm != "" {
		toks = strings.Fields(p.Norm)
	}
	if len(toks) == 0 {
		return base
	}
	out := base
	copied := false
	for _, tok := range toks {
		canon, ok := enCategoryEquivalents[tok]
		if !ok || !containsToken(relevant, canon) || containsToken(out, canon) {
			continue
		}
		if !copied {
			dup := make([]string, len(base), len(base)+2)
			copy(dup, base)
			out = dup
			copied = true
		}
		out = append(out, canon)
	}
	return out
}

func preparedConflictingRole(pa, pb Prepared) bool {
	if len(pa.RoleTokens) > 0 && len(pb.RoleTokens) > 0 && !sameStringSet(pa.RoleTokens, pb.RoleTokens) {
		relevant := make([]string, 0, len(pa.RoleTokens)+len(pb.RoleTokens))
		relevant = append(relevant, pa.RoleTokens...)
		relevant = append(relevant, pb.RoleTokens...)
		effA := augmentRolesWithEnEquivalents(pa, pa.RoleTokens, relevant)
		effB := augmentRolesWithEnEquivalents(pb, pb.RoleTokens, relevant)
		if !sameStringSet(effA, effB) {
			return true
		}
	}
	if pa.HasPrepDlya != pb.HasPrepDlya {
		withDlya, other := pa, pb
		if !withDlya.HasPrepDlya {
			withDlya, other = pb, pa
		}
		// Asymmetric "для" indicates an accessory/compatibility mismatch when:
		// 1) the "для"-side contains a product/role noun ("чехол для Samsung" vs "Samsung"),
		// 2) the phrase starts with "для" ("для iPhone" vs "iPhone"), or
		// 3) none of the head tokens before "для" match any token on the other side
		//    ("держалка для iPhone" vs "iPhone"), whereas synonymous dative phrases share
		//    the head noun ("подарки для женщин" vs "подарки женщинам").
		if len(withDlya.RoleTokens) > 0 || len(other.RoleTokens) > 0 {
			return true
		}
		toks := withDlya.Tokens
		if len(toks) == 0 && withDlya.Norm != "" {
			toks = strings.Fields(withDlya.Norm)
		}
		if len(toks) == 0 || toks[0] == "для" {
			return true
		}
		otherToks := other.Tokens
		if len(otherToks) == 0 && other.Norm != "" {
			otherToks = strings.Fields(other.Norm)
		}
		if !sharesHeadBeforeDlya(toks, otherToks) {
			return true
		}
	}
	return false
}

func sharesHeadBeforeDlya(dlyaToks, otherToks []string) bool {
	for _, t := range dlyaToks {
		if t == "для" {
			break
		}
		tr := []rune(t)
		if len(tr) < 3 {
			continue
		}
		for _, o := range otherToks {
			if t == o {
				return true
			}
			or := []rune(o)
			if len(or) >= 3 && min(len(tr), len(or)) >= 4 {
				prefix := min(4, min(len(tr), len(or)))
				match := true
				for i := 0; i < prefix; i++ {
					if tr[i] != or[i] {
						match = false
						break
					}
				}
				if match {
					return true
				}
			}
		}
	}
	return false
}

func extractRoles(toks []string) []string {
	var out []string
	for _, t := range toks {
		if canon, ok := distinctRoleTokens[t]; ok {
			out = append(out, canon)
			continue
		}
		for _, role := range orgRoleSuffixes {
			if len(t) > len(role)+2 && strings.HasSuffix(t, role) {
				out = append(out, role)
				break
			}
		}
	}
	return out
}

// extractNumericTokensForGuard extracts numeric/model tokens like ExtractNumericTokens,
// applying the same compact model-code joining ("P-6000" / "P 6000" -> "p6000", "BM-2300W" -> "bm2300w")
// and stripping recognized measurement-unit suffixes before homoglyph folding (e.g. "5кг" / "5kg" -> "5",
// "5см" / "5cm" -> "5", "16гб" / "16gb" -> "16") because the unit identity is already bound
// in UnitTokens ("5:kg", "5:cm", "16:gb"). Model codes like "s23", "k5", "ddr4", "205/55"
// are kept verbatim.
func extractNumericTokensForGuard(s string) []string {
	toks := tokenizeAndCompactModelCodes(s, DefaultNormalizeOptions())
	var nums []string
	for _, tok := range toks {
		if !tokenHasDigit(tok) {
			continue
		}
		if num, _, ok := splitAttachedQuantityUnit(tok); ok {
			nums = append(nums, num)
			continue
		}
		rs := []rune(tok)
		for i, r := range rs {
			if rep, ok := cyrToLatHomoglyph[r]; ok {
				rs[i] = rep
			}
		}
		nums = append(nums, string(rs))
	}
	return nums
}

// nonModelCodePrefixes lists 1–3 letter prepositions, conjunctions, particles, and common
// words that must never be glued onto a following number as an alphanumeric SKU prefix.
var nonModelCodePrefixes = map[string]struct{}{
	// Russian 1–3 letter function words, particles & common nouns
	"в": {}, "во": {}, "на": {}, "по": {}, "от": {}, "до": {}, "за": {}, "из": {},
	"у": {}, "к": {}, "ко": {}, "с": {}, "со": {}, "о": {}, "об": {}, "и": {}, "а": {},
	"но": {}, "не": {}, "ни": {}, "же": {}, "бы": {}, "ли": {}, "то": {}, "да": {},
	"ну": {}, "отд": {}, "шт": {}, "г": {}, "ул": {}, "д": {}, "кв": {},
	"для": {}, "при": {}, "под": {}, "над": {}, "без": {}, "про": {}, "или": {}, "как": {},
	"что": {}, "все": {}, "его": {}, "она": {}, "они": {}, "это": {}, "тут": {}, "там": {},
	"где": {}, "нет": {}, "год": {}, "дом": {}, "мир": {}, "лес": {}, "кот": {}, "пес": {},
	"сон": {}, "сын": {}, "код": {}, "тип": {}, "вид": {}, "вес": {}, "ток": {}, "пар": {},
	"газ": {}, "лед": {}, "мед": {}, "сыр": {}, "чай": {}, "сок": {}, "суп": {}, "рис": {},
	"лук": {}, "мак": {}, "лак": {}, "мел": {}, "пол": {}, "зал": {}, "бар": {}, "душ": {},
	"фен": {}, "бак": {}, "вал": {}, "нож": {}, "мяч": {}, "куб": {}, "шар": {}, "топ": {},
	"хит": {}, "раз": {}, "два": {}, "три": {}, "сто": {}, "тыс": {}, "млн": {}, "млр": {},
	"руб": {}, "коп": {}, "уп": {}, "кор": {}, "ком": {}, "нач": {}, "зав": {}, "зам": {},
	"ген": {}, "рос": {}, "мос": {}, "спб": {}, "рф": {}, "сша": {}, "кнр": {},
	// English 1–3 letter function words, common words & tech abbreviations
	"in": {}, "on": {}, "at": {}, "to": {}, "of": {}, "by": {}, "or": {}, "no": {},
	"us": {}, "uk": {}, "ru": {}, "go": {}, "is": {}, "be": {}, "an": {}, "as": {},
	"up": {}, "if": {}, "my": {}, "we": {}, "he": {}, "it": {}, "do": {}, "so": {},
	"the": {}, "and": {}, "for": {}, "not": {}, "but": {}, "all": {}, "any": {}, "can": {},
	"had": {}, "her": {}, "was": {}, "one": {}, "two": {}, "six": {}, "ten": {}, "out": {},
	"day": {}, "get": {}, "has": {}, "him": {}, "his": {}, "how": {}, "man": {}, "new": {},
	"now": {}, "old": {}, "see": {}, "way": {}, "who": {}, "boy": {}, "did": {}, "its": {},
	"let": {}, "put": {}, "say": {}, "she": {}, "too": {}, "use": {}, "air": {}, "pro": {},
	"max": {}, "min": {}, "top": {}, "set": {}, "box": {}, "kit": {}, "bag": {}, "cup": {},
	"cap": {}, "pen": {}, "key": {}, "car": {}, "bus": {}, "van": {}, "dog": {}, "cat": {},
	"bed": {}, "mat": {}, "pad": {}, "fan": {}, "led": {}, "lcd": {}, "ips": {}, "usb": {},
	"aux": {}, "lan": {}, "wan": {}, "cpu": {}, "gpu": {}, "ram": {}, "ssd": {}, "hdd": {},
	"psu": {}, "dvd": {}, "nfc": {}, "gps": {}, "sim": {}, "app": {}, "web": {}, "ios": {},
	"mac": {}, "win": {}, "red": {}, "hot": {}, "ice": {}, "dry": {}, "wet": {}, "big": {},
	"low": {}, "mid": {}, "raw": {}, "bio": {}, "eco": {}, "fit": {}, "gym": {}, "run": {},
	"ski": {}, "spa": {}, "tea": {}, "oil": {}, "gel": {}, "wax": {}, "ink": {}, "ton": {},
	"ver": {}, "gen": {}, "rev": {}, "vol": {}, "num": {}, "art": {}, "sku": {}, "lot": {},
	"ref": {}, "pin": {}, "bit": {}, "bar": {}, "psi": {}, "rpm": {}, "dpi": {}, "fps": {},
	"rgb": {}, "hdr": {}, "uhd": {}, "fhd": {}, "qhd": {}, "kwh": {},
}

func isSingleScriptAlphaModelPart(tok string, maxLen int) (rCount int, isCyr bool, ok bool) {
	hasLat := false
	hasCyr := false
	for _, r := range tok {
		if r >= 'a' && r <= 'z' {
			hasLat = true
		} else if r >= 'а' && r <= 'я' {
			hasCyr = true
		} else {
			return 0, false, false
		}
		rCount++
		if rCount > maxLen {
			return 0, false, false
		}
	}
	if rCount == 0 || (hasLat && hasCyr) {
		return 0, false, false
	}
	if _, stop := nonModelCodePrefixes[tok]; stop {
		return 0, false, false
	}
	if _, mod := modelModifiers[tok]; mod {
		return 0, false, false
	}
	if _, cat := productCategoryTokens[tok]; cat {
		return 0, false, false
	}
	if _, leg := legalSuffixes[tok]; leg {
		return 0, false, false
	}
	// 3-letter measurement units (e.g. "mah", "ghz", "mhz", "квт", "мач", "ггц", "мгц") are never model prefixes.
	if rCount == 3 {
		if _, unit := canonicalMeasurementUnits[tok]; unit {
			return 0, false, false
		}
	}
	return rCount, hasCyr, true
}

func isModelCodePrefix(tok string) (ok bool, isCyr bool, requireMultiDigit bool) {
	rCount, cyr, ok := isSingleScriptAlphaModelPart(tok, 3)
	if !ok {
		return false, false, false
	}
	return true, cyr, rCount == 3
}

func isModelCodeNumericTail(tok string, prefixIsCyr bool, requireMultiDigit bool) bool {
	if len(tok) == 0 || tok[0] < '0' || tok[0] > '9' {
		return false
	}
	// Never compact fractions/decimals or tokens with punctuation ("1.5", "205/55").
	// Allow trailing digits plus an optional 1–2 letter suffix in the same script as the prefix
	// (e.g. "6000", "2300w", "1000x", "650m", "23", "23м"), excluding multi-char units.
	i := 0
	for i < len(tok) && tok[i] >= '0' && tok[i] <= '9' {
		i++
	}
	if requireMultiDigit && i < 2 {
		return false
	}
	if i == len(tok) {
		return true
	}
	suffix := tok[i:]
	if _, _, isMultiUnit := splitAttachedMultiCharUnit(tok); isMultiUnit {
		return false
	}
	sufRunes := 0
	for _, r := range suffix {
		if prefixIsCyr {
			if r < 'а' || r > 'я' {
				return false
			}
		} else {
			if r < 'a' || r > 'z' {
				return false
			}
		}
		sufRunes++
		if sufRunes > 2 {
			return false
		}
	}
	return sufRunes > 0
}

func isAllASCIIDigits(tok string) bool {
	if tok == "" {
		return false
	}
	for i := 0; i < len(tok); i++ {
		if tok[i] < '0' || tok[i] > '9' {
			return false
		}
	}
	return true
}

func isModelCodeTrailingSuffix(tok string, prefixIsCyr bool) bool {
	rCount, isCyr, ok := isSingleScriptAlphaModelPart(tok, 1)
	if !ok || rCount != 1 || isCyr != prefixIsCyr {
		return false
	}
	if isUnitToken(tok) {
		return false
	}
	return true
}

// isAlnumModelPrefixDigits matches an already-merged alphanumeric code of the form
// <1..3 single-script letters><pure ASCII digits> (e.g. "ax53", "dwe560", "f16"),
// applying the same prefix stop-list and 3-letter >=2-digit constraints as isModelCodePrefix.
func isAlnumModelPrefixDigits(tok string) (ok bool, isCyr bool) {
	digitStart := -1
	for i := 0; i < len(tok); i++ {
		if tok[i] >= '0' && tok[i] <= '9' {
			digitStart = i
			break
		}
	}
	if digitStart <= 0 {
		return false, false
	}
	prefix := tok[:digitStart]
	digits := tok[digitStart:]
	if !isAllASCIIDigits(digits) {
		return false, false
	}
	okPrefix, prefixIsCyr, requireMultiDigit := isModelCodePrefix(prefix)
	if !okPrefix || (requireMultiDigit && len(digits) < 2) {
		return false, false
	}
	return true, prefixIsCyr
}

// suffixActsAsNextPrefix reports whether a standalone 1-letter token at sufIdx actually starts
// the following model code ("F 16 S 24" -> "f16", "s24"; "F 16 S-24V" -> "f16", "s24v")
// rather than being a trailing suffix of the preceding code ("DeWalt DWE 560 K 220V" ->
// "dewalt", "dwe560k", "220v"). When the following token is an attached measurement quantity
// such as "220v" or "24v", the standalone letter is treated as its prefix only when explicitly
// bound by a direct hyphen ("S-24V"), not across whitespace ("K 220V").
func suffixActsAsNextPrefix(toks []string, hyphenBefore []bool, sufIdx int, prefixIsCyr bool) bool {
	if sufIdx+1 >= len(toks) {
		return false
	}
	nextTok := toks[sufIdx+1]
	nextFollowedByUnit := sufIdx+2 < len(toks) && isPureQuantityNumber(nextTok) && isUnitToken(toks[sufIdx+2])
	if nextFollowedByUnit || !isModelCodeNumericTail(nextTok, prefixIsCyr, false) {
		return false
	}
	if _, _, isAttachedQty := splitAttachedQuantityUnit(nextTok); isAttachedQty {
		return sufIdx+1 < len(hyphenBefore) && hyphenBefore[sufIdx+1]
	}
	return true
}

func tokenizeAndCompactModelCodes(s string, opts NormalizeOptions) []string {
	rawTokens, rawHyphen := tokenizeWithHyphen(s, opts)
	expTokens, expHyphen := expandAttachedQuantityTokensWithHyphen(rawTokens, rawHyphen)
	return compactModelCodeTokensWithHyphen(expTokens, expHyphen)
}

// compactModelCodeTokens merges adjacent short alphabetic SKU prefixes (1–3 letters, plus
// slash-separated code prefixes like "ECH/AS-2000") with their following numeric/alphanumeric code
// and optional space/hyphen-separated single-letter model suffix ("P-6000" / "P 6000" -> "p6000",
// "BM-2300W" -> "bm2300w", "BWS-900" -> "bws900", "DWE-560K" / "DWE 560 K" / "DWE560 K" -> "dwe560k",
// "RT-AX 53 U" / "RT-AX53 U" -> "ax53u", "RTX 3060" -> "rtx3060", "МБ-23" -> "мб23") without affecting
// measurement quantities ("16 мб 23", "m 5 kg", "GSB 18 V", "DWE 560 K 220V"), adjacent model codes
// ("F 16 S 24" / "F 16 S-24V" -> "f16", "s24v"), or longer brand/model words ("iPhone 14").
func compactModelCodeTokens(toks []string) []string {
	return compactModelCodeTokensWithHyphen(toks, nil)
}

func compactModelCodeTokensWithHyphen(toks []string, hyphenBefore []bool) []string {
	if len(toks) < 2 {
		return toks
	}
	out := make([]string, 0, len(toks))
	for i := 0; i < len(toks); i++ {
		if i+1 < len(toks) {
			if okPrefix, prefixIsCyr, requireMultiDigit := isModelCodePrefix(toks[i]); okPrefix {
				// Do not merge if the prefix itself acts as a measurement unit for a preceding pure number
				// ("16 мб 23", "5 кг 10") or if the following number is followed by a unit ("x 5 kg", "GSB 18 V").
				// Preceding non-unit quantities like "220V P-6000" still merge "P-6000" -> "p6000".
				prevActsAsQuantityUnit := i > 0 && isPureQuantityNumber(toks[i-1]) && isUnitToken(toks[i])
				nextFollowedByUnit := i+2 < len(toks) && isPureQuantityNumber(toks[i+1]) && isUnitToken(toks[i+2])
				if !prevActsAsQuantityUnit && !nextFollowedByUnit && isModelCodeNumericTail(toks[i+1], prefixIsCyr, requireMultiDigit) {
					merged := toks[i] + toks[i+1]
					// Optionally attach a space/hyphen-separated single-letter model suffix in the same script
					// ("RT-AX 53 U" -> "ax53u", "DWE 560 K" -> "dwe560k", "DWM 102 S" -> "dwm102s")
					// unless that letter starts a following model code ("F 16 S 24" / "F 16 S-24V").
					if i+2 < len(toks) && isAllASCIIDigits(toks[i+1]) && isModelCodeTrailingSuffix(toks[i+2], prefixIsCyr) &&
						!suffixActsAsNextPrefix(toks, hyphenBefore, i+2, prefixIsCyr) {
						out = append(out, merged+toks[i+2])
						i += 2
						continue
					}
					out = append(out, merged)
					i++
					continue
				}
			}
			// Also attach a space/hyphen-separated single-letter suffix after an already-merged
			// prefix+digits token ("RT-AX53 U" -> "ax53u", "DWE560 K" -> "dwe560k") with the same guards.
			if okAlnum, prefixIsCyr := isAlnumModelPrefixDigits(toks[i]); okAlnum &&
				isModelCodeTrailingSuffix(toks[i+1], prefixIsCyr) &&
				!suffixActsAsNextPrefix(toks, hyphenBefore, i+1, prefixIsCyr) {
				out = append(out, toks[i]+toks[i+1])
				i++
				continue
			}
		}
		out = append(out, toks[i])
	}
	return out
}

func isUnitToken(tok string) bool {
	_, ok := canonicalMeasurementUnits[tok]
	return ok
}

// expandAttachedQuantityTokensWithHyphen separates unambiguous multi-character measurement units from
// attached leading numbers ("5kg" -> "5", "kg"; "16гб" -> "16", "гб") inside Prepared so
// equivalent quantity notations score identically without changing Normalize/Tokenize output.
func expandAttachedQuantityTokensWithHyphen(toks []string, hyphenBefore []bool) ([]string, []bool) {
	if len(toks) == 0 {
		return nil, nil
	}
	out := make([]string, 0, len(toks))
	outH := make([]bool, 0, len(toks))
	for i, tok := range toks {
		hb := i < len(hyphenBefore) && hyphenBefore[i]
		if num, unit, ok := splitAttachedMultiCharUnit(tok); ok {
			out = append(out, num, unit)
			outH = append(outH, hb, false)
		} else {
			out = append(out, tok)
			outH = append(outH, hb)
		}
	}
	return out, outH
}

func isPureQuantityNumber(tok string) bool {
	if tok == "" {
		return false
	}
	hasDigit := false
	for _, r := range tok {
		if r >= '0' && r <= '9' {
			hasDigit = true
		} else if r != '.' && r != '/' {
			return false
		}
	}
	return hasDigit
}

func splitAttachedQuantityUnit(tok string) (num, canonUnit string, ok bool) {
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
	if u, exists := canonicalMeasurementUnits[suffix]; exists {
		return tok[:i], u, true
	}
	return "", "", false
}

// extractQuantityUnits binds each numeric value to its immediately following (or attached)
// canonical measurement unit (e.g. "5 kg" / "5 кг" / "5кг" -> "5:kg"). Standalone Russian
// preposition/conjunction letters ("в", "а") are only treated as units when attached to a
// number ("220в") or not followed by a Cyrillic word ("блок питания 12 в" vs "дом 5 в москве").
func extractQuantityUnits(toks []string) []string {
	var out []string
	for i := 0; i < len(toks); i++ {
		t := toks[i]
		if num, u, ok := splitAttachedQuantityUnit(t); ok {
			out = append(out, num+":"+u)
			continue
		}
		if i+1 < len(toks) && isPureQuantityNumber(t) {
			next := toks[i+1]
			u, ok := canonicalMeasurementUnits[next]
			if !ok {
				continue
			}
			// Guard Russian single-letter preposition/conjunction "в"/"а" followed by a Cyrillic word.
			if (next == "в" || next == "а") && i+2 < len(toks) && HasCyrillic(toks[i+2]) {
				continue
			}
			out = append(out, t+":"+u)
			i++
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

func isVoicedInitialContext(r rune) bool {
	if isCyrVowel(r) || isLatVowel(r) {
		return true
	}
	switch r {
	case 'в', 'л', 'м', 'н', 'р', 'v', 'l', 'm', 'n', 'r', 'w':
		return true
	}
	return false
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
	return isVoicedInitialContext(pa.SecondRune) && isVoicedInitialContext(pb.SecondRune)
}

func initialObstruentClass(r rune) (class byte, voiced bool, ok bool) {
	switch r {
	case 'д', 'd':
		return 'T', true, true
	case 'т', 't':
		return 'T', false, true
	case 'б', 'b':
		return 'P', true, true
	case 'п', 'p':
		return 'P', false, true
	case 'г', 'g':
		return 'K', true, true
	case 'к', 'k', 'q':
		return 'K', false, true
	case 'з', 'z':
		return 'S', true, true
	case 'с', 's':
		return 'S', false, true
	}
	return 0, false, false
}

func crossInitialCompatible(a, b byte) bool {
	if a == b {
		return true
	}
	if isPhonVowel(a) && isPhonVowel(b) {
		return true
	}
	if a > b {
		a, b = b, a
	}
	switch [2]byte{a, b} {
	case [2]byte{'C', 'S'}, [2]byte{'C', 'Z'}, [2]byte{'S', 'Z'}, [2]byte{'H', 'K'}:
		return true
	}
	return false
}

func stripCrossKeyVowels(k string) string {
	var buf [64]byte
	dst := buf[:0]
	for i := 0; i < len(k); i++ {
		ch := k[i]
		if !isPhonVowel(ch) {
			dst = append(dst, ch)
		}
	}
	return string(dst)
}

func crossConsSkeletonCompatible(ca, cb string) bool {
	if len(ca) != len(cb) {
		return false
	}
	for i := 0; i < len(ca); i++ {
		x, y := ca[i], cb[i]
		if x == y {
			continue
		}
		if x > y {
			x, y = y, x
		}
		switch [2]byte{x, y} {
		case [2]byte{'C', 'S'}, [2]byte{'C', 'Z'}, [2]byte{'S', 'Z'}, [2]byte{'H', 'K'}, [2]byte{'M', 'N'}:
			continue
		default:
			return false
		}
	}
	return true
}

func isInitialAcronymClusterProthesis(ka, kb string) bool {
	// Handles Russian letter-name pronunciation of Latin consonant-cluster acronyms:
	// "NVIDIA" (NFITIA) <-> "энвидиа" (INFITIA), "LG" (LK) <-> "элджи" (ILCI),
	// "MSI" (MSI) <-> "эмэсай" (IMISAI), without affecting vowel-initial pairs like "NOAA" vs "ЯНАО".
	check := func(acro, spelled string) bool {
		if len(acro) < 2 || len(spelled) < 2 {
			return false
		}
		if spelled[0] != 'I' || isPhonVowel(acro[0]) || isPhonVowel(acro[1]) {
			return false
		}
		switch acro[0] {
		case 'F', 'L', 'M', 'N', 'S':
			return spelled[1] == acro[0]
		}
		return false
	}
	return check(ka, kb) || check(kb, ka)
}

func isEnglishOneInitial(pa, pb Prepared) bool {
	return (strings.HasPrefix(pa.Norm, "one") && pb.FirstRune == 'в') ||
		(strings.HasPrefix(pb.Norm, "one") && pa.FirstRune == 'в')
}

// preparedCrossShortEntityPenalty guards single-word EN<->RU pairs against false phonetic
// collapses caused by:
//  1. conflicting initial obstruent voicing before a vowel/sonorant ("Дайсон" vs "Tyson"),
//  2. missing/added or incompatible word-initial phoneme ("Smartavia" vs "Мордовия",
//     "ChatGPT" vs "ОДКБ", "NOAA" vs "ЯНАО", "Lada" vs "НАТО"),
//  3. differing consonant skeletons on very short (<= 5 runes) cross-script words
//     ("Metro" vs "Метео", "Kyodo" vs "Катар", "NASA" vs "НАТО").
func preparedCrossShortEntityPenalty(pa, pb Prepared) float64 {
	if !pa.SingleWord || !pb.SingleWord {
		return 0.0
	}
	pen := 0.0
	maxL := max(pa.RuneLen, pb.RuneLen)
	if maxL <= 7 {
		ca, va, oka := initialObstruentClass(pa.FirstRune)
		cb, vb, okb := initialObstruentClass(pb.FirstRune)
		if oka && okb && ca == cb && va != vb && isVoicedInitialContext(pa.SecondRune) && isVoicedInitialContext(pb.SecondRune) {
			pen = math.Max(pen, 0.25)
		}
	}
	if len(pa.CrossKeys) > 0 && len(pb.CrossKeys) > 0 {
		checkedInitial := false
		initialMatch := isEnglishOneInitial(pa, pb)
		if !initialMatch {
			for _, ka := range pa.CrossKeys {
				if ka == "" || ka[0] >= 0x80 {
					continue
				}
				for _, kb := range pb.CrossKeys {
					if kb == "" || kb[0] >= 0x80 {
						continue
					}
					checkedInitial = true
					if crossInitialCompatible(ka[0], kb[0]) || isInitialAcronymClusterProthesis(ka, kb) {
						initialMatch = true
						break
					}
				}
				if initialMatch {
					break
				}
			}
		}
		if checkedInitial && !initialMatch {
			pen = math.Max(pen, 0.22)
		}
		if maxL <= 5 {
			checkedCons := false
			consMatch := false
			for _, ka := range pa.CrossKeys {
				if ka == "" || !isASCIIString(ka) {
					continue
				}
				ca := stripCrossKeyVowels(ka)
				for _, kb := range pb.CrossKeys {
					if kb == "" || !isASCIIString(kb) {
						continue
					}
					checkedCons = true
					if crossConsSkeletonCompatible(ca, stripCrossKeyVowels(kb)) {
						consMatch = true
						break
					}
				}
				if consMatch {
					break
				}
			}
			if checkedCons && !consMatch {
				pen = math.Max(pen, 0.20)
			}
		}
	}
	return pen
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
