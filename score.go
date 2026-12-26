package rufuzzy

import (
	"math"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"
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
// Note: CrossScript reports the raw cross-script phonetic similarity prior to multiplicative
// guards (NumericPenalty, ShortPenalty) and smooth monotonic per-pair compression
// (cross-script subset, fused-compound, multi-word residual, and medium-length consonant guards).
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

	prepared    bool
	prepOpts    MatchOptions
	parenParsed bool
	parenBase   []string
	parenGroups []parenTokenGroup
	dirParsed   bool
	dirPivot    dirPivotSpec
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
		p.parenParsed = true
		if strings.IndexByte(s, '(') >= 0 {
			p.parenBase, p.parenGroups = splitParenGroups(s, opts.Normalize)
		} else {
			p.parenBase = p.Tokens
		}
		if !opts.Normalize.StripLegalSuffixes {
			p.dirParsed = true
			p.dirPivot = extractDirPivot(s, p.Tokens, opts.Normalize)
		}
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

// cyrModelModifiers maps unambiguous Cyrillic spellings of English model-tier modifiers
// to their canonical Latin keys ("макс" -> "max", "ультра" -> "ultra", etc.).
// Context-sensitive "про" (which can be a Russian preposition in "книга про космос")
// is handled explicitly in extractModifiers.
var cyrModelModifiers = map[string]string{
	"макс":   "max",
	"плюс":   "plus",
	"ультра": "ultra",
	"мини":   "mini",
	"лайт":   "lite",
	"супер":  "super",
	"эйр":    "air",
	"эир":    "air",
}

// mediaRoleTokens are platform/media container nouns that change entity identity both
// asymmetrically ("Telegram-канал" vs "Telegram") and when qualified by a specific channel
// name ("Telegram-канал Baza" vs "Telegram-канал").
var mediaRoleTokens = map[string]struct{}{
	"канал": {}, "бот": {}, "чат": {},
}

// productCategoryTokens denote canonical product/device/media categories that alter entity
// identity even when present on only one side (e.g. "ПК Альфа" vs "Альфа", "Планшеты Samsung
// Galaxy A" vs "Samsung Galaxy", "чехол Samsung" vs "Samsung", "Telegram-канал" vs "Telegram").
var productCategoryTokens = map[string]struct{}{
	"чехол": {}, "смартфон": {}, "телефон": {}, "планшет": {}, "кабель": {}, "зарядка": {},
	"стекло": {}, "пленка": {}, "аккумулятор": {}, "шуруповерт": {}, "фильтр": {}, "пылесос": {},
	"насадка": {}, "шланг": {}, "пк": {}, "ноутбук": {}, "монитор": {}, "принтер": {},
	"наушники": {}, "часы": {}, "телевизор": {}, "роутер": {}, "клавиатура": {}, "колонка": {},
	"холодильник": {}, "ремешок": {}, "сумка": {}, "рюкзак": {}, "держатель": {}, "подставка": {},
	"адаптер": {}, "пульт": {},
	"весы": {}, "кроссовки": {}, "куртка": {}, "газонокосилка": {},
	"канал": {}, "бот": {}, "чат": {},
}

// distinctRoleTokens maps high-signal Russian category/division nouns (singular, plural,
// and genitive forms used after "для") to a canonical role key so inflected forms
// ("планшет"/"планшеты"/"планшета", "смартфон"/"смартфона", "чехол"/"чехлы") match without
// false conflict while different or asymmetric categories remain distinct.
// English category equivalents live in enCategoryEquivalents and are reconciled per pair.
var distinctRoleTokens = map[string]string{
	"чехол": "чехол", "чехлы": "чехол", "чехла": "чехол", "чехлов": "чехол",
	"смартфон": "смартфон", "смартфоны": "смартфон", "смартфона": "смартфон", "смартфонов": "смартфон",
	"телефон": "телефон", "телефоны": "телефон", "телефона": "телефон", "телефонов": "телефон",
	"планшет": "планшет", "планшеты": "планшет", "планшета": "планшет", "планшетов": "планшет",
	"кабель": "кабель", "кабели": "кабель", "кабеля": "кабель", "кабелей": "кабель",
	"зарядка": "зарядка", "зарядки": "зарядка", "зарядок": "зарядка",
	"стекло": "стекло", "стекла": "стекло", "стекол": "стекло",
	"пленка": "пленка", "пленки": "пленка", "пленок": "пленка",
	"аккумулятор": "аккумулятор", "аккумуляторы": "аккумулятор", "аккумулятора": "аккумулятор", "аккумуляторов": "аккумулятор",
	"шуруповерт": "шуруповерт", "шуруповерты": "шуруповерт", "шуруповерта": "шуруповерт", "шуруповертов": "шуруповерт",
	"фильтр": "фильтр", "фильтры": "фильтр", "фильтра": "фильтр", "фильтров": "фильтр",
	"пылесос": "пылесос", "пылесосы": "пылесос", "пылесоса": "пылесос", "пылесосов": "пылесос",
	"насадка": "насадка", "насадки": "насадка", "насадок": "насадка",
	"шланг": "шланг", "шланги": "шланг", "шланга": "шланг", "шлангов": "шланг",
	"пк": "пк",
	"ноутбук": "ноутбук", "ноутбуки": "ноутбук", "ноутбука": "ноутбук", "ноутбуков": "ноутбук",
	"монитор": "монитор", "мониторы": "монитор", "монитора": "монитор", "мониторов": "монитор",
	"принтер": "принтер", "принтеры": "принтер", "принтера": "принтер", "принтеров": "принтер",
	"наушник": "наушники", "наушники": "наушники", "наушника": "наушники", "наушников": "наушники",
	"часы": "часы", "часов": "часы", "смартчасы": "часы", "смартчасов": "часы",
	"телевизор": "телевизор", "телевизоры": "телевизор", "телевизора": "телевизор", "телевизоров": "телевизор",
	"роутер": "роутер", "роутеры": "роутер", "роутера": "роутер", "роутеров": "роутер",
	"клавиатура": "клавиатура", "клавиатуры": "клавиатура", "клавиатур": "клавиатура",
	"колонка": "колонка", "колонки": "колонка", "колонок": "колонка",
	"холодильник": "холодильник", "холодильники": "холодильник", "холодильника": "холодильник", "холодильников": "холодильник",
	"ремешок": "ремешок", "ремешки": "ремешок", "ремешка": "ремешок", "ремешков": "ремешок",
	"сумка": "сумка", "сумки": "сумка", "сумок": "сумка",
	"рюкзак": "рюкзак", "рюкзаки": "рюкзак", "рюкзака": "рюкзак", "рюкзаков": "рюкзак",
	"держатель": "держатель", "держатели": "держатель", "держателя": "держатель", "держателей": "держатель",
	"подставка": "подставка", "подставки": "подставка", "подставок": "подставка",
	"адаптер": "адаптер", "адаптеры": "адаптер", "адаптера": "адаптер", "адаптеров": "адаптер",
	"пульт": "пульт", "пульты": "пульт", "пульта": "пульт", "пультов": "пульт",
	"весы": "весы", "весов": "весы", "весам": "весы", "весами": "весы",
	"кроссовка": "кроссовки", "кроссовки": "кроссовки", "кроссовок": "кроссовки", "кроссовкам": "кроссовки",
	"куртка": "куртка", "куртки": "куртка", "куртку": "куртка", "курток": "куртка",
	"газонокосилка": "газонокосилка", "газонокосилки": "газонокосилка", "газонокосилку": "газонокосилка", "газонокосилок": "газонокосилка",
	"канал": "канал", "каналы": "канал", "канала": "канал", "каналов": "канал",
	"бот": "бот", "боты": "бот", "бота": "бот",
	"чат": "чат", "чаты": "чат", "чата": "чат",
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
	"scale": "весы", "scales": "весы",
	"sneaker": "кроссовки", "sneakers": "кроссовки",
	"jacket": "куртка", "jackets": "куртка",
	"lawnmower": "газонокосилка", "lawnmowers": "газонокосилка",
	"channel": "канал", "channels": "канал",
	"bot": "бот", "bots": "бот",
	"chat": "чат", "chats": "чат",
}

// orgRoleSuffixEntry maps an inflected Russian compound-organization division suffix
// at the end of fused names (e.g. "Сбербанк"/"Сбербанка", "СберСтрахование"/"СберСтрахования",
// "Роснефть"/"Роснефти", "Росатом"/"Росатома", "Аэрофлот"/"Аэрофлота") to its canonical role.
type orgRoleSuffixEntry struct {
	suffix string
	canon  string
}

var orgRoleSuffixes = []orgRoleSuffixEntry{
	{"страхование", "страхование"}, {"страхования", "страхование"}, {"страхованию", "страхование"},
	{"страхованием", "страхование"}, {"страховании", "страхование"},
	{"банк", "банк"}, {"банка", "банк"}, {"банку", "банк"}, {"банком", "банк"},
	{"банке", "банк"}, {"банки", "банк"}, {"банков", "банк"},
	{"нефть", "нефть"}, {"нефти", "нефть"}, {"нефтью", "нефть"},
	{"флот", "флот"}, {"флота", "флот"}, {"флоту", "флот"}, {"флотом", "флот"}, {"флоте", "флот"},
	{"атом", "атом"}, {"атома", "атом"}, {"атому", "атом"}, {"атомом", "атом"}, {"атоме", "атом"},
	{"маркет", "маркет"}, {"маркета", "маркет"}, {"маркету", "маркет"}, {"маркетом", "маркет"}, {"маркете", "маркет"},
	{"экспресс", "экспресс"}, {"экспресса", "экспресс"}, {"экспрессу", "экспресс"}, {"экспрессом", "экспресс"}, {"экспрессе", "экспресс"},
	{"река", "река"}, {"реки", "река"}, {"реке", "река"}, {"реку", "река"}, {"рекой", "река"},
	{"такси", "такси"}, {"еда", "еда"}, {"сити", "сити"},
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
		if opts.EnablePhonetic && pa.RuMeta != "" && pb.RuMeta != "" && !pa.HasLat && !pb.HasLat {
			bd.Phonetic = 1.0
		}
		if opts.EnableCrossScript && len(pa.CrossKeys) > 0 && len(pb.CrossKeys) > 0 {
			bd.CrossScript = 1.0
		}
		if opts.GuardNumbers && !opts.Normalize.StripLegalSuffixes && hasProductDirectionInversion(pa, pb, opts.Normalize) {
			bd.NumericPenalty = 0.35
			return ScoreResult{Score: 0.65, Breakdown: bd}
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
			pen := preparedNumericAndRolePenalty(pa, pb, opts, true)
			if hasAsymmetricProductCategory(pa, pb) {
				pen = math.Max(pen, 0.30)
			}
			ta, tb := preparedTokens(pa), preparedTokens(pb)
			if len(ta) != len(tb) {
				switch hasRoleOrgExtraQualifier(pa, pb, opts) {
				case roleQualMedia:
					pen = math.Max(pen, 0.25)
				case roleQualDefault, roleQualInst:
					pen = math.Max(pen, 0.22)
				}
			}
			if hasAsymmetricParenQualifier(pa, pb, opts) {
				pen = math.Max(pen, 0.22)
			}
			if rPen := residualTokenConflictPenalty(pa, pb, opts, true); rPen > pen {
				pen = rPen
			}
			if !opts.Normalize.StripLegalSuffixes {
				if hasProductPrepPolarityConflict(pa, pb) {
					pen = math.Max(pen, 0.38)
				}
				if hasProductDirectionInversion(pa, pb, opts.Normalize) {
					pen = math.Max(pen, 0.35)
				}
			}
			if pen > 0 {
				bd.NumericPenalty = pen
				score *= (1.0 - pen)
			}
			if score > 0.70 && hasFusedCrossCompoundConflict(pa, pb, opts) {
				score = 0.70 + 0.25*(score-0.70)
			}
			if score > 0.68 && crossMultiWordHasResidualConflict(pa, pb, opts) {
				score = 0.68 + 0.25*(score-0.68)
			}
			score = crossSubsetCompress(pa, pb, score, opts)
		}
		if opts.GuardShortEntities {
			pen := preparedCrossShortEntityPenalty(pa, pb)
			if vPen := spelledAcronymVoicingPenalty(pa, pb); vPen > pen {
				pen = vPen
			}
			if pen > 0 {
				bd.ShortPenalty = pen
				score *= (1.0 - pen)
			}
			score = crossMediumConsonantCompress(pa, pb, score)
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

	// Russian Metaphone covers Cyrillic tokens only; skip it when either side contains Latin
	// tokens so shared Russian category prefixes ("Чехол для смартфона POCO" vs "Nike",
	// "Аэрогриль DEMIAND Duos" vs "Sanders", "Telegram-канал Baza" vs "Telegram-канал") never
	// produce a spurious Phonetic=1.0 boost that ignores differing Latin brand/model names.
	if opts.EnablePhonetic && pa.RuMeta != "" && pb.RuMeta != "" && !pa.HasLat && !pb.HasLat {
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

	dedRel := dedRelNone
	var dedA, dedB dedicationSpec
	roleQual := roleQualNone
	hasParenQual := false
	hasPrepPolarity := false
	hasDirInversion := false
	if opts.GuardNumbers {
		dedA, dedB, dedRel = evaluateDedications(pa, pb, opts)
		switch dedRel {
		case dedRelCompat:
			if len(dedA.base) != len(dedB.base) {
				roleQual = hasRoleOrgExtraQualifierTokens(dedA.base, dedB.base, pa, pb, opts)
			}
		case dedRelOneSide:
			dBase, oBase := dedA.base, dedB.base
			if dedB.kind == dedicationPerson {
				dBase, oBase = dedB.base, dedA.base
			}
			if isSpecificDedicationBase(oBase) {
				if len(dBase) != len(oBase) {
					roleQual = hasRoleOrgExtraQualifierTokens(dBase, oBase, pa, pb, opts)
				}
			} else if len(pa.Tokens) != len(pb.Tokens) {
				roleQual = hasRoleOrgExtraQualifier(pa, pb, opts)
			}
		default:
			if len(pa.Tokens) != len(pb.Tokens) {
				roleQual = hasRoleOrgExtraQualifier(pa, pb, opts)
			}
		}
		hasParenQual = hasAsymmetricParenQualifier(pa, pb, opts)
		if !opts.Normalize.StripLegalSuffixes {
			hasPrepPolarity = hasProductPrepPolarityConflict(pa, pb)
			hasDirInversion = hasProductDirectionInversion(pa, pb, opts.Normalize)
		}
	}

	surface := math.Max(bd.Edit, bd.TokenSort)
	if hasDirInversion {
		surface = bd.Edit
	} else if len(pa.Tokens) != len(pb.Tokens) && bd.TokenSet > surface {
		suppressTokenSet := opts.GuardNumbers && (preparedConflictingRole(pa, pb) ||
			hasAsymmetricProductCategory(pa, pb) ||
			roleQual != roleQualNone ||
			hasParenQual ||
			hasPrepPolarity ||
			dedRel == dedRelConflict ||
			hasProductExtraLatinQualifier(pa, pb, opts))
		if !suppressTokenSet {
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
	if opts.GuardNumbers && roleQual == roleQualNone {
		if canonScore := canonicalDedicationScore(dedA, dedB, dedRel, pa, pb, opts); canonScore > score {
			score = canonScore
		}
	}

	if opts.GuardNumbers {
		pen := preparedNumericAndRolePenalty(pa, pb, opts, false)
		switch roleQual {
		case roleQualMedia:
			pen = math.Max(pen, 0.22)
		case roleQualInst:
			pen = math.Max(pen, 0.12)
		}
		if hasParenQual {
			pen = math.Max(pen, 0.22)
		}
		if hasPrepPolarity {
			pen = math.Max(pen, 0.38)
		}
		if hasDirInversion {
			pen = math.Max(pen, 0.35)
		}
		if dedRel == dedRelConflict {
			pen = math.Max(pen, 0.25)
		}
		if rPen := residualTokenConflictPenalty(pa, pb, opts, false); rPen > pen {
			pen = rPen
		}
		if pen > 0 {
			bd.NumericPenalty = pen
			score *= (1.0 - pen)
		}
	}

	if opts.GuardShortEntities {
		pen := preparedShortEntityPenalty(pa, pb, bd.Phonetic)
		if opts.EnableCrossScript {
			if vPen := spelledAcronymVoicingPenalty(pa, pb); vPen > pen {
				pen = vPen
			}
		}
		if pen > 0 {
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

func preparedTokens(p Prepared) []string {
	if len(p.Tokens) > 0 || p.Norm == "" {
		return p.Tokens
	}
	return splitSpacesFast(p.Norm)
}

func sameTokenMultiset(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	if len(a) == 0 {
		return true
	}
	var saStack, sbStack [16]string
	var sa, sb []string
	if len(a) <= len(saStack) {
		sa = saStack[:len(a)]
		sb = sbStack[:len(b)]
	} else {
		sa = make([]string, len(a))
		sb = make([]string, len(b))
	}
	copy(sa, a)
	copy(sb, b)
	sort.Strings(sa)
	sort.Strings(sb)
	for i := range sa {
		if sa[i] != sb[i] {
			return false
		}
	}
	return true
}

func preparedNumericAndRolePenalty(pa, pb Prepared, opts MatchOptions, crossPair bool) float64 {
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
	if !(crossPair && pa.SingleWord && pb.SingleWord && (len(pa.ModTokens) == 0 || len(pb.ModTokens) == 0)) &&
		(len(pa.ModTokens) > 0 || len(pb.ModTokens) > 0) && !sameStringSet(pa.ModTokens, pb.ModTokens) {
		pen = math.Max(pen, 0.35)
	}
	ta, tb := preparedTokens(pa), preparedTokens(pb)
	if !sameTokenMultiset(ta, tb) {
		sa := extractSeriesTokens(ta)
		sb := extractSeriesTokens(tb)
		if len(sa) > 0 && len(sb) > 0 {
			if !sameStringSet(sa, sb) {
				pen = math.Max(pen, 0.38)
			}
		} else if (len(sa) > 0) != (len(sb) > 0) {
			if !crossPair {
				if !isJoinedSeriesTokenMatch(ta, tb) {
					pen = math.Max(pen, 0.25)
				}
			} else if len(ta) != len(tb) {
				// Penalize mixed-script single-letter series additions ("Город N" vs "Город")
				// only when the series-bearing side mixes Cyrillic and Latin itself (never
				// pure-Latin toponyms with hyphenated ezafe/conjunctions like "Shahr-e Kord"
				// <-> "Шехре-Корд" or "Pul-e Khomri" <-> "Пули-Хумри"), and the other side
				// has no single-letter token at all ("Samsung Galaxy A" <-> "Самсунг Галакси А").
				seriesPrep, otherToks := pa, tb
				if len(sb) > 0 {
					seriesPrep, otherToks = pb, ta
				}
				if seriesPrep.HasCyr && seriesPrep.HasLat && !hasAnySingleLetterToken(otherToks) && !isJoinedSeriesTokenMatch(ta, tb) {
					pen = math.Max(pen, 0.25)
				}
			}
		}
		if !opts.Normalize.StripLegalSuffixes {
			s2a := extractProductTwoLetterSeries(pa, ta, opts.Normalize)
			s2b := extractProductTwoLetterSeries(pb, tb, opts.Normalize)
			if len(s2a) > 0 && len(s2b) > 0 {
				if !sameStringSet(s2a, s2b) {
					pen = math.Max(pen, 0.38)
				}
			} else if !crossPair && (len(s2a) > 0) != (len(s2b) > 0) {
				if !isJoinedTwoLetterSeriesMatch(ta, tb) {
					pen = math.Max(pen, 0.28)
				}
			}
			if aPen := productAudienceConflictPenalty(ta, tb, opts.Weights); aPen > pen {
				pen = aPen
			}
		}
	}
	if preparedConflictingRole(pa, pb) {
		pen = math.Max(pen, 0.42)
	}
	return pen
}

// productAudienceTokens maps unambiguous target-audience qualifiers (used only in product profile
// when GuardNumbers is enabled) to canonical audience groups so inflections match cleanly
// ("подарки для женщин" <-> "подарки женщинам", "памперсы для девочек" <-> "памперсы девочкам",
// "adidas kids" <-> "адидас кидс") while opposing or asymmetric product audiences are separated
// ("куртка мужская зима" != "куртка женская зима", "adidas кроссовки" != "adidas kids кроссовки").
var productAudienceTokens = map[string]string{
	"мужской": "male", "мужская": "male", "мужское": "male", "мужские": "male",
	"мужского": "male", "мужских": "male", "мужчинам": "male", "мужчин": "male",
	"men": "male", "mens": "male", "male": "male",
	"женский": "female", "женская": "female", "женское": "female", "женские": "female",
	"женского": "female", "женских": "female", "женщинам": "female", "женщин": "female",
	"women": "female", "womens": "female", "female": "female", "ladies": "female",
	"детский": "kids", "детская": "kids", "детское": "kids", "детские": "kids",
	"детского": "kids", "детских": "kids", "детей": "kids", "детям": "kids",
	"подростковый": "kids", "подростковая": "kids", "подростковое": "kids", "подростковые": "kids",
	"малышей": "kids", "малышам": "kids",
	"kids": "kids", "kid": "kids", "кидс": "kids", "кидз": "kids",
	"children": "kids", "child": "kids", "junior": "kids", "джуниор": "kids",
	"baby": "kids", "toddler": "kids",
	"мальчик": "boy", "мальчика": "boy", "мальчиков": "boy", "мальчикам": "boy", "boy": "boy", "boys": "boy",
	"девочка": "girl", "девочки": "girl", "девочек": "girl", "девочкам": "girl", "girl": "girl", "girls": "girl",
	"унисекс": "unisex", "unisex": "unisex",
}

func extractProductAudience(toks []string) []string {
	var out []string
	for _, t := range toks {
		if g, ok := productAudienceTokens[t]; ok && !containsToken(out, g) {
			out = append(out, g)
		}
	}
	return out
}

func productAudienceConflictPenalty(ta, tb []string, w WeightOptions) float64 {
	if len(ta) < 2 && len(tb) < 2 {
		return 0.0
	}
	aa := extractProductAudience(ta)
	ab := extractProductAudience(tb)
	if len(aa) == 0 && len(ab) == 0 {
		return 0.0
	}
	if sameStringSet(aa, ab) {
		return 0.0
	}
	if len(aa) > 0 && len(ab) > 0 {
		return 0.30
	}
	// Asymmetric audience token: skip penalty if strings fuse identically ("кидс бокс" <-> "кидсбокс"),
	// if an audience token appears as a fused prefix/suffix inside a compound token on the other side,
	// or if every audience group matches a close spelling typo of any inflected form of that group
	// (e.g. "подарки для денщин" <-> "подарки женщинам": "денщин" is 1 edit from "женщин").
	if strings.Join(ta, "") == strings.Join(tb, "") {
		return 0.0
	}
	withToks, withGroups, withoutAud := ta, aa, tb
	if len(aa) == 0 {
		withToks, withGroups, withoutAud = tb, ab, ta
	}
	allMatchedByTypo := true
	for _, grp := range withGroups {
		matched := false
		for _, o := range withoutAud {
			for _, wt := range withToks {
				if productAudienceTokens[wt] == grp && len(o) > len(wt) &&
					(strings.HasPrefix(o, wt) || strings.HasSuffix(o, wt)) {
					matched = true
					break
				}
			}
			if matched {
				break
			}
			if utf8.RuneCountInString(o) < 5 {
				continue
			}
			for form, fGrp := range productAudienceTokens {
				if fGrp != grp || utf8.RuneCountInString(form) < 5 {
					continue
				}
				if WeightedDamerau(form, o, w) >= 0.78 {
					matched = true
					break
				}
			}
			if matched {
				break
			}
		}
		if !matched {
			allMatchedByTypo = false
			break
		}
	}
	if allMatchedByTypo {
		return 0.0
	}
	return 0.25
}

func isProductTwoLetterSeriesAt(toks []string, i int) bool {
	if i < 1 || i >= len(toks) {
		return false
	}
	t := toks[i]
	if len(t) != 2 || t[0] < 'a' || t[0] > 'z' || t[1] < 'a' || t[1] > 'z' {
		return false
	}
	if isLatVowel(rune(t[0])) || isLatVowel(rune(t[1])) {
		return false
	}
	if _, stop := nonModelCodePrefixes[t]; stop {
		return false
	}
	if _, unit := canonicalMeasurementUnits[t]; unit {
		return false
	}
	if _, mod := modelModifiers[t]; mod {
		return false
	}
	if _, leg := legalSuffixes[t]; leg {
		return false
	}
	if _, leg := trailingLegalSuffixes[t]; leg {
		return false
	}
	if _, cat := enCategoryEquivalents[t]; cat {
		return false
	}
	prev := toks[i-1]
	return HasLatin(prev) && !HasCyrillic(prev) && len(prev) >= 2 && !isPureQuantityNumber(prev)
}

func extractProductTwoLetterSeries(p Prepared, toks []string, normOpts NormalizeOptions) []string {
	if len(toks) < 2 {
		return nil
	}
	checkToks := toks
	if preparedHasParen(p, normOpts) {
		base, groups := preparedParenGroups(p, normOpts)
		hasParenAcronym := false
		for _, g := range groups {
			for _, pt := range g.tokens {
				if isParenTokenAcronym(pt, base, nil, g.prefixLen) {
					hasParenAcronym = true
					break
				}
			}
			if hasParenAcronym {
				break
			}
		}
		if hasParenAcronym {
			// Rebuild token list in original positional order, dropping only parenthetical
			// tokens that spell an acronym of the outside text or preceding prefix so
			// non-acronym tokens inside parentheses keep their preceding token context
			// (e.g. "Husqvarna (LC) пила", "Financial Times (FT) (LC) edition").
			checkToks = make([]string, 0, len(toks))
			basePos := 0
			for _, g := range groups {
				if g.prefixLen > basePos {
					checkToks = append(checkToks, base[basePos:g.prefixLen]...)
					basePos = g.prefixLen
				}
				for _, pt := range g.tokens {
					if isParenTokenAcronym(pt, base, nil, g.prefixLen) {
						continue
					}
					checkToks = append(checkToks, pt)
				}
			}
			if basePos < len(base) {
				checkToks = append(checkToks, base[basePos:]...)
			}
		}
	}
	var out []string
	for i := 1; i < len(checkToks); i++ {
		if isProductTwoLetterSeriesAt(checkToks, i) && !containsToken(out, checkToks[i]) {
			out = append(out, checkToks[i])
		}
	}
	return out
}

func isJoinedTwoLetterSeriesMatch(ta, tb []string) bool {
	check := func(split, joined []string) bool {
		found := false
		for i := 1; i < len(split); i++ {
			if !isProductTwoLetterSeriesAt(split, i) {
				continue
			}
			found = true
			t := split[i]
			rightJoined := i+1 < len(split) && containsToken(joined, t+split[i+1])
			leftJoined := containsToken(joined, split[i-1]+t)
			if !rightJoined && !leftJoined {
				return false
			}
		}
		return found
	}
	return check(ta, tb) || check(tb, ta)
}

// hasProductExtraLatinQualifier reports whether, in product mode, the longer side of a same-script
// pair contains an unmatched substantive Latin brand/lineup/series token (e.g. "magic" in
// "honor magic 8 pro" vs "honor 8 pro", "lc" in "газонокосилка husqvarna lc" vs "husqvarna",
// "kids" in "adidas kids кроссовки" vs "adidas кроссовки") that is NOT formed by splitting a
// joined token on the opposite side ("G-Shock" <-> "GShock", "Dual Zone" <-> "DualZone") and
// NOT an English equivalent of a Russian category on the other side. Suppressing the TokenSet
// boost prevents partial product names from inflating past the match threshold.
func hasProductExtraLatinQualifier(pa, pb Prepared, opts MatchOptions) bool {
	if opts.Normalize.StripLegalSuffixes {
		return false
	}
	ta, tb := preparedTokens(pa), preparedTokens(pb)
	if len(ta) < 2 || len(tb) < 2 {
		return false
	}
	checkExtra := func(srcPrep Prepared, src, dst []string, dstRoles []string) bool {
		var pBase []string
		var pGroups []parenTokenGroup
		parsedParen := false
		for i, t := range src {
			if containsToken(dst, t) {
				continue
			}
			if !HasLatin(t) || HasCyrillic(t) || tokenHasDigit(t) || len(t) < 2 {
				continue
			}
			if _, fn := residualFunctionWords[t]; fn {
				continue
			}
			if _, u := canonicalMeasurementUnits[t]; u {
				continue
			}
			if canon, ok := enCategoryEquivalents[t]; ok && containsToken(dstRoles, canon) {
				continue
			}
			if (i > 0 && containsToken(dst, src[i-1]+t)) || (i+1 < len(src) && containsToken(dst, t+src[i+1])) {
				continue
			}
			if isAcronymOfTokens(t, dst) {
				continue
			}
			if preparedHasParen(srcPrep, opts.Normalize) {
				if !parsedParen {
					pBase, pGroups = preparedParenGroups(srcPrep, opts.Normalize)
					parsedParen = true
				}
				if len(pGroups) > 0 && isTokenAnyParenAcronym(t, pBase, dst, pGroups) {
					continue
				}
			}
			// Ignore close spelling typos of a token already present on dst
			isTypo := false
			for _, o := range dst {
				if HasLatin(o) && !HasCyrillic(o) && WeightedDamerau(t, o, opts.Weights) >= 0.72 {
					isTypo = true
					break
				}
			}
			if !isTypo {
				return true
			}
		}
		return false
	}
	return checkExtra(pa, ta, tb, pb.RoleTokens) || checkExtra(pb, tb, ta, pa.RoleTokens)
}

func hasMediaRole(roles []string) bool {
	for _, r := range roles {
		if _, ok := mediaRoleTokens[r]; ok {
			return true
		}
	}
	return false
}

// seriesPrecedingMarkers lists words after which a following single Latin letter "a"
// denotes a series/connector/tier rather than the English indefinite article
// (e.g. "USB Type A Cable", "Samsung Galaxy A", "Vitamin A").
var seriesPrecedingMarkers = map[string]struct{}{
	"type": {}, "class": {}, "series": {}, "model": {}, "gen": {}, "usb": {},
	"galaxy": {}, "grade": {}, "tier": {}, "plan": {}, "group": {}, "version": {},
	"size": {}, "vitamin": {}, "category": {},
	"серия": {}, "класс": {}, "тип": {}, "модель": {}, "версия": {}, "размер": {}, "группа": {},
}

// isSeriesLetterAt is the single classifier shared by extractSeriesTokens and
// isJoinedSeriesTokenMatch for single-letter Latin series qualifiers.
func isSeriesLetterAt(toks []string, i int) bool {
	if i < 1 || i >= len(toks) {
		return false
	}
	t := toks[i]
	if len(t) != 1 || t[0] < 'a' || t[0] > 'z' {
		return false
	}
	prev := toks[i-1]
	if isPureQuantityNumber(prev) && isUnitToken(t) {
		return false
	}
	if t == "x" && isPureQuantityNumber(prev) && i+1 < len(toks) && isPureQuantityNumber(toks[i+1]) {
		return false
	}
	if t == "a" && i+1 < len(toks) {
		next := toks[i+1]
		// Treat "a" as an English article only between two ordinary Latin words when the
		// preceding word is not a series/type marker ("Rent a Car" vs "USB Type A черный").
		if HasLatin(prev) && !HasCyrillic(prev) && !tokenHasDigit(prev) &&
			HasLatin(next) && !HasCyrillic(next) && !tokenHasDigit(next) {
			if _, isMarker := seriesPrecedingMarkers[prev]; !isMarker {
				return false
			}
		}
	}
	return true
}

// extractSeriesTokens extracts single-letter Latin series/lineup qualifiers following a brand
// or model word (e.g. "realme P" vs "Realme B", "Samsung Galaxy A" vs "Samsung Galaxy S",
// "USB Type A черный" vs "USB Type черный", "USB A" vs "USB C").
func extractSeriesTokens(toks []string) []string {
	if len(toks) < 2 {
		return nil
	}
	var out []string
	for i := 1; i < len(toks); i++ {
		if isSeriesLetterAt(toks, i) {
			out = append(out, toks[i])
		}
	}
	return out
}

// isJoinedSeriesTokenMatch reports whether every single-letter Latin series token in one side
// joins with an adjacent token (either right: "Часы G-Shock" <-> "Часы GShock", or left:
// "Кабель USB-C" <-> "Кабель USBC") to form an existing token on the other side.
func isJoinedSeriesTokenMatch(ta, tb []string) bool {
	check := func(split, joined []string) bool {
		found := false
		for i := 1; i < len(split); i++ {
			if !isSeriesLetterAt(split, i) {
				continue
			}
			found = true
			t := split[i]
			rightJoined := i+1 < len(split) && containsToken(joined, t+split[i+1])
			leftJoined := containsToken(joined, split[i-1]+t)
			if !rightJoined && !leftJoined {
				return false
			}
		}
		return found
	}
	return check(ta, tb) || check(tb, ta)
}

func initialLetterEquiv(a, b rune) bool {
	if a == b {
		return true
	}
	if b >= 'а' && b <= 'я' && a >= 'a' && a <= 'z' {
		a, b = b, a
	}
	if a < 'а' || a > 'я' || b < 'a' || b > 'z' {
		return false
	}
	switch a {
	case 'а':
		return b == 'a'
	case 'б':
		return b == 'b'
	case 'в':
		return b == 'v' || b == 'w'
	case 'г':
		return b == 'g' || b == 'h'
	case 'д':
		return b == 'd'
	case 'е', 'э':
		return b == 'e'
	case 'ж':
		return b == 'z' || b == 'j'
	case 'з':
		return b == 'z'
	case 'и':
		return b == 'i'
	case 'й':
		return b == 'y' || b == 'j' || b == 'i'
	case 'к':
		return b == 'k' || b == 'c' || b == 'q'
	case 'л':
		return b == 'l'
	case 'м':
		return b == 'm'
	case 'н':
		return b == 'n'
	case 'о':
		return b == 'o'
	case 'п':
		return b == 'p'
	case 'р':
		return b == 'r'
	case 'с':
		return b == 's' || b == 'c'
	case 'т':
		return b == 't'
	case 'у':
		return b == 'u'
	case 'ф':
		return b == 'f'
	case 'х':
		return b == 'h' || b == 'x' || b == 'k'
	case 'ц':
		return b == 'c' || b == 't'
	case 'ч':
		return b == 'c'
	case 'ш', 'щ':
		return b == 's'
	case 'ы':
		return b == 'y'
	case 'ю':
		return b == 'y' || b == 'u'
	case 'я':
		return b == 'y'
	}
	return false
}

// russianCompoundStemPrefixes lists unambiguous Russian combining first stems (plus narrow
// non-compound stem exclusions such as "туристический", "автоматический", "информационный")
// used to locate true internal morpheme boundaries for single-extra-letter compound initialisms
// (e.g. "тур|операторов" -> АТОР, "нефте|перерабатывающий" -> МНПЗ, "газо|химический" -> АГХК,
// "аэро|гидродинамический" -> ЦАГИ, "электро|механический" -> УЭМЗ) without accepting arbitrary
// internal letters such as "(АТЕР)" or "(АТПР)" or false splits inside plain adjectives
// ("государственный", "российский", "городской", "финансовый").
var russianCompoundStemPrefixes = []string{
	"тур", "нефте", "газо", "аэро", "электро", "авто", "авиа", "судо", "рыбо",
	"энерго", "радио", "теле", "тепло", "гидро", "био", "хим", "машино",
	"приборо", "станко", "металло", "вагоно", "сельхоз", "лесо", "горно",
	"водо", "градо", "здраво", "микро", "нано", "кино", "фото", "метео",
	"крипто", "кибер", "строй", "информ", "само", "дальне",
}

func isNonCompoundPrefixRest(pref, rest string) bool {
	switch pref {
	case "тур":
		return strings.HasPrefix(rest, "ист")
	case "авто":
		return strings.HasPrefix(rest, "мат") || strings.HasPrefix(rest, "ном") ||
			strings.HasPrefix(rest, "риз") || strings.HasPrefix(rest, "рит")
	case "био":
		return strings.HasPrefix(rest, "граф") || strings.HasPrefix(rest, "лог")
	case "хим":
		return strings.HasPrefix(rest, "ич") || strings.HasPrefix(rest, "ик")
	case "информ":
		return strings.HasPrefix(rest, "ац") || strings.HasPrefix(rest, "ир")
	case "само":
		return strings.HasPrefix(rest, "й") || strings.HasPrefix(rest, "стоят") ||
			strings.HasPrefix(rest, "зван") || strings.HasPrefix(rest, "вольн") ||
			strings.HasPrefix(rest, "родн")
	case "дальне":
		return strings.HasPrefix(rest, "й")
	}
	return false
}

func compoundSecondStemInitial(tok string) (rune, bool) {
	if utf8.RuneCountInString(tok) < 9 {
		return 0, false
	}
	for _, pref := range russianCompoundStemPrefixes {
		if strings.HasPrefix(tok, pref) {
			rest := tok[len(pref):]
			if utf8.RuneCountInString(rest) >= 4 && !isNonCompoundPrefixRest(pref, rest) {
				r, _ := utf8.DecodeRuneInString(rest)
				if r != utf8.RuneError && unicode.IsLetter(r) {
					return r, true
				}
			}
		}
	}
	return 0, false
}

// isAcronymOfTokens reports whether cand is an initialism/acronym formed from the leading
// letters of baseToks (e.g. "ap" for ["associated", "press"], "мгу" or "mgu" for ["московский",
// "государственный", "университет"], "срнц" or "srnc"), including single-extra-letter Russian
// compound initialisms where one long compound word (>= 9 runes) splits on a recognized
// Russian combining prefix and contributes both its leading letter and the exact second-stem
// initial (e.g. "атор" for "ассоциация тур|операторов россии", "мнпз" for
// "московский нефте|перерабатывающий завод", "агхк", "цаги").
func isAcronymOfTokens(cand string, baseToks []string) bool {
	cr := []rune(cand)
	if len(cr) < 2 || len(cr) > len(baseToks)+1 {
		return false
	}
	var contentToks []string
	var initials []rune
	for _, bt := range baseToks {
		if _, skip := residualFunctionWords[bt]; skip {
			continue
		}
		r, _ := utf8.DecodeRuneInString(bt)
		if r != utf8.RuneError {
			contentToks = append(contentToks, bt)
			initials = append(initials, r)
		}
	}
	if len(cr) == len(initials) {
		match := true
		for i := range cr {
			if !initialLetterEquiv(cr[i], initials[i]) {
				match = false
				break
			}
		}
		if match {
			return true
		}
	}
	if len(cr) == len(baseToks) {
		match := true
		for i, bt := range baseToks {
			r, _ := utf8.DecodeRuneInString(bt)
			if !initialLetterEquiv(cr[i], r) {
				match = false
				break
			}
		}
		if match {
			return true
		}
	}
	if len(contentToks) >= 3 && len(cr) == len(contentToks)+1 && len(cr) <= 8 {
		for splitIdx, bt := range contentToks {
			secInit, hasSplit := compoundSecondStemInitial(bt)
			if !hasSplit {
				continue
			}
			ok := true
			for k := 0; k < splitIdx; k++ {
				if !initialLetterEquiv(cr[k], initials[k]) {
					ok = false
					break
				}
			}
			if !ok || !initialLetterEquiv(cr[splitIdx], initials[splitIdx]) {
				continue
			}
			if !initialLetterEquiv(cr[splitIdx+1], secInit) {
				continue
			}
			for k := splitIdx + 1; k < len(contentToks); k++ {
				if !initialLetterEquiv(cr[k+1], initials[k]) {
					ok = false
					break
				}
			}
			if ok {
				return true
			}
		}
	}
	return false
}

func tokenCanonRole(tok string, relevant []string) string {
	if c, ok := distinctRoleTokens[tok]; ok {
		return c
	}
	if len(relevant) > 0 {
		if c, ok := enCategoryEquivalents[tok]; ok && containsToken(relevant, c) {
			return c
		}
	}
	return ""
}

func guardTokenEquivSim(a, b string, opts MatchOptions) (float64, bool) {
	if a == b {
		return 1.0, true
	}
	aCyr, aLat := HasCyrillic(a), HasLatin(a)
	bCyr, bLat := HasCyrillic(b), HasLatin(b)
	crossTok := (aCyr && !aLat && bLat && !bCyr) || (bCyr && !bLat && aLat && !aCyr)
	if crossTok {
		if !opts.EnableCrossScript {
			return 0.0, false
		}
		sim := residualTokenCompat(a, b, opts)
		return sim, sim >= 0.75
	}
	if utf8.RuneCountInString(a) >= 4 && utf8.RuneCountInString(b) >= 4 {
		sim := WeightedDamerau(a, b, opts.Weights)
		return sim, sim >= 0.82
	}
	return 0.0, false
}

// matchShorterTokensOneToOne matches every token of shorter 1-to-1 into longer using linear-time
// exact multiset matching first, followed by optional canonical role equivalents and bounded
// greedy cross-script or high-similarity near-typo matching on any remaining tokens (<= maxResidualTokens
// per side) with order-independent tie-breaking.
func matchShorterTokensOneToOne(shorter, longer, relevantRoles []string, isInst bool, opts MatchOptions) ([]bool, bool) {
	if len(shorter) == 0 || len(shorter) > len(longer) {
		return nil, false
	}
	var usedSStack [maxResidualTokens]bool
	var usedS []bool
	if len(shorter) <= len(usedSStack) {
		usedS = usedSStack[:len(shorter)]
	} else {
		usedS = make([]bool, len(shorter))
	}
	usedL := make([]bool, len(longer))

	// Pass 1: exact 1-to-1 matches across the full slices before bounding fuzzy passes.
	matchedCount := 0
	if len(longer) <= maxResidualTokens {
		for i, st := range shorter {
			for j, lt := range longer {
				if !usedL[j] && lt == st {
					usedS[i] = true
					usedL[j] = true
					matchedCount++
					break
				}
			}
		}
	} else {
		posByTok := make(map[string][]int, len(longer))
		for j, lt := range longer {
			posByTok[lt] = append(posByTok[lt], j)
		}
		for i, st := range shorter {
			if idxs := posByTok[st]; len(idxs) > 0 {
				j := idxs[0]
				posByTok[st] = idxs[1:]
				usedS[i] = true
				usedL[j] = true
				matchedCount++
			}
		}
	}
	if matchedCount == len(shorter) {
		return usedL, true
	}
	if len(shorter)-matchedCount > maxResidualTokens || len(longer)-matchedCount > maxResidualTokens {
		return nil, false
	}

	// Pass 2: canonical role equivalents across inflections or RU<->EN (e.g. "канал" <-> "channel",
	// or institutional noun inflections "корпус" <-> "корпуса", "суд" <-> "суда").
	if isInst || len(relevantRoles) > 0 {
		canonOf := func(tok string) string {
			if isInst {
				return institutionalRoleTokens[tok]
			}
			return tokenCanonRole(tok, relevantRoles)
		}
		for i, st := range shorter {
			if usedS[i] {
				continue
			}
			rc := canonOf(st)
			if rc == "" {
				continue
			}
			for j, lt := range longer {
				if !usedL[j] && canonOf(lt) == rc {
					usedS[i] = true
					usedL[j] = true
					matchedCount++
					break
				}
			}
		}
		if matchedCount == len(shorter) {
			return usedL, true
		}
	}

	// Pass 3: cross-script phonetic or high-similarity typo matches, strictly symmetric.
	var candsStack [32]residualPair
	cands := candsStack[:0]
	for i, st := range shorter {
		if usedS[i] {
			continue
		}
		for j, lt := range longer {
			if usedL[j] {
				continue
			}
			if sim, ok := guardTokenEquivSim(st, lt, opts); ok {
				lo, hi := st, lt
				if hi < lo {
					lo, hi = hi, lo
				}
				cands = append(cands, residualPair{i: i, j: j, sim: sim, lo: lo, hi: hi})
			}
		}
	}
	if len(cands) > 1 {
		sort.Slice(cands, func(x, y int) bool {
			if cands[x].sim != cands[y].sim {
				return cands[x].sim > cands[y].sim
			}
			if cands[x].lo != cands[y].lo {
				return cands[x].lo < cands[y].lo
			}
			return cands[x].hi < cands[y].hi
		})
	}
	for _, p := range cands {
		if usedS[p.i] || usedL[p.j] {
			continue
		}
		usedS[p.i] = true
		usedL[p.j] = true
		matchedCount++
	}
	if matchedCount != len(shorter) {
		return nil, false
	}
	return usedL, true
}

// enMediaRoleTokens are unambiguous English media container nouns reconciled symmetrically
// when BOTH sides carry a media role ("Telegram Channel" vs "Telegram Channel RT") without
// exposing ambiguous English product nouns ("Watch", "Monitor", "Cable", "TV").
var enMediaRoleTokens = map[string]string{
	"channel": "канал", "channels": "канал",
	"bot": "бот", "bots": "бот",
	"chat": "чат", "chats": "чат",
}

func extractEnMediaRoles(toks []string) []string {
	var out []string
	for _, t := range toks {
		if canon, ok := enMediaRoleTokens[t]; ok && !containsToken(out, canon) {
			out = append(out, canon)
		}
	}
	return out
}

type roleQualKind uint8

const (
	roleQualNone roleQualKind = iota
	roleQualDefault
	roleQualMedia
	roleQualInst
)

// institutionalRoleTokens are high-signal Russian public-institution nouns checked strictly
// inside hasRoleOrgExtraQualifier when BOTH sides share the same canonical role (keeping them
// out of distinctRoleTokens so they never trigger spurious 0.42 cross-role conflicts such as
// "Яндекс Такси" vs "Служба такси Яндекс").
var institutionalRoleTokens = map[string]string{
	"администрация": "администрация", "администрации": "администрация", "администраций": "администрация",
	"университет": "университет", "университета": "университет", "университеты": "университет", "университетов": "университет",
	"суд": "суд", "суда": "суд", "суды": "суд", "судов": "суд",
	"служба": "служба", "службы": "служба", "служб": "служба",
	"охрана": "охрана", "охраны": "охрана",
	"силы": "силы", "сил": "силы", "силам": "силы", "силами": "силы", "силах": "силы",
	"прокуратура": "прокуратура", "прокуратуры": "прокуратура", "прокуратуре": "прокуратура", "прокуратуру": "прокуратура", "прокуратурой": "прокуратура", "прокуратур": "прокуратура",
	"генпрокуратура": "генпрокуратура", "генпрокуратуры": "генпрокуратура", "генпрокуратуре": "генпрокуратура", "генпрокуратуру": "генпрокуратура", "генпрокуратурой": "генпрокуратура",
	"штаб": "штаб", "штаба": "штаб", "штабу": "штаб", "штабом": "штаб", "штабе": "штаб", "штабы": "штаб", "штабов": "штаб",
	"генштаб": "генштаб", "генштаба": "генштаб", "генштабу": "генштаб", "генштабом": "генштаб", "генштабе": "генштаб", "генштабы": "генштаб", "генштабов": "генштаб",
	"управление": "управление", "управления": "управление", "управлению": "управление", "управлением": "управление", "управлении": "управление", "управлений": "управление", "управлениях": "управление",
	"гидрометцентр": "гидрометцентр", "гидрометцентра": "гидрометцентр", "гидрометцентру": "гидрометцентр", "гидрометцентром": "гидрометцентр", "гидрометцентре": "гидрометцентр",
	"корпус": "корпус", "корпуса": "корпус", "корпусу": "корпус", "корпусом": "корпус", "корпусе": "корпус", "корпусы": "корпус", "корпусов": "корпус",
	"инспекция": "инспекция", "инспекции": "инспекция", "инспекцию": "инспекция", "инспекцией": "инспекция", "инспекциею": "инспекция", "инспекций": "инспекция", "инспекциям": "инспекция", "инспекциями": "инспекция", "инспекциях": "инспекция",
	"госавтоинспекция": "госавтоинспекция", "госавтоинспекции": "госавтоинспекция", "госавтоинспекцию": "госавтоинспекция", "госавтоинспекцией": "госавтоинспекция", "госавтоинспекциею": "госавтоинспекция", "госавтоинспекций": "госавтоинспекция", "госавтоинспекциям": "госавтоинспекция", "госавтоинспекциями": "госавтоинспекция", "госавтоинспекциях": "госавтоинспекция",
	"департамент": "департамент", "департамента": "департамент", "департаменту": "департамент", "департаментом": "департамент", "департаменте": "департамент", "департаменты": "департамент", "департаментов": "департамент", "департаментам": "департамент", "департаментами": "департамент", "департаментах": "департамент",
	"госдепартамент": "госдепартамент", "госдепартамента": "госдепартамент", "госдепартаменту": "госдепартамент", "госдепартаментом": "госдепартамент", "госдепартаменте": "госдепартамент", "госдепартаменты": "госдепартамент", "госдепартаментов": "госдепартамент", "госдепартаментам": "госдепартамент", "госдепартаментами": "госдепартамент", "госдепартаментах": "госдепартамент",
	"дума": "дума", "думы": "дума", "думе": "дума", "думу": "дума", "думой": "дума", "думою": "дума", "дум": "дума", "думам": "дума", "думами": "дума", "думах": "дума",
	"госдума": "госдума", "госдумы": "госдума", "госдуме": "госдума", "госдуму": "госдума", "госдумой": "госдума", "госдумою": "госдума", "госдум": "госдума", "госдумам": "госдума", "госдумами": "госдума", "госдумах": "госдума",
	"совет": "совет", "совета": "совет", "совету": "совет", "советом": "совет", "совете": "совет", "советы": "совет", "советов": "совет", "советам": "совет", "советами": "совет", "советах": "совет",
	"госсовет": "госсовет", "госсовета": "госсовет", "госсовету": "госсовет", "госсоветом": "госсовет", "госсовете": "госсовет", "госсоветы": "госсовет", "госсоветов": "госсовет", "госсоветам": "госсовет", "госсоветами": "госсовет", "госсоветах": "госсовет",
	"собрание": "собрание", "собрания": "собрание", "собранию": "собрание", "собранием": "собрание", "собрании": "собрание", "собраний": "собрание", "собраниям": "собрание", "собраниями": "собрание", "собраниях": "собрание",
	"гвардия": "гвардия", "гвардии": "гвардия", "гвардию": "гвардия", "гвардией": "гвардия", "гвардиею": "гвардия", "гвардий": "гвардия", "гвардиям": "гвардия", "гвардиями": "гвардия", "гвардиях": "гвардия",
	"больница": "больница", "больницы": "больница", "больнице": "больница", "больницу": "больница", "больницей": "больница", "больницею": "больница", "больниц": "больница", "больницам": "больница", "больницами": "больница", "больницах": "больница",
	"коллегия": "коллегия", "коллегии": "коллегия", "коллегию": "коллегия", "коллегией": "коллегия", "коллегиею": "коллегия", "коллегий": "коллегия", "коллегиям": "коллегия", "коллегиями": "коллегия", "коллегиях": "коллегия",
	"фонд": "фонд", "фонда": "фонд", "фонду": "фонд", "фондом": "фонд", "фонде": "фонд", "фонды": "фонд", "фондов": "фонд", "фондам": "фонд", "фондами": "фонд", "фондах": "фонд",
	"институт": "институт", "института": "институт", "институту": "институт", "институтом": "институт", "институте": "институт", "институты": "институт", "институтов": "институт", "институтам": "институт", "институтами": "институт", "институтах": "институт",
	"госуниверситет": "университет", "госуниверситета": "университет", "госуниверситету": "университет", "госуниверситетом": "университет", "госуниверситете": "университет", "госуниверситеты": "университет", "госуниверситетов": "университет",
	"министерство": "министерство", "министерства": "министерство", "министерству": "министерство", "министерством": "министерство", "министерстве": "министерство", "министерств": "министерство", "министерствам": "министерство", "министерствами": "министерство", "министерствах": "министерство",
	"федерация": "федерация", "федерации": "федерация", "федерацию": "федерация", "федерацией": "федерация", "федерациею": "федерация", "федераций": "федерация", "федерациям": "федерация", "федерациями": "федерация", "федерациях": "федерация",
	"палата": "палата", "палаты": "палата", "палате": "палата", "палату": "палата", "палатой": "палата", "палатою": "палата", "палат": "палата", "палатам": "палата", "палатами": "палата", "палатах": "палата",
	"правительство": "правительство", "правительства": "правительство", "правительству": "правительство", "правительством": "правительство", "правительстве": "правительство", "правительств": "правительство", "правительствам": "правительство", "правительствами": "правительство", "правительствах": "правительство",
	"форум": "форум", "форума": "форум", "форуму": "форум", "форумом": "форум", "форуме": "форум", "форумы": "форум", "форумов": "форум", "форумам": "форум", "форумами": "форум", "форумах": "форум",
	"завод": "завод", "завода": "завод", "заводу": "завод", "заводом": "завод", "заводе": "завод", "заводы": "завод", "заводов": "завод", "заводам": "завод", "заводами": "завод", "заводах": "завод",
	"комитет": "комитет", "комитета": "комитет", "комитету": "комитет", "комитетом": "комитет", "комитете": "комитет", "комитеты": "комитет", "комитетов": "комитет", "комитетам": "комитет", "комитетами": "комитет", "комитетах": "комитет",
	"республика": "республика", "республики": "республика", "республике": "республика", "республику": "республика", "республикой": "республика", "республикою": "республика", "республик": "республика", "республикам": "республика", "республиками": "республика", "республиках": "республика",
	"комиссия": "комиссия", "комиссии": "комиссия", "комиссию": "комиссия", "комиссией": "комиссия", "комиссиею": "комиссия", "комиссий": "комиссия", "комиссиям": "комиссия", "комиссиями": "комиссия", "комиссиях": "комиссия",
	"агентство": "агентство", "агентства": "агентство", "агентству": "агентство", "агентством": "агентство", "агентстве": "агентство", "агентств": "агентство", "агентствам": "агентство", "агентствами": "агентство", "агентствах": "агентство",
	"бюро": "бюро",
	// Standard Russian abbreviated ministry names (treated uniformly with Госдума/Госсовет/Генштаб).
	"минобороны": "минобороны", "минкультуры": "минкультуры", "минпросвещения": "минпросвещения",
	"минэкологии": "минэкологии", "минэкономики": "минэкономики", "минцифры": "минцифры",
	"минприроды": "минприроды", "минобрнауки": "минобрнауки", "минвостокразвития": "минвостокразвития",
	"минпромторг": "минпромторг", "минпромторга": "минпромторг", "минпромторгу": "минпромторг", "минпромторгом": "минпромторг", "минпромторге": "минпромторг",
	"минсельхоз": "минсельхоз", "минсельхоза": "минсельхоз", "минсельхозу": "минсельхоз", "минсельхозом": "минсельхоз", "минсельхозе": "минсельхоз",
	"минспорт": "минспорт", "минспорта": "минспорт", "минспорту": "минспорт", "минспортом": "минспорт", "минспорте": "минспорт",
	"минстрой": "минстрой", "минстроя": "минстрой", "минстрою": "минстрой", "минстроем": "минстрой", "минстрое": "минстрой",
	"минтруд": "минтруд", "минтруда": "минтруд", "минтруду": "минтруд", "минтрудом": "минтруд", "минтруде": "минтруд",
	"минэнерго": "минэнерго", "минфин": "минфин", "минфина": "минфин", "минфину": "минфин", "минфином": "минфин", "минфине": "минфин",
	"минздрав": "минздрав", "минздрава": "минздрав", "минздраву": "минздрав", "минздравом": "минздрав", "минздраве": "минздрав",
	"минюст": "минюст", "минюста": "минюст", "минюсту": "минюст", "минюстом": "минюст", "минюсте": "минюст",
	"минтранс": "минтранс", "минтранса": "минтранс", "минтрансу": "минтранс", "минтрансом": "минтранс", "минтрансе": "минтранс",
}

var gosExpansionAdjectives = map[string]struct{}{
	"государственный": {}, "государственная": {}, "государственное": {}, "государственного": {},
	"государственной": {}, "государственному": {}, "государственным": {}, "государственную": {},
	"государственном": {}, "государственные": {}, "государственных": {}, "государственными": {},
}

func hasGosCompoundRole(toks []string) bool {
	for _, t := range toks {
		if strings.HasPrefix(t, "гос") && len(t) > len("гос")+3 {
			if _, ok := institutionalRoleTokens[t]; ok {
				return true
			}
		}
	}
	return false
}

// shortCountryAcronyms lists 2-letter vowel-bearing country/union/region/ministry
// abbreviations so institutional qualifier detection stays strictly case-insensitive and
// independent of Prepared.Raw (e.g. "суд" != "суд ес", "генеральный штаб" != "генеральный штаб мо").
// Pure-consonant 2-letter acronyms (рф, рб, рт, рк, вс, ск) are covered by isPureConsonantToken,
// and all non-function, non-legal, non-acronym tokens with >= 3 runes (сша, оаэ, юар, юво, фсо,
// мид, вмс, фрг, уфы, ...) are handled uniformly from the normalized token without reading Raw.
var shortCountryAcronyms = map[string]struct{}{
	"ес": {}, "мо": {}, "ло": {}, "юо": {},
}

var optionalCityAppositives = map[string]struct{}{
	"город": {}, "города": {}, "городу": {}, "городом": {}, "городе": {},
}

const (
	ruSlotMascNom uint16 = 1 << iota
	ruSlotFemNom
	ruSlotNeutNom
	ruSlotPlurNom
	ruSlotMNGen
	ruSlotMNDat
	ruSlotMNInst
	ruSlotMNPrep
	ruSlotFemObl
	ruSlotFemAcc
	ruSlotPlurDat
	ruSlotPlurGenPrep
	ruSlotPlurInst
	ruSlotAll uint16 = 0xFFFF
)

// compoundGeoAdjPrefixes lists bound left halves produced when hyphens split Russian compound
// adjectives (e.g. "Ханты-Мансийского", "Ямало-Ненецкого", "Северо-Западного", "Южно-Сахалинского")
// so chains of agreeing modifiers before a non-city head noun are not truncated at the hyphen split,
// while standalone towns ending in "-ово/-ино" ("Иваново", "Кемерово") stay unaffected.
var compoundGeoAdjPrefixes = map[string]struct{}{
	"ханты": {}, "ямало": {}, "карачаево": {}, "кабардино": {},
	"северо": {}, "южно": {}, "западно": {}, "восточно": {},
	"центрально": {}, "средне": {}, "верхне": {}, "нижне": {},
	"дальне": {}, "горно": {}, "усть": {}, "наро": {},
	"санкт": {}, "ново": {}, "старо": {}, "красно": {},
	"мало": {}, "больше": {},
}

var nonCityHeadNounMasks = buildNonCityHeadNounMasks()

func buildNonCityHeadNounMasks() map[string]uint16 {
	m := make(map[string]uint16, 384)
	add := func(form string, mask uint16) {
		m[form] |= mask
	}
	addMasc := func(stem string, nomPlurA bool) {
		add(stem, ruSlotMascNom)
		if nomPlurA {
			add(stem+"а", ruSlotMNGen|ruSlotPlurNom)
		} else {
			add(stem+"а", ruSlotMNGen)
			add(stem+"ы", ruSlotPlurNom)
		}
		add(stem+"у", ruSlotMNDat)
		add(stem+"ом", ruSlotMNInst)
		add(stem+"е", ruSlotMNPrep)
		add(stem+"ов", ruSlotPlurGenPrep)
		add(stem+"ам", ruSlotPlurDat)
		add(stem+"ами", ruSlotPlurInst)
		add(stem+"ах", ruSlotPlurGenPrep)
	}
	addFemA := func(stem, genSingEnd string) {
		add(stem+"а", ruSlotFemNom)
		add(stem+genSingEnd, ruSlotFemObl|ruSlotPlurNom)
		add(stem+"е", ruSlotFemObl)
		add(stem+"у", ruSlotFemAcc)
		add(stem+"ой", ruSlotFemObl)
		add(stem+"ою", ruSlotFemObl)
		add(stem, ruSlotPlurGenPrep)
		add(stem+"ам", ruSlotPlurDat)
		add(stem+"ами", ruSlotPlurInst)
		add(stem+"ах", ruSlotPlurGenPrep)
	}
	addFemIa := func(stem string) {
		add(stem+"ия", ruSlotFemNom)
		add(stem+"ии", ruSlotFemObl|ruSlotPlurNom)
		add(stem+"ию", ruSlotFemAcc)
		add(stem+"ией", ruSlotFemObl)
		add(stem+"иею", ruSlotFemObl)
		add(stem+"ий", ruSlotPlurGenPrep)
		add(stem+"иям", ruSlotPlurDat)
		add(stem+"иями", ruSlotPlurInst)
		add(stem+"иях", ruSlotPlurGenPrep)
	}
	addNeutO := func(stem string) {
		add(stem+"о", ruSlotNeutNom)
		add(stem+"а", ruSlotMNGen|ruSlotPlurNom)
		add(stem+"у", ruSlotMNDat)
		add(stem+"ом", ruSlotMNInst)
		add(stem+"е", ruSlotMNPrep)
		add(stem, ruSlotPlurGenPrep)
		add(stem+"ам", ruSlotPlurDat)
		add(stem+"ами", ruSlotPlurInst)
		add(stem+"ах", ruSlotPlurGenPrep)
	}
	addNeutIe := func(stem string) {
		add(stem+"ие", ruSlotNeutNom)
		add(stem+"ия", ruSlotMNGen|ruSlotPlurNom)
		add(stem+"ию", ruSlotMNDat)
		add(stem+"ием", ruSlotMNInst)
		add(stem+"ии", ruSlotMNPrep)
		add(stem+"ий", ruSlotPlurGenPrep)
		add(stem+"иям", ruSlotPlurDat)
		add(stem+"иями", ruSlotPlurInst)
		add(stem+"иях", ruSlotPlurGenPrep)
	}

	// Territorial and administrative units.
	add("область", ruSlotFemNom|ruSlotFemAcc)
	add("области", ruSlotFemObl|ruSlotPlurNom)
	add("областью", ruSlotFemObl)
	add("областей", ruSlotPlurGenPrep)
	add("областям", ruSlotPlurDat)
	add("областями", ruSlotPlurInst)
	add("областях", ruSlotPlurGenPrep)

	add("край", ruSlotMascNom)
	add("края", ruSlotMNGen|ruSlotPlurNom)
	add("краю", ruSlotMNDat|ruSlotMNPrep)
	add("краем", ruSlotMNInst)
	add("крае", ruSlotMNPrep)
	add("краев", ruSlotPlurGenPrep)
	add("краёв", ruSlotPlurGenPrep)
	add("краям", ruSlotPlurDat)
	add("краями", ruSlotPlurInst)
	add("краях", ruSlotPlurGenPrep)

	addMasc("округ", true)
	add("округу", ruSlotMNPrep)
	addMasc("хутор", true)
	for _, s := range []string{"район", "микрорайон", "регион", "муниципалитет", "союз"} {
		addMasc(s, false)
	}
	for _, pair := range [][2]string{
		{"республик", "и"}, {"стран", "ы"}, {"станиц", "ы"},
	} {
		addFemA(pair[0], pair[1])
	}
	for _, s := range []string{"федерац", "росс", "территор", "автоном"} {
		addFemIa(s)
	}
	for _, stem := range []string{"поселк", "посёлк"} {
		add(stem+"а", ruSlotMNGen)
		add(stem+"у", ruSlotMNDat)
		add(stem+"ом", ruSlotMNInst)
		add(stem+"е", ruSlotMNPrep)
		add(stem+"и", ruSlotPlurNom)
		add(stem+"ов", ruSlotPlurGenPrep)
		add(stem+"ам", ruSlotPlurDat)
		add(stem+"ами", ruSlotPlurInst)
		add(stem+"ах", ruSlotPlurGenPrep)
	}
	add("поселок", ruSlotMascNom)
	add("посёлок", ruSlotMascNom)
	addNeutO("сел")
	add("сёла", ruSlotPlurNom)
	add("сёл", ruSlotPlurGenPrep)
	add("сёлам", ruSlotPlurDat)
	add("сёлами", ruSlotPlurInst)
	add("сёлах", ruSlotPlurGenPrep)
	add("деревня", ruSlotFemNom)
	add("деревни", ruSlotFemObl|ruSlotPlurNom)
	add("деревне", ruSlotFemObl)
	add("деревню", ruSlotFemAcc)
	add("деревней", ruSlotFemObl)
	add("деревнею", ruSlotFemObl)
	add("деревень", ruSlotPlurGenPrep)
	add("деревням", ruSlotPlurDat)
	add("деревнями", ruSlotPlurInst)
	add("деревнях", ruSlotPlurGenPrep)
	addNeutO("государств")
	addNeutIe("поселен")
	addNeutIe("значен")
	addNeutIe("подчинен")

	// Plural forms of "город" and non-city institutional / thematic head nouns.
	add("городов", ruSlotPlurGenPrep)
	add("городам", ruSlotPlurDat)
	add("городами", ruSlotPlurInst)
	add("городах", ruSlotPlurGenPrep)
	for _, s := range []string{"совет", "парламент", "комитет", "департамент", "отдел", "гарнизон", "труд"} {
		addMasc(s, false)
	}
	for _, pair := range [][2]string{
		{"дум", "ы"}, {"палат", "ы"}, {"управ", "ы"}, {"префектур", "ы"},
	} {
		addFemA(pair[0], pair[1])
	}
	for _, s := range []string{"мэр", "комисс"} {
		addFemIa(s)
	}
	for _, s := range []string{"правительств", "министерств", "ведомств", "агентств", "дел"} {
		addNeutO(s)
	}
	for _, s := range []string{"собран", "отделен", "движен"} {
		addNeutIe(s)
	}
	for _, abbr := range []string{"сша", "оаэ", "юар", "нато", "оон"} {
		add(abbr, ruSlotAll)
	}
	return m
}

// russianAdjSlotMask returns the bitmask of compatible Russian full-adjective morphological slots
// for a normalized lowercase Cyrillic token (requiring a stem of at least 2 runes).
func russianAdjSlotMask(tok string) uint16 {
	rlen := utf8.RuneCountInString(tok)
	if rlen < 4 {
		return 0
	}
	if rlen >= 5 {
		switch {
		case strings.HasSuffix(tok, "ого"), strings.HasSuffix(tok, "его"):
			return ruSlotMNGen
		case strings.HasSuffix(tok, "ому"), strings.HasSuffix(tok, "ему"):
			return ruSlotMNDat
		case strings.HasSuffix(tok, "ыми"), strings.HasSuffix(tok, "ими"):
			return ruSlotPlurInst
		}
	}
	switch {
	case strings.HasSuffix(tok, "ой"):
		return ruSlotMascNom | ruSlotFemObl
	case strings.HasSuffix(tok, "ей"), strings.HasSuffix(tok, "ою"), strings.HasSuffix(tok, "ею"):
		return ruSlotFemObl
	case strings.HasSuffix(tok, "ый"), strings.HasSuffix(tok, "ий"):
		return ruSlotMascNom
	case strings.HasSuffix(tok, "ая"), strings.HasSuffix(tok, "яя"):
		return ruSlotFemNom
	case strings.HasSuffix(tok, "ое"), strings.HasSuffix(tok, "ее"):
		return ruSlotNeutNom
	case strings.HasSuffix(tok, "ые"), strings.HasSuffix(tok, "ие"):
		return ruSlotPlurNom
	case strings.HasSuffix(tok, "ым"), strings.HasSuffix(tok, "им"):
		return ruSlotMNInst | ruSlotPlurDat
	case strings.HasSuffix(tok, "ом"), strings.HasSuffix(tok, "ем"):
		return ruSlotMNPrep
	case strings.HasSuffix(tok, "ую"), strings.HasSuffix(tok, "юю"):
		return ruSlotFemAcc
	case strings.HasSuffix(tok, "ых"), strings.HasSuffix(tok, "их"):
		return ruSlotPlurGenPrep
	}
	return 0
}

// isOptionalCityAppositive reports whether an unmatched singular Russian city noun
// ("город", "города", "городу", "городом", "городе") at longerToks[j] acts as an optional
// appositive directly before a matched Cyrillic city name on the shorter side
// (e.g. "по городу Москве" <-> "по Москве", "по городу Нижнему Новгороду" <-> "по Нижнему Новгороду",
// "по городу Химки Московской области" <-> "по Химки Московской области"), while rejecting
// repeated markers ("по городу городу Москве"), dangling prefixes ("по городу Санкт"),
// unmatched/absent cities, and chains of agreeing adjectives modifying a non-city territorial,
// institutional, or thematic head noun (e.g. "города Московской области",
// "города Центрального федерального округа", "города Ханты-Мансийского автономного округа",
// "города Российской Федерации", "города Московской городской прокуратуры").
func isOptionalCityAppositive(longerToks []string, usedL []bool, j int) bool {
	if _, ok := optionalCityAppositives[longerToks[j]]; !ok {
		return false
	}
	if j > 0 {
		if _, repeated := optionalCityAppositives[longerToks[j-1]]; repeated {
			return false
		}
	}
	if j+1 >= len(longerToks) || !usedL[j+1] {
		return false
	}
	next := longerToks[j+1]
	if !isPureCyrillicWord(next) || utf8.RuneCountInString(next) < 3 || isPureConsonantToken(next) {
		return false
	}
	if _, fn := residualFunctionWords[next]; fn || isLegalQualifierToken(next) || isBareRoleToken(next) {
		return false
	}
	if _, city := optionalCityAppositives[next]; city {
		return false
	}
	if nonCityHeadNounMasks[next] != 0 {
		return false
	}
	if _, bound := compoundGeoAdjPrefixes[next]; bound && (j+2 >= len(longerToks) || !usedL[j+2]) {
		return false
	}

	const maxCityAdjChain = 8
	mask := ruSlotAll
	seenAdj := false
	limit := j + 1 + maxCityAdjChain
	if limit > len(longerToks) {
		limit = len(longerToks)
	}
	for k := j + 1; k < limit; k++ {
		tok := longerToks[k]
		if !isPureCyrillicWord(tok) || utf8.RuneCountInString(tok) < 3 || isPureConsonantToken(tok) {
			break
		}
		if _, fn := residualFunctionWords[tok]; fn || isLegalQualifierToken(tok) {
			break
		}
		if _, city := optionalCityAppositives[tok]; city {
			break
		}
		if nMask := nonCityHeadNounMasks[tok]; nMask != 0 {
			if seenAdj && (mask&nMask) != 0 {
				return false
			}
			break
		}
		if isBareRoleToken(tok) {
			if seenAdj {
				return false
			}
			break
		}
		if _, bound := compoundGeoAdjPrefixes[tok]; bound {
			if k+1 < len(longerToks) {
				if aNext := russianAdjSlotMask(longerToks[k+1]); aNext != 0 && (mask&aNext) != 0 {
					continue
				}
			}
			break
		}
		if aMask := russianAdjSlotMask(tok); aMask != 0 {
			if seenAdj && (mask&aMask) == 0 {
				break
			}
			mask &= aMask
			seenAdj = true
			continue
		}
		break
	}
	return true
}

func extractInstitutionalRoles(toks []string) []string {
	var out []string
	for _, t := range toks {
		if canon, ok := institutionalRoleTokens[t]; ok && !containsToken(out, canon) {
			out = append(out, canon)
		}
	}
	return out
}

func hasCommonString(a, b []string) bool {
	for _, x := range a {
		if containsToken(b, x) {
			return true
		}
	}
	return false
}

// hasRoleOrgExtraQualifier prevents TokenSet and cross-script subset matches from inflating
// asymmetric subsidiary, division, public-institution, or media-channel names that already
// carry a role noun (e.g. "СберСтрахование" vs "СберСтрахование жизни", "Telegram-канал" vs
// "Telegram-канал Baza", "администрация" vs "администрация Сочи", "Апелляционный суд" vs
// "Апелляционный военный суд", "Береговая охрана" vs "Береговая охрана США"), while still
// allowing harmless repetition of the same role noun ("Газпромбанк" vs "банк Газпромбанк"),
// articles, legal forms, and parenthetical/prefix acronyms.
func hasRoleOrgExtraQualifier(pa, pb Prepared, opts MatchOptions) roleQualKind {
	return hasRoleOrgExtraQualifierTokens(preparedTokens(pa), preparedTokens(pb), pa, pb, opts)
}

func hasRoleOrgExtraQualifierTokens(ta, tb []string, pa, pb Prepared, opts MatchOptions) roleQualKind {
	if len(ta) == len(tb) || len(ta) == 0 || len(tb) == 0 {
		return roleQualNone
	}
	var effA, effB, relevant []string
	isInst := false
	if len(pa.RoleTokens) > 0 || len(pb.RoleTokens) > 0 {
		relevant = make([]string, 0, len(pa.RoleTokens)+len(pb.RoleTokens))
		relevant = append(relevant, pa.RoleTokens...)
		relevant = append(relevant, pb.RoleTokens...)
		effA = augmentRolesWithEnEquivalents(pa, pa.RoleTokens, relevant)
		effB = augmentRolesWithEnEquivalents(pb, pb.RoleTokens, relevant)
	}
	if len(effA) == 0 || len(effB) == 0 {
		// Recognize shared English media roles ("Telegram Channel" vs "Telegram Channel RT")
		// strictly when BOTH sides carry a media container noun.
		ma := extractEnMediaRoles(ta)
		mb := extractEnMediaRoles(tb)
		if len(ma) > 0 && len(mb) > 0 {
			effA, effB = ma, mb
			relevant = make([]string, 0, len(effA)+len(effB))
			relevant = append(relevant, effA...)
			relevant = append(relevant, effB...)
		} else {
			// Recognize shared Russian institutional nouns ("администрация", "университет",
			// "суд", "служба", "охрана", "министерство", ...) strictly when BOTH sides share
			// a canonical noun; also guard bare 1-word vs 2-word additions where the extra token
			// is an institutional role ("Московский" != "Московский суд"), non-legal 3..4 consonant
			// acronym ("Московский" != "Московский НПЗ"), or single-letter Cyrillic brand prefix
			// ("Р-школа" != "школа", preserving "г. Москва" <-> "Москва").
			ia := extractInstitutionalRoles(ta)
			ib := extractInstitutionalRoles(tb)
			if len(ia) > 0 && len(ib) > 0 && hasCommonString(ia, ib) {
				effA, effB = ia, ib
				relevant = nil
				isInst = true
			} else if isSingleWordSpecificAddition(ta, tb) {
				return roleQualInst
			} else {
				return roleQualNone
			}
		}
	}
	shorterToks, longerToks := ta, tb
	shorterRoles := effA
	longerPrep := pb
	if len(tb) < len(ta) {
		shorterToks, longerToks = tb, ta
		shorterRoles = effB
		longerPrep = pa
	}
	usedL, ok := matchShorterTokensOneToOne(shorterToks, longerToks, relevant, isInst, opts)
	if !ok {
		return roleQualNone
	}
	var matchedLongStack [maxResidualTokens]string
	matchedLong := matchedLongStack[:0]
	for j, tok := range longerToks {
		if usedL[j] {
			matchedLong = append(matchedLong, tok)
		}
	}
	var parenBase []string
	var parenGroups []parenTokenGroup
	if preparedHasParen(longerPrep, opts.Normalize) {
		parenBase, parenGroups = preparedParenGroups(longerPrep, opts.Normalize)
	}
	isMedia := !isInst && (hasMediaRole(shorterRoles) || hasMediaRole(effA) || hasMediaRole(effB))
	shorterHasGosRole := isInst && hasGosCompoundRole(shorterToks)
	_, shorterHasLocalizedPo := hasTerritorialPoQualifier(shorterToks)
	if !isInst {
		shorterHasLocalizedPo = false
	}
	longerPoIdx := -1
	if shorterHasLocalizedPo {
		if idx, ok := hasTerritorialPoQualifier(longerToks); ok {
			longerPoIdx = idx
		}
	}
	for j, tok := range longerToks {
		if usedL[j] {
			continue
		}
		if isInst {
			if _, city := optionalCityAppositives[tok]; city {
				if isOptionalCityAppositive(longerToks, usedL, j) {
					continue
				}
				return roleQualInst
			}
			if shorterHasGosRole {
				if _, gosAdj := gosExpansionAdjectives[tok]; gosAdj {
					continue
				}
			}
			// Preserve regional branch equivalence when both sides already carry "по <region>"
			// and the longer side only inserts the optional federal qualifier "России"/"РФ"
			// before "по" (e.g. "Следственный комитет по Самарской области" <-> "... России по Самарской области",
			// "МЧС по Республике Крым" <-> "ГУ МЧС России по Республике Крым").
			if shorterHasLocalizedPo && longerPoIdx > j && (tok == "россии" || tok == "рф") {
				continue
			}
		}
		if containsToken(shorterToks, tok) || containsToken(shorterRoles, tok) {
			continue
		}
		if isInst {
			if rc, ok := institutionalRoleTokens[tok]; ok && containsToken(shorterRoles, rc) {
				continue
			}
			// Do not penalize a bare bank/org container prefix before a 1-word institution name
			// used as a brand ("Банк Форум" <-> "Форум").
			if len(shorterToks) == 1 && tok == "банк" {
				continue
			}
		} else if rc := tokenCanonRole(tok, relevant); rc != "" && containsToken(shorterRoles, rc) {
			continue
		}
		if _, fn := residualFunctionWords[tok]; fn || isLegalQualifierToken(tok) {
			continue
		}
		if isAcronymOfTokens(tok, shorterToks) || isAcronymOfTokens(tok, matchedLong) {
			continue
		}
		if len(parenGroups) > 0 && isTokenAnyParenAcronym(tok, parenBase, shorterToks, parenGroups) {
			continue
		}
		rlen := utf8.RuneCountInString(tok)
		if isInst {
			_, shortGeo := shortCountryAcronyms[tok]
			if rlen >= 3 || (rlen == 2 && (isPureConsonantToken(tok) || shortGeo)) {
				return roleQualInst
			}
		} else if rlen >= 4 || (isMedia && rlen >= 2) {
			if isMedia {
				return roleQualMedia
			}
			return roleQualDefault
		}
	}
	return roleQualNone
}

func isLegalQualifierToken(tok string) bool {
	k := foldStringDiacritics(tok)
	if _, ok := legalSuffixes[k]; ok {
		return true
	}
	if _, ok := trailingLegalSuffixes[k]; ok {
		return true
	}
	return false
}

type parenTokenGroup struct {
	prefixLen int
	tokens    []string
}

func preparedHasParen(p Prepared, normOpts NormalizeOptions) bool {
	if p.parenParsed && p.prepOpts.Normalize == normOpts {
		return len(p.parenGroups) > 0
	}
	return strings.IndexByte(p.Raw, '(') >= 0
}

func preparedParenGroups(p Prepared, normOpts NormalizeOptions) ([]string, []parenTokenGroup) {
	if p.parenParsed && p.prepOpts.Normalize == normOpts {
		return p.parenBase, p.parenGroups
	}
	if strings.IndexByte(p.Raw, '(') < 0 {
		if p.prepared && p.prepOpts.Normalize == normOpts {
			return preparedTokens(p), nil
		}
		return splitParenGroups(p.Raw, normOpts)
	}
	return splitParenGroups(p.Raw, normOpts)
}

// splitParenGroups splits raw in a single depth-tracking pass into normalized tokens outside
// parentheses and per-group parenthetical tokens annotated with the count of outside tokens
// preceding each group (including nested or unclosed trailing groups).
func splitParenGroups(raw string, normOpts NormalizeOptions) (outsideToks []string, groups []parenTokenGroup) {
	if strings.IndexByte(raw, '(') < 0 {
		return tokenizeAndCompactModelCodes(raw, normOpts), nil
	}
	depth := 0
	outStart := 0
	parenStart := -1
	for i := 0; i < len(raw); i++ {
		switch raw[i] {
		case '(':
			if depth == 0 {
				if i > outStart {
					outsideToks = append(outsideToks, tokenizeAndCompactModelCodes(raw[outStart:i], normOpts)...)
				}
				parenStart = i + 1
			}
			depth++
		case ')':
			if depth > 0 {
				depth--
				if depth == 0 && parenStart >= 0 {
					if pt := tokenizeAndCompactModelCodes(raw[parenStart:i], normOpts); len(pt) > 0 {
						groups = append(groups, parenTokenGroup{prefixLen: len(outsideToks), tokens: pt})
					}
					parenStart = -1
					outStart = i + 1
				}
			}
		}
	}
	if depth > 0 && parenStart >= 0 && parenStart < len(raw) {
		if pt := tokenizeAndCompactModelCodes(raw[parenStart:], normOpts); len(pt) > 0 {
			groups = append(groups, parenTokenGroup{prefixLen: len(outsideToks), tokens: pt})
		}
	} else if depth == 0 && outStart < len(raw) {
		outsideToks = append(outsideToks, tokenizeAndCompactModelCodes(raw[outStart:], normOpts)...)
	}
	return outsideToks, groups
}

func flattenUniqueParenGroups(groups []parenTokenGroup, maxScan int) []string {
	if len(groups) == 0 {
		return nil
	}
	var out []string
	var seen map[string]struct{}
	scanned := 0
	for _, g := range groups {
		for _, t := range g.tokens {
			if maxScan > 0 && scanned >= maxScan {
				return out
			}
			scanned++
			if seen != nil {
				if _, ok := seen[t]; ok {
					continue
				}
				seen[t] = struct{}{}
				out = append(out, t)
				continue
			}
			if containsToken(out, t) {
				continue
			}
			out = append(out, t)
			if len(out) == 16 {
				seen = make(map[string]struct{}, 32)
				for _, x := range out {
					seen[x] = struct{}{}
				}
			}
		}
	}
	return out
}

func isParenTokenAcronym(tok string, baseSrc, baseOther []string, prefixLen int) bool {
	if isAcronymOfTokens(tok, baseSrc) || (len(baseOther) > 0 && isAcronymOfTokens(tok, baseOther)) {
		return true
	}
	if prefixLen >= 2 && prefixLen < len(baseSrc) && isAcronymOfTokens(tok, baseSrc[:prefixLen]) {
		return true
	}
	// Allow trailing parenthetical acronyms that abbreviate the leading institutional words
	// before a trailing country/jurisdiction word, e.g. "Министерство иностранных дел России (МИД)"
	// where "мид" abbreviates ["министерство", "иностранных", "дел"] right before "россии".
	if prefixLen >= 3 && prefixLen <= len(baseSrc) && utf8.RuneCountInString(tok) >= 2 {
		tail := baseSrc[prefixLen-1]
		if tail == "россии" || tail == "рф" || tail == "ссср" || tail == "сша" || tail == "украины" || tail == "беларуси" || tail == "казахстана" {
			if isAcronymOfTokens(tok, baseSrc[:prefixLen-1]) {
				return true
			}
		}
	}
	return false
}

func isParenGroupAcronymToken(tok string, g parenTokenGroup, baseSrc, baseOther []string) bool {
	if isParenTokenAcronym(tok, baseSrc, baseOther, g.prefixLen) {
		return true
	}
	if len(g.tokens) < 2 {
		return false
	}
	// Support composite parenthetical acronyms that repeat a trailing qualifier from the base
	// phrase, e.g. "Следственный комитет России (СК России)" where "россии" is already present
	// in baseSrc and "ск" is the initialism of the remaining base words ["следственный", "комитет"].
	filterShared := func(base []string) []string {
		var out []string
		dropped := false
		for _, bt := range base {
			if bt != tok && containsToken(g.tokens, bt) && (containsToken(baseOther, bt) || containsToken(baseSrc, bt)) {
				dropped = true
				continue
			}
			out = append(out, bt)
		}
		if !dropped || len(out) < 2 {
			return nil
		}
		return out
	}
	if f := filterShared(baseSrc); len(f) >= 2 && isAcronymOfTokens(tok, f) {
		return true
	}
	if g.prefixLen >= 2 && g.prefixLen < len(baseSrc) {
		if f := filterShared(baseSrc[:g.prefixLen]); len(f) >= 2 && isAcronymOfTokens(tok, f) {
			return true
		}
	}
	if len(baseOther) >= 2 {
		if f := filterShared(baseOther); len(f) >= 2 && isAcronymOfTokens(tok, f) {
			return true
		}
	}
	return false
}

func isTokenAnyParenAcronym(tok string, baseSrc, baseOther []string, groups []parenTokenGroup) bool {
	for _, g := range groups {
		if containsToken(g.tokens, tok) && isParenGroupAcronymToken(tok, g, baseSrc, baseOther) {
			return true
		}
	}
	return false
}

// parenTokenEquiv checks whether two parenthetical qualifier tokens represent the same
// entity/spelling (exact match, cross-script equivalent, or pure vowel/spelling variant with
// identical leading letter and phonetic consonant skeleton such as "тумэн" <-> "тумен"), while
// keeping distinct near-spelling place names separate ("Малиновка" != "Калиновка",
// "Ульяновск" != "Ульяновка").
type dedicationKind uint8

const (
	dedicationNone dedicationKind = iota
	dedicationPerson
	dedicationMulti
	dedicationOther
)

type dedicationRelation uint8

const (
	dedRelNone dedicationRelation = iota
	dedRelCompat
	dedRelOneSide
	dedRelConflict
)

type dedicationNamePart struct {
	initial rune
	full    string
}

type dedicationSpec struct {
	base  []string
	kind  dedicationKind
	core  string
	slots [2]dedicationNamePart // [0] given name / first initial, [1] patronymic / second initial
}

var dedicationNameParticles = map[string]struct{}{
	"де": {}, "дю": {}, "ла": {}, "ле": {}, "да": {}, "ди": {},
	"фон": {}, "ван": {}, "дер": {}, "аль": {}, "эль": {}, "ибн": {}, "бен": {},
}

func isPureCyrillicWord(tok string) bool {
	if tok == "" {
		return false
	}
	for _, r := range tok {
		if !unicode.Is(unicode.Cyrillic, r) {
			return false
		}
	}
	return true
}

func isBareRoleToken(tok string) bool {
	if _, ok := institutionalRoleTokens[tok]; ok {
		return true
	}
	if _, ok := distinctRoleTokens[tok]; ok {
		return true
	}
	return false
}

var genericSingleDedicationNouns = map[string]struct{}{
	"институт": {}, "академия": {}, "колледж": {}, "техникум": {}, "училище": {},
	"школа": {}, "гимназия": {}, "лицей": {}, "завод": {}, "фабрика": {}, "комбинат": {},
	"театр": {}, "музей": {}, "библиотека": {}, "больница": {}, "клиника": {}, "госпиталь": {},
	"парк": {}, "сквер": {}, "площадь": {}, "улица": {}, "проспект": {}, "бульвар": {},
	"стадион": {}, "дворец": {}, "центр": {}, "фонд": {}, "станция": {}, "аэропорт": {}, "вокзал": {},
}

func isSpecificDedicationBase(base []string) bool {
	if len(base) == 0 {
		return false
	}
	if len(base) >= 2 {
		return true
	}
	rlen := utf8.RuneCountInString(base[0])
	if rlen < 2 || rlen > 5 || isBareRoleToken(base[0]) {
		return false
	}
	_, generic := genericSingleDedicationNouns[base[0]]
	return !generic
}

func hasDedicationMarker(toks []string) bool {
	for i := 1; i < len(toks)-1; i++ {
		if toks[i] == "имени" || toks[i] == "им" {
			return true
		}
	}
	return false
}

func baseTokensForDedication(p Prepared, opts MatchOptions) []string {
	if preparedHasParen(p, opts.Normalize) {
		out, _ := preparedParenGroups(p, opts.Normalize)
		return out
	}
	return preparedTokens(p)
}

// dedicationMiddleIHasDot reports whether a 3-token Cyrillic dedication tail
// [word>=3, "и", word>=2] carries an explicit period right after the middle "и"
// in raw outside parenthetical groups (e.g. "Михаила И. Глинки" -> true, patronymic
// initial "И."), distinguishing it from a two-surname conjunction ("Ломоносова и
// Баумана" -> false). When raw is empty, it returns false so bare "X и Y" defaults
// safely to multi-person coordination.
func dedicationMiddleIHasDot(raw string) bool {
	if raw == "" || strings.IndexByte(raw, '.') < 0 {
		return false
	}
	cleaned := raw
	if strings.IndexByte(raw, '(') >= 0 {
		var b strings.Builder
		b.Grow(len(raw))
		depth := 0
		for i := 0; i < len(raw); i++ {
			switch raw[i] {
			case '(':
				if depth == 0 {
					b.WriteByte(' ')
				}
				depth++
			case ')':
				if depth > 0 {
					depth--
					if depth == 0 {
						b.WriteByte(' ')
					}
				}
			default:
				if depth == 0 {
					b.WriteByte(raw[i])
				}
			}
		}
		cleaned = b.String()
	}
	type rawWord struct {
		text string
		dot  bool
	}
	rs := []rune(cleaned)
	var words []rawWord
	var cur []rune
	for i := 0; i < len(rs); i++ {
		r := rs[i]
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			lr := unicode.ToLower(r)
			if lr == 'ё' {
				lr = 'е'
			}
			cur = append(cur, lr)
			continue
		}
		if unicode.Is(unicode.Mn, r) && len(cur) > 0 {
			if r == '\u0306' && cur[len(cur)-1] == 'и' {
				cur[len(cur)-1] = 'й'
			}
			continue
		}
		if (r == '\'' || r == '’' || r == '`') && len(cur) > 0 && i+1 < len(rs) && unicode.IsLetter(rs[i+1]) {
			continue
		}
		if len(cur) > 0 {
			words = append(words, rawWord{text: string(cur), dot: r == '.'})
			cur = cur[:0]
		}
	}
	if len(cur) > 0 {
		words = append(words, rawWord{text: string(cur)})
	}
	for m := 1; m+3 < len(words); m++ {
		if words[m].text != "имени" && words[m].text != "им" {
			continue
		}
		if words[m+1].text == "имени" || words[m+1].text == "им" {
			continue
		}
		return words[m+2].text == "и" && words[m+2].dot
	}
	return false
}

// parseDedicationSpec parses a trailing Russian eponymous dedication ("имени" / "им.")
// identically for joined ("М.В." -> "мв") and spaced ("М. В." -> "м", "в") initials,
// full given/patronymic names ("Михаила Васильевича Ломоносова"), given name with patronymic
// initial ("Михаила В. Ломоносова", "Михаила И. Глинки" when "И." has a period in raw),
// and reversed surname-first initials ("Ломоносова М.В.", "Ломоносова М. В."). Multi-person
// conjunctions ("Ломоносова и Баумана") are tagged as dedicationMulti (while leading initial
// "И. В. Ломоносова" and dotted middle initial "Михаила И. Глинки" stay a single person).
// Numeric/anniversary phrases ("50-летия Октября"), role words, foreign scripts, and nobiliary
// particles ("де Голля") fall through to dedicationOther without modification.
func parseDedicationSpec(toks []string, raw string) dedicationSpec {
	markerIdx := -1
	for i := 1; i < len(toks)-1; i++ {
		if toks[i] == "имени" || toks[i] == "им" {
			markerIdx = i
			break
		}
	}
	if markerIdx < 0 {
		return dedicationSpec{base: toks, kind: dedicationNone}
	}
	base := toks[:markerIdx]
	tail := toks[markerIdx+1:]
	if len(tail) == 0 || len(tail) > 5 {
		return dedicationSpec{base: base, kind: dedicationOther}
	}
	for _, t := range tail {
		if tokenHasDigit(t) || !isPureCyrillicWord(t) || isBareRoleToken(t) {
			return dedicationSpec{base: base, kind: dedicationOther}
		}
		if t == "имени" || t == "им" {
			return dedicationSpec{base: base, kind: dedicationOther}
		}
	}
	// Detect multi-person coordination ("Ломоносова и Баумана"): conjunction "и" strictly between
	// two >= 2-rune tokens; leading "и" ("И. В. Ломоносова") is a given-name initial, and a
	// 3-token tail with a dotted middle initial ("Михаила И. Глинки") is a single person.
	dottedMiddleI := len(tail) == 3 && tail[1] == "и" &&
		utf8.RuneCountInString(tail[0]) >= 3 && utf8.RuneCountInString(tail[2]) >= 2 &&
		dedicationMiddleIHasDot(raw)
	for k := 1; k < len(tail)-1; k++ {
		if tail[k] != "и" || (dottedMiddleI && k == 1) {
			continue
		}
		leftWord, rightWord := false, false
		for _, lt := range tail[:k] {
			if utf8.RuneCountInString(lt) >= 2 {
				leftWord = true
				break
			}
		}
		for _, rt := range tail[k+1:] {
			if utf8.RuneCountInString(rt) >= 2 {
				rightWord = true
				break
			}
		}
		if leftWord && rightWord {
			return dedicationSpec{base: base, kind: dedicationMulti}
		}
	}
	if len(tail) >= 2 {
		for _, t := range tail {
			if _, isPart := dedicationNameParticles[t]; isPart {
				return dedicationSpec{base: base, kind: dedicationOther}
			}
		}
	}
	firstRune := func(s string) rune {
		r, _ := utf8.DecodeRuneInString(s)
		return r
	}
	spec := dedicationSpec{base: base, kind: dedicationPerson}
	switch len(tail) {
	case 1:
		if utf8.RuneCountInString(tail[0]) < 2 {
			return dedicationSpec{base: base, kind: dedicationOther}
		}
		spec.core = tail[0]
		return spec
	case 2:
		r0 := []rune(tail[0])
		r1 := []rune(tail[1])
		switch {
		case len(r0) == 1 && len(r1) >= 2:
			// "М. Ломоносова"
			spec.slots[0] = dedicationNamePart{initial: r0[0]}
			spec.core = tail[1]
			return spec
		case len(r0) == 2 && len(r1) >= 3:
			// "М.В. Ломоносова" (normalize.go joins 1-letter dot-separated initials into "мв")
			spec.slots[0] = dedicationNamePart{initial: r0[0]}
			spec.slots[1] = dedicationNamePart{initial: r0[1]}
			spec.core = tail[1]
			return spec
		case len(r0) >= 3 && len(r1) == 1:
			// "Ломоносова М."
			spec.core = tail[0]
			spec.slots[0] = dedicationNamePart{initial: r1[0]}
			return spec
		case len(r0) >= 3 && len(r1) == 2:
			// "Ломоносова М.В."
			spec.core = tail[0]
			spec.slots[0] = dedicationNamePart{initial: r1[0]}
			spec.slots[1] = dedicationNamePart{initial: r1[1]}
			return spec
		case len(r0) >= 3 && len(r1) >= 3:
			// "Михаила Ломоносова"
			spec.slots[0] = dedicationNamePart{initial: r0[0], full: tail[0]}
			spec.core = tail[1]
			return spec
		}
	case 3:
		l0 := utf8.RuneCountInString(tail[0])
		l1 := utf8.RuneCountInString(tail[1])
		l2 := utf8.RuneCountInString(tail[2])
		switch {
		case l0 == 1 && l1 == 1 && l2 >= 2:
			// "М. В. Ломоносова"
			spec.slots[0] = dedicationNamePart{initial: firstRune(tail[0])}
			spec.slots[1] = dedicationNamePart{initial: firstRune(tail[1])}
			spec.core = tail[2]
			return spec
		case l0 >= 2 && l1 == 1 && l2 == 1:
			// "Ломоносова М. В."
			spec.core = tail[0]
			spec.slots[0] = dedicationNamePart{initial: firstRune(tail[1])}
			spec.slots[1] = dedicationNamePart{initial: firstRune(tail[2])}
			return spec
		case l0 >= 3 && l1 == 1 && l2 >= 2:
			// "Михаила В. Ломоносова"
			spec.slots[0] = dedicationNamePart{initial: firstRune(tail[0]), full: tail[0]}
			spec.slots[1] = dedicationNamePart{initial: firstRune(tail[1])}
			spec.core = tail[2]
			return spec
		case l0 >= 3 && l1 >= 3 && l2 >= 3:
			// "Михаила Васильевича Ломоносова"
			spec.slots[0] = dedicationNamePart{initial: firstRune(tail[0]), full: tail[0]}
			spec.slots[1] = dedicationNamePart{initial: firstRune(tail[1]), full: tail[1]}
			spec.core = tail[2]
			return spec
		}
	}
	return dedicationSpec{base: base, kind: dedicationOther}
}

func symWeightedDamerau(a, b string, w WeightOptions) float64 {
	if a == b {
		return 1.0
	}
	if b < a {
		a, b = b, a
	}
	return WeightedDamerau(a, b, w)
}

func dedicationCoresMatch(a, b string, w WeightOptions) bool {
	if a == b {
		return true
	}
	if utf8.RuneCountInString(a) >= 4 && utf8.RuneCountInString(b) >= 4 {
		return symWeightedDamerau(a, b, w) >= 0.78
	}
	return false
}

func dedicationSlotCompatible(a, b dedicationNamePart) bool {
	if a.initial == 0 || b.initial == 0 {
		return true
	}
	if a.initial != b.initial {
		return false
	}
	if a.full != "" && b.full != "" {
		return a.full == b.full
	}
	return true
}

func evaluateDedications(pa, pb Prepared, opts MatchOptions) (da, db dedicationSpec, rel dedicationRelation) {
	rawA, rawB := preparedTokens(pa), preparedTokens(pb)
	if !hasDedicationMarker(rawA) && !hasDedicationMarker(rawB) {
		return da, db, dedRelNone
	}
	ta := baseTokensForDedication(pa, opts)
	tb := baseTokensForDedication(pb, opts)
	da = parseDedicationSpec(ta, pa.Raw)
	db = parseDedicationSpec(tb, pb.Raw)
	switch {
	case da.kind == dedicationPerson && db.kind == dedicationPerson:
		if !dedicationCoresMatch(da.core, db.core, opts.Weights) ||
			!dedicationSlotCompatible(da.slots[0], db.slots[0]) ||
			!dedicationSlotCompatible(da.slots[1], db.slots[1]) {
			return da, db, dedRelConflict
		}
		return da, db, dedRelCompat
	case (da.kind == dedicationPerson && db.kind == dedicationMulti) ||
		(db.kind == dedicationPerson && da.kind == dedicationMulti):
		return da, db, dedRelConflict
	case (da.kind == dedicationPerson && db.kind == dedicationNone) ||
		(db.kind == dedicationPerson && da.kind == dedicationNone):
		return da, db, dedRelOneSide
	default:
		return da, db, dedRelNone
	}
}

// canonicalDedicationScore prevents expanded given/patronymic names ("Михаила Васильевича")
// or dot-spacing differences ("М.В." vs "М. В.") or an optional dedication on a matching
// specific base ("МГУ" vs "МГУ имени М.В. Ломоносова") from depressing surface similarity below
// 0.80 when the base names are identical and dedications are compatible. Applied strictly before
// independent multiplicative guards (parenthetical/numeric penalties).
func canonicalDedicationScore(da, db dedicationSpec, rel dedicationRelation, pa, pb Prepared, opts MatchOptions) float64 {
	switch rel {
	case dedRelCompat:
		if !isSpecificDedicationBase(da.base) || !sameTokenMultiset(da.base, db.base) {
			return 0.0
		}
		// Require matching base token order as sorted canonical sequence for exact symmetry.
		buildCanon := func(spec dedicationSpec, other dedicationSpec) string {
			toks := make([]string, 0, len(spec.base)+4)
			toks = append(toks, spec.base...)
			sort.Strings(toks)
			toks = append(toks, "имени")
			for i := 0; i < 2; i++ {
				if spec.slots[i].initial != 0 && other.slots[i].initial != 0 {
					toks = append(toks, string(spec.slots[i].initial))
				}
			}
			toks = append(toks, spec.core)
			return strings.Join(toks, " ")
		}
		ca := buildCanon(da, db)
		cb := buildCanon(db, da)
		missingSlots := 0
		for i := 0; i < 2; i++ {
			if (da.slots[i].initial != 0) != (db.slots[i].initial != 0) {
				missingSlots++
			}
		}
		capFactor := 0.94
		if missingSlots == 1 {
			capFactor = 0.91
		} else if missingSlots == 2 {
			capFactor = 0.88
		}
		return capFactor * symWeightedDamerau(ca, cb, opts.Weights)
	case dedRelOneSide:
		dBase, oBase := da.base, db.base
		if db.kind == dedicationPerson {
			dBase, oBase = db.base, da.base
		}
		if !isSpecificDedicationBase(oBase) || !sameTokenMultiset(dBase, oBase) {
			return 0.0
		}
		return 0.84
	default:
		return 0.0
	}
}

func parenTokenEquiv(t, o string, oIsAcronym bool, opts MatchOptions) bool {
	if t == o {
		return true
	}
	// Never allow a non-acronym parenthetical token (e.g. "(АТЕР)" or "(АТАР)", regardless of
	// letter case) to fuzzy-collapse into a recognized base-phrase acronym such as "(АТОР)".
	if oIsAcronym {
		return false
	}
	tCyr, tLat := HasCyrillic(t), HasLatin(t)
	oCyr, oLat := HasCyrillic(o), HasLatin(o)
	if (tCyr && !tLat && oLat && !oCyr) || (oCyr && !oLat && tLat && !tCyr) {
		return opts.EnableCrossScript && residualTokenCompat(t, o, opts) >= 0.75
	}
	rt, ro := []rune(t), []rune(o)
	if len(rt) >= 4 && len(ro) >= 4 && rt[0] == ro[0] &&
		extractPhoneticConsonants(rt) == extractPhoneticConsonants(ro) {
		return WeightedDamerau(t, o, opts.Weights) >= 0.88
	}
	return false
}

// hasAsymmetricParenQualifier detects when either side of a multi-word pair with matching
// base names carries a non-acronym, non-legal parenthetical qualifier absent on the other side
// (e.g. "Государственное Собрание" vs "Государственное Собрание (Ил Тумэн)",
// "... (СРНЦ)" vs "... (СРНЦ) (London)", "... (СРНЦ)" vs "... (Восток)", nested
// "((МГЗС) Восток)", or unclosed "(Ил Тумэн"), while allowing shared parenthetical groups,
// legal forms such as "(ПАО)" / "(GmbH)", and initialisms such as "Associated Press (AP)" or
// "... (СРНЦ)".
func hasAsymmetricParenQualifier(pa, pb Prepared, opts MatchOptions) bool {
	if !preparedHasParen(pa, opts.Normalize) && !preparedHasParen(pb, opts.Normalize) {
		return false
	}
	baseA, groupsA := preparedParenGroups(pa, opts.Normalize)
	baseB, groupsB := preparedParenGroups(pb, opts.Normalize)
	if len(groupsA) == 0 && len(groupsB) == 0 {
		return false
	}
	if len(baseA) < 2 || len(baseB) < 2 {
		return false
	}
	shorterBase, longerBase := baseA, baseB
	if len(baseB) < len(baseA) {
		shorterBase, longerBase = baseB, baseA
	}
	if _, ok := matchShorterTokensOneToOne(shorterBase, longerBase, nil, false, opts); !ok {
		return false
	}
	const maxParenScan = 1024
	parenA := flattenUniqueParenGroups(groupsA, maxParenScan)
	parenB := flattenUniqueParenGroups(groupsB, maxParenScan)

	hasExtra := func(groupsSrc, groupsOther []parenTokenGroup, baseSrc, baseOther, parenOther []string) bool {
		var exactOther map[string]struct{}
		if len(baseOther)+len(parenOther) > 16 {
			exactOther = make(map[string]struct{}, len(baseOther)+len(parenOther))
			for _, o := range baseOther {
				exactOther[o] = struct{}{}
			}
			for _, o := range parenOther {
				exactOther[o] = struct{}{}
			}
		}
		hasExact := func(t string) bool {
			if exactOther != nil {
				_, ok := exactOther[t]
				return ok
			}
			return containsToken(baseOther, t) || containsToken(parenOther, t)
		}
		extraToks := 0
		extraRunes := 0
		scanned := 0
		distinctResidual := 0
		var seen map[string]struct{}
		var seenStack [16]string
		seenSmall := seenStack[:0]
		alreadySeen := func(t string) bool {
			if seen != nil {
				if _, ok := seen[t]; ok {
					return true
				}
				seen[t] = struct{}{}
				return false
			}
			if containsToken(seenSmall, t) {
				return true
			}
			if len(seenSmall) < len(seenStack) {
				seenSmall = append(seenSmall, t)
			} else {
				seen = make(map[string]struct{}, 32)
				for _, x := range seenSmall {
					seen[x] = struct{}{}
				}
				seen[t] = struct{}{}
			}
			return false
		}
		for _, g := range groupsSrc {
			for _, t := range g.tokens {
				if scanned >= maxParenScan || distinctResidual >= maxResidualTokens {
					return extraToks >= 1 && extraRunes >= 2
				}
				scanned++
				if alreadySeen(t) {
					continue
				}
				if _, fn := residualFunctionWords[t]; fn {
					continue
				}
				if isParenGroupAcronymToken(t, g, baseSrc, baseOther) || isLegalQualifierToken(t) {
					continue
				}
				// Skip exact shared tokens before consuming the fuzzy residual budget so long
				// shared parenthetical lists cannot mask a trailing difference ("North" vs "South").
				if hasExact(t) {
					continue
				}
				distinctResidual++
				matched := false
				for _, o := range baseOther {
					if parenTokenEquiv(t, o, false, opts) {
						matched = true
						break
					}
				}
				if !matched {
					for _, o := range parenOther {
						oIsAcro := isTokenAnyParenAcronym(o, baseOther, baseSrc, groupsOther)
						if parenTokenEquiv(t, o, oIsAcro, opts) {
							matched = true
							break
						}
					}
				}
				if matched {
					continue
				}
				extraToks++
				extraRunes += utf8.RuneCountInString(t)
			}
		}
		return extraToks >= 1 && extraRunes >= 2
	}
	return hasExtra(groupsA, groupsB, baseA, baseB, parenB) || hasExtra(groupsB, groupsA, baseB, baseA, parenA)
}

var residualFunctionWords = map[string]struct{}{
	"для": {}, "на": {}, "в": {}, "во": {}, "с": {}, "со": {}, "к": {}, "ко": {},
	"по": {}, "из": {}, "от": {}, "до": {}, "за": {}, "под": {}, "над": {}, "при": {},
	"без": {}, "о": {}, "об": {}, "и": {}, "а": {}, "но": {}, "или": {},
	"the": {}, "of": {}, "for": {}, "on": {}, "in": {}, "at": {}, "to": {}, "by": {},
	"and": {}, "a": {}, "an": {},
}

func hasPrefixAbbrev(a, b string) bool {
	ra, rb := []rune(a), []rune(b)
	if len(ra) > len(rb) {
		ra, rb = rb, ra
	}
	if len(ra) < 3 || len(ra) == len(rb) {
		return false
	}
	for i := range ra {
		if ra[i] != rb[i] {
			return false
		}
	}
	return true
}

func preparedCrossSingleToken(tok string, keys []string) Prepared {
	p := Prepared{
		Raw:        tok,
		Norm:       tok,
		HasCyr:     HasCyrillic(tok),
		HasLat:     HasLatin(tok),
		SingleWord: true,
		RuneLen:    utf8.RuneCountInString(tok),
		CrossKeys:  keys,
	}
	if len(tok) > 0 {
		r1, s1 := utf8.DecodeRuneInString(tok)
		p.FirstRune = r1
		if s1 < len(tok) {
			p.SecondRune, _ = utf8.DecodeRuneInString(tok[s1:])
		}
	}
	return p
}

func residualTokenCompat(a, b string, opts MatchOptions) float64 {
	if a == b {
		return 1.0
	}
	if canonA, okA := enCategoryEquivalents[a]; okA {
		if roleB, okB := distinctRoleTokens[b]; okB && canonA == roleB {
			return 1.0
		}
	}
	if canonB, okB := enCategoryEquivalents[b]; okB {
		if roleA, okA := distinctRoleTokens[a]; okA && canonB == roleA {
			return 1.0
		}
	}
	if hasPrefixAbbrev(a, b) {
		return 0.75
	}
	aCyr, aLat := HasCyrillic(a), HasLatin(a)
	bCyr, bLat := HasCyrillic(b), HasLatin(b)
	crossTok := (aCyr && !aLat && bLat && !bCyr) || (bCyr && !bLat && aLat && !aCyr)
	if crossTok && opts.EnableCrossScript {
		ka, kb := crossTokenKeys(a), crossTokenKeys(b)
		sim := crossScriptKeysSim(ka, kb)
		if opts.GuardShortEntities {
			pa := preparedCrossSingleToken(a, ka)
			pb := preparedCrossSingleToken(b, kb)
			if pen := preparedCrossShortEntityPenalty(pa, pb); pen > 0 {
				sim *= (1.0 - pen)
			}
		}
		return sim
	}
	best := WeightedDamerau(a, b, opts.Weights)
	if opts.EnablePhonetic && aCyr && bCyr && !aLat && !bLat {
		ma, mb := RuMetaphone(a), RuMetaphone(b)
		if ma != "" && mb != "" {
			if s := DamerauSimilarity(ma, mb); s > best {
				// Avoid letting RuMetaphone mask distinct short Russian roots ("дом" vs "том").
				ra, rb := []rune(a), []rune(b)
				if max(len(ra), len(rb)) > 5 || extractPhoneticConsonants(ra) == extractPhoneticConsonants(rb) {
					best = s
				}
			}
		}
	}
	return best
}

func hasProductCategoryRole(roles []string) bool {
	for _, r := range roles {
		if _, ok := productCategoryTokens[r]; ok {
			return true
		}
	}
	return false
}

func sliceHasLatin(toks []string) bool {
	for _, t := range toks {
		if HasLatin(t) {
			return true
		}
	}
	return false
}

const maxResidualTokens = 32

type residualPair struct {
	i   int
	j   int
	sim float64
	lo  string
	hi  string
}

func isPureConsonantToken(tok string) bool {
	rc := 0
	for _, r := range tok {
		if !unicode.IsLetter(r) {
			return false
		}
		if isCyrVowel(r) || isLatVowel(r) {
			return false
		}
		rc++
	}
	return rc >= 2 && rc <= 5
}

type acronymScript uint8

const (
	acronymScriptNone acronymScript = iota
	acronymScriptCyrillic
	acronymScriptLatin
)

type acronymKind uint8

const (
	acronymUnknown acronymKind = iota
	acronymStructural
	acronymKnown
)

type acronymSpan struct {
	core   string
	script acronymScript
	kind   acronymKind
}

// knownCyrConsonantAcronyms lists verified official Cyrillic pure-consonant agency,
// state-body, and sovereign acronyms whose distinct pairs should conflict even at
// Damerau distance 1 (e.g. ФСБ != ФСО, ФСБ != ФСС, ФНС != ФТС, МВД != МИД, ФАС != ФМС).
// Same-agency variants like СКР/ЦБР and typo-like forms remain acronymStructural so
// СК <-> СКР, ЦБ <-> ЦБР, and 1-char typos (УФСБ <-> УФСВ, МЧС <-> МЧЗ) stay compatible.
var knownCyrConsonantAcronyms = map[string]struct{}{
	"мчс":  {},
	"мвд":  {},
	"фсб":  {},
	"фссп": {},
	"фнс":  {},
	"фмс":  {},
	"фтс":  {},
	"фсс":  {},
	"свр":  {},
	"мфц":  {},
	"пфр":  {},
	"сфр":  {},
	"вс":   {},
	"ск":   {},
	"цб":   {},
	"рф":   {},
	"снг":  {},
	"рб":   {},
	"рк":   {},
	"рт":   {},
}

// knownCyrVowelAcronyms lists verified official Cyrillic vowel-bearing agency,
// state-body, sovereign, and international-organization acronyms without private brands,
// legal/institution types (ГБУ/ФГУП/МУП/МБОУ), or high-collision ordinary homonyms.
var knownCyrVowelAcronyms = map[string]struct{}{
	// Russian federal agencies & state bodies
	"фас":   {},
	"фсин":  {},
	"гибдд": {},
	"фсо":   {},
	"мид":   {},
	"фмба":  {},
	"фомс":  {},
	"цик":   {},
	"загс":  {},
	"сизо":  {},
	"гру":   {},
	"пво":   {},
	// International organizations & sovereign acronyms
	"оон":    {},
	"нато":   {},
	"обсе":   {},
	"еспч":   {},
	"еаэс":   {},
	"шос":    {},
	"асеан":  {},
	"магатэ": {},
	"юнеско": {},
	"юнисеф": {},
	"цру":    {},
	"анб":    {},
	"сша":    {},
	"оаэ":    {},
	"юар":    {},
}

// agencyPrefixedVowelCores lists vowel-bearing Russian federal agency cores that validly
// take territorial prefixes "гу" or "у" (joined or spaced, e.g. УФАС, ГУФСИН, УГИБДД).
// Explicitly excludes "мид" to avoid matching the personal name "Умид".
var agencyPrefixedVowelCores = map[string]struct{}{
	"фас":   {},
	"фсин":  {},
	"гибдд": {},
	"фсо":   {},
}

// agencyOPrefixedCores lists licensed Russian agency cores that validly take the
// territorial prefix "о" in joined form (ОМВД, ОФМС, ОГИБДД) without colliding with
// ordinary Russian words starting with "о-" (e.g. "остр", "откр", "омс").
var agencyOPrefixedCores = map[string]struct{}{
	"мвд":   {},
	"фмс":   {},
	"гибдд": {},
}

// knownLatinAcronyms lists verified zero-homonym international-organization and
// universal hardware/interface acronyms without private brand names.
var knownLatinAcronyms = map[string]struct{}{
	"nato":   {},
	"nasa":   {},
	"unesco": {},
	"unicef": {},
	"osce":   {},
	"usb":    {},
	"gpu":    {},
	"cpu":    {},
	"hdmi":   {},
	"rgb":    {},
}

func isPureCyrConsonantTail(tok string) bool {
	rc := 0
	for _, r := range tok {
		if r < 'а' || r > 'я' || isCyrVowel(r) || r == 'ь' || r == 'ъ' || r == 'й' {
			return false
		}
		rc++
		if rc > 5 {
			return false
		}
	}
	return rc >= 2
}

func isLatinConsonantSkeleton(tok string) bool {
	rc := 0
	for _, r := range tok {
		if r < 'a' || r > 'z' || isLatVowel(r) {
			return false
		}
		rc++
		if rc > 5 {
			return false
		}
	}
	return rc >= 2
}

func isExcludedFromAcronym(tok string) bool {
	if tok == "" || isLegalQualifierToken(tok) {
		return true
	}
	if _, fn := residualFunctionWords[tok]; fn {
		return true
	}
	if _, u := canonicalMeasurementUnits[tok]; u {
		return true
	}
	if _, m := modelModifiers[tok]; m {
		return true
	}
	return false
}

// classifyAgencyPrefixedCore checks whether rest is a valid Russian agency core after
// stripping a territorial prefix ("гу" or "у").
func classifyAgencyPrefixedCore(rest string) (acronymSpan, bool) {
	if isExcludedFromAcronym(rest) {
		return acronymSpan{}, false
	}
	if _, ok := agencyPrefixedVowelCores[rest]; ok {
		return acronymSpan{core: rest, script: acronymScriptCyrillic, kind: acronymKnown}, true
	}
	rc := utf8.RuneCountInString(rest)
	if rc >= 3 && rc <= 4 && isPureCyrConsonantTail(rest) {
		kind := acronymStructural
		if _, ok := knownCyrConsonantAcronyms[rest]; ok {
			kind = acronymKnown
		}
		return acronymSpan{core: rest, script: acronymScriptCyrillic, kind: kind}, true
	}
	return acronymSpan{}, false
}

// classifyAcronymToken classifies a single normalized token strictly from normalized text
// (case-insensitive and independent of Prepared.Raw). Whole-token dictionaries are checked
// before single-step territorial prefix stripping (no recursive stripping).
func classifyAcronymToken(normTok string) acronymSpan {
	if isExcludedFromAcronym(normTok) {
		return acronymSpan{}
	}
	if _, ok := knownCyrConsonantAcronyms[normTok]; ok {
		return acronymSpan{core: normTok, script: acronymScriptCyrillic, kind: acronymKnown}
	}
	if _, ok := knownCyrVowelAcronyms[normTok]; ok {
		return acronymSpan{core: normTok, script: acronymScriptCyrillic, kind: acronymKnown}
	}
	if _, ok := knownLatinAcronyms[normTok]; ok {
		return acronymSpan{core: normTok, script: acronymScriptLatin, kind: acronymKnown}
	}
	for _, pref := range []string{"гу", "у"} {
		if strings.HasPrefix(normTok, pref) {
			if sp, ok := classifyAgencyPrefixedCore(normTok[len(pref):]); ok {
				return sp
			}
		}
	}
	if strings.HasPrefix(normTok, "о") {
		rest := normTok[len("о"):]
		if _, ok := agencyOPrefixedCores[rest]; ok {
			return acronymSpan{core: rest, script: acronymScriptCyrillic, kind: acronymKnown}
		}
	}
	if isPureCyrConsonantTail(normTok) {
		return acronymSpan{core: normTok, script: acronymScriptCyrillic, kind: acronymStructural}
	}
	if isLatinConsonantSkeleton(normTok) {
		return acronymSpan{core: normTok, script: acronymScriptLatin, kind: acronymStructural}
	}
	return acronymSpan{}
}

// extractAcronymSpans extracts canonical acronym spans from a normalized token slice.
// fullSpan is true iff the entire token slice represents a single acronym span (1 token or
// a spaced 2-token territorial agency span like ["гу", "мчс"] or ["у", "фас"]).
func extractAcronymSpans(toks []string, buf []acronymSpan) (spans []acronymSpan, fullSpan bool) {
	spans = buf[:0]
	consumed := 0
	for i := 0; i < len(toks); {
		if i+1 < len(toks) && (toks[i] == "гу" || toks[i] == "у") {
			if sp, ok := classifyAgencyPrefixedCore(toks[i+1]); ok {
				spans = append(spans, sp)
				consumed += 2
				i += 2
				continue
			}
		}
		if sp := classifyAcronymToken(toks[i]); sp.kind != acronymUnknown {
			spans = append(spans, sp)
			consumed++
		}
		i++
	}
	return spans, len(spans) == 1 && consumed == len(toks)
}

// acronymConflict reports whether two canonical acronym spans name distinct same-script
// agencies/acronyms. Preserves identical canonical cores (ГУМЧС <-> ГУ МЧС <-> МЧС,
// УФАС <-> ФАС, УФСИН <-> ФСИН, УГИБДД <-> ГИБДД, ОМВД <-> УМВД <-> ГУ МВД <-> МВД),
// cross-script pairs in mixed phrases (МЧС <-> MCHS, НАТО <-> NATO), and 1-char typos
// (УФСБ <-> УФСВ, МЧС <-> МЧЗ, ФАС <-> ФАЗ, ГИБДД <-> ГБДД, СК <-> СКР, ЦБ <-> ЦБР).
func acronymConflict(a, b acronymSpan) bool {
	if a.kind == acronymUnknown || b.kind == acronymUnknown {
		return false
	}
	if a.script == acronymScriptNone || a.script != b.script {
		return false
	}
	if a.core == b.core {
		return false
	}
	if a.kind == acronymKnown && b.kind == acronymKnown {
		return true
	}
	return DamerauSimilarity(a.core, b.core) < 0.60
}

// distinctAcronymSpanConflict reports whether two normalized residual spans are each a
// single canonical same-script acronym span and conflict with each other.
func distinctAcronymSpanConflict(a, b []string) bool {
	if len(a) == 0 || len(a) > 2 || len(b) == 0 || len(b) > 2 {
		return false
	}
	var saBuf, sbBuf [2]acronymSpan
	sa, fullA := extractAcronymSpans(a, saBuf[:0])
	if !fullA {
		return false
	}
	sb, fullB := extractAcronymSpans(b, sbBuf[:0])
	if !fullB {
		return false
	}
	return acronymConflict(sa[0], sb[0])
}

type acronymMatchPair struct {
	i, j      int
	exactCore bool
	sim       float64
	lo, hi    string
	loKind    acronymKind
	hiKind    acronymKind
}

// hasConflictingAcronymSpans extracts canonical acronym spans from residual slices remA and
// remB, pairs compatible same-script spans 1-to-1 in a strictly symmetric order, and reports
// whether any remaining unmatched same-script pair conflicts.
func hasConflictingAcronymSpans(remA, remB []string) bool {
	var saBuf, sbBuf [maxResidualTokens]acronymSpan
	sa, _ := extractAcronymSpans(remA, saBuf[:0])
	if len(sa) == 0 {
		return false
	}
	sb, _ := extractAcronymSpans(remB, sbBuf[:0])
	if len(sb) == 0 {
		return false
	}
	if len(sa) == 1 && len(sb) == 1 {
		return acronymConflict(sa[0], sb[0])
	}
	var candsStack [32]acronymMatchPair
	cands := candsStack[:0]
	for i, a := range sa {
		for j, b := range sb {
			if a.script != b.script || acronymConflict(a, b) {
				continue
			}
			lo, hi := a.core, b.core
			if hi < lo {
				lo, hi = hi, lo
			}
			loK, hiK := a.kind, b.kind
			if hiK < loK {
				loK, hiK = hiK, loK
			}
			sim := 1.0
			if a.core != b.core {
				sim = DamerauSimilarity(a.core, b.core)
			}
			cands = append(cands, acronymMatchPair{
				i:         i,
				j:         j,
				exactCore: a.core == b.core,
				sim:       sim,
				lo:        lo,
				hi:        hi,
				loKind:    loK,
				hiKind:    hiK,
			})
		}
	}
	if len(cands) > 1 {
		sort.Slice(cands, func(x, y int) bool {
			if cands[x].exactCore != cands[y].exactCore {
				return cands[x].exactCore
			}
			if cands[x].sim != cands[y].sim {
				return cands[x].sim > cands[y].sim
			}
			if cands[x].lo != cands[y].lo {
				return cands[x].lo < cands[y].lo
			}
			if cands[x].hi != cands[y].hi {
				return cands[x].hi < cands[y].hi
			}
			if cands[x].loKind != cands[y].loKind {
				return cands[x].loKind > cands[y].loKind
			}
			return cands[x].hiKind > cands[y].hiKind
		})
	}
	var usedAStack, usedBStack [maxResidualTokens]bool
	usedA := usedAStack[:len(sa)]
	usedB := usedBStack[:len(sb)]
	for _, p := range cands {
		if usedA[p.i] || usedB[p.j] {
			continue
		}
		usedA[p.i] = true
		usedB[p.j] = true
	}
	for i, a := range sa {
		if usedA[i] {
			continue
		}
		for j, b := range sb {
			if usedB[j] {
				continue
			}
			if acronymConflict(a, b) {
				return true
			}
		}
	}
	return false
}

var crossIgnorableSubsetTokens = map[string]struct{}{
	// Articles, prepositions & conjunctions
	"для": {}, "на": {}, "в": {}, "во": {}, "с": {}, "со": {}, "к": {}, "ко": {},
	"по": {}, "из": {}, "от": {}, "до": {}, "за": {}, "под": {}, "над": {}, "при": {},
	"без": {}, "о": {}, "об": {}, "и": {}, "а": {}, "но": {}, "или": {},
	"the": {}, "of": {}, "for": {}, "on": {}, "in": {}, "at": {}, "to": {}, "by": {},
	"and": {}, "a": {}, "an": {}, "de": {}, "du": {}, "des": {}, "la": {}, "le": {},
	"les": {}, "el": {}, "los": {}, "las": {}, "il": {}, "der": {}, "die": {}, "das": {},
	"di": {}, "da": {}, "van": {}, "von": {},
	"dos": {}, "do": {}, "del": {}, "della": {}, "degli": {}, "dei": {},
	"sur": {}, "en": {}, "au": {}, "aux": {}, "am": {}, "im": {}, "zum": {}, "zur": {},
	"und": {}, "et": {}, "y": {}, "e": {}, "o": {},
	// Cyrillic transliterations of those articles/prepositions (keeps 2-vs-2 toponyms symmetric:
	// e.g. "Лос-Текес" <-> "Los Teques", "Ла-Серена" <-> "La Serena", "Канзас-Сити" <-> "Kansas City")
	"лос": {}, "лас": {}, "ла": {}, "ле": {}, "де": {}, "дес": {}, "дю": {}, "ду": {},
	"дус": {}, "дас": {}, "дель": {}, "ди": {}, "да": {}, "ван": {}, "фон": {}, "дер": {},
	"сити": {},
	// Arabic/Romance/Japanese toponymic articles, prefixes & municipal suffixes
	"al": {}, "аль": {}, "ал": {}, "эль": {}, "эн": {}, "эр": {}, "эт": {}, "эс": {},
	"эш": {}, "эд": {}, "ас": {}, "ар": {}, "ан": {}, "аш": {}, "ат": {}, "аз": {},
	"shi": {}, "ku": {}, "gun": {}, "cho": {}, "machi": {},
	"san": {}, "sao": {}, "сан": {}, "сен": {}, "сент": {}, "saint": {}, "st": {},
	"city": {},
	// Optional agency prefixes, sovereign tails, corporate/club/GI designators
	"иа": {}, "иаа": {}, "рф": {},
	"oao": {}, "zao": {}, "ooo": {}, "pao": {}, "fgup": {},
	"jsc": {}, "ojsc": {}, "pjsc": {}, "cjsc": {}, "ad": {}, "sa": {}, "ag": {},
	"nv": {}, "bv": {}, "ab": {}, "as": {}, "oy": {}, "npo": {}, "нпо": {},
	"group": {}, "груп": {}, "групп": {}, "группа": {}, "holding": {}, "холдинг": {},
	"foods": {}, "company": {}, "компания": {},
	"fc": {}, "hc": {}, "sc": {}, "ac": {}, "bc": {}, "cf": {}, "fk": {}, "hk": {},
	"фк": {}, "хк": {}, "пфк": {}, "мфк": {},
	"pdo": {}, "pgi": {}, "doc": {}, "aoc": {},
}

func filterCrossSubstantiveTokens(p Prepared, otherToks []string, opts MatchOptions) []string {
	var base []string
	var groups []parenTokenGroup
	if preparedHasParen(p, opts.Normalize) {
		base, groups = preparedParenGroups(p, opts.Normalize)
	} else {
		base = preparedTokens(p)
	}
	out := make([]string, 0, len(base)+len(groups))
	for _, t := range base {
		if _, ign := crossIgnorableSubsetTokens[t]; ign {
			continue
		}
		if isOrgSuffixContainedIn(t, otherToks) {
			continue
		}
		out = append(out, t)
	}
	for _, g := range groups {
		for _, t := range g.tokens {
			if _, ign := crossIgnorableSubsetTokens[t]; ign {
				continue
			}
			if isParenGroupAcronymToken(t, g, base, otherToks) || isLegalQualifierToken(t) {
				continue
			}
			out = append(out, t)
		}
	}
	return out
}

func isOrgSuffixContainedIn(tok string, otherToks []string) bool {
	canon := ""
	for _, e := range orgRoleSuffixes {
		if tok == e.suffix {
			canon = e.canon
			break
		}
	}
	if canon == "" {
		return false
	}
	for _, o := range otherToks {
		for _, e := range orgRoleSuffixes {
			if e.canon == canon && len(o) > len(e.suffix)+2 && strings.HasSuffix(o, e.suffix) {
				return true
			}
		}
	}
	return false
}

func maxJoinedCrossSim(ka, kb []string) float64 {
	best := 0.0
	for i, x := range ka {
		if x == "" {
			continue
		}
		jx := strings.ReplaceAll(x, " ", "")
		for j, y := range kb {
			if y == "" {
				continue
			}
			jy := strings.ReplaceAll(y, " ", "")
			s := weightedASCIIKeySim(jx, jy)
			if i > 0 && j > 0 {
				s *= 0.98
			}
			if s > best {
				best = s
				if best >= 1.0 {
					return 1.0
				}
			}
		}
	}
	return best
}

// crossSubsetCompress applies smooth monotonic per-pair compression above 0.70 when one side
// carries extra substantive token(s) missing on the other (e.g. "California Post" vs "Калифорния",
// "Premier" vs "Матч Премьер", "Daily Карелия" vs "Карелия", "FlyOne Armenia" vs "Армения",
// "RT France" vs "Франция", "Telegram" vs "ЧП Сочи / Telegram"), while preserving fused/split
// compounds ("Суши шоп" <-> "Sushishop", "Doctor Питера" <-> "doctorpiter.ru"), articles
// ("The Independent" <-> "Индепендент"), agency prefixes ("ИА UssurMedia" <-> "UssurMedia.ru"),
// parenthetical acronyms ("Financial Times (FT)"), and relative order among compressed scores.
func crossSubsetCompress(pa, pb Prepared, score float64, opts MatchOptions) float64 {
	if score <= 0.70 {
		return score
	}
	ta, tb := preparedTokens(pa), preparedTokens(pb)
	// Standalone Cyrillic hard-sign brand prefix ("Ъ-Волга" vs "Volga") produces an empty
	// phonetic key and would otherwise bypass maxJoinedCrossSim at 1.000.
	if containsToken(ta, "ъ") != containsToken(tb, "ъ") {
		return 0.70 + 0.25*(score-0.70)
	}
	eaAll := filterCrossSubstantiveTokens(pa, tb, opts)
	ebAll := filterCrossSubstantiveTokens(pb, ta, opts)
	// Guard cases where a dropped function word carried the cross-script similarity
	// (e.g. "УК или ТСЖ" -> "ук" vs "Geely" where joined "UKILI" ~= "KILI") while the
	// only substantive tokens left are unrelated. Check before maxJoinedCrossSim bypass.
	if len(eaAll) == 1 && len(ebAll) == 1 && (len(eaAll) < len(ta) || len(ebAll) < len(tb)) {
		if residualTokenCompat(eaAll[0], ebAll[0], opts) < 0.50 {
			return 0.68 + 0.25*(score-0.68)
		}
	}
	// Do not bypass subset compression via maxJoinedCrossSim when one side is a single
	// consonant-only acronym ("ММВЗ") and the other is a multi-word name ("MWS AI").
	singleAcroVsMulti := (len(ta) == 1 && len(tb) >= 2 && isPureConsonantToken(ta[0])) ||
		(len(tb) == 1 && len(ta) >= 2 && isPureConsonantToken(tb[0]))
	if !singleAcroVsMulti && maxJoinedCrossSim(pa.CrossKeys, pb.CrossKeys) >= 0.85 {
		return score
	}
	if len(eaAll) == 0 || len(ebAll) == 0 || len(eaAll) == len(ebAll) {
		return score
	}
	// Strip exact shared tokens with multiplicity before bounding at maxResidualTokens so long
	// inputs stay O(maxResidualTokens^2) without truncating trailing differences.
	countsB := make(map[string]int, len(ebAll))
	for _, t := range ebAll {
		countsB[t]++
	}
	var ea, eb []string
	for _, t := range eaAll {
		if countsB[t] > 0 {
			countsB[t]--
			continue
		}
		ea = append(ea, t)
	}
	countsA := make(map[string]int, len(eaAll))
	for _, t := range eaAll {
		countsA[t]++
	}
	for _, t := range ebAll {
		if countsA[t] > 0 {
			countsA[t]--
			continue
		}
		eb = append(eb, t)
	}
	if len(ea) == len(eb) {
		return score
	}
	shorter, longer := ea, eb
	if len(eb) < len(ea) {
		shorter, longer = eb, ea
	}
	if len(shorter) == 0 {
		extraRunes := 0
		for _, lt := range longer {
			extraRunes += utf8.RuneCountInString(lt)
			if extraRunes >= 2 {
				return 0.70 + 0.25*(score-0.70)
			}
		}
		return score
	}
	// Preserve spelled-out multi-syllable Cyrillic renderings of a single Latin acronym
	// (e.g. "BBC" <-> "Би би си").
	if len(shorter) == 1 && len(longer) <= maxResidualTokens {
		if _, isAcro := isShortLatinAcronymToken(shorter[0]); isAcro {
			joinedLong := strings.Join(longer, "")
			if HasCyrillic(joinedLong) && !HasLatin(joinedLong) && residualTokenCompat(shorter[0], joinedLong, opts) >= 0.80 {
				return score
			}
		}
	}
	extraUnchecked := false
	if len(longer) > maxResidualTokens {
		for _, lt := range longer[maxResidualTokens:] {
			if utf8.RuneCountInString(lt) >= 2 {
				extraUnchecked = true
				break
			}
		}
		longer = longer[:maxResidualTokens]
	}
	if len(shorter) > maxResidualTokens {
		shorter = shorter[:maxResidualTokens]
	}
	if extraUnchecked {
		return 0.70 + 0.25*(score-0.70)
	}
	// Ensure at least one extra token has >= 2 runes after aligning shorter tokens 1-to-1.
	usedL := make([]bool, len(longer))
	for _, st := range shorter {
		bestJ := -1
		bestS := -1.0
		for j, lt := range longer {
			if usedL[j] {
				continue
			}
			if s := residualTokenCompat(st, lt, opts); s > bestS {
				bestS = s
				bestJ = j
			}
		}
		if bestJ >= 0 {
			usedL[bestJ] = true
		}
	}
	extraRunes := 0
	for j, lt := range longer {
		if !usedL[j] {
			extraRunes += utf8.RuneCountInString(lt)
		}
	}
	if extraRunes < 2 {
		return score
	}
	return 0.70 + 0.25*(score-0.70)
}

// hasFusedCrossCompoundConflict detects 2-token vs 1-fused-token cross-script pairs that
// match primarily on a shared trailing/leading stem while their remaining part conflicts
// (e.g. "Gemi Trafık" vs "СитиТрафик", where "trafik"=="трафик" but "gemi" != "сити"), while
// keeping genuine split/fused equivalents ("Doctor Питера" <-> "doctorpiter.ru", "Суши шоп" <->
// "Sushishop") and redundant org-role prefixes ("банк Сбербанк" <-> "Sberbank") intact.
// Callers apply smooth monotonic per-pair compression above 0.70, preserving relative order
// among compressed scores.
func hasFusedCrossCompoundConflict(pa, pb Prepared, opts MatchOptions) bool {
	ta, tb := preparedTokens(pa), preparedTokens(pb)
	if len(ta) == len(tb) {
		return false
	}
	ea := filterCrossSubstantiveTokens(pa, tb, opts)
	eb := filterCrossSubstantiveTokens(pb, ta, opts)
	var multi []string
	var single string
	switch {
	case len(ea) == 2 && len(eb) == 1:
		multi, single = ea, eb[0]
	case len(eb) == 2 && len(ea) == 1:
		multi, single = eb, ea[0]
	default:
		return false
	}
	if isOrgSuffixContainedIn(multi[0], multi) || isOrgSuffixContainedIn(multi[1], multi) {
		return false
	}
	sr := []rune(single)
	if len(sr) < 6 {
		return false
	}
	bestPartMin := -1.0
	bestSum := -1.0
	for split := 2; split <= len(sr)-2; split++ {
		left := string(sr[:split])
		right := string(sr[split:])
		s0 := residualTokenCompat(multi[0], left, opts)
		s1 := residualTokenCompat(multi[1], right, opts)
		if s0+s1 > bestSum {
			bestSum = s0 + s1
			bestPartMin = math.Min(s0, s1)
		}
	}
	return bestPartMin >= 0 && bestPartMin < 0.56
}

// crossMultiWordHasResidualConflict detects multi-word cross-script pairs (without shared
// Cyrillic prefix handled by residualTokenConflictPenalty) that share at least one strong
// phonetically matched word (e.g. "RT France" vs "МИД Франции", "Alta Banka" vs "Альфа-банк",
// "Лос-Анджелес Лейкерс" vs "Los Angeles Times", "Daily Карелия" vs "Daily Caller",
// "МТС-банк" vs "Deutsche Bank", "bank.yuga.ru" vs "Инго Банк", "Taction Technology" vs
// "Т-Технологии") while their remaining substantive tokens diverge. Callers apply smooth
// monotonic per-pair compression above 0.68, preserving relative order among compressed scores
// without depressing lower-scoring retrieval candidates.
func crossMultiWordHasResidualConflict(pa, pb Prepared, opts MatchOptions) bool {
	if !opts.EnableCrossScript {
		return false
	}
	ta, tb := preparedTokens(pa), preparedTokens(pb)
	eaAll := filterCrossSubstantiveTokens(pa, tb, opts)
	ebAll := filterCrossSubstantiveTokens(pb, ta, opts)
	if len(eaAll) == 1 && len(ebAll) == 1 && len(ta) >= 2 && len(tb) >= 2 {
		return eaAll[0] != ebAll[0] && residualTokenCompat(eaAll[0], ebAll[0], opts) < 0.56
	}
	if len(eaAll) < 2 || len(ebAll) < 2 {
		return false
	}
	// Strip exact shared tokens first so long shared prefixes never truncate trailing differences.
	hasStrongShared := false
	var ea, eb []string
	for _, t := range eaAll {
		if containsToken(ebAll, t) {
			hasStrongShared = true
			continue
		}
		ea = append(ea, t)
	}
	for _, t := range ebAll {
		if containsToken(eaAll, t) {
			continue
		}
		eb = append(eb, t)
	}
	if len(ea) == 0 || len(eb) == 0 {
		return false
	}
	if len(ea) > maxResidualTokens {
		ea = ea[:maxResidualTokens]
	}
	if len(eb) > maxResidualTokens {
		eb = eb[:maxResidualTokens]
	}
	var cands []residualPair
	for i, a := range ea {
		for j, b := range eb {
			s := residualTokenCompat(a, b, opts)
			if s >= 0.72 {
				hasStrongShared = true
			}
			if s >= 0.66 {
				lo, hi := a, b
				if hi < lo {
					lo, hi = hi, lo
				}
				cands = append(cands, residualPair{i: i, j: j, sim: s, lo: lo, hi: hi})
			}
		}
	}
	if !hasStrongShared {
		return false
	}
	if len(cands) > 1 {
		sort.Slice(cands, func(x, y int) bool {
			if cands[x].sim != cands[y].sim {
				return cands[x].sim > cands[y].sim
			}
			if cands[x].lo != cands[y].lo {
				return cands[x].lo < cands[y].lo
			}
			return cands[x].hi < cands[y].hi
		})
	}
	usedA := make([]bool, len(ea))
	usedB := make([]bool, len(eb))
	for _, p := range cands {
		if usedA[p.i] || usedB[p.j] {
			continue
		}
		usedA[p.i] = true
		usedB[p.j] = true
	}
	var remA, remB []string
	for i, a := range ea {
		if !usedA[i] {
			remA = append(remA, a)
		}
	}
	for j, b := range eb {
		if !usedB[j] {
			remB = append(remB, b)
		}
	}
	if len(remA) == 0 || len(remB) == 0 {
		return false
	}
	return residualTokenCompat(strings.Join(remA, ""), strings.Join(remB, ""), opts) < 0.66
}

// residualTokenDiff extracts deduplicated non-shared, non-function residual tokens (capped at
// maxResidualTokens per side) while preserving first-appearance order and reporting whether the
// two token slices share at least one token (and whether any shared token contains Cyrillic).
// Short inputs stay stack-allocated (zero heap allocations); long inputs switch to a single
// bitflag map for expected O(len(ta)+len(tb)) runtime.
func residualTokenDiff(ta, tb []string, diffABuf, diffBBuf []string) (diffA, diffB []string, hasShared, sharedHasCyr bool) {
	diffA = diffABuf[:0]
	diffB = diffBBuf[:0]
	if len(ta)+len(tb) <= maxResidualTokens {
		for _, t := range ta {
			if containsToken(tb, t) {
				hasShared = true
				if HasCyrillic(t) {
					sharedHasCyr = true
				}
				continue
			}
			if len(diffA) == maxResidualTokens {
				continue
			}
			if _, fn := residualFunctionWords[t]; fn {
				continue
			}
			if !containsToken(diffA, t) {
				diffA = append(diffA, t)
			}
		}
		if !hasShared || len(diffA) == 0 {
			return diffA, diffB, hasShared, sharedHasCyr
		}
		for _, t := range tb {
			if len(diffB) == maxResidualTokens {
				break
			}
			if containsToken(ta, t) {
				continue
			}
			if _, fn := residualFunctionWords[t]; fn {
				continue
			}
			if !containsToken(diffB, t) {
				diffB = append(diffB, t)
			}
		}
		return diffA, diffB, hasShared, sharedHasCyr
	}

	const (
		tokInA uint8 = 1 << iota
		tokInB
		tokEmitA
		tokEmitB
	)
	flags := make(map[string]uint8, len(ta)+len(tb))
	for _, t := range ta {
		flags[t] |= tokInA
	}
	for _, t := range tb {
		flags[t] |= tokInB
	}
	for _, t := range ta {
		f := flags[t]
		if f&tokInB != 0 {
			hasShared = true
			if HasCyrillic(t) {
				sharedHasCyr = true
			}
			continue
		}
		if len(diffA) == maxResidualTokens {
			continue
		}
		if _, fn := residualFunctionWords[t]; fn {
			continue
		}
		if f&tokEmitA == 0 {
			flags[t] = f | tokEmitA
			diffA = append(diffA, t)
		}
	}
	if !hasShared || len(diffA) == 0 {
		return diffA, diffB, hasShared, sharedHasCyr
	}
	for _, t := range tb {
		if len(diffB) == maxResidualTokens {
			break
		}
		f := flags[t]
		if f&tokInA != 0 {
			continue
		}
		if _, fn := residualFunctionWords[t]; fn {
			continue
		}
		if f&tokEmitB == 0 {
			flags[t] = f | tokEmitB
			diffB = append(diffB, t)
		}
	}
	return diffA, diffB, hasShared, sharedHasCyr
}

// residualTokenConflictPenalty penalizes multi-word pairs (both same-script and mixed/cross-script)
// that share a category/brand prefix while their remaining brand/model tokens are completely
// unrelated (e.g. "Чехол для смартфона POCO" vs "Nike", "Главное управление МЧС России" vs
// "МВД России"), while preserving cross-script equivalents, pure-Cyrillic rewordings, typos,
// inflections, joined spellings, and prefix abbreviations.
func residualTokenConflictPenalty(pa, pb Prepared, opts MatchOptions, crossPair bool) float64 {
	ta, tb := preparedTokens(pa), preparedTokens(pb)
	if len(ta) < 2 || len(tb) < 2 {
		return 0.0
	}
	bothProductCat := hasProductCategoryRole(pa.RoleTokens) && hasProductCategoryRole(pb.RoleTokens)
	bothHaveLat := pa.HasLat && pb.HasLat
	var diffAStack, diffBStack [maxResidualTokens]string
	diffA, diffB, hasShared, sharedHasCyr := residualTokenDiff(ta, tb, diffAStack[:0], diffBStack[:0])
	if !hasShared || len(diffA) == 0 || len(diffB) == 0 {
		return 0.0
	}
	// Strip verified parenthetical acronyms of the base phrase from residual diffs so
	// "(МИД)" in "Министерство иностранных дел России (МИД)" never conflicts with "РФ"
	// in "Министерство иностранных дел РФ", while non-matching parenthetical acronyms
	// ("Управление (МВД)" vs "Управление (МЧС)") still trigger full conflict penalties.
	if preparedHasParen(pa, opts.Normalize) {
		baseA, groupsA := preparedParenGroups(pa, opts.Normalize)
		baseB, _ := preparedParenGroups(pb, opts.Normalize)
		filtered := diffA[:0]
		for _, tok := range diffA {
			if isTokenAnyParenAcronym(tok, baseA, baseB, groupsA) {
				continue
			}
			filtered = append(filtered, tok)
		}
		diffA = filtered
	}
	if preparedHasParen(pb, opts.Normalize) {
		baseB, groupsB := preparedParenGroups(pb, opts.Normalize)
		baseA, _ := preparedParenGroups(pa, opts.Normalize)
		filtered := diffB[:0]
		for _, tok := range diffB {
			if isTokenAnyParenAcronym(tok, baseB, baseA, groupsB) {
				continue
			}
			filtered = append(filtered, tok)
		}
		diffB = filtered
	}
	if len(diffA) == 0 || len(diffB) == 0 {
		return 0.0
	}

	appliesTo := func(remA, remB []string) bool {
		if bothProductCat {
			return true
		}
		if crossPair {
			return sharedHasCyr && (sliceHasLatin(remA) || sliceHasLatin(remB))
		}
		return bothHaveLat && sliceHasLatin(remA) && sliceHasLatin(remB)
	}

	if len(diffA) == 1 && len(diffB) == 1 {
		pen := 0.0
		if distinctAcronymSpanConflict(diffA, diffB) {
			pen = 0.30
		}
		if appliesTo(diffA, diffB) && residualTokenCompat(diffA[0], diffB[0], opts) < 0.48 {
			if 0.35 > pen {
				pen = 0.35
			}
		}
		return pen
	}

	if distinctAcronymSpanConflict(diffA, diffB) {
		return 0.30
	}

	var acAStack, acBStack [maxResidualTokens]acronymSpan
	acA := acAStack[:len(diffA)]
	acB := acBStack[:len(diffB)]
	hasAcA, hasAcB := false, false
	for i, a := range diffA {
		acA[i] = classifyAcronymToken(a)
		if acA[i].kind != acronymUnknown {
			hasAcA = true
		}
	}
	for j, b := range diffB {
		acB[j] = classifyAcronymToken(b)
		if acB[j].kind != acronymUnknown {
			hasAcB = true
		}
	}
	checkAcronymAfterMatch := hasAcA && hasAcB
	if !crossPair && !bothProductCat && !bothHaveLat && !checkAcronymAfterMatch {
		return 0.0
	}

	var acConflictAStack, acConflictBStack [maxResidualTokens]bool
	acConflictA := acConflictAStack[:len(diffA)]
	acConflictB := acConflictBStack[:len(diffB)]
	if checkAcronymAfterMatch {
		for i := range diffA {
			if acA[i].kind == acronymUnknown {
				continue
			}
			for j := range diffB {
				if acronymConflict(acA[i], acB[j]) {
					acConflictA[i] = true
					acConflictB[j] = true
				}
			}
		}
	}

	// Compute compatibility once per pair, keep pairs >= 0.55, and greedily match in
	// descending similarity order with order-independent tie-breaking for strict symmetry.
	// Never pair two distinct conflicting same-script acronyms via phonetic similarity
	// (e.g. "ГУФССП" vs "УФСБ", "УФАС" vs "УМВД"), and never let a stray different-script
	// token (e.g. "FAS", "FPS", "LIVE") absorb an acronym that conflicts with a same-script
	// acronym on the opposite side, so the conflict remains visible to hasConflictingAcronymSpans.
	var candsStack [32]residualPair
	cands := candsStack[:0]
	for i, a := range diffA {
		aHasCyr, aHasLat := HasCyrillic(a), HasLatin(a)
		for j, b := range diffB {
			if acronymConflict(acA[i], acB[j]) {
				continue
			}
			if acConflictA[i] || acConflictB[j] {
				bHasCyr, bHasLat := HasCyrillic(b), HasLatin(b)
				if aHasCyr != bHasCyr || aHasLat != bHasLat {
					continue
				}
			}
			if s := residualTokenCompat(a, b, opts); s >= 0.55 {
				lo, hi := a, b
				if hi < lo {
					lo, hi = hi, lo
				}
				cands = append(cands, residualPair{i: i, j: j, sim: s, lo: lo, hi: hi})
			}
		}
	}
	if len(cands) > 1 {
		sort.Slice(cands, func(x, y int) bool {
			if cands[x].sim != cands[y].sim {
				return cands[x].sim > cands[y].sim
			}
			if cands[x].lo != cands[y].lo {
				return cands[x].lo < cands[y].lo
			}
			return cands[x].hi < cands[y].hi
		})
	}

	var usedAStack, usedBStack [maxResidualTokens]bool
	usedA := usedAStack[:len(diffA)]
	usedB := usedBStack[:len(diffB)]
	for _, p := range cands {
		if usedA[p.i] || usedB[p.j] {
			continue
		}
		usedA[p.i] = true
		usedB[p.j] = true
	}

	var remAStack, remBStack [maxResidualTokens]string
	remA := remAStack[:0]
	remB := remBStack[:0]
	for i, a := range diffA {
		if !usedA[i] {
			remA = append(remA, a)
		}
	}
	for j, b := range diffB {
		if !usedB[j] {
			remB = append(remB, b)
		}
	}
	if len(remA) == 0 || len(remB) == 0 {
		return 0.0
	}
	pen := 0.0
	if hasConflictingAcronymSpans(remA, remB) {
		pen = 0.30
	}
	if appliesTo(remA, remB) && residualTokenCompat(strings.Join(remA, ""), strings.Join(remB, ""), opts) < 0.48 {
		if 0.35 > pen {
			pen = 0.35
		}
	}
	return pen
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
		// 1) the sides carry mismatched product/role sets (e.g. "чехол для Samsung" vs "Samsung",
		//    "чехол для смартфона POCO" vs "смартфон POCO"),
		// 2) the phrase starts with "для" ("для iPhone" vs "iPhone"), or
		// 3) none of the head tokens before "для" match any token on the other side
		//    ("держалка для iPhone" vs "iPhone", "подсветка для телевизора" vs "телевизор"),
		//    whereas synonymous phrases share both the head noun and role set
		//    ("подарки для женщин" vs "подарки женщинам", "чехол для смартфона POCO" vs "чехол на смартфон POCO").
		if len(withDlya.RoleTokens) > 0 || len(other.RoleTokens) > 0 {
			relevant := make([]string, 0, len(withDlya.RoleTokens)+len(other.RoleTokens))
			relevant = append(relevant, withDlya.RoleTokens...)
			relevant = append(relevant, other.RoleTokens...)
			effA := augmentRolesWithEnEquivalents(withDlya, withDlya.RoleTokens, relevant)
			effB := augmentRolesWithEnEquivalents(other, other.RoleTokens, relevant)
			if !sameStringSet(effA, effB) {
				return true
			}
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
		tRole, hasTRole := distinctRoleTokens[t]
		for _, o := range otherToks {
			if t == o {
				return true
			}
			if hasTRole {
				if oRole, ok := distinctRoleTokens[o]; ok && oRole == tRole {
					return true
				}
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
	for i, t := range toks {
		if canon, ok := distinctRoleTokens[t]; ok {
			// A product category noun governed by "без"/"с"/"со" ("шуруповерт без аккумулятора",
			// "дрель с зарядкой") describes kit completeness rather than the head product category.
			if i > 0 {
				if _, isProdCat := productCategoryTokens[canon]; isProdCat {
					prev := toks[i-1]
					if prev == "без" || prev == "с" || prev == "со" {
						continue
					}
				}
			}
			out = append(out, canon)
			continue
		}
		for _, entry := range orgRoleSuffixes {
			if len(t) > len(entry.suffix)+2 && strings.HasSuffix(t, entry.suffix) {
				out = append(out, entry.canon)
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
	toks, _ := tokenizeAndCompactModelCodesWithHyphen(s, opts)
	return toks
}

func tokenizeAndCompactModelCodesWithHyphen(s string, opts NormalizeOptions) ([]string, []bool) {
	rawTokens, rawHyphen := tokenizeWithHyphen(s, opts)
	expTokens, expHyphen := expandAttachedQuantityTokensWithHyphen(rawTokens, rawHyphen)
	return compactModelCodeTokensKeepHyphen(expTokens, expHyphen)
}

// compactModelCodeTokens merges adjacent short alphabetic SKU prefixes (1–3 letters, plus
// slash-separated code prefixes like "ECH/AS-2000") with their following numeric/alphanumeric code
// and optional space/hyphen-separated single-letter model suffix ("P-6000" / "P 6000" -> "p6000",
// "BM-2300W" -> "bm2300w", "BWS-900" -> "bws900", "DWE-560K" / "DWE 560 K" / "DWE560 K" -> "dwe560k",
// "RT-AX 53 U" / "RT-AX53 U" -> "ax53u", "RTX 3060" -> "rtx3060", "МБ-23" -> "мб23") without affecting
// measurement quantities ("16 мб 23", "m 5 kg", "GSB 18 V", "DWE 560 K 220V"), adjacent model codes
// ("F 16 S 24" / "F 16 S-24V" -> "f16", "s24v"), or longer brand/model words ("iPhone 14").
func compactModelCodeTokens(toks []string) []string {
	out, _ := compactModelCodeTokensKeepHyphen(toks, nil)
	return out
}

func compactModelCodeTokensWithHyphen(toks []string, hyphenBefore []bool) []string {
	out, _ := compactModelCodeTokensKeepHyphen(toks, hyphenBefore)
	return out
}

func compactModelCodeTokensKeepHyphen(toks []string, hyphenBefore []bool) ([]string, []bool) {
	if len(toks) < 2 {
		return toks, hyphenBefore
	}
	out := make([]string, 0, len(toks))
	var outH []bool
	if len(hyphenBefore) == len(toks) {
		outH = make([]bool, 0, len(toks))
	}
	push := func(tok string, hb bool) {
		out = append(out, tok)
		if outH != nil {
			outH = append(outH, hb)
		}
	}
	for i := 0; i < len(toks); i++ {
		hb := i < len(hyphenBefore) && hyphenBefore[i]
		if i+1 < len(toks) {
			okPrefix, prefixIsCyr, requireMultiDigit := isModelCodePrefix(toks[i])
			// Allow direct-hyphen-bound 2-letter Latin SKU prefixes ("AS-2000", "AS-2000W", "IS-250") even
			// when the letters overlap an English function word in nonModelCodePrefixes, provided the
			// numeric tail starts with at least 3 ASCII digits and satisfies isModelCodeNumericTail
			// (leaving "2-in-1", "top-10", "win-11" and multi-char units like "in-200gb" intact).
			if !okPrefix && i+1 < len(hyphenBefore) && hyphenBefore[i+1] && len(toks[i]) == 2 &&
				toks[i][0] >= 'a' && toks[i][0] <= 'z' && toks[i][1] >= 'a' && toks[i][1] <= 'z' {
				dLen := 0
				for dLen < len(toks[i+1]) && toks[i+1][dLen] >= '0' && toks[i+1][dLen] <= '9' {
					dLen++
				}
				if dLen >= 3 && isModelCodeNumericTail(toks[i+1], false, true) {
					_, isUnit := canonicalMeasurementUnits[toks[i]]
					_, isMod := modelModifiers[toks[i]]
					_, isLeg := legalSuffixes[toks[i]]
					if !isUnit && !isMod && !isLeg {
						okPrefix, prefixIsCyr, requireMultiDigit = true, false, true
					}
				}
			}
			if okPrefix {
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
						push(merged+toks[i+2], hb)
						i += 2
						continue
					}
					push(merged, hb)
					i++
					continue
				}
			}
			// Also attach a space/hyphen-separated single-letter suffix after an already-merged
			// prefix+digits token ("RT-AX53 U" -> "ax53u", "DWE560 K" -> "dwe560k") with the same guards.
			if okAlnum, prefixIsCyr := isAlnumModelPrefixDigits(toks[i]); okAlnum &&
				isModelCodeTrailingSuffix(toks[i+1], prefixIsCyr) &&
				!suffixActsAsNextPrefix(toks, hyphenBefore, i+1, prefixIsCyr) {
				push(toks[i]+toks[i+1], hb)
				i++
				continue
			}
		}
		push(toks[i], hb)
	}
	return out, outH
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

func isAnyModifierWord(tok string) bool {
	if _, ok := modelModifiers[tok]; ok {
		return true
	}
	if _, ok := cyrModelModifiers[tok]; ok {
		return true
	}
	return false
}

func extractModifiers(toks []string) []string {
	var out []string
	for i, t := range toks {
		if _, ok := modelModifiers[t]; ok {
			out = append(out, t)
			continue
		}
		if canon, ok := cyrModelModifiers[t]; ok {
			out = append(out, canon)
			continue
		}
		// Cyrillic "про" acts as the model-tier modifier "pro" at the end of a multi-word
		// entity ("чехол на поко х7 про", "сиа про"), immediately after an alphanumeric or
		// multi-digit model code ("поко х7 про черный", "айфон 15 про черный"), after a
		// single digit followed by a spec/modifier ("серия 5 про 256 гб"), or before another
		// tier modifier ("айфон 15 про макс"), while preserving the Russian preposition "про"
		// ("книга про космос", "книга 2 про космос").
		if t == "про" && i > 0 {
			prev := toks[i-1]
			prevIsModelCode := tokenHasDigit(prev) && (tokenHasLetter(prev) || len(prev) >= 2)
			nextIsMod := i+1 < len(toks) && isAnyModifierWord(toks[i+1])
			nextIsSpec := i+1 < len(toks) && (tokenHasDigit(toks[i+1]) || HasLatin(toks[i+1]))
			if i == len(toks)-1 || prevIsModelCode || nextIsMod || (tokenHasDigit(prev) && nextIsSpec) {
				out = append(out, "pro")
			}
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
		case [2]byte{'C', 'S'}, [2]byte{'C', 'Z'}, [2]byte{'S', 'Z'}, [2]byte{'H', 'K'}:
			continue
		case [2]byte{'M', 'N'}:
			// Allow nasal labial assimilation before 'P' (e.g. "Sinba" <-> "Симба", "Tenpo" <-> "Темпо"),
			// but separate distinct short roots such as "Атом" (TM) vs "Atan" (TN).
			if i+1 < len(ca) && ca[i+1] == 'P' && cb[i+1] == 'P' {
				continue
			}
			return false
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

func isShortLatinAcronymToken(tok string) ([]rune, bool) {
	if len(tok) < 1 || len(tok) > 5 {
		return nil, false
	}
	var buf [5]rune
	rs := buf[:0]
	for i := 0; i < len(tok); i++ {
		ch := tok[i]
		if ch < 'a' || ch > 'z' {
			return nil, false
		}
		rs = append(rs, rune(ch))
	}
	if len(rs) == 1 || isLatinAcronym(rs) {
		return rs, true
	}
	return nil, false
}

func latinSpelledVoicedSeq(rs []rune) string {
	var buf [12]byte
	dst := buf[:0]
	for _, r := range rs {
		switch r {
		case 'b':
			dst = append(dst, 'b')
		case 'p':
			dst = append(dst, 'p')
		case 'd':
			dst = append(dst, 'd')
		case 't':
			dst = append(dst, 't')
		case 'v':
			dst = append(dst, 'v')
		case 'f':
			dst = append(dst, 'f')
		case 'g', 'j':
			dst = append(dst, 'j')
		case 'c', 's':
			dst = append(dst, 's')
		case 'z':
			dst = append(dst, 'z')
		case 'k', 'q':
			dst = append(dst, 'k')
		case 'h':
			dst = append(dst, 'c')
		case 'l':
			dst = append(dst, 'l')
		case 'm':
			dst = append(dst, 'm')
		case 'n':
			dst = append(dst, 'n')
		case 'r':
			dst = append(dst, 'r')
		case 'x':
			dst = append(dst, 'k', 's')
		}
	}
	return string(dst)
}

func cyrSpelledVoicedSeq(tok string) string {
	rs := []rune(tok)
	var buf [24]byte
	dst := buf[:0]
	for i := 0; i < len(rs); i++ {
		r := rs[i]
		if r == 'д' && i+1 < len(rs) && rs[i+1] == 'ж' {
			dst = append(dst, 'j')
			i++
			continue
		}
		switch r {
		case 'б':
			dst = append(dst, 'b')
		case 'п':
			dst = append(dst, 'p')
		case 'д':
			dst = append(dst, 'd')
		case 'т':
			dst = append(dst, 't')
		case 'в':
			dst = append(dst, 'v')
		case 'ф':
			dst = append(dst, 'f')
		case 'г':
			dst = append(dst, 'g')
		case 'к':
			dst = append(dst, 'k')
		case 'з':
			dst = append(dst, 'z')
		case 'с':
			dst = append(dst, 's')
		case 'ж':
			dst = append(dst, 'z')
		case 'ш', 'щ':
			dst = append(dst, 's')
		case 'ц', 'ч':
			dst = append(dst, 'c')
		case 'л':
			dst = append(dst, 'l')
		case 'м':
			dst = append(dst, 'm')
		case 'н':
			dst = append(dst, 'n')
		case 'р':
			dst = append(dst, 'r')
		case 'х':
			dst = append(dst, 'h')
		}
	}
	return string(dst)
}

// spelledVoicedSeqMatches reports whether Cyrillic voiced consonant sequence cyrSeq
// matches Latin letter-name voiced consonant sequence latSeq (allowing Russian "зед" -> "zd"
// as well as "зи" -> "z" for letter 'z').
func spelledVoicedSeqMatches(latSeq, cyrSeq string) bool {
	i, j := 0, 0
	for i < len(latSeq) && j < len(cyrSeq) {
		if latSeq[i] != cyrSeq[j] {
			return false
		}
		if latSeq[i] == 'z' && j+1 < len(cyrSeq) && cyrSeq[j+1] == 'd' &&
			(i+1 >= len(latSeq) || latSeq[i+1] != 'd') {
			j += 2
		} else {
			j++
		}
		i++
	}
	return i == len(latSeq) && j == len(cyrSeq)
}

func spelledAcronymCompare(lat string, rs []rune, cyr string) (usedSpelled bool, voicedMatch bool) {
	spelled := latinAcronymSpelledKey(rs)
	if spelled == "" {
		return false, false
	}
	cyrKeys := crossCyrillicToken(cyr)
	if len(cyrKeys) == 0 {
		return false, false
	}
	spelledSim := crossScriptKeysSim([]string{spelled}, cyrKeys)
	if spelledSim < 0.72 {
		return false, false
	}
	allLat := crossLatinToken(lat)
	var nonSpelledStack [maxTokenCrossVariants]string
	nonSpelled := nonSpelledStack[:0]
	for _, k := range allLat {
		if k != spelled {
			nonSpelled = append(nonSpelled, k)
		}
	}
	if len(nonSpelled) > 0 && crossScriptKeysSim(nonSpelled, cyrKeys) >= spelledSim {
		return false, false
	}
	return true, spelledVoicedSeqMatches(latinSpelledVoicedSeq(rs), cyrSpelledVoicedSeq(cyr))
}

// spelledAcronymVoicingPenalty guards both standalone and multi-word matches that rely on
// letter-by-letter Russian pronunciation of short Latin acronyms ("BBC" -> PIPISI, "DC" -> TISI,
// "GT" -> CITI) against voicing/consonant collisions at ANY letter position ("BBC" != "биписи",
// "BPC" != "бибиси", "USB DC" != "USB Тиси", "USB GT" != "USB Сити", "USB BB" != "USB Пепе")
// while preserving exact voiced readings ("BBC" == "бибиси", "BPC" == "биписи", "USB BB" == "USB Биби").
func spelledAcronymVoicingPenalty(pa, pb Prepared) float64 {
	if !(pa.HasLat && pb.HasCyr) && !(pb.HasLat && pa.HasCyr) {
		return 0.0
	}
	ta, tb := preparedTokens(pa), preparedTokens(pb)
	if len(ta) == 0 || len(tb) == 0 {
		return 0.0
	}
	// Compute exact 1-to-1 multiset differences across the FULL token slices first so shared
	// context never truncates trailing acronym syllables before cancellation, while preserving
	// exact syllable order and multiplicity ("Би-би-си" -> ["би", "би", "си"]).
	var diffAStack, diffBStack [maxResidualTokens]string
	diffA := diffAStack[:0]
	diffB := diffBStack[:0]
	if len(ta) <= maxResidualTokens && len(tb) <= maxResidualTokens {
		var usedBStack [maxResidualTokens]bool
		usedB := usedBStack[:len(tb)]
		for _, t := range ta {
			found := false
			for j, bt := range tb {
				if !usedB[j] && bt == t {
					usedB[j] = true
					found = true
					break
				}
			}
			if !found {
				diffA = append(diffA, t)
			}
		}
		if len(diffA) == 0 {
			return 0.0
		}
		for j, bt := range tb {
			if !usedB[j] {
				diffB = append(diffB, bt)
			}
		}
	} else {
		countsB := make(map[string]int, len(tb))
		for _, t := range tb {
			countsB[t]++
		}
		matched := make(map[string]int, min(len(ta), len(tb)))
		for _, t := range ta {
			if countsB[t] > 0 {
				countsB[t]--
				matched[t]++
			} else if len(diffA) < maxResidualTokens {
				diffA = append(diffA, t)
			}
		}
		if len(diffA) == 0 {
			return 0.0
		}
		for _, t := range tb {
			if matched[t] > 0 {
				matched[t]--
			} else if len(diffB) < maxResidualTokens {
				diffB = append(diffB, t)
			}
		}
	}
	if len(diffB) == 0 {
		return 0.0
	}

	checkDir := func(latSide, cyrSide []string) bool {
		// Fast skip when cyrSide has no Cyrillic tokens; also mark short Cyrillic letter-name
		// syllables (<= 4 runes: "би", "пи", "си", "эйч", "джи", "джей") for contiguous runs.
		cyrCount := 0
		var isSyllableStack [maxResidualTokens]bool
		isSyllable := isSyllableStack[:len(cyrSide)]
		for i, c := range cyrSide {
			if HasCyrillic(c) && !HasLatin(c) {
				cyrCount++
				if utf8.RuneCountInString(c) <= 4 {
					isSyllable[i] = true
				}
			}
		}
		if cyrCount == 0 {
			return false
		}
		for _, lt := range latSide {
			rs, ok := isShortLatinAcronymToken(lt)
			if !ok {
				continue
			}
			hadSpelledConflict := false
			hadVoicedMatch := false
			for _, ct := range cyrSide {
				if !HasCyrillic(ct) || HasLatin(ct) {
					continue
				}
				usedSpelled, vMatch := spelledAcronymCompare(lt, rs, ct)
				if !usedSpelled {
					continue
				}
				if vMatch {
					hadVoicedMatch = true
					break
				}
				hadSpelledConflict = true
			}
			// Match hyphenated/spaced Russian letter-name runs of length 2..len(rs) inside
			// multi-word translated phrases ("BBC Radio" <-> "Би-би-си Радио" / "Би-пи-си Радио").
			if !hadVoicedMatch && len(rs) >= 2 && cyrCount >= 2 {
				maxSpan := min(len(rs), len(cyrSide))
				for start := 0; start < len(cyrSide) && !hadVoicedMatch; start++ {
					if !isSyllable[start] {
						continue
					}
					var runBuf strings.Builder
					runBuf.WriteString(cyrSide[start])
					for span := 2; span <= maxSpan && start+span <= len(cyrSide); span++ {
						nextIdx := start + span - 1
						if !isSyllable[nextIdx] {
							break
						}
						runBuf.WriteString(cyrSide[nextIdx])
						if usedSpelled, vMatch := spelledAcronymCompare(lt, rs, runBuf.String()); usedSpelled {
							if vMatch {
								hadVoicedMatch = true
								break
							}
							hadSpelledConflict = true
						}
					}
				}
			}
			if hadSpelledConflict && !hadVoicedMatch {
				return true
			}
		}
		return false
	}

	if checkDir(diffA, diffB) || checkDir(diffB, diffA) {
		return 0.28
	}
	return 0.0
}

type stopFeature struct {
	cls       byte
	voiced    bool
	preVowel  bool
	preSonor  bool
}

func extractLatStopFeatures(tok string) []stopFeature {
	rs := []rune(tok)
	n := len(rs)
	var out []stopFeature
	for i := 0; i < n; i++ {
		if i+1 == n {
			break // ignore word-final stop (devoicing in Russian loanwords: Ford <-> Форт)
		}
		r := rs[i]
		nextIdx := i + 1
		if r == 'c' && i+1 < n && rs[i+1] == 'h' {
			if i+2 >= n {
				break
			}
			nr := rs[i+2]
			out = append(out, stopFeature{cls: 'K', voiced: false, preVowel: isLatVowel(nr), preSonor: isVoicedInitialContext(nr)})
			i++
			continue
		}
		var cls byte
		var voiced bool
		switch r {
		case 'b':
			cls, voiced = 'P', true
		case 'p':
			if rs[nextIdx] == 'h' {
				i++
				continue
			}
			cls, voiced = 'P', false
		case 'd':
			cls, voiced = 'T', true
		case 't':
			cls, voiced = 'T', false
		case 'g':
			if isFrontVowel(rs[nextIdx]) {
				continue
			}
			cls, voiced = 'K', true
		case 'k', 'q':
			cls, voiced = 'K', false
		case 'c':
			if isFrontVowel(rs[nextIdx]) {
				continue
			}
			cls, voiced = 'K', false
		default:
			continue
		}
		if len(out) > 0 && out[len(out)-1].cls == cls && rs[i-1] == r {
			continue // skip geminate second char
		}
		nr := rs[nextIdx]
		out = append(out, stopFeature{cls: cls, voiced: voiced, preVowel: isLatVowel(nr), preSonor: isVoicedInitialContext(nr)})
	}
	return out
}

func extractCyrStopFeatures(tok string) []stopFeature {
	rs := []rune(tok)
	n := len(rs)
	var out []stopFeature
	for i := 0; i < n; i++ {
		if i+1 == n {
			break
		}
		r := rs[i]
		var cls byte
		var voiced bool
		switch r {
		case 'б':
			cls, voiced = 'P', true
		case 'п':
			cls, voiced = 'P', false
		case 'д':
			if rs[i+1] == 'ж' || rs[i+1] == 'з' || rs[i+1] == 'ц' {
				i++
				continue
			}
			cls, voiced = 'T', true
		case 'т':
			if rs[i+1] == 'ч' {
				i++
				continue
			}
			cls, voiced = 'T', false
		case 'г':
			cls, voiced = 'K', true
		case 'к':
			cls, voiced = 'K', false
		default:
			continue
		}
		if len(out) > 0 && out[len(out)-1].cls == cls && rs[i-1] == r {
			continue
		}
		nr := rs[i+1]
		out = append(out, stopFeature{cls: cls, voiced: voiced, preVowel: isCyrVowel(nr), preSonor: isVoicedInitialContext(nr)})
	}
	return out
}

func stopPlaceVoicing(r rune, isLat bool) (byte, bool, bool) {
	if isLat {
		switch r {
		case 'b':
			return 'P', true, true
		case 'p':
			return 'P', false, true
		case 'd':
			return 'T', true, true
		case 't':
			return 'T', false, true
		case 'g':
			return 'K', true, true
		case 'k', 'c', 'q':
			return 'K', false, true
		}
		return 0, false, false
	}
	switch r {
	case 'б':
		return 'P', true, true
	case 'п':
		return 'P', false, true
	case 'д':
		return 'T', true, true
	case 'т':
		return 'T', false, true
	case 'г':
		return 'K', true, true
	case 'к':
		return 'K', false, true
	}
	return 0, false, false
}

// hasNonFinalOppositeVoicingStopPair reports whether tok contains an adjacent non-final pair of
// same-place hard stops with opposite voicing (e.g. Cyrillic "кг"/"гк"/"пб"/"тд" in "КГЭУ", "КГБ",
// or Latin "kg"/"gk"/"pb"/"td" in "KGEU", "KGB") while excluding word-final clusters like "-dt".
func hasNonFinalOppositeVoicingStopPair(tok string, isLat bool) bool {
	rs := []rune(tok)
	for i := 0; i+2 < len(rs); i++ {
		c1, v1, ok1 := stopPlaceVoicing(rs[i], isLat)
		if !ok1 {
			continue
		}
		c2, v2, ok2 := stopPlaceVoicing(rs[i+1], isLat)
		if ok2 && c1 == c2 && v1 != v2 {
			return true
		}
	}
	return false
}

// shortCrossStopVoicingConflict catches non-final hard-stop voicing reversals on very short
// single-word EN<->RU pairs (<= 5 runes, e.g. "ECHL" vs "ИГИЛ" ch!=г, "CBOS" vs "КПСС" b!=п,
// "КГЭУ" кг vs "Kaiyi" k), while allowing final devoicing ("Ford" <-> "Форт") and spelled Latin acronyms.
func shortCrossStopVoicingConflict(pa, pb Prepared) bool {
	if max(pa.RuneLen, pb.RuneLen) > 5 {
		return false
	}
	var lat, cyr string
	if pa.HasLat && !pa.HasCyr && pb.HasCyr && !pb.HasLat {
		lat, cyr = pa.Norm, pb.Norm
	} else if pb.HasLat && !pb.HasCyr && pa.HasCyr && !pa.HasLat {
		lat, cyr = pb.Norm, pa.Norm
	} else {
		return false
	}
	if rs, ok := isShortLatinAcronymToken(lat); ok {
		if used, _ := spelledAcronymCompare(lat, rs, cyr); used {
			return false
		}
	}
	if hasNonFinalOppositeVoicingStopPair(lat, true) != hasNonFinalOppositeVoicingStopPair(cyr, false) {
		return true
	}
	ls := extractLatStopFeatures(lat)
	cs := extractCyrStopFeatures(cyr)
	if len(ls) == 0 || len(ls) != len(cs) {
		return false
	}
	for i := range ls {
		if ls[i].cls != cs[i].cls {
			return false
		}
	}
	for i := range ls {
		if ls[i].voiced == cs[i].voiced {
			continue
		}
		// Voiced Latin stop directly before vowel disagrees with voiceless Cyrillic stop ("CBOS" vs "КПСС"),
		// or voiceless Latin stop/ch before vowel/sonorant disagrees with voiced Cyrillic stop before vowel/sonorant ("ECHL" vs "ИГИЛ").
		if (ls[i].voiced && ls[i].preVowel && !cs[i].voiced) ||
			(!ls[i].voiced && ls[i].preSonor && cs[i].voiced && cs[i].preSonor) {
			return true
		}
	}
	return false
}

// preparedCrossShortEntityPenalty guards single-word EN<->RU pairs against false phonetic
// collapses caused by:
//  1. conflicting initial obstruent voicing before a vowel/sonorant ("Дайсон" vs "Tyson",
//     "FEELZ" vs "Велес" while keeping German "Volkswagen" <-> "Фольксваген"),
//  2. missing/added or incompatible word-initial phoneme ("Smartavia" vs "Мордовия",
//     "ChatGPT" vs "ОДКБ", "NOAA" vs "ЯНАО", "Lada" vs "НАТО"),
//  3. extreme length disparity on tiny tokens ("ICEYE" vs "Из.ru", preserving "LG" <-> "элджи"),
//  4. non-final hard-stop voicing reversals on very short words ("ECHL" vs "ИГИЛ", "CBOS" vs "КПСС"),
//  5. differing consonant skeletons across short (<= 5), medium (6..8, e.g. "BluRadio" vs "Бурятия",
//     "Antara" vs "Анталья", "Levita" vs "Ливия", "Parade" vs "Париж", "Tefal" vs "Тайвань",
//     "Stampa" vs "Стамбул", "SOUTHCOM" vs "Следком", "BBCNews" vs "ПГНИУ"), and long (>= 9,
//     e.g. "crossover" vs "кроссовки", "progoroduhta" vs "прокуратура") cross-script words.
func preparedCrossShortEntityPenalty(pa, pb Prepared) float64 {
	if !pa.SingleWord || !pb.SingleWord {
		return 0.0
	}
	pen := 0.0
	minL := min(pa.RuneLen, pb.RuneLen)
	maxL := max(pa.RuneLen, pb.RuneLen)
	if maxL <= 7 {
		ca, va, oka := initialObstruentClass(pa.FirstRune)
		cb, vb, okb := initialObstruentClass(pb.FirstRune)
		if oka && okb && ca == cb && va != vb {
			aVoiced := isVoicedInitialContext(pa.SecondRune) || (pa.HasLat && !pa.HasCyr && isLatinAcronym([]rune(pa.Norm)))
			bVoiced := isVoicedInitialContext(pb.SecondRune) || (pb.HasLat && !pb.HasCyr && isLatinAcronym([]rune(pb.Norm)))
			if aVoiced && bVoiced {
				pen = math.Max(pen, 0.25)
			}
		}
		// Guard f <-> в and w <-> ф before vowels/sonorants ("FEELZ" != "Велес") and w <-> ф
		// against pure-consonant Cyrillic acronyms ("WABC" != "ФПК") without penalizing
		// German initial v -> ф ("Volkswagen" <-> "Фольксваген", "Vogel" <-> "Фогель").
		fVsV := (pa.FirstRune == 'f' && pb.FirstRune == 'в') || (pb.FirstRune == 'f' && pa.FirstRune == 'в')
		wVsF := (pa.FirstRune == 'w' && pb.FirstRune == 'ф') || (pb.FirstRune == 'w' && pa.FirstRune == 'ф')
		if fVsV && isVoicedInitialContext(pa.SecondRune) && isVoicedInitialContext(pb.SecondRune) {
			pen = math.Max(pen, 0.25)
		} else if wVsF &&
			(isVoicedInitialContext(pa.SecondRune) || isPureConsonantToken(pa.Norm)) &&
			(isVoicedInitialContext(pb.SecondRune) || isPureConsonantToken(pb.Norm)) {
			pen = math.Max(pen, 0.25)
		}
		if maxL <= 5 {
			// Guard short spelled Latin g/j acronyms ("gt" -> CITI) against colliding with
			// Cyrillic words starting with plain с/з ("сити" -> SITI).
			gVsS := ((pa.FirstRune == 'g' || pa.FirstRune == 'j') && (pb.FirstRune == 'с' || pb.FirstRune == 'з')) ||
				((pb.FirstRune == 'g' || pb.FirstRune == 'j') && (pa.FirstRune == 'с' || pa.FirstRune == 'з'))
			if gVsS {
				pen = math.Max(pen, 0.22)
			}
			// Guard extreme length mismatch on very short non-acronym words ("ICEYE" vs "из"),
			// preserving spelled acronyms ("LG" <-> "элджи", "DJ" <-> "диджей").
			if minL <= 2 && maxL >= 5 {
				shortTok := pa.Norm
				if pb.RuneLen < pa.RuneLen {
					shortTok = pb.Norm
				}
				if _, isAcro := isShortLatinAcronymToken(shortTok); !isAcro {
					pen = math.Max(pen, 0.22)
				}
			}
			if shortCrossStopVoicingConflict(pa, pb) {
				pen = math.Max(pen, 0.22)
			}
			// Guard short Latin words with silent final '-e' (no '-ia/-io/-ie/-y') against Russian
			// '-ия/-ие' nouns when matched only via secondary final-e expansion ("Mere" != "мэрия").
			silentEvsIa := func(lat, cyr string) bool {
				return len(lat) >= 4 && strings.HasSuffix(lat, "e") &&
					!strings.HasSuffix(lat, "ie") && !strings.HasSuffix(lat, "ye") &&
					(strings.HasSuffix(cyr, "ия") || strings.HasSuffix(cyr, "ие"))
			}
			if (pa.HasLat && !pa.HasCyr && pb.HasCyr && !pb.HasLat && silentEvsIa(pa.Norm, pb.Norm)) ||
				(pb.HasLat && !pb.HasCyr && pa.HasCyr && !pa.HasLat && silentEvsIa(pb.Norm, pa.Norm)) {
				pen = math.Max(pen, 0.16)
			}
			// Guard short Latin initial "sh" (voiceless fricative) against Cyrillic initial "дз"
			// (voiced affricate, e.g. "Shein" != "Дзен").
			shVsDz := (strings.HasPrefix(pa.Norm, "sh") && strings.HasPrefix(pb.Norm, "дз")) ||
				(strings.HasPrefix(pb.Norm, "sh") && strings.HasPrefix(pa.Norm, "дз"))
			if shVsDz {
				pen = math.Max(pen, 0.22)
			}
			// Guard short Cyrillic words ending in vowel+"й" ("О'кей") against short Latin words
			// ending in a plain back vowel "-a/-o/-u" ("Okko") when both share only a 1-consonant skeleton.
			cyrYotVsLatVowel := func(cyr, lat string) bool {
				if !(strings.HasSuffix(cyr, "ай") || strings.HasSuffix(cyr, "ей") ||
					strings.HasSuffix(cyr, "ой") || strings.HasSuffix(cyr, "эй")) {
					return false
				}
				if len(lat) < 3 {
					return false
				}
				last := lat[len(lat)-1]
				if last != 'a' && last != 'o' && last != 'u' {
					return false
				}
				return len(stripCrossKeyVowels(pa.CrossKeys[0])) <= 1 && len(stripCrossKeyVowels(pb.CrossKeys[0])) <= 1
			}
			if len(pa.CrossKeys) > 0 && len(pb.CrossKeys) > 0 &&
				((pa.HasCyr && !pa.HasLat && pb.HasLat && !pb.HasCyr && cyrYotVsLatVowel(pa.Norm, pb.Norm)) ||
					(pb.HasCyr && !pb.HasLat && pa.HasLat && !pa.HasCyr && cyrYotVsLatVowel(pb.Norm, pa.Norm))) {
				pen = math.Max(pen, 0.22)
			}
		}
	}
	// Initial Latin 'h' is transcribed in Russian as 'х', 'г', or silent, never voiceless 'к'
	// (e.g. "КРЭТ" != "Hürriyet").
	if (pa.FirstRune == 'к' && pb.FirstRune == 'h') || (pb.FirstRune == 'к' && pa.FirstRune == 'h') {
		pen = math.Max(pen, 0.22)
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
		} else if maxL >= 9 {
			// Guard long vowel-rich single words (e.g. glued domains like "progoroduhta" vs
			// "прокуратура", or "crossover" KRSFR vs "кроссовки" KRSFK) where shared vowels
			// dilute hard consonant mismatches.
			checkedLongCons := false
			bestConsSim := 0.0
			bestMaxCons := 0
			checkedShortLong := false
			bestShortLongSim := 0.0
			bestShortLongMin := 0
			bestShortLongMax := 0
			for _, ka := range pa.CrossKeys {
				if ka == "" || !isASCIIString(ka) {
					continue
				}
				ca := stripCrossKeyVowels(ka)
				for _, kb := range pb.CrossKeys {
					if kb == "" || !isASCIIString(kb) {
						continue
					}
					cb := stripCrossKeyVowels(kb)
					if len(ca) >= 5 && len(cb) >= 5 {
						checkedLongCons = true
						s := weightedASCIIKeySim(ca, cb)
						mc := max(len(ca), len(cb))
						if s > bestConsSim || (s == bestConsSim && mc > bestMaxCons) {
							bestConsSim = s
							bestMaxCons = mc
						}
					} else if len(ca) >= 3 && len(cb) >= 3 {
						checkedShortLong = true
						s := weightedASCIIKeySim(ca, cb)
						mn, mc := min(len(ca), len(cb)), max(len(ca), len(cb))
						if s > bestShortLongSim || (s == bestShortLongSim && (mc > bestShortLongMax || (mc == bestShortLongMax && mn > bestShortLongMin))) {
							bestShortLongSim = s
							bestShortLongMin = mn
							bestShortLongMax = mc
						}
					}
				}
			}
			if checkedLongCons {
				if bestMaxCons >= 6 && bestConsSim < 0.75 {
					pen = math.Max(pen, 0.15)
				} else if bestMaxCons == 5 && bestConsSim < 0.81 {
					pen = math.Max(pen, 0.12)
				} else if bestMaxCons >= 6 && hasCrossLeadingConsPrefixGap(pa.CrossKeys, pb.CrossKeys) {
					// Guard long glued brand prefixes sharing a trailing stem ("Экспресс" KSPRS vs "AliExpress" LKSPRS).
					pen = math.Max(pen, 0.15)
				}
			} else if checkedShortLong && bestShortLongMin == 3 && bestShortLongMax == 4 && bestShortLongSim <= 0.75 {
				// Vowel-rich long words with diverging 3-vs-4 consonant skeleton and different
				// vowel/consonant ending ("valeriya" FLR/-я vs "вильярреал" FLRL/-л).
				la, _ := utf8.DecodeLastRuneInString(pa.Norm)
				lb, _ := utf8.DecodeLastRuneInString(pb.Norm)
				va := isLatVowel(la) || isCyrVowel(la)
				vb := isLatVowel(lb) || isCyrVowel(lb)
				if va != vb {
					pen = math.Max(pen, 0.12)
				}
			}
		}
	}
	return pen
}

// crossMediumConsonantCompress smoothly compresses medium-length (6..8 runes) single-word
// cross-script scores above 0.74 when their consonant skeletons diverge ("BluRadio" PLRT vs
// "Бурятия" PRT, "Esquire" SKFR vs "Искра" SKR, "Antara" NTR vs "Анталья" NTL, "Levita" LFT vs
// "Ливия" LF, "Parade" PRT vs "Париж" PRZ, "Tefal" TFL vs "Тайвань" TFN, "Stampa" STMP vs
// "Стамбул" STMPL, "SOUTHCOM" STKM vs "Следком" SLTKM, "BBCNews" PKNS vs "ПГНИУ" PKN), without
// depressing genuine French silent-ending brand matches ("Peugeot" <-> "пежо", "Renault" <-> "рено")
// or 6+ consonant typos ("Grundfos" <-> "грюнфос").
func crossMediumConsonantCompress(pa, pb Prepared, score float64) float64 {
	if score <= 0.64 || !pa.SingleWord || !pb.SingleWord {
		return score
	}
	maxL := max(pa.RuneLen, pb.RuneLen)
	if maxL < 6 || maxL > 8 || len(pa.CrossKeys) == 0 || len(pb.CrossKeys) == 0 {
		return score
	}
	checked := false
	bestConsSim := 0.0
	bestMaxCons := 0
	for _, ka := range pa.CrossKeys {
		if ka == "" || !isASCIIString(ka) {
			continue
		}
		ca := stripCrossKeyVowels(ka)
		if len(ca) < 2 {
			continue
		}
		for _, kb := range pb.CrossKeys {
			if kb == "" || !isASCIIString(kb) {
				continue
			}
			cb := stripCrossKeyVowels(kb)
			if len(cb) < 2 {
				continue
			}
			checked = true
			s := weightedASCIIKeySim(ca, cb)
			mc := max(len(ca), len(cb))
			if s > bestConsSim || (s == bestConsSim && mc > bestMaxCons) {
				bestConsSim = s
				bestMaxCons = mc
			}
		}
	}
	if !checked {
		return score
	}
	if bestConsSim <= 0.805 && hasAlignedStopVoicingMismatch(pa, pb) {
		return 0.64 + 0.25*(score-0.64)
	}
	if score > 0.74 && bestConsSim < 0.72 {
		return 0.74 + 0.25*(score-0.74)
	}
	return score
}

// hasAlignedStopVoicingMismatch reports whether a cross-script single-word pair shares the
// exact same sequence of non-final hard-stop places of articulation (P/T/K) with at least one
// voicing reversal (e.g. "BluRadio" d!=т "Бурятия", "BBCNews" b!=п/c!=г "ПГНИУ",
// "Stampa" p!=б "Стамбул", "SOUTHCOM" t!=д "Следком").
func hasAlignedStopVoicingMismatch(pa, pb Prepared) bool {
	var lat, cyr string
	if pa.HasLat && !pa.HasCyr && pb.HasCyr && !pb.HasLat {
		lat, cyr = pa.Norm, pb.Norm
	} else if pb.HasLat && !pb.HasCyr && pa.HasCyr && !pa.HasLat {
		lat, cyr = pb.Norm, pa.Norm
	} else {
		return false
	}
	ls := extractLatStopFeatures(lat)
	cs := extractCyrStopFeatures(cyr)
	if len(ls) == 0 || len(ls) != len(cs) {
		return false
	}
	mismatch := false
	for i := range ls {
		if ls[i].cls != cs[i].cls {
			return false
		}
		if ls[i].voiced != cs[i].voiced {
			mismatch = true
		}
	}
	return mismatch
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

func hasAnySingleLetterToken(toks []string) bool {
	for _, t := range toks {
		if utf8.RuneCountInString(t) == 1 {
			r, _ := utf8.DecodeRuneInString(t)
			if unicode.IsLetter(r) {
				return true
			}
		}
	}
	return false
}

// isSingleWordSpecificAddition guards bare 1-word vs 2-word same-script pairs where the
// added token changes entity identity: an institutional noun ("Московский" != "Московский суд"),
// a non-legal 3..4-letter consonant-only Cyrillic acronym ("Московский" != "Московский НПЗ"),
// or a single-letter Cyrillic brand prefix ("Р-школа" != "школа"), while preserving legal forms
// ("ФГБУ"), abbreviations ("г. Москва" <-> "Москва"), articles, and club prefixes ("ФК"/"ХК").
func isSingleWordSpecificAddition(ta, tb []string) bool {
	shorter, longer := ta, tb
	if len(tb) < len(ta) {
		shorter, longer = tb, ta
	}
	if len(shorter) != 1 || len(longer) != 2 {
		return false
	}
	s := shorter[0]
	var extra string
	postposed := false
	switch {
	case longer[0] == s && longer[1] != s:
		extra = longer[1]
		postposed = true
	case longer[1] == s && longer[0] != s:
		extra = longer[0]
	default:
		return false
	}
	if _, fn := residualFunctionWords[extra]; fn || isLegalQualifierToken(extra) {
		return false
	}
	rlen := utf8.RuneCountInString(extra)
	if isPureCyrillicWord(extra) && rlen == 1 && extra != "г" {
		return true
	}
	if !postposed {
		// Preserve preposed prefixes/country designations ("Вфл вольфсбург" <-> "Вольфсбург",
		// "Республика Сингапур" <-> "Сингапур") while blocking postposed entity additions
		// ("Московский" != "Московский суд", "Московский" != "Московский НПЗ").
		return false
	}
	if _, isInst := institutionalRoleTokens[extra]; isInst {
		return true
	}
	if isPureCyrillicWord(extra) && rlen >= 3 && rlen <= 4 && isPureConsonantToken(extra) {
		return true
	}
	return false
}

// hasCrossLeadingConsPrefixGap reports whether every cross-script key pair of two long
// single words has >= 5 consonants each, starts with a different consonant, and the longer
// consonant skeleton strictly ends with the shorter one (e.g. "Экспресс" KSPRS vs
// "AliExpress" LKSPRS).
func hasCrossLeadingConsPrefixGap(ka, kb []string) bool {
	checked := false
	for _, a := range ka {
		if a == "" || !isASCIIString(a) {
			continue
		}
		ca := stripCrossKeyVowels(a)
		if len(ca) < 5 {
			continue
		}
		for _, b := range kb {
			if b == "" || !isASCIIString(b) {
				continue
			}
			cb := stripCrossKeyVowels(b)
			if len(cb) < 5 {
				continue
			}
			checked = true
			shortC, longC := ca, cb
			if len(cb) < len(ca) {
				shortC, longC = cb, ca
			}
			if len(longC) <= len(shortC) || longC[0] == shortC[0] || !strings.HasSuffix(longC, shortC) {
				return false
			}
		}
	}
	return checked
}

const (
	maxPrepPolarityGroups = 8
	maxPrepFuzzyRunes     = 32
	maxDirSideTokens      = 12
)

var territorialPoMarkers = map[string]struct{}{
	"области": {}, "краю": {}, "республике": {}, "округу": {}, "району": {},
	"городу": {}, "г": {}, "москве": {}, "санкт": {}, "петербургу": {},
	"севастополю": {}, "крыму": {}, "татарстану": {}, "башкортостану": {},
	"дагестану": {}, "чечне": {}, "мо": {}, "ло": {}, "хмао": {}, "янао": {},
}

func hasTerritorialPoQualifier(toks []string) (int, bool) {
	for i, t := range toks {
		if t != "по" {
			continue
		}
		end := min(len(toks), i+4)
		for j := i + 1; j < end; j++ {
			if _, ok := territorialPoMarkers[toks[j]]; ok {
				return i, true
			}
		}
	}
	return -1, false
}

var prepNegationVerbs = map[string]struct{}{
	"поставляется": {}, "поставляются": {},
	"входит": {}, "входят": {},
	"идет": {}, "идут": {},
	"комплектуется": {}, "комплектуются": {},
	"прилагается": {}, "прилагаются": {},
	"включен": {}, "включена": {}, "включено": {}, "включены": {},
}

var prepGenericHeadNouns = map[string]struct{}{
	"устройство": {}, "устройства": {}, "устройству": {}, "устройством": {}, "устройстве": {},
	"блок": {}, "блока": {}, "блоку": {}, "блоком": {}, "блоке": {},
	"элемент": {}, "элемента": {}, "элементу": {}, "элементом": {}, "элементе": {},
	"модуль": {}, "модуля": {}, "модулю": {}, "модулем": {}, "модуле": {},
	"система": {}, "системы": {}, "системе": {}, "систему": {}, "системой": {},
	"комплект": {}, "комплекта": {}, "комплекту": {}, "комплектом": {}, "комплекте": {},
}

type prepComponent struct {
	w1 string
	w2 string
}

func isValidPrepWord(w string) bool {
	if w == "" || w == "не" || w == "нет" || isPureQuantityNumber(w) {
		return false
	}
	if _, fn := residualFunctionWords[w]; fn {
		return false
	}
	return utf8.RuneCountInString(w) >= 2
}

func canJoinPrepPair(w1, w2 string) bool {
	if w2 == "" || w2 == "не" || w2 == "нет" {
		return false
	}
	if _, fn := residualFunctionWords[w2]; fn {
		return false
	}
	if isPureCyrillicWord(w1) && isPureCyrillicWord(w2) && utf8.RuneCountInString(w2) >= 2 {
		return true
	}
	if HasLatin(w1) && (HasLatin(w2) || isPureQuantityNumber(w2) || tokenHasDigit(w2)) {
		return true
	}
	return false
}

func appendPrepComponent(dst []prepComponent, c prepComponent) []prepComponent {
	if len(dst) >= maxPrepPolarityGroups {
		return dst
	}
	for _, ex := range dst {
		if ex == c {
			return dst
		}
	}
	return append(dst, c)
}

func isUnitWithSameDimInSlice(toks []string, targetUnit string) bool {
	if targetUnit == "" {
		return false
	}
	targetCanon, ok := canonicalMeasurementUnits[targetUnit]
	if !ok {
		return false
	}
	for k := 0; k < len(toks); k++ {
		if !tokenHasDigit(toks[k]) {
			continue
		}
		cur := toks[k]
		if k+1 < len(toks) && isPureQuantityNumber(cur) && tokenHasDigit(toks[k+1]) {
			k++
			cur = toks[k]
		}
		u := strings.TrimLeft(cur, "0123456789./")
		if !isPureQuantityNumber(cur[:len(cur)-len(u)]) {
			continue
		}
		if u == "" && k+1 < len(toks) {
			u = toks[k+1]
		}
		if c, ok := canonicalMeasurementUnits[u]; ok && c == targetCanon {
			return true
		}
	}
	return false
}

func isQuantityAfterNa(toks []string, fromIdx, naIdx int) bool {
	if naIdx < 0 || naIdx >= len(toks)-1 || toks[naIdx] != "на" {
		return false
	}
	i := naIdx + 1
	if !tokenHasDigit(toks[i]) {
		return false
	}
	// Normalizer splits decimal comma: "2,5 Ач" -> "2", "5", "ач".
	if i+1 < len(toks) && isPureQuantityNumber(toks[i]) && tokenHasDigit(toks[i+1]) {
		i++
	}
	t := toks[i]
	u := strings.TrimLeft(t, "0123456789./")
	if !isPureQuantityNumber(t[:len(t)-len(u)]) {
		return false
	}
	// Preserve fused telecom standards like 4G / 5G.
	if u == "g" {
		return false
	}
	if u == "" {
		if i+1 == len(toks) {
			return true
		}
		u = toks[i+1]
	}
	// Same measurement unit on both sides ("с 3.5 мм на 6.3 мм", "с 220V на 12V")
	// denotes a real directional adapter rather than a trailing battery/power spec.
	if fromIdx >= 0 && fromIdx+1 < naIdx && isUnitWithSameDimInSlice(toks[fromIdx+1:naIdx], u) {
		return false
	}
	if isUnitToken(u) {
		return true
	}
	switch u {
	case "ач", "ah", "втч", "wh", "квтч", "kwh",
		"ч", "час", "часа", "часов",
		"мес", "месяц", "месяца", "месяцев",
		"год", "года", "лет",
		"шт", "штука", "штуки", "штук",
		"чел", "человек", "человека",
		"место", "места", "мест",
		"персону", "персоны", "персон",
		"литр", "литра", "литров":
		return true
	}
	return false
}

func hasLeadingMeasureUnitDim(toks []string, targetCanon string) bool {
	if len(toks) == 0 || !tokenHasDigit(toks[0]) {
		return false
	}
	i := 0
	if len(toks) > 1 && isPureQuantityNumber(toks[0]) && tokenHasDigit(toks[1]) {
		i = 1
	}
	t := toks[i]
	u := strings.TrimLeft(t, "0123456789./")
	if !isPureQuantityNumber(t[:len(t)-len(u)]) {
		return false
	}
	if u == "" {
		if i+1 >= len(toks) {
			return false
		}
		u = toks[i+1]
	}
	c, ok := canonicalMeasurementUnits[u]
	return ok && c == targetCanon
}

func dirTarget(t []string, i int) int {
	if i < 0 || i >= len(t)-3 {
		return -1
	}
	s := t[i] == "с" || t[i] == "со"
	if !s && t[i] != "из" && t[i] != "от" {
		return -1
	}
	if i > 0 && t[i] == "с" {
		p := t[i-1]
		if _, ok := seriesPrecedingMarkers[p]; ok || p == "витамин" || p == "категория" {
			return -1
		}
	}
	sawVoltUnit := false
	for j := i + 1; j <= i+4 && j+1 < len(t); j++ {
		w := t[j]
		// Allow Cyrillic connector letter ("USB-С" / "Тип С") and voltage unit ("220 В") before "на".
		if w == "с" || (s && w == "в") {
			if _, ok := seriesPrecedingMarkers[t[j-1]]; ok || t[j-1] == "usb" || t[j-1] == "type" || t[j-1] == "тип" {
				continue
			}
			if s && w == "в" && isPureQuantityNumber(t[j-1]) {
				sawVoltUnit = true
				continue
			}
		}
		switch w {
		case "на":
			if sawVoltUnit {
				if s && j > i+1 && hasLeadingMeasureUnitDim(t[j+1:], "v") {
					return j
				}
				return -1
			}
			if s && j > i+1 && !isQuantityAfterNa(t, i, j) {
				return j
			}
			return -1
		case "в", "до", "к":
			if !s && j > i+1 {
				return j
			}
			return -1
		case "с", "со", "без", "из", "от":
			return -1
		}
	}
	return -1
}

func isDirectionalFromS(toks []string, i int) bool {
	return dirTarget(toks, i) >= 0 && (toks[i] == "с" || toks[i] == "со")
}

func extractProductPrepPolarity(toks []string) (neg, pos []prepComponent) {
	n := len(toks)
	for i := 0; i < n; i++ {
		t := toks[i]
		if t == "без" && i+1 < n {
			j := i + 1
			for j < n && len(neg) < maxPrepPolarityGroups {
				if isPureQuantityNumber(toks[j]) {
					j++
					continue
				}
				w1 := toks[j]
				if !isValidPrepWord(w1) {
					break
				}
				comp := prepComponent{w1: w1}
				j++
				if j < n && canJoinPrepPair(w1, toks[j]) {
					comp.w2 = toks[j]
					j++
				}
				neg = appendPrepComponent(neg, comp)
				if j < n && toks[j] == "и" {
					j++
					continue
				}
				break
			}
		} else if (t == "с" || t == "со") && i+1 < n {
			if t == "с" && i > 0 {
				if _, marker := seriesPrecedingMarkers[toks[i-1]]; marker {
					continue
				}
				if toks[i-1] == "витамин" || toks[i-1] == "категория" {
					continue
				}
			}
			if isDirectionalFromS(toks, i) {
				continue
			}
			j := i + 1
			var group []prepComponent
			for j < n && len(group) < maxPrepPolarityGroups {
				if isPureQuantityNumber(toks[j]) {
					j++
					continue
				}
				w1 := toks[j]
				if !isValidPrepWord(w1) {
					break
				}
				comp := prepComponent{w1: w1}
				j++
				if j < n && canJoinPrepPair(w1, toks[j]) {
					comp.w2 = toks[j]
					j++
				}
				group = append(group, comp)
				if j < n && toks[j] == "и" {
					j++
					continue
				}
				break
			}
			if len(group) == 0 {
				continue
			}
			if j < n && (toks[j] == "не" || toks[j] == "нет") {
				if toks[j] == "не" && j+1 < n {
					if _, negVerb := prepNegationVerbs[toks[j+1]]; negVerb {
						for _, c := range group {
							neg = appendPrepComponent(neg, c)
						}
					}
				}
				continue
			}
			for _, c := range group {
				pos = appendPrepComponent(pos, c)
			}
		} else if t == "не" && i > 0 && i+1 < n {
			if _, negVerb := prepNegationVerbs[toks[i+1]]; !negVerb {
				continue
			}
			prev := toks[i-1]
			if !isValidPrepWord(prev) {
				continue
			}
			if i >= 2 && (toks[i-2] == "с" || toks[i-2] == "со" || toks[i-2] == "без") {
				continue
			}
			if i >= 2 && isValidPrepWord(toks[i-2]) && isPureCyrillicWord(toks[i-2]) && isPureCyrillicWord(prev) {
				if _, genHead := prepGenericHeadNouns[prev]; genHead {
					if i < 3 || (toks[i-3] != "с" && toks[i-3] != "со" && toks[i-3] != "без") {
						neg = appendPrepComponent(neg, prepComponent{w1: toks[i-2], w2: prev})
						continue
					}
				}
			}
			neg = appendPrepComponent(neg, prepComponent{w1: prev})
		}
	}
	return neg, pos
}

func prepPolarityTokenMatch(a, b string) bool {
	if a == b {
		return true
	}
	if !isPureCyrillicWord(a) || !isPureCyrillicWord(b) {
		return false
	}
	if len(a) > maxPrepFuzzyRunes*4 || len(b) > maxPrepFuzzyRunes*4 {
		return false
	}
	ra, rb := []rune(a), []rune(b)
	if len(ra) > maxPrepFuzzyRunes || len(rb) > maxPrepFuzzyRunes {
		return false
	}
	minL := min(len(ra), len(rb))
	if minL < 4 {
		return false
	}
	pref := 0
	for pref < minL && ra[pref] == rb[pref] {
		pref++
	}
	needPref := 4
	if minL == 4 {
		needPref = 3
	}
	if pref < needPref {
		return false
	}
	if pref >= 5 && len(ra)-pref <= 3 && len(rb)-pref <= 3 {
		return true
	}
	return DamerauSimilarity(a, b) >= 0.66
}

func prepComponentMatch(a, b prepComponent) bool {
	if a.w2 == "" && b.w2 == "" {
		return prepPolarityTokenMatch(a.w1, b.w1)
	}
	if a.w2 != "" && b.w2 != "" {
		return prepPolarityTokenMatch(a.w1, b.w1) && prepPolarityTokenMatch(a.w2, b.w2)
	}
	single, pair := a, b
	if a.w2 != "" {
		single, pair = b, a
	}
	if prepPolarityTokenMatch(single.w1, pair.w2) {
		return true
	}
	if prepPolarityTokenMatch(single.w1, pair.w1) {
		if _, genHead := prepGenericHeadNouns[pair.w2]; genHead || HasLatin(pair.w1) {
			return true
		}
	}
	return false
}

func hasPrepComponentMatch(list []prepComponent, target prepComponent) bool {
	for _, item := range list {
		if prepComponentMatch(item, target) {
			return true
		}
	}
	return false
}

func hasPrepPolarityCue(toks []string) bool {
	for _, t := range toks {
		if t == "без" || t == "не" {
			return true
		}
	}
	return false
}

// hasProductPrepPolarityConflict detects direct bidirectional Russian prepositional polarity
// oppositions in product mode ("без АКБ и ЗУ" vs "с АКБ и ЗУ", "без зарядного, с аккумулятором"
// vs "с зарядным, без аккумулятора", "ноутбук с Windows 11" vs "ноутбук без Windows 11",
// "с аккумулятором" vs "с аккумулятором не поставляется"), while canceling matched same-polarity
// phrases first (so reordered identical specs never self-conflict) and leaving underspecified
// ("unknown") pairs unpenalized.
func hasProductPrepPolarityConflict(pa, pb Prepared) bool {
	ta, tb := preparedTokens(pa), preparedTokens(pb)
	if len(ta) < 2 || len(tb) < 2 {
		return false
	}
	if !hasPrepPolarityCue(ta) && !hasPrepPolarityCue(tb) {
		return false
	}
	negA, posA := extractProductPrepPolarity(ta)
	negB, posB := extractProductPrepPolarity(tb)
	if (len(negA) == 0 && len(negB) == 0) || (len(posA) == 0 && len(posB) == 0) {
		return false
	}
	var remNegA, remNegB, remPosA, remPosB []prepComponent
	for _, x := range negA {
		if !hasPrepComponentMatch(negB, x) {
			remNegA = append(remNegA, x)
		}
	}
	for _, x := range negB {
		if !hasPrepComponentMatch(negA, x) {
			remNegB = append(remNegB, x)
		}
	}
	for _, x := range posA {
		if !hasPrepComponentMatch(posB, x) {
			remPosA = append(remPosA, x)
		}
	}
	for _, x := range posB {
		if !hasPrepComponentMatch(posA, x) {
			remPosB = append(remPosB, x)
		}
	}
	for _, x := range remNegA {
		if hasPrepComponentMatch(remPosB, x) {
			return true
		}
	}
	for _, x := range remNegB {
		if hasPrepComponentMatch(remPosA, x) {
			return true
		}
	}
	return false
}

type dirPivotSpec struct {
	valid bool
	left  []string
	right []string
}

func hasBidirectionalOrAmbiguousArrow(raw string) bool {
	return strings.Contains(raw, "↔") ||
		strings.Contains(raw, "⇔") ||
		strings.Contains(raw, "<->") ||
		strings.Contains(raw, "<=>") ||
		strings.Contains(raw, "⇄") ||
		strings.Contains(raw, "⇆")
}

func hasAnyDirectionalArrow(raw string) bool {
	return strings.Contains(raw, "->") ||
		strings.Contains(raw, "<-") ||
		strings.Contains(raw, "→") ||
		strings.Contains(raw, "←") ||
		strings.Contains(raw, "⟶") ||
		strings.Contains(raw, "⟵") ||
		strings.Contains(raw, "⇒") ||
		strings.Contains(raw, "⇐")
}

func findSingleArrowPivot(raw string) (pos, width int, reversed, ok bool) {
	if hasBidirectionalOrAmbiguousArrow(raw) {
		return 0, 0, false, false
	}
	found := false
	for i := 0; i < len(raw); {
		matchW, matchRev := 0, false
		switch {
		case strings.HasPrefix(raw[i:], "→"):
			matchW, matchRev = len("→"), false
		case strings.HasPrefix(raw[i:], "⟶"):
			matchW, matchRev = len("⟶"), false
		case strings.HasPrefix(raw[i:], "⇒"):
			matchW, matchRev = len("⇒"), false
		case strings.HasPrefix(raw[i:], "←"):
			matchW, matchRev = len("←"), true
		case strings.HasPrefix(raw[i:], "⟵"):
			matchW, matchRev = len("⟵"), true
		case strings.HasPrefix(raw[i:], "⇐"):
			matchW, matchRev = len("⇐"), true
		case i+1 < len(raw) && raw[i] == '-' && raw[i+1] == '>' && (i == 0 || raw[i-1] != '<'):
			matchW, matchRev = 2, false
		case i+1 < len(raw) && raw[i] == '<' && raw[i+1] == '-' && (i+2 >= len(raw) || raw[i+2] != '>'):
			matchW, matchRev = 2, true
		}
		if matchW > 0 {
			if found {
				return 0, 0, false, false
			}
			pos, width, reversed, found = i, matchW, matchRev, true
			i += matchW
			continue
		}
		i++
	}
	return pos, width, reversed, found
}

func canonSingleDirMod(s string) (string, bool) {
	if len(s) == 1 && s[0] >= 'a' && s[0] <= 'z' {
		return s, true
	}
	switch s {
	case "а":
		return "a", true
	case "в":
		return "b", true
	case "с":
		return "c", true
	}
	return "", false
}

// compactDirSideTokens parses connector designations by a closed grammar
// ("USB-C"/"USB-С"/"USB Type C"/"USB Тип С" -> "usb_c", "Type-C"/"Тип С" -> "type_c")
// without ever absorbing an arbitrary preceding noun ("кабель Type C" -> "кабель", "type_c"),
// respects direct hyphen joins ("USB-С черный" vs "usb с кабелем"), and bounds the side length
// to keep cross-overlap strictly O(1).
func compactDirSideTokens(toks []string, hyphenBefore []bool, keepTail bool) []string {
	if len(toks) == 0 {
		return nil
	}
	hasHyph := len(hyphenBefore) == len(toks)
	if keepTail && len(toks) > 3*maxDirSideTokens {
		shift := len(toks) - 3*maxDirSideTokens
		toks = toks[shift:]
		if hasHyph {
			hyphenBefore = hyphenBefore[shift:]
		}
	}
	out := make([]string, 0, min(len(toks), maxDirSideTokens))
	for i := 0; i < len(toks); i++ {
		if !keepTail && len(out) == maxDirSideTokens {
			break
		}
		base, j := toks[i], i+1
		switch base {
		case "usb", "юсб":
			base = "usb"
			if j < len(toks) && (toks[j] == "type" || toks[j] == "тип" || toks[j] == "типа") {
				j++
			}
		case "type", "тип", "типа":
			base = "type"
		default:
			out = append(out, toks[i])
			continue
		}
		if j < len(toks) {
			if m, ok := canonSingleDirMod(toks[j]); ok && (m == "a" || m == "b" || m == "c") {
				// Avoid swallowing a bare Russian preposition ("usb с кабелем", "тип в корпусе"),
				// while preserving explicit hyphenated connectors ("USB-С черный", "Type-С длина 1 м").
				isCyrPrep := toks[j] == "с" || toks[j] == "в"
				directHyphen := hasHyph && hyphenBefore[j]
				if isCyrPrep && !directHyphen && j+1 < len(toks) && isPureCyrillicWord(toks[j+1]) {
					if _, fn := residualFunctionWords[toks[j+1]]; !fn {
						out = append(out, toks[i])
						continue
					}
				}
				out = append(out, base+"_"+m)
				i = j
				continue
			}
		}
		out = append(out, toks[i])
	}
	if len(out) <= maxDirSideTokens {
		return out
	}
	if keepTail {
		return out[len(out)-maxDirSideTokens:]
	}
	return out[:maxDirSideTokens]
}

func makeDirPivot(a []string, ah []bool, b []string, bh []bool, rev bool) dirPivotSpec {
	if len(a) == 0 || len(b) == 0 {
		return dirPivotSpec{}
	}
	left := compactDirSideTokens(a, ah, true)
	right := compactDirSideTokens(b, bh, false)
	if len(left) == 0 || len(right) == 0 {
		return dirPivotSpec{}
	}
	// Canonicalize standalone "type_a/b/c" to "usb_a/b/c" strictly within directional comparison.
	for _, side := range [][]string{left, right} {
		for i, t := range side {
			if m, ok := strings.CutPrefix(t, "type_"); ok {
				side[i] = "usb_" + m
			}
		}
	}
	if rev {
		left, right = right, left
	}
	return dirPivotSpec{valid: true, left: left, right: right}
}

func extractDirPivot(raw string, toks []string, normOpts NormalizeOptions) dirPivotSpec {
	if raw != "" {
		if hasBidirectionalOrAmbiguousArrow(raw) {
			return dirPivotSpec{}
		}
		if hasAnyDirectionalArrow(raw) {
			pos, width, reversed, ok := findSingleArrowPivot(raw)
			if !ok {
				return dirPivotSpec{}
			}
			lt, lh := tokenizeAndCompactModelCodesWithHyphen(raw[:pos], normOpts)
			rt, rh := tokenizeAndCompactModelCodesWithHyphen(raw[pos+width:], normOpts)
			return makeDirPivot(lt, lh, rt, rh, reversed)
		}
	}
	for i := range toks {
		if j := dirTarget(toks, i); j >= 0 {
			var lh, rh []bool
			if raw != "" {
				fullT, fullH := tokenizeAndCompactModelCodesWithHyphen(raw, normOpts)
				if len(fullT) == len(toks) && len(fullH) == len(toks) {
					lh = fullH[i+1 : j]
					rh = fullH[j+1:]
				}
			}
			return makeDirPivot(toks[i+1:j], lh, toks[j+1:], rh, false)
		}
	}
	return dirPivotSpec{}
}

func preparedDirPivot(p Prepared, normOpts NormalizeOptions) dirPivotSpec {
	if p.dirParsed && p.prepOpts.Normalize == normOpts {
		return p.dirPivot
	}
	return extractDirPivot(p.Raw, preparedTokens(p), normOpts)
}

func containsDirToken(toks []string, target string) bool {
	for _, x := range toks {
		if prepPolarityTokenMatch(x, target) {
			return true
		}
	}
	return false
}

func hasSubstantiveCrossOverlap(sideA, sameSideB, oppSideB, oppSideA []string) bool {
	for _, t := range sideA {
		if _, fn := residualFunctionWords[t]; fn {
			continue
		}
		if containsDirToken(sameSideB, t) || containsDirToken(oppSideA, t) {
			continue
		}
		if containsDirToken(oppSideB, t) {
			return true
		}
	}
	return false
}

func directionInversionOneWay(a, b dirPivotSpec) bool {
	return hasSubstantiveCrossOverlap(a.left, b.left, b.right, a.right) &&
		hasSubstantiveCrossOverlap(a.right, b.right, b.left, a.left)
}

// hasProductDirectionInversion detects opposite unidirectional pivots across two product titles
// symmetrically ("DisplayPort → HDMI" vs "HDMI → DisplayPort", "USB-C → USB-A" vs "USB-A → USB-C",
// "HDMI → VGA" vs "HDMI ← VGA", "с DisplayPort на HDMI" vs "с HDMI на DisplayPort") while
// preserving equivalent forms ("DisplayPort → HDMI" <-> "с DisplayPort на HDMI"), bidirectional
// markers ("↔"), multi-output hubs ("USB-C → HDMI + VGA" <-> "USB-C → VGA + HDMI"), and
// underspecified titles without a directional marker ("переходник DisplayPort HDMI").
func hasProductDirectionInversion(pa, pb Prepared, normOpts NormalizeOptions) bool {
	da := preparedDirPivot(pa, normOpts)
	if !da.valid {
		return false
	}
	db := preparedDirPivot(pb, normOpts)
	if !db.valid {
		return false
	}
	return directionInversionOneWay(da, db) || directionInversionOneWay(db, da)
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
