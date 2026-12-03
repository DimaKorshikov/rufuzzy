package rufuzzy

import (
	"math"
	"strings"
	"sync"
	"testing"
)

func TestNormalizeAndLegalSuffixes(t *testing.T) {
	ent := EntityNormalizeOptions()
	cases := []struct {
		in   string
		want string
	}{
		{"ООО «ТехноМир»", "техномир"},
		{"Техномир ГК", "техномир"},
		{"ПАО «Сбербанк России»", "сбербанк россии"},
		{"Apple Inc.", "apple"},
		{"iPhone SE", "iphone se"},
		{"Samsung Electronics Co., Ltd.", "samsung electronics"},
		{"Robert Bosch GmbH", "robert bosch"},
		{"ООО «ВсеИнструменты.ру»", "всеинструменты"},
		{"ООО «МВМ» М.Видео", "мвм мвидео"},
		{"L'Oréal", "loreal"},
		{"De'Longhi", "delonghi"},
		{"Kärcher", "karcher"},
		{"ООО", "ооо"}, // sole legal suffix must not empty the string
	}
	for _, tc := range cases {
		got := NormalizeEntity(tc.in, ent)
		if got != tc.want {
			t.Errorf("NormalizeEntity(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}

	// Homoglyph repair + GOST Roman sub-index protection
	if got := Normalize("Кабель 5cм intеl рrо"); got != "кабель 5см intel pro" {
		t.Errorf("homoglyph repair failed: got %q", got)
	}
	if got := NormalizeEntity("Категория IIа и Iб", DefaultNormalizeOptions()); got != "категория IIа и Iб" {
		t.Errorf("GOST Roman subindex was corrupted: got %q", got)
	}
}

func TestExtractNumericTokens(t *testing.T) {
	got := ExtractNumericTokens("Шина 205/55 R16 USB 2.0 Керхер К5")
	want := []string{"205/55", "r16", "2.0", "k5"}
	if len(got) != len(want) {
		t.Fatalf("ExtractNumericTokens = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("token[%d] = %q, want %q", i, got[i], want[i])
		}
	}
}

func TestRuMetaphone(t *testing.T) {
	samePairs := [][2]string{
		{"молоко", "малако"},
		{"дуб", "дуп"},
		{"макита", "макида"},
		{"алюминий", "аллюминий"},
		{"сбербанк", "збербанк"},
		{"газпром", "гаспром"},
		{"лукойл", "лукоил"},
		{"детский мир", "децкий мир"},
		{"камаз", "камас"},
		{"автоваз", "афтавас"},
		{"водопровод", "вадаправот"},
		{"подшипник", "пачипник"},
		{"пятёрочка", "питерочка"},
	}
	for _, p := range samePairs {
		ka := RuMetaphone(p[0])
		kb := RuMetaphone(p[1])
		if ka == "" || ka != kb {
			t.Errorf("RuMetaphone(%q)=%q != RuMetaphone(%q)=%q", p[0], ka, p[1], kb)
		}
	}
}

func TestCrossScriptInboxAndBrands(t *testing.T) {
	opts := DefaultMatchOptions()
	pos := [][2]string{
		{"сяоми", "Xiaomi"},
		{"ксяоми", "Xiaomi"},
		{"шаоми", "Xiaomi"},
		{"грундфос", "Grundfos"},
		{"грюндфос", "Grundfos"},
		{"керхер", "Kärcher"},
		{"бош", "Bosch"},
		{"хёндай", "Hyundai"},
		{"ив роше", "Yves Rocher"},
		{"леруа мерлен", "Leroy Merlin"},
		{"пежо", "Peugeot"},
		{"рено", "Renault"},
		{"шанель", "Chanel"},
		{"филипс", "Philips"},
		{"шварцкопф", "Schwarzkopf"},
		{"книпекс", "Knipex"},
		{"фольксваген", "Volkswagen"},
	}
	for _, p := range pos {
		res := Score(p[0], p[1], opts)
		if res.Score < 0.72 {
			t.Errorf("Score(%q, %q) = %.3f (cross=%.3f, keysA=%v, keysB=%v), want >= 0.72",
				p[0], p[1], res.Score, res.Breakdown.CrossScript, CrossScriptKeys(p[0]), CrossScriptKeys(p[1]))
		}
	}

	negs := [][2]string{
		{"омск", "томск"},
		{"Bosch", "Boss"},
		{"Miele", "Milka"},
		{"iPhone SE", "iPhone"},
		{"iPhone 14", "iPhone 15"},
		{"iPhone 15 Pro", "iPhone 15 Pro Max"},
		{"RTX 4060", "RTX 4070"},
		{"RTX 4060", "RTX 4060 Ti"},
		{"205/55 R16", "205/65 R16"},
		{"USB 2.0", "USB 3.0"},
		{"чехол для Samsung", "смартфон Samsung"},
		{"ООО Альфа-Банк", "ООО Альфа-Страхование"},
	}
	for _, p := range negs {
		res := Score(p[0], p[1], opts)
		if res.Score >= 0.80 {
			t.Errorf("hard negative Score(%q, %q) = %.3f (bd=%+v), want < 0.80", p[0], p[1], res.Score, res.Breakdown)
		}
	}
}

func TestMetricsExactness(t *testing.T) {
	// Verify Myers 64-bit matches classic DP on ASCII, Cyrillic, and >64 rune strings
	pairs := [][2]string{
		{"", ""},
		{"abc", ""},
		{"kitten", "sitting"},
		{"аккумулятор", "акумулятор"},
		{"холодильник", "холдоильник"},
		{"a very long string with more than sixty four characters to trigger dp fallback 1234567890",
			"a very long string with more than sixty four chars to trigger dp fallback 1234567899"},
	}
	for _, p := range pairs {
		got := Levenshtein(p[0], p[1])
		want := dpLevenshtein([]rune(p[0]), []rune(p[1]))
		if got != want {
			t.Errorf("Levenshtein(%q, %q) = %d, want %d", p[0], p[1], got, want)
		}
	}

	// True Damerau vs OSA on classic "ca" -> "abc" (OSA=3, True Damerau=2)
	if got := OSADistance("ca", "abc"); got != 3 {
		t.Errorf("OSADistance(ca, abc) = %d, want 3", got)
	}
	if got := DamerauLevenshtein("ca", "abc"); got != 2 {
		t.Errorf("DamerauLevenshtein(ca, abc) = %d, want 2", got)
	}

	// WeightedDamerau rewards phonetic & transposition typos over unrelated substitutions
	w := DefaultWeightOptions()
	if WeightedDamerau("молоко", "малако", w) <= WeightedDamerau("молоко", "мжлжкж", w) {
		t.Error("WeightedDamerau should prefer phonetic vowel shifts over unrelated letters")
	}
	if WeightedDamerau("холодильник", "холдоильник", w) <= WeightedDamerau("холодильник", "холжзильник", w) {
		t.Error("WeightedDamerau should prefer adjacent transposition over two unrelated substitutions")
	}

	// JaroWinkler bounds
	if jw := JaroWinkler("martha", "marhta"); math.Abs(jw-0.9611) > 0.01 {
		t.Errorf("JaroWinkler(martha, marhta) = %.4f, want ~0.9611", jw)
	}
	// TrigramJaccard
	if tj := TrigramJaccard("Bosch", "Бош"); tj != 0.0 {
		t.Errorf("TrigramJaccard(Bosch, Бош) = %.3f, want 0.0", tj)
	}
	// TokenSortRatio & TokenSetRatio
	if ts := TokenSortRatio("Рога и Копыта", "Копыта и Рога"); ts != 1.0 {
		t.Errorf("TokenSortRatio reordered = %.3f, want 1.0", ts)
	}
	if ts := TokenSetRatio("Bosch", "Robert Bosch"); ts < 0.99 {
		t.Errorf("TokenSetRatio subset = %.3f, want 1.0", ts)
	}
}

func BenchmarkLevenshteinMyers(b *testing.B) {
	for i := 0; i < b.N; i++ {
		_ = Levenshtein("холодильник", "холдоильник")
	}
}

func BenchmarkScoreCrossScript(b *testing.B) {
	opts := DefaultMatchOptions()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = Score("ксяоми", "Xiaomi", opts)
	}
}

func TestPhoneticSubstitutionCostIsSymmetric(t *testing.T) {
	w := DefaultWeightOptions()
	for _, pair := range [][2]string{{"с", "ц"}, {"o", "u"}} {
		for _, p := range [][2]string{pair, {pair[1], pair[0]}} {
			if got := WeightedDamerau(p[0], p[1], w); math.Abs(got-(1-w.PhoneticSubCost)) > 1e-9 {
				t.Errorf("WeightedDamerau(%q, %q) = %v", p[0], p[1], got)
			}
		}
	}
}

func TestCrossScriptMultiWordOneToOneMatching(t *testing.T) {
	opts := DefaultMatchOptions()

	// Single-word candidates must not beat multi-word organizations by reusing one token.
	cases := []struct {
		query  string
		better string
		worse  string
	}{
		{"Казахстанская фондовая биржа", "Kazakhstan Stock Exchange", "Bursa"},
		{"Загребская фондовая биржа", "Zagreb Stock Exchange", "Barysaw"},
		{"Колыванский камнерезный завод", "Kolyvan Stone Cutting Factory", "Savannah"},
		{"Монди", "Mondi Group", "Monte Grande"},
	}
	for _, tc := range cases {
		sBetter := Score(tc.query, tc.better, opts).Score
		sWorse := Score(tc.query, tc.worse, opts).Score
		if sBetter <= sWorse {
			t.Errorf("Score(%q, %q)=%.3f should beat Score(%q, %q)=%.3f",
				tc.query, tc.better, sBetter, tc.query, tc.worse, sWorse)
		}
	}

	// Symmetry of cross-script multi-word similarity.
	a, b := "Банк Англии", "Bank of England"
	if s1, s2 := CrossScriptSimilarity(a, b), CrossScriptSimilarity(b, a); math.Abs(s1-s2) > 1e-9 {
		t.Errorf("CrossScriptSimilarity not symmetric: %.6f vs %.6f", s1, s2)
	}

	// Joined/split cross-script forms still match tightly.
	if s := Score("Суши шоп", "Sushishop", opts).Score; s < 0.90 {
		t.Errorf("Score(Суши шоп, Sushishop) = %.3f, want >= 0.90", s)
	}

	// Model modifier SE remains protected against base model collapse.
	if s := Score("iPhone SE", "iPhone", opts).Score; s >= 0.65 {
		t.Errorf("Score(iPhone SE, iPhone) = %.3f, want < 0.65", s)
	}
}

func TestAuditV011GuardsAndProfiles(t *testing.T) {
	opts := DefaultMatchOptions()

	// P1#1: unit "kg" after a number and ambiguous "ПК" must not be stripped into exact collapse.
	if s := Score("5 kg", "5", opts).Score; s >= 0.65 {
		t.Errorf("Score(5 kg, 5) = %.3f, want < 0.65", s)
	}
	if s := Score("10 kg", "10", opts).Score; s >= 0.65 {
		t.Errorf("Score(10 kg, 10) = %.3f, want < 0.65", s)
	}
	if s := Score("ПК Альфа", "Альфа", opts).Score; s >= 0.80 {
		t.Errorf("Score(ПК Альфа, Альфа) = %.3f, want < 0.80", s)
	}
	// Legitimate corporate trailing legal suffixes still strip cleanly.
	if s := Score("Bosch GmbH & Co. KG", "Bosch", opts).Score; s != 1.0 {
		t.Errorf("Score(Bosch GmbH & Co. KG, Bosch) = %.3f, want 1.000", s)
	}
	if s := Score("Siemens AG", "Siemens", opts).Score; s != 1.0 {
		t.Errorf("Score(Siemens AG, Siemens) = %.3f, want 1.000", s)
	}
	// ProductMatchOptions preserves corporate-looking tokens verbatim.
	pOpts := ProductMatchOptions()
	if got := NormalizeEntity("Siemens AG 5 kg", pOpts.Normalize); got != "siemens ag 5 kg" {
		t.Errorf("ProductNormalizeOptions(Siemens AG 5 kg) = %q, want %q", got, "siemens ag 5 kg")
	}
	// Canonical quantity+unit binding: equivalent units match, swapped quantities or missing units are penalized,
	// and standalone Russian preposition "в" before a Cyrillic word is not mistaken for volts.
	if s := Score("5 kg", "5 кг", pOpts).Score; s < 0.90 {
		t.Errorf("Score(5 kg, 5 кг) = %.3f, want >= 0.90", s)
	}
	if s := Score("5kg", "5 kg", pOpts).Score; s != 1.0 {
		t.Errorf("Score(5kg, 5 kg) = %.3f, want 1.000", s)
	}
	if s := Score("смесь 5kg", "смесь 5 kg", pOpts).Score; s != 1.0 {
		t.Errorf("Score(смесь 5kg, смесь 5 kg) = %.3f, want 1.000", s)
	}
	if s := Score("16gb", "16 гб", pOpts).Score; s < 0.90 {
		t.Errorf("Score(16gb, 16 гб) = %.3f, want >= 0.90", s)
	}
	if s := Score("5кг", "5 kg", pOpts).Score; s < 0.90 {
		t.Errorf("Score(5кг, 5 kg) = %.3f, want >= 0.90", s)
	}
	if got := NormalizeEntity("3M 5G", pOpts.Normalize); got != "3m 5g" {
		t.Errorf("NormalizeEntity(3M 5G) = %q, want %q (single-letter brand/tech codes preserved)", got, "3m 5g")
	}
	if r := Score("5см", "5 cm", pOpts); r.Breakdown.NumericPenalty != 0 {
		t.Errorf("Score(5см, 5 cm) NumericPenalty = %.3f, want 0", r.Breakdown.NumericPenalty)
	}
	if s := Score("кабель 5см", "кабель 5 см", pOpts).Score; s < 0.85 {
		t.Errorf("Score(кабель 5см, кабель 5 см) = %.3f, want >= 0.85", s)
	}
	if s := Score("16гб", "16 gb", pOpts).Score; s < 0.90 {
		t.Errorf("Score(16гб, 16 gb) = %.3f, want >= 0.90", s)
	}
	if s := Score("220в", "220 v", pOpts).Score; s < 0.90 {
		t.Errorf("Score(220в, 220 v) = %.3f, want >= 0.90", s)
	}
	if s := Score("16 gb", "16 гб", pOpts).Score; s < 0.90 {
		t.Errorf("Score(16 gb, 16 гб) = %.3f, want >= 0.90", s)
	}
	if s := Score("16gb", "16 mb", pOpts).Score; s >= 0.80 {
		t.Errorf("Score(16gb, 16 mb) = %.3f, want < 0.80", s)
	}
	if s := Score("Samsung S23", "Samsung S24", pOpts).Score; s >= 0.80 {
		t.Errorf("Score(Samsung S23, Samsung S24) = %.3f, want < 0.80", s)
	}
	if s := Score("5 kg 10 g", "10 kg 5 g", pOpts).Score; s >= 0.80 {
		t.Errorf("Score(5 kg 10 g, 10 kg 5 g) = %.3f, want < 0.80", s)
	}
	if s := Score("блок питания 12 в", "блок питания 12", pOpts).Score; s >= 0.80 {
		t.Errorf("Score(блок питания 12 в, блок питания 12) = %.3f, want < 0.80", s)
	}
	if pPrep := Prepare("дом 5 в москве", opts); len(pPrep.UnitTokens) != 0 {
		t.Errorf("Prepare(дом 5 в москве).UnitTokens = %v, want empty (preposition 'в' is not volts)", pPrep.UnitTokens)
	}
	if rPrep := Score("дом 5 в москве", "дом 5 москва", opts); rPrep.Breakdown.NumericPenalty != 0 {
		t.Errorf("Score(дом 5 в москве, дом 5 москва) NumericPenalty = %.3f, want 0", rPrep.Breakdown.NumericPenalty)
	}

	// P1#2: cross-script short-entity initial obstruent guard (Dyson vs Tyson in both directions).
	for _, pair := range [][2]string{{"Дайсон", "Dyson"}, {"Dyson", "Дайсон"}} {
		if s := Score(pair[0], pair[1], opts).Score; s < 0.95 {
			t.Errorf("Score(%q, %q) = %.3f, want >= 0.95", pair[0], pair[1], s)
		}
	}
	for _, pair := range [][2]string{
		{"Дайсон", "Tyson"}, {"Tyson", "Дайсон"},
		{"Dyson", "Тайсон"}, {"Тайсон", "Dyson"},
	} {
		if s := Score(pair[0], pair[1], opts).Score; s >= 0.80 {
			t.Errorf("Score(%q, %q) = %.3f, want < 0.80", pair[0], pair[1], s)
		}
	}

	// P2#1: DropAdjectiveEnding measures runes, not UTF-8 bytes.
	adjOpts := PhoneticOptions{AggressiveDevoice: true, DropAdjectiveEnding: true}
	if got := RuMetaphoneWithOptions("ский", adjOpts); got == "" {
		t.Errorf("RuMetaphoneWithOptions(ский, DropAdjectiveEnding=true) must not strip 4-rune word to empty")
	}
	if got, plain := RuMetaphoneWithOptions("майский", adjOpts), RuMetaphone("майский"); got != plain {
		t.Errorf("7-rune word майский should not drop -ский: got %q, want %q", got, plain)
	}
	if got, plain := RuMetaphoneWithOptions("московский", adjOpts), RuMetaphone("московский"); got == plain || got == "" {
		t.Errorf("10-rune word московский should drop -ский: got %q, plain %q", got, plain)
	}
}

func TestPreparedCompatibilityAndConcurrency(t *testing.T) {
	defOpts := DefaultMatchOptions()
	bareOpts := MatchOptions{}

	// P1#3: Prepared with disabled guards/cross-script must match Score when evaluated with defOpts.
	pa := Prepare("iPhone 14", bareOpts)
	pb := Prepare("iPhone 15", bareOpts)
	wantNum := Score("iPhone 14", "iPhone 15", defOpts)
	gotNum := ScorePrepared(pa, pb, defOpts)
	if math.Abs(gotNum.Score-wantNum.Score) > 1e-9 || gotNum.Breakdown.NumericPenalty != wantNum.Breakdown.NumericPenalty {
		t.Errorf("ScorePrepared with mismatched Prepare opts = %+v, want %+v", gotNum, wantNum)
	}

	px := Prepare("ксяоми", bareOpts)
	py := Prepare("Xiaomi", bareOpts)
	wantCross := Score("ксяоми", "Xiaomi", defOpts)
	gotCross := ScorePrepared(px, py, defOpts)
	if math.Abs(gotCross.Score-wantCross.Score) > 1e-9 {
		t.Errorf("ScorePrepared cross-script recompute = %.3f, want %.3f", gotCross.Score, wantCross.Score)
	}

	// Unprepared literal struct with Raw populated still works safely.
	gotRaw := ScorePrepared(Prepared{Raw: "ксяоми"}, Prepared{Raw: "Xiaomi"}, defOpts)
	if math.Abs(gotRaw.Score-wantCross.Score) > 1e-9 {
		t.Errorf("ScorePrepared raw struct = %.3f, want %.3f", gotRaw.Score, wantCross.Score)
	}

	// Bidirectional profile switching: disabling GuardNumbers / EnablePhonetic / EnableCrossScript
	// on previously prepared entities must produce the exact same ScoreResult as fresh Score().
	noGuardOpts := defOpts
	noGuardOpts.GuardNumbers = false
	noPhonOpts := defOpts
	noPhonOpts.EnablePhonetic = false
	noCrossOpts := defOpts
	noCrossOpts.EnableCrossScript = false
	prodOpts := ProductMatchOptions()

	profiles := []MatchOptions{defOpts, bareOpts, noGuardOpts, noPhonOpts, noCrossOpts, prodOpts}
	switchPairs := [][2]string{
		{"ПК Альфа", "Альфа"},
		{"5 kg", "5"},
		{"5 kg", "5 кг"},
		{"ксяоми", "Xiaomi"},
		{"iPhone 14", "iPhone 15"},
		{"збербанк", "сбербанк"},
	}
	for _, pair := range switchPairs {
		for _, prepOpt := range profiles {
			pa := Prepare(pair[0], prepOpt)
			pb := Prepare(pair[1], prepOpt)
			for _, evalOpt := range profiles {
				want := Score(pair[0], pair[1], evalOpt)
				got := ScorePrepared(pa, pb, evalOpt)
				if got != want {
					t.Errorf("ScorePrepared(%q, %q) prep=%+v eval=%+v -> %+v, want %+v",
						pair[0], pair[1], prepOpt, evalOpt, got, want)
				}
			}
		}
	}

	// Real concurrent read stress test under -race with mixed evaluation profiles on shared Prepared values.
	corpus := []string{"Xiaomi", "Grundfos", "Kärcher", "Bosch", "Boss", "iPhone 14", "iPhone 15", "Омск", "Томск", "ПК Альфа", "Альфа", "5 kg"}
	prepped := make([]Prepared, len(corpus))
	for i, c := range corpus {
		prepped[i] = Prepare(c, defOpts)
	}
	queries := []string{"ксяоми", "грюндфос", "iPhone 14", "омск", "ПК Альфа", "5 кг", "Казахстанская фондовая биржа"}
	preppedQ := make([]Prepared, len(queries))
	for i, q := range queries {
		preppedQ[i] = Prepare(q, defOpts)
	}

	var wg sync.WaitGroup
	for g := 0; g < 16; g++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for iter := 0; iter < 80; iter++ {
				evalOpt := profiles[(id+iter)%len(profiles)]
				pq := preppedQ[(id+iter)%len(preppedQ)]
				for _, pc := range prepped {
					r := ScorePrepared(pq, pc, evalOpt)
					if r.Score < 0 || r.Score > 1 || math.IsNaN(r.Score) {
						t.Errorf("invalid score %.4f", r.Score)
					}
				}
				hits := MatchTopK(queries[(id+iter)%len(queries)], corpus, 3, evalOpt)
				if len(hits) == 0 {
					t.Errorf("empty MatchTopK")
				}
			}
		}(g)
	}
	wg.Wait()
}

func TestZeroAndBoundaryOptions(t *testing.T) {
	// P1#4: zero MatchOptions must not falsely report disabled phonetic channels on exact match.
	rZero := Score("тест", "тест", MatchOptions{})
	if rZero.Score != 1.0 || rZero.Breakdown.Phonetic != 0 || rZero.Breakdown.CrossScript != 0 {
		t.Errorf("MatchOptions{} exact breakdown = %+v, want Phonetic=0 CrossScript=0", rZero)
	}

	// Negative / NaN / Inf weights stay sanitized and bounded in [0, 1].
	badWeights := []WeightOptions{
		{TranspositionCost: 1, PhoneticSubCost: -1},
		{TranspositionCost: math.NaN(), PhoneticSubCost: math.Inf(1), KeyboardSubCost: math.Inf(-1), DoubleCharCost: -5},
		{PhoneticSubCost: 0.2}, // partial override must not zero other costs
	}
	for _, w := range badWeights {
		s := WeightedDamerau("а", "о", w)
		if s < 0 || s > 1 || math.IsNaN(s) {
			t.Errorf("WeightedDamerau out of [0,1] for %+v: %.4f", w, s)
		}
		if s2 := WeightedDamerau("аб", "ба", w); s2 >= 1.0 {
			t.Errorf("transposition should not be free for %+v: %.4f", w, s2)
		}
	}
}

func TestEdgeCasesLongStringsAndMatchTopK(t *testing.T) {
	opts := DefaultMatchOptions()

	// P1#5: exact known distances around 63/64/65-rune Myers boundary and long strings.
	for _, n := range []int{63, 64, 65, 300} {
		a := strings.Repeat("а", n)
		b := strings.Repeat("а", n-2) + "бв"
		if got := Levenshtein(a, b); got != 2 {
			t.Errorf("Levenshtein(len=%d) = %d, want 2", n, got)
		}
		if got := Levenshtein(a, a+"г"); got != 1 {
			t.Errorf("Levenshtein(len=%d, +1) = %d, want 1", n, got)
		}
	}
	// True DamerauLevenshtein preserves mathematical exactness on long strings (> 256 runes),
	// whereas OSADistance returns restricted alignment distance (2 vs 3 on prefix + "CA"/"ABC").
	longA := strings.Repeat("абвг", 250) // 1000 runes
	longB := "бавг" + strings.Repeat("абвг", 249)
	if got := DamerauLevenshtein(longA, longB); got != 1 {
		t.Errorf("DamerauLevenshtein(1000 runes, 1 swap) = %d, want 1", got)
	}
	pref := strings.Repeat("x", 254)
	if got := DamerauLevenshtein(pref+"CA", pref+"ABC"); got != 2 {
		t.Errorf("DamerauLevenshtein(x*254+CA, x*254+ABC) = %d, want 2 (unrestricted)", got)
	}
	if got := OSADistance(pref+"CA", pref+"ABC"); got != 3 {
		t.Errorf("OSADistance(x*254+CA, x*254+ABC) = %d, want 3 (restricted)", got)
	}

	// Differing 49th phonetic token beyond maxPhoneticTokens must never yield a false 1.0 score.
	base48Lat := strings.TrimSpace(strings.Repeat("alpha ", 48))
	base48Cyr := strings.TrimSpace(strings.Repeat("альфа ", 48))
	if s := CrossScriptSimilarity(base48Lat+" omega", base48Lat+" delta"); s >= 1.0 {
		t.Errorf("CrossScriptSimilarity(49 tokens differing tail) = %.6f, want < 1.0", s)
	}
	if s := Score(base48Cyr+" омега", base48Lat+" delta", opts).Score; s >= 1.0 {
		t.Errorf("Score(49 cross-script tokens differing tail) = %.6f, want < 1.0", s)
	}
	if s := CrossScriptSimilarity(base48Cyr+" омега", base48Lat+" omega"); s != 1.0 {
		t.Errorf("CrossScriptSimilarity(49 identical phonetic tokens) = %.6f, want 1.0", s)
	}

	// Empty, emoji-only, invalid UTF-8, and non-ASCII CJK scripts (standalone and mixed tokens).
	if s := Score("", "", opts).Score; s != 0 {
		t.Errorf("Score empty = %.3f, want 0", s)
	}
	if s := Score("🔥🚀", "🔥🚀", opts).Score; s != 0 {
		t.Errorf("Score emoji-only = %.3f, want 0", s)
	}
	badUTF := string([]byte{0xff, 0xfe, 'a', 'b', 'c'})
	if s := Score(badUTF, "abc", opts).Score; s < 0 || s > 1 || math.IsNaN(s) {
		t.Errorf("invalid UTF-8 score = %.3f", s)
	}
	if s := CrossScriptSimilarity("東京", "東京"); s != 1.0 {
		t.Errorf("CrossScriptSimilarity(東京, 東京) = %.3f, want 1.0", s)
	}
	if s := CrossScriptSimilarity("東京", "大阪"); s != 0.0 {
		t.Errorf("CrossScriptSimilarity(東京, 大阪) = %.3f, want 0.0", s)
	}
	if s := CrossScriptSimilarity("A東京", "A大阪"); s >= 0.70 {
		t.Errorf("CrossScriptSimilarity(A東京, A大阪) = %.3f, want < 0.70 (mixed CJK runes preserved)", s)
	}

	// Direct public MatchTopK edge cases: k<=0, k>N, duplicates, deterministic tie-breaking, MinScore.
	corpus := []string{"Alpha", "Beta", "Alpha", "Gamma"}
	if got := MatchTopK("Alpha", corpus, 0, opts); got != nil {
		t.Errorf("MatchTopK(k=0) = %v, want nil", got)
	}
	if got := MatchTopK("Alpha", corpus, -2, opts); got != nil {
		t.Errorf("MatchTopK(k=-2) = %v, want nil", got)
	}
	if got := MatchTopK("Alpha", nil, 5, opts); got != nil {
		t.Errorf("MatchTopK(empty corpus) = %v, want nil", got)
	}
	hits := MatchTopK("Alpha", corpus, 10, opts)
	if len(hits) < 2 || hits[0].Index != 0 || hits[1].Index != 2 || hits[0].Score != 1.0 || hits[1].Score != 1.0 {
		t.Errorf("MatchTopK tie-break/duplicates = %+v", hits)
	}
	strict := opts
	strict.MinScore = 1.0
	strictHits := MatchTopK("Alpha", corpus, 10, strict)
	if len(strictHits) != 2 {
		t.Errorf("MatchTopK(MinScore=1.0) len=%d, want 2", len(strictHits))
	}
	if emptyHits := MatchTopK("🔥🔥🔥", corpus, 5, opts); len(emptyHits) != 0 {
		t.Errorf("MatchTopK(emoji query) len=%d, want 0", len(emptyHits))
	}

	// Symmetry on multi-word pairs with repeated words and ties.
	symPairs := [][2]string{
		{"Банк Банк Англии", "Bank of England"},
		{"Казахстанская фондовая биржа", "Kazakhstan Stock Exchange"},
		{"ООО Рога и Копыта", "Копыта и Рога"},
	}
	w := DefaultWeightOptions()
	for _, p := range symPairs {
		if s1, s2 := Score(p[0], p[1], opts).Score, Score(p[1], p[0], opts).Score; math.Abs(s1-s2) > 1e-9 {
			t.Errorf("Score asymmetry on %q vs %q: %.6f vs %.6f", p[0], p[1], s1, s2)
		}
		if s1, s2 := CrossScriptSimilarity(p[0], p[1]), CrossScriptSimilarity(p[1], p[0]); math.Abs(s1-s2) > 1e-9 {
			t.Errorf("CrossScriptSimilarity asymmetry on %q vs %q: %.6f vs %.6f", p[0], p[1], s1, s2)
		}
		if s1, s2 := WeightedDamerau(p[0], p[1], w), WeightedDamerau(p[1], p[0], w); math.Abs(s1-s2) > 1e-9 {
			t.Errorf("WeightedDamerau asymmetry on %q vs %q: %.6f vs %.6f", p[0], p[1], s1, s2)
		}
	}
}

func TestPhoneticRulesV4(t *testing.T) {
	prod := ProductMatchOptions()
	ent := DefaultMatchOptions()

	// 1. 3-letter SKU prefixes must compact identically across hyphen / space / joined forms.
	skuPos := [][2]string{
		{"Bort BWS-900", "Bort BWS900"},
		{"DeWalt DWE-560K", "DeWalt DWE560K"},
		{"Makita DHP-453", "Makita DHP453"},
		{"NVIDIA RTX 3060", "NVIDIA RTX3060"},
		{"Omron HEM-9200T", "Omron HEM9200T"},
		{"Фильтр Аквафор DWM-102S", "Фильтр Аквафор DWM102S"},
		{"Dreame AHD-18", "Dreame AHD18"},
		{"КПН-400", "КПН400"},
	}
	for _, p := range skuPos {
		if got := Score(p[0], p[1], prod).Score; got < 0.999 {
			t.Errorf("SKU v4 %q vs %q = %.4f, want 1.000", p[0], p[1], got)
		}
		if got := Score(p[0], p[1], ent).Score; got < 0.999 {
			t.Errorf("SKU v4 (entity) %q vs %q = %.4f, want 1.000", p[0], p[1], got)
		}
	}

	// 2. 3-letter SKU guards: different models, single-digit common words, and 3-letter units must NOT wrongly merge.
	skuNeg := [][2]string{
		{"Bort BWS-900", "Bort BWS-950"},
		{"DeWalt DWE-550", "DeWalt DWE-560"},
		{"Makita DHP-453", "Makita DHP-458"},
		{"P-6000", "P-7000"},
		{"BM-2300W", "BM-2300B"},
	}
	for _, p := range skuNeg {
		if got := Score(p[0], p[1], prod).Score; got >= 0.80 {
			t.Errorf("SKU negative %q vs %q = %.4f, want < 0.80", p[0], p[1], got)
		}
	}
	// Common 3-letter words and 3-letter units before numbers stay separate tokens in Prepare.
	for _, tc := range []struct {
		in   string
		want string
	}{
		{"top 30", "top 30"},
		{"bar 15", "bar 15"},
		{"500 mah 20", "500 mah 20"},
		{"дом 25", "дом 25"},
		{"год 2026", "год 2026"},
		{"cat 6", "cat 6"},
		{"BWS 9", "bws 9"}, // 3-letter prefix requires >= 2 digits
	} {
		if got := Prepare(tc.in, prod).Norm; got != tc.want {
			t.Errorf("Prepare(%q).Norm = %q, want %q", tc.in, got, tc.want)
		}
	}

	// 3. Cross-script & RU phonetic additions (дз->C, nj->N|NC, ea->I|IA, а<->э) without regressions.
	if got := Score("ниндзя", "Ninja", ent).Score; got < 0.999 {
		t.Errorf("Score(ниндзя, Ninja) = %.4f, want 1.000", got)
	}
	if got := Score("горенье", "Gorenje", ent).Score; got < 0.999 {
		t.Errorf("Score(горенье, Gorenje) = %.4f, want 1.000 (must preserve Slavic nj->N)", got)
	}
	if got := Score("аппл", "эппл", ent).Score; got < 0.78 {
		t.Errorf("Score(аппл, эппл) = %.4f, want >= 0.78", got)
	}
	if got := Score("сиа про", "Sea Pro", ent).Score; got < 0.60 {
		t.Errorf("Score(сиа про, Sea Pro) = %.4f, want >= 0.60", got)
	}
	if got := Score("СберСтрахование", "СберСтрахование жизни", ent).Score; got >= 0.80 {
		t.Errorf("Score(СберСтрахование, СберСтрахование жизни) = %.4f, want < 0.80", got)
	}
	if got := Score("СберСтрахование жизни", "СберСтрахование", ent).Score; got >= 0.80 {
		t.Errorf("Score(СберСтрахование жизни, СберСтрахование) = %.4f, want < 0.80", got)
	}
	// Repeating the already-present role word ("банк Газпромбанк" vs "Газпромбанк") must NOT be penalized.
	for _, p := range [][2]string{
		{"Газпромбанк", "банк Газпромбанк"},
		{"банк Газпромбанк", "Газпромбанк"},
		{"Сбербанк", "банк Сбербанк"},
		{"банк Сбербанк", "Сбербанк"},
	} {
		if got := Score(p[0], p[1], ent).Score; got < 0.80 {
			t.Errorf("Score(%q, %q) = %.4f, want >= 0.80 (same role word repeated)", p[0], p[1], got)
		}
	}
	// Verify single-document Index parity for all 6 role-repetition and subsidiary directions.
	for _, tc := range []struct {
		doc       string
		query     string
		wantMatch bool
	}{
		{"Газпромбанк", "банк Газпромбанк", true},
		{"банк Газпромбанк", "Газпромбанк", true},
		{"Сбербанк", "банк Сбербанк", true},
		{"банк Сбербанк", "Сбербанк", true},
		{"СберСтрахование жизни", "СберСтрахование", false},
		{"СберСтрахование", "СберСтрахование жизни", false},
	} {
		idx := BuildIndex([]string{tc.doc}, DefaultIndexOptions())
		hits := idx.Search(tc.query, 1)
		if tc.wantMatch {
			if len(hits) == 0 || hits[0].Text != tc.doc || hits[0].Score < 0.80 {
				t.Errorf("Index(%q).Search(%q) = %+v, want score >= 0.80", tc.doc, tc.query, hits)
			}
		} else {
			if len(hits) > 0 && hits[0].Score >= 0.80 {
				t.Errorf("Index(%q).Search(%q) = %.4f, want < 0.80", tc.doc, tc.query, hits[0].Score)
			}
		}
	}
	// Verify crossCyrillicPrimary matches CrossScriptKeys()[0] on дз-words.
	for _, w := range []string{"ниндзя", "дзюдо", "дзен", "джиллетт"} {
		p := Prepare(w, ent)
		prim := crossCyrillicPrimary(p.Norm)
		if len(p.CrossKeys) == 0 || prim != p.CrossKeys[0] {
			t.Errorf("crossCyrillicPrimary(%q) = %q != CrossKeys[0] %v", w, prim, p.CrossKeys)
		}
	}
}

func TestPhoneticRulesV5(t *testing.T) {
	prod := ProductMatchOptions()
	ent := DefaultMatchOptions()

	// Space/hyphen-separated single-letter model suffixes after numeric codes (v0.4.1 / rules v5)
	posPairs := [][2]string{
		{"ASUS RT-AX 53 U", "ASUS RT-AX53U"},
		{"ASUS RT-AX53 U", "ASUS RT-AX53U"},
		{"RT-AX 53 U", "RT-AX53U"},
		{"RT-AX53 U", "RT-AX53U"},
		{"RT-AX 53-U", "RT-AX53U"},
		{"DeWalt DWE 560 K", "DeWalt DWE560K"},
		{"DeWalt DWE560 K", "DeWalt DWE560K"},
		{"DeWalt DWE 560 K 220V", "DeWalt DWE560K 220V"},
		{"DeWalt DWE560 K 220V", "DeWalt DWE560K 220V"},
		{"DeWalt DWE 560 K 220 В", "DeWalt DWE560K 220 В"},
		{"DeWalt DWE 560 K 5 kg", "DeWalt DWE560K 5 kg"},
		{"DeWalt DWE 560 K 5kg", "DeWalt DWE560K 5 kg"},
		{"Фильтр Аквафор DWM 102 S", "Фильтр Аквафор DWM102S"},
		{"Omron HEM 9200 T", "Omron HEM9200T"},
		{"Atvel F 16", "Atvel F16"},
		{"TP-Link Archer C 50", "TP-Link Archer C50"},
		{"ASUS AX 55", "ASUS AX55"},
		{"TP-Link AC 1200", "TP-Link AC1200"},
		// Adjacent model codes must not steal the prefix of the second code (including direct hyphen "S-24V")
		{"F 16 S 24", "F16 S24"},
		{"F 16 S-24V", "F16 S24V"},
		{"F16 S-24V", "F16 S24V"},
	}
	for _, p := range posPairs {
		for _, opts := range []MatchOptions{ent, prod} {
			if got := Score(p[0], p[1], opts).Score; got < 0.99 {
				t.Errorf("Score(%q, %q) = %.4f, want ~1.0", p[0], p[1], got)
			}
			if got := Score(p[1], p[0], opts).Score; got < 0.99 {
				t.Errorf("Score(%q, %q) = %.4f, want ~1.0", p[1], p[0], got)
			}
		}
		// Single-document Index parity
		idx := BuildIndex([]string{p[1]}, ProductIndexOptions())
		hits := idx.Search(p[0], 1)
		if len(hits) != 1 || hits[0].Text != p[1] || hits[0].Score < 0.99 {
			t.Errorf("Index(%q).Search(%q) = %+v, want score ~1.0", p[1], p[0], hits)
		}
	}

	// Hard negatives: different model numbers, missing/different trailing suffix, Russian prepositions, units
	negPairs := [][2]string{
		{"ASUS RT-AX 53 U", "ASUS RT-AX 55 U"},
		{"ASUS RT-AX 53 U", "ASUS RT-AX 53"},
		{"Atvel F 16", "Atvel F 15"},
		{"TP-Link Archer C 50", "TP-Link Archer C 60"},
		{"DeWalt DWE 560 K", "DeWalt DWE 560 B"},
		{"DeWalt DWE 560 K 220V", "DeWalt DWE560 K220V"},
		{"DeWalt DWE560 K 220V", "DeWalt DWE560 K220V"},
		{"Bosch GSB 18 V", "Bosch GSB 12 V"},
		{"МБ 23 к дому", "МБ23к дому"},
		{"МБ23 к дому", "МБ23к дому"},
		{"F 16 S-24V", "F16S 24V"},
	}
	for _, p := range negPairs {
		if got := Score(p[0], p[1], prod).Score; got >= 0.75 {
			t.Errorf("Score(%q, %q) = %.4f, want < 0.75", p[0], p[1], got)
		}
		idx := BuildIndex([]string{p[1]}, ProductIndexOptions())
		hits := idx.Search(p[0], 1)
		if len(hits) > 0 && hits[0].Score >= 0.75 {
			t.Errorf("Index(%q).Search(%q) = %.4f, want < 0.75", p[1], p[0], hits[0].Score)
		}
	}

	// Direct token-level checks for adjacent models vs space-separated attached voltage specs
	got := tokenizeAndCompactModelCodes("F 16 S 24", ProductNormalizeOptions())
	if len(got) != 2 || got[0] != "f16" || got[1] != "s24" {
		t.Fatalf("tokenizeAndCompactModelCodes(F 16 S 24) = %v, want [f16 s24]", got)
	}
	gotHyphenV := tokenizeAndCompactModelCodes("F 16 S-24V", ProductNormalizeOptions())
	if len(gotHyphenV) != 2 || gotHyphenV[0] != "f16" || gotHyphenV[1] != "s24v" {
		t.Fatalf("tokenizeAndCompactModelCodes(F 16 S-24V) = %v, want [f16 s24v]", gotHyphenV)
	}
	for _, q := range []string{"DeWalt DWE 560 K 220V", "DeWalt DWE560 K 220V"} {
		gotVolt := tokenizeAndCompactModelCodes(q, ProductNormalizeOptions())
		if len(gotVolt) != 3 || gotVolt[0] != "dewalt" || gotVolt[1] != "dwe560k" || gotVolt[2] != "220v" {
			t.Fatalf("tokenizeAndCompactModelCodes(%q) = %v, want [dewalt dwe560k 220v]", q, gotVolt)
		}
	}
	// Dual-candidate index test: F 16 S-24V must rank F16 S24V (1.0) ahead of F16S 24V
	dualIdx := BuildIndex([]string{"F16S 24V", "F16 S24V"}, ProductIndexOptions())
	dualHits := dualIdx.Search("F 16 S-24V", 2)
	if len(dualHits) == 0 || dualHits[0].Text != "F16 S24V" || dualHits[0].Score < 0.99 {
		t.Fatalf("dual index Search(F 16 S-24V) = %+v, want F16 S24V first with score ~1.0", dualHits)
	}
	// Dual-candidate index test: DeWalt DWE 560 K 220V and DWE560 K 220V must rank DWE560K 220V (1.0) ahead of DWE560 K220V
	dewaltIdx := BuildIndex([]string{"DeWalt DWE560 K220V", "DeWalt DWE560K 220V"}, ProductIndexOptions())
	for _, q := range []string{"DeWalt DWE 560 K 220V", "DeWalt DWE560 K 220V"} {
		dHits := dewaltIdx.Search(q, 2)
		if len(dHits) < 2 || dHits[0].Text != "DeWalt DWE560K 220V" || dHits[0].Score < 0.99 || dHits[1].Score >= 0.70 {
			t.Fatalf("dual index Search(%q) = %+v, want DeWalt DWE560K 220V (~1.0) ahead of DWE560 K220V (<0.70)", q, dHits)
		}
	}
}

func TestPhoneticRulesV6(t *testing.T) {
	ent := DefaultMatchOptions()
	prod := ProductMatchOptions()

	// 1. Cross-script & e-commerce false-positive regressions fixed in v0.4.2 (rules v6)
	hardNegs := [][2]string{
		{"ChatGPT", "ОДКБ"},
		{"Smartavia", "Мордовия"},
		{"KP.RU", "КПРФ"},
		{"NOAA", "ЯНАО"},
		{"Axios", "ЯСИА"},
		{"Kyodo", "Катар"},
		{"Metro", "Метео"},
		{"Samsung Galaxy", "Планшеты Samsung Galaxy A"},
		{"чехлы Samsung Galaxy", "планшеты Samsung Galaxy"},
		{"наушники Apple", "часы Apple"},
	}
	for _, p := range hardNegs {
		for _, opts := range []MatchOptions{ent, prod} {
			s1 := Score(p[0], p[1], opts).Score
			s2 := Score(p[1], p[0], opts).Score
			if s1 >= 0.72 || s2 >= 0.72 {
				t.Errorf("Score(%q, %q) = %.4f / %.4f, want < 0.72", p[0], p[1], s1, s2)
			}
		}
		// Exact Index parity in both directions
		for _, dir := range [][2]string{{p[0], p[1]}, {p[1], p[0]}} {
			idx := BuildIndex([]string{dir[1]}, DefaultIndexOptions())
			hits := idx.Search(dir[0], 1)
			if len(hits) > 0 {
				if hits[0].Score >= 0.72 {
					t.Errorf("Index(%q).Search(%q) = %.4f, want < 0.72", dir[1], dir[0], hits[0].Score)
				}
				if want := Score(dir[0], dir[1], ent).Score; math.Abs(hits[0].Score-want) > 1e-9 {
					t.Errorf("Index/Score parity mismatch for (%q, %q): idx=%.6f score=%.6f", dir[0], dir[1], hits[0].Score, want)
				}
			}
		}
	}

	// Strict non-empty Index/Score parity in both directions on guaranteed candidate pairs
	strictParityPairs := [][2]string{
		{"Samsung Galaxy", "Планшеты Samsung Galaxy A"},
		{"Smartavia", "Мордовия"},
		{"Samsung monitor", "Samsung монитор"},
		{"Canon printer", "Canon принтер"},
		{"iPhone adapter", "iPhone адаптер"},
		{"Apple Watch adapter", "Apple Watch адаптер"},
		{"Samsung Smart TV adapter", "Samsung Smart TV адаптер"},
		{"кабель-адаптер", "кабель-adapter"},
		{"Apple watch", "Apple часы"},
		{"Триколор ТВ", "Tricolor TV"},
		{"KrasnodarMedia.su", "KrasnodarMedia"},
	}
	for _, p := range strictParityPairs {
		for _, dir := range [][2]string{{p[0], p[1]}, {p[1], p[0]}} {
			for _, opts := range []IndexOptions{DefaultIndexOptions(), ProductIndexOptions()} {
				idx := BuildIndex([]string{dir[1]}, opts)
				hits := idx.Search(dir[0], 1)
				want := Score(dir[0], dir[1], opts.Match).Score
				if len(hits) != 1 || math.Abs(hits[0].Score-want) > 1e-9 {
					t.Errorf("strict Index/Score parity (%q -> %q): hits=%+v want=%.6f", dir[0], dir[1], hits, want)
				}
			}
		}
	}

	// Cross-script equivalent RU/EN product categories must have NumericPenalty == 0:
	// cognate categories score ~1.0; translated categories avoid the 0.30 asymmetric penalty.
	for _, tc := range []struct {
		a, b   string
		minScr float64
	}{
		{"Samsung monitor", "Samsung монитор", 0.99},
		{"Canon printer", "Canon принтер", 0.99},
		{"iPhone adapter", "iPhone адаптер", 0.99},
		{"Apple Watch adapter", "Apple Watch адаптер", 0.99},
		{"Samsung Smart TV adapter", "Samsung Smart TV адаптер", 0.99},
		{"кабель-адаптер", "кабель-adapter", 0.99},
		{"Lenovo tablet", "Lenovo планшет", 0.65},
		{"Apple watch", "Apple часы", 0.65},
	} {
		for _, opts := range []MatchOptions{ent, prod} {
			sr1 := Score(tc.a, tc.b, opts)
			sr2 := Score(tc.b, tc.a, opts)
			if sr1.Breakdown.NumericPenalty != 0 || sr2.Breakdown.NumericPenalty != 0 || sr1.Score < tc.minScr || sr2.Score < tc.minScr {
				t.Errorf("EN<->RU category parity (%q, %q): sr1=%+v sr2=%+v, want score >= %.2f and NumericPenalty=0", tc.a, tc.b, sr1, sr2, tc.minScr)
			}
		}
	}
	// Genuine compound category conflict must still be penalized
	if sr := Score("Apple Watch адаптер", "Apple часы", prod); sr.Breakdown.NumericPenalty == 0 {
		t.Errorf("Apple Watch адаптер vs Apple часы must retain category conflict penalty, got %+v", sr)
	}

	// 2. Domain normalization: .su, 2-rune hosts, trailing punctuation/period, digit hosts, and 1-rune UTF-8 protection
	normCases := [][2]string{
		{"KrasnodarMedia.su", "krasnodarmedia"},
		{"KrasnodarMedia.su,", "krasnodarmedia"},
		{"KrasnodarMedia.su.", "krasnodarmedia"},
		{"KrasnodarMedia.su. Далее", "krasnodarmedia далее"},
		{"(KrasnodarMedia.su)", "krasnodarmedia"},
		{"foo.ru.com", "foo ru"},
		{"detector404.ru", "detector404"},
		{"KP.RU", "kp"},
		{"VK.COM", "vk"},
		{"a.ru", "a.ru"},
		{"я.ru", "я.ru"},
		{"я.ru.", "я.ru"},
		{"ж.рф", "ж.рф"},
		{"é.com", "e.com"},
	}
	for _, tc := range normCases {
		if got := NormalizeEntity(tc[0], EntityNormalizeOptions()); got != tc[1] {
			t.Fatalf("NormalizeEntity(%q) = %q, want %q", tc[0], got, tc[1])
		}
	}

	// 3. Cross-script positives preserved and improved (j -> C/Z/H/I, dz -> C, M<->N, French silent -lt, acronym prothesis, H<->K skeleton)
	posPairs := []struct {
		a, b   string
		minScr float64
	}{
		{"KrasnodarMedia.su", "KrasnodarMedia", 0.99},
		{"detector404.ru", "Detector404", 0.99},
		{"dzen.ru", "Дзен", 0.99},
		{"Триколор ТВ", "Tricolor TV", 0.99},
		{"ООО «ТехноЦентр.su»", "ТехноЦентр", 0.99},
		{"жабра", "Jabra", 0.99},
		{"джабра", "Jabra", 0.99},
		{"джаноме", "Janome", 0.99},
		{"джокари", "Jokari", 0.99},
		{"Халапа", "Jalapa", 0.99},
		{"Хульяка", "Juliaca", 0.99},
		{"энвидиа", "NVIDIA", 0.85},
		{"рено", "Renault", 0.75},
		{"пежо", "Peugeot", 0.72},
		{"Герат", "Herat", 0.88},
		{"Галле", "Halle", 0.85},
		{"Bam", "Бан", 0.84},
		// Singular/plural of the same product category must not trigger a role conflict
		{"планшет Samsung", "планшеты Samsung", 0.88},
		{"чехол iPhone", "чехлы iPhone", 0.80},
	}
	for _, tc := range posPairs {
		got := Score(tc.a, tc.b, ent).Score
		if got < tc.minScr {
			t.Errorf("Score(%q, %q) = %.4f, want >= %.2f", tc.a, tc.b, got, tc.minScr)
		}
	}
	if sr := Score("Bam", "Бан", ent); sr.Breakdown.ShortPenalty != 0 {
		t.Errorf("M<->N skeleton compatibility (Bam vs Бан): ShortPenalty=%.2f, want 0", sr.Breakdown.ShortPenalty)
	}
	// Primary match Xiaomi must strictly outrank double-fallback matches samet/SOMMER for "сяоми"
	sXiaomi := Score("сяоми", "Xiaomi", ent).Score
	for _, trap := range []string{"samet", "SOMMER", "Sammer"} {
		if sTrap := Score("сяоми", trap, ent).Score; sTrap >= sXiaomi {
			t.Errorf("сяоми vs %q = %.4f, must be strictly below Xiaomi (%.4f)", trap, sTrap, sXiaomi)
		}
	}
	if sVal := Score("ваулина", "VALEHINO", ent).Score; sVal >= 0.99 {
		t.Errorf("ваулина vs VALEHINO = %.4f, must not collapse to 1.0", sVal)
	}
	if sr := Score("чехол iPhone", "чехлы iPhone", ent); sr.Breakdown.NumericPenalty != 0 {
		t.Errorf("singular/plural role conflict on чехол/чехлы: NumericPenalty=%.2f, want 0", sr.Breakdown.NumericPenalty)
	}
	if sr := Score("планшет Samsung", "планшеты Samsung", ent); sr.Breakdown.NumericPenalty != 0 {
		t.Errorf("singular/plural role conflict on планшет/планшеты: NumericPenalty=%.2f, want 0", sr.Breakdown.NumericPenalty)
	}

	// 4. Paronym ranking-gap invariant (contrast pairs from threshold calibration)
	for _, p := range [][2]string{{"задвоить", "задушить"}, {"фитинг", "фишинг"}, {"акция", "аукцион"}} {
		if got := Score(p[0], p[1], ent).Score; got >= 0.80 {
			t.Errorf("paronym Score(%q, %q) = %.4f, want < 0.80", p[0], p[1], got)
		}
	}
	if gap := Score("фитинговый", "фитенговый", ent).Score - Score("фитинговый", "фишинговый", ent).Score; gap < 0.10 {
		t.Errorf("typo vs paronym gap (фитинговый) = %.4f, want >= 0.10", gap)
	}
	if gap := Score("акционный", "акционый", ent).Score - Score("акционный", "аукционный", ent).Score; gap < 0.10 {
		t.Errorf("typo vs paronym gap (акционный) = %.4f, want >= 0.10", gap)
	}
}
