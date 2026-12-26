package rufuzzy

import (
	"bytes"
	"fmt"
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
		// In rules v10 (v0.5.4), short-word M<->N skeleton compatibility is restricted to
		// labial assimilation before 'P' (e.g. Simba <-> Синба); non-labial short pairs such as
		// "Атом" vs "Atan" and "Bam" vs "Бан" receive ShortPenalty=0.20 (see TestPhoneticRulesV10).
		{"Simba", "Синба", 0.90},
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
	if sr := Score("Simba", "Синба", ent); sr.Breakdown.ShortPenalty != 0 {
		t.Errorf("labial M<->N skeleton compatibility (Simba vs Синба): ShortPenalty=%.2f, want 0", sr.Breakdown.ShortPenalty)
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

func TestPhoneticRulesV7(t *testing.T) {
	ent := DefaultMatchOptions()
	prod := ProductMatchOptions()

	// 1. False positives resolved in v0.4.3 (rules v7):
	//    single-letter series modifiers, residual Latin/category brand conflicts,
	//    mixed-script RuMetaphone blindness, media channel roles, parenthetical regional
	//    qualifiers, multi-word cross-script media vs city, long consonant skeletons,
	//    and medial 'h' + Cyrillic 'ау'.
	hardNegs := []struct {
		a, b   string
		maxScr float64
	}{
		{"realme P", "Realme B", 0.70},
		{"Samsung Galaxy A", "Samsung Galaxy S", 0.70},
		{"realme P", "realme", 0.72},
		{"USB A", "USB C", 0.70},
		{"Аэрогриль DEMIAND Duos", "Аэрогриль Demiand Sanders", 0.70},
		{"Аэрогриль Xiaomi Dual Zone Air Fryer", "Аэрогриль Xiaomi Smart Air Fryer", 0.70},
		{"Наручные часы SHOCK G-Shock", "Наручные часы Souvenirclock", 0.70},
		{"Чехол для смартфона POCO", "Чехол для смартфона Nike", 0.70},
		{"Чехол для смартфона POCO", "Чехол на смартфон Nike", 0.70},
		{"Чехол для смартфона POCO", "Смартфон POCO", 0.50},
		{"Чехол для смартфона Самсунг", "Чехол для смартфона Сяоми", 0.70},
		{"Telegram-канал", "Telegram", 0.70},
		{"Telegram-канал Baza", "Telegram-канал", 0.72},
		{"Telegram-канал RT", "Telegram-канал", 0.78},
		{"The Washington Post", "Вашингтон", 0.78},
		{"The New York Times", "Нью-Йорк", 0.78},
		{"progoroduhta.ru", "прокуратура", 0.72},
		{"Государственное Собрание", "Государственное Собрание (Ил Тумэн)", 0.72},
		{"ваулина", "VALEHINO", 0.76},
		{"айфон 15 про", "айфон 15", 0.65},
		{"X5", "S5", 0.40},
	}
	for _, tc := range hardNegs {
		for _, opts := range []MatchOptions{ent, prod} {
			s1 := Score(tc.a, tc.b, opts).Score
			s2 := Score(tc.b, tc.a, opts).Score
			if s1 >= tc.maxScr || s2 >= tc.maxScr {
				t.Errorf("Score(%q, %q) = %.4f / %.4f, want < %.2f", tc.a, tc.b, s1, s2, tc.maxScr)
			}
			if math.Abs(s1-s2) > 1e-9 {
				t.Errorf("Score symmetry mismatch (%q, %q): %.6f vs %.6f", tc.a, tc.b, s1, s2)
			}
		}
		for _, dir := range [][2]string{{tc.a, tc.b}, {tc.b, tc.a}} {
			idx := BuildIndex([]string{dir[1]}, DefaultIndexOptions())
			hits := idx.Search(dir[0], 1)
			if len(hits) > 0 {
				if hits[0].Score >= tc.maxScr {
					t.Errorf("Index(%q).Search(%q) = %.4f, want < %.2f", dir[1], dir[0], hits[0].Score, tc.maxScr)
				}
				if want := Score(dir[0], dir[1], ent).Score; math.Abs(hits[0].Score-want) > 1e-9 {
					t.Errorf("Index/Score parity mismatch for (%q, %q): idx=%.6f score=%.6f", dir[0], dir[1], hits[0].Score, want)
				}
			}
		}
	}

	// 2. Positives & control pairs resolved or protected in v0.4.3 (rules v7)
	posPairs := []struct {
		a, b   string
		minScr float64
	}{
		{"Чехол для смартфона POCO", "Чехол на смартфон POCO", 0.82},
		{"Чехол для планшета Lenovo", "Чехол на планшет Lenovo", 0.82},
		{"Чехол Sony на смартфон POCO", "Чехол Sony на смартфон поко", 0.82},
		{"чехол на поко х7 про", "Чехол на POCO X7 Pro", 0.99},
		{"сиа про", "Sea Pro", 0.99},
		{"айфон 15 про макс", "iPhone 15 Pro Max", 0.99},
		{"Макс Фактор", "Max Factor", 0.99},
		{"книга про космос", "книга космос", 0.82},
		{"Telegram channel", "Telegram-канал", 0.95},
		{"The Washington Post", "Вашингтон Пост", 0.90},
		{"The Independent", "Индепендент", 0.90},
		{"Associated Press (AP)", "Associated Press", 0.90},
		{"Московский государственный университет (МГУ)", "Московский государственный университет", 0.90},
		{"Х5 group", "X5 Group", 0.99},
		{"Х5", "X5", 0.99},
		{"БМВ Х5", "BMW X5", 0.99},
		{"Huawei", "Хуавей", 0.99},
		{"Kawasaki", "Кавасаки", 0.99},
		{"Rehau", "Рехау", 0.99},
		{"Honor", "Хонор", 0.99},
		{"Grohe", "Гроэ", 0.99},
		{"Часы G-Shock", "Часы GShock", 0.88},
		{"Смартфон T-Mobile", "Смартфон TMobile", 0.88},
		{"Аэрогриль Xiaomi Dual Zone", "Аэрогриль Xiaomi DualZone", 0.90},
		{"Московский государственный университет", "Московский гос университет", 0.70},
	}
	for _, tc := range posPairs {
		for _, opts := range []MatchOptions{ent, prod} {
			sr1 := Score(tc.a, tc.b, opts)
			sr2 := Score(tc.b, tc.a, opts)
			if sr1.Score < tc.minScr || sr2.Score < tc.minScr {
				t.Errorf("Score(%q, %q) = %.4f / %.4f (bd=%+v), want >= %.2f", tc.a, tc.b, sr1.Score, sr2.Score, sr1.Breakdown, tc.minScr)
			}
			if math.Abs(sr1.Score-sr2.Score) > 1e-9 {
				t.Errorf("Score symmetry mismatch (%q, %q): %.6f vs %.6f", tc.a, tc.b, sr1.Score, sr2.Score)
			}
		}
	}

	// Ensure pure-Cyrillic rewordings, prefix abbreviations, joined compounds, and preposition 'про' get NumericPenalty == 0
	for _, p := range [][2]string{
		{"Почта Греции", "Греческая почта"},
		{"книга про космос", "книга космос"},
		{"Часы G-Shock", "Часы GShock"},
		{"Аэрогриль Xiaomi Dual Zone", "Аэрогриль Xiaomi DualZone"},
		{"Московский государственный университет", "Московский гос университет"},
	} {
		if sr := Score(p[0], p[1], ent); sr.Breakdown.NumericPenalty != 0 {
			t.Errorf("Score(%q, %q) must not receive NumericPenalty, got %+v", p[0], p[1], sr)
		}
	}

	// 3. Strict non-empty Index/Score parity in both directions across key v0.4.3 pairs
	strictParityPairs := [][2]string{
		{"realme P", "Realme B"},
		{"Аэрогриль DEMIAND Duos", "Аэрогриль Demiand Sanders"},
		{"Чехол для смартфона POCO", "Чехол для смартфона Nike"},
		{"Чехол для смартфона POCO", "Чехол на смартфон POCO"},
		{"чехол на поко х7 про", "Чехол на POCO X7 Pro"},
		{"Telegram-канал", "Telegram"},
		{"Telegram-канал Baza", "Telegram-канал"},
		{"Telegram channel", "Telegram-канал"},
		{"The Washington Post", "Вашингтон"},
		{"Государственное Собрание", "Государственное Собрание (Ил Тумэн)"},
		{"Associated Press (AP)", "Associated Press"},
		{"Х5 group", "X5 Group"},
		{"Х5", "X5"},
		{"сиа про", "Sea Pro"},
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

	// 4. crossCyrillicPrimary must stay in exact lockstep with CrossKeys[0]
	for _, w := range []string{"х5", "х7", "ваулина", "рехау", "ауди", "хоум", "ватч", "матч", "кидс", "подс", "дсд"} {
		p := Prepare(w, ent)
		prim := crossCyrillicPrimary(p.Norm)
		if len(p.CrossKeys) == 0 || prim != p.CrossKeys[0] {
			t.Errorf("crossCyrillicPrimary(%q) = %q != CrossKeys[0] %v", w, prim, p.CrossKeys)
		}
	}

	// 5. EN<->RU phonetic rules (spelled acronyms, -ds/-дс, consonant acronym c/x/g, dg/ng/kn/wh/wr/eu/sch/cer/тч/Louis/one)
	enRuPos := []struct {
		a, b   string
		minScr float64
	}{
		{"эрджиби", "RGB", 0.99},
		{"диджиай", "DJI", 0.99},
		{"эйчдиэмай", "HDMI", 0.99},
		{"бибикей", "BBK", 0.99},
		{"тисиэл", "TCL", 0.99},
		{"элджи", "LG", 0.99},
		{"лджи", "LG", 0.85},
		{"диджей", "DJ", 0.95},
		{"джити", "GT", 0.99},
		{"диси", "DC", 0.99},
		{"биби", "BB", 0.99},
		{"кидс", "kids", 0.99},
		{"кидз", "kids", 0.99},
		{"подс", "pods", 0.99},
		{"фудс", "foods", 0.99},
		{"бидс", "beads", 0.99},
		{"родс", "rods", 0.99},
		{"хендс", "hands", 0.90},
		{"бердс", "birds", 0.99},
		{"врх", "WRX", 0.99},
		{"дсд", "DCD", 0.95},
		{"смх", "CMX", 0.99},
		{"атх", "ATX", 0.99},
		{"мтх", "MTX", 0.99},
		{"смс", "CMS", 0.99},
		{"сбд", "CBD", 0.99},
		{"сбр", "CBR", 0.99},
		{"жпс", "GPS", 0.99},
		{"лсд", "LCD", 0.99},
		{"нфс", "NFC", 0.99},
		{"ссм", "CCM", 0.99},
		{"ван", "one", 0.99},
		{"уан", "one", 0.99},
		{"эдгар", "Edgar", 0.99},
		{"найт", "knight", 0.99},
		{"нит", "knit", 0.99},
		{"уайт", "white", 0.99},
		{"евро", "euro", 0.99},
		{"луи", "Louis", 0.99},
		{"пари", "Paris", 0.99},
		{"ватч", "watch", 0.99},
		{"ренж", "range", 0.90},
		{"монж", "monge", 0.99},
		{"скул", "school", 0.99},
		{"керамик", "ceramic", 0.99},
		{"керсанит", "Cersanit", 0.99},
		{"хбокс", "Xbox", 0.99},
		{"иксбокс", "Xbox", 0.99},
		{"кнорр", "Knorr", 0.99},
		{"онега", "Onega", 0.99},
		{"про", "Pro", 0.99},
		{"айр", "Air", 0.99},
		{"лайт", "Light", 0.99},
		{"се", "SE", 0.99},
		{"бибиси", "BBC", 0.99},
		{"Би-би-си", "BBC", 0.99},
		{"би би си", "BBC", 0.99},
		{"USB Би-би-си", "USB BBC", 0.99},
		{"Би-би-си Радио", "BBC Radio", 0.90},
		{"биписи", "BPC", 0.99},
		{"USB Биби", "USB BB", 0.99},
		{"USB Диси", "USB DC", 0.99},
		{"USB Бибиси Биписи", "USB BBC BPC", 0.99},
	}
	for _, tc := range enRuPos {
		for _, iopts := range []IndexOptions{DefaultIndexOptions(), ProductIndexOptions()} {
			s1 := Score(tc.a, tc.b, iopts.Match)
			s2 := Score(tc.b, tc.a, iopts.Match)
			if s1.Score < tc.minScr || s2.Score < tc.minScr {
				t.Errorf("EN<->RU pos (%q, %q) = %.4f / %.4f (bd=%+v), want >= %.2f", tc.a, tc.b, s1.Score, s2.Score, s1.Breakdown, tc.minScr)
			}
			if math.Abs(s1.Score-s2.Score) > 1e-9 {
				t.Errorf("EN<->RU symmetry (%q, %q): %.6f vs %.6f", tc.a, tc.b, s1.Score, s2.Score)
			}
			for _, dir := range [][2]string{{tc.a, tc.b}, {tc.b, tc.a}} {
				idx := BuildIndex([]string{dir[1]}, iopts)
				hits := idx.Search(dir[0], 1)
				if len(hits) != 1 || math.Abs(hits[0].Score-s1.Score) > 1e-9 {
					t.Errorf("EN<->RU Index parity (%q -> %q): hits=%+v want=%.6f", dir[0], dir[1], hits, s1.Score)
				}
			}
		}
	}

	// 6. Short-word and acronym FP guards must hold in both Score and Index.Search (both directions)
	enRuNeg := []struct {
		a, b   string
		maxScr float64
	}{
		{"gt", "сити", 0.78},
		{"bb", "пепе", 0.78},
		{"dc", "тиси", 0.78},
		{"g", "си", 0.78},
		{"BBC", "биписи", 0.78},
		{"BBC", "Би-пи-си", 0.78},
		{"BBC", "би пи си", 0.78},
		{"USB BBC", "USB Би-пи-си", 0.78},
		{"BBC Radio", "Би-пи-си Радио", 0.78},
		{"BPC", "бибиси", 0.78},
		{"USB DC", "USB Тиси", 0.78},
		{"USB BBC", "USB Биписи", 0.78},
		{"USB GT", "USB Сити", 0.78},
		{"USB BB", "USB Пепе", 0.78},
		{"Кабель USB DC", "Кабель USB Тиси", 0.78},
		{"cat", "сат", 0.70},
		{"cat", "сад", 0.70},
		{"cola", "сало", 0.70},
		{"poco", "база", 0.70},
		{"code", "сад", 0.70},
		{"box", "бах", 0.70},
		{"city", "кити", 0.70},
		{"cent", "кент", 0.70},
		{"Radar", "Рада", 0.75},
		{"XL", "XXL", 0.70},
		{"KP.RU", "КПРФ", 0.60},
		{"Dior", "АТОР", 0.70},
		{"ESPN", "Испания", 0.80},
	}
	for _, tc := range enRuNeg {
		for _, iopts := range []IndexOptions{DefaultIndexOptions(), ProductIndexOptions()} {
			s1 := Score(tc.a, tc.b, iopts.Match)
			s2 := Score(tc.b, tc.a, iopts.Match)
			if s1.Score >= tc.maxScr || s2.Score >= tc.maxScr {
				t.Errorf("EN<->RU neg (%q, %q) = %.4f / %.4f (bd=%+v), want < %.2f", tc.a, tc.b, s1.Score, s2.Score, s1.Breakdown, tc.maxScr)
			}
			if math.Abs(s1.Score-s2.Score) > 1e-9 {
				t.Errorf("EN<->RU neg symmetry (%q, %q): %.6f vs %.6f", tc.a, tc.b, s1.Score, s2.Score)
			}
			for _, dir := range [][2]string{{tc.a, tc.b}, {tc.b, tc.a}} {
				idx := BuildIndex([]string{dir[1]}, iopts)
				min80 := iopts.Match
				min80.MinScore = 0.80
				if hits := idx.SearchWithOptions(dir[0], 1, min80); len(hits) != 0 {
					t.Errorf("Index MinScore=0.80 must reject (%q -> %q), got %+v", dir[0], dir[1], hits)
				}
			}
		}
	}
}

func TestPhoneticRulesV7AuditRegressions(t *testing.T) {
	ent := DefaultMatchOptions()
	prod := ProductMatchOptions()

	// P1 #1: Cross-script alphabet switch must not bypass residual, channel-name, or paren guards,
	// including shared parenthetical acronyms paired with an additional non-acronym qualifier.
	crossNegs := []struct {
		a, b   string
		maxScr float64
	}{
		{"Чехол для смартфона POCO", "Чехол для смартфона Найк", 0.70},
		{"Аэрогриль DEMIAND Duos", "Аэрогриль Демианд Сандерс", 0.70},
		{"Телеграм-канал", "Телеграм-канал RT", 0.78},
		{"Телеграм-канал", "Telegram-канал RT", 0.78},
		{"Телеграм-канал", "Telegram channel RT", 0.78},
		{"Telegram-канал", "Телеграм-канал RT", 0.78},
		{"Telegram Channel", "Telegram Channel RT", 0.78},
		{"Official Telegram Channel", "Official Telegram Channel RT", 0.78},
		{"Official Telegram Channel for International News", "Official Telegram Channel for International News RT", 0.78},
		{
			"Official Telegram Channel for International News and Analysis from the United Nations Department of Economic and Social Affairs covering Sustainable Development Climate Policy Global Health Education Human Rights and International Trade Research",
			"Official Telegram Channel for International News and Analysis from the United Nations Department of Economic and Social Affairs covering Sustainable Development Climate Policy Global Health Education Human Rights and International Trade Research RT",
			0.79,
		},
		{"Северный региональный научный центр", "Северный региональный научный центр (London)", 0.78},
		{"Северный региональный научный центр (СРНЦ)", "Северный региональный научный центр (СРНЦ) (London)", 0.78},
		{"Северный региональный научный центр (СРНЦ)", "Северный региональный научный центр (СРНЦ) (Восток)", 0.78},
		{"Северный региональный научный центр (СРНЦ)", "Северный региональный научный центр (СРНЦ) (Юг)", 0.78},
		{"Северный региональный научный центр (Москва)", "Северный региональный научный центр (Омск)", 0.78},
		{"Детская поликлиника (Малиновка)", "Детская поликлиника (Калиновка)", 0.78},
		{"Городская больница (Ульяновск)", "Городская больница (Ульяновка)", 0.78},
		{"Северный региональный научный центр (СРНЦ)", "Северный региональный научный центр (Восток)", 0.78},
		{"Северный региональный научный центр (СРНЦ)", "Северный региональный научный центр (SRNC) (London)", 0.78},
	}
	for _, tc := range crossNegs {
		for _, opts := range []MatchOptions{ent, prod} {
			s1 := Score(tc.a, tc.b, opts)
			s2 := Score(tc.b, tc.a, opts)
			if s1.Score >= tc.maxScr || s2.Score >= tc.maxScr {
				t.Errorf("cross guard bypass (%q, %q): %.4f / %.4f, want < %.2f (bd=%+v)", tc.a, tc.b, s1.Score, s2.Score, tc.maxScr, s1.Breakdown)
			}
			if math.Abs(s1.Score-s2.Score) > 1e-9 {
				t.Errorf("symmetry mismatch (%q, %q): %.6f vs %.6f", tc.a, tc.b, s1.Score, s2.Score)
			}
		}
		for _, dir := range [][2]string{{tc.a, tc.b}, {tc.b, tc.a}} {
			for _, iopts := range []IndexOptions{DefaultIndexOptions(), ProductIndexOptions()} {
				idx := BuildIndex([]string{dir[1]}, iopts)
				hits := idx.Search(dir[0], 1)
				want := Score(dir[0], dir[1], iopts.Match)
				if len(hits) != 1 || math.Abs(hits[0].Score-want.Score) > 1e-9 || hits[0].Breakdown != want.Breakdown {
					t.Errorf("Index/Score parity (%q -> %q): hits=%+v want=%+v", dir[0], dir[1], hits, want)
				}
				min80 := iopts.Match
				min80.MinScore = 0.80
				if filtered := idx.SearchWithOptions(dir[0], 1, min80); len(filtered) != 0 {
					t.Errorf("MinScore=0.80 must reject (%q -> %q), got %+v", dir[0], dir[1], filtered)
				}
			}
		}
	}
	// Positive cross-script and parenthetical acronym controls must remain above threshold in both directions & Index
	for _, tc := range []struct {
		a, b   string
		minScr float64
	}{
		{"Чехол для смартфона POCO", "Чехол для смартфона Поко", 0.99},
		{"Телеграм-канал", "Telegram-канал", 0.99},
		{"Телеграм-канал", "Telegram channel", 0.90},
		{"Северный региональный научный центр", "Северный региональный научный центр (СРНЦ)", 0.90},
		{"Северный региональный научный центр (СРНЦ)", "Северный региональный научный центр (SRNC)", 0.90},
		{"Государственное Собрание (Ил Тумэн)", "Государственное Собрание (Ил Тумен)", 0.90},
	} {
		for _, iopts := range []IndexOptions{DefaultIndexOptions(), ProductIndexOptions()} {
			for _, dir := range [][2]string{{tc.a, tc.b}, {tc.b, tc.a}} {
				sr := Score(dir[0], dir[1], iopts.Match)
				idx := BuildIndex([]string{dir[1]}, iopts)
				hits := idx.Search(dir[0], 1)
				if sr.Score < tc.minScr || sr.Breakdown.NumericPenalty != 0 || len(hits) != 1 || math.Abs(hits[0].Score-sr.Score) > 1e-9 {
					t.Errorf("positive control (%q -> %q): sr=%+v hits=%+v, want >= %.2f with NumericPenalty=0", dir[0], dir[1], sr, hits, tc.minScr)
				}
			}
		}
	}

	// P1 #2: Diacritic legal suffix ("Газпрон Sàrl") must yield bit-identical ScoreResult across
	// Score, ScorePrepared(Prepare), ScorePrepared(Prepared{Raw}), and Index.Search (incl. MinScore=0.83).
	{
		q, doc := "Газпром", "Газпрон Sàrl"
		srDirect := Score(q, doc, ent)
		srPrep := ScorePrepared(Prepare(q, ent), Prepare(doc, ent), ent)
		srRaw := ScorePrepared(Prepared{Raw: q}, Prepared{Raw: doc}, ent)
		idx := BuildIndex([]string{doc}, DefaultIndexOptions())
		hits := idx.Search(q, 1)
		if len(hits) != 1 {
			t.Fatalf("Index(%q).Search(%q) returned %d hits, want 1", doc, q, len(hits))
		}
		if srDirect != srPrep || srDirect != srRaw ||
			math.Abs(hits[0].Score-srDirect.Score) > 1e-12 || hits[0].Breakdown != srDirect.Breakdown {
			t.Errorf("diacritic legal suffix parity mismatch: direct=%+v prep=%+v raw=%+v idx=%+v",
				srDirect, srPrep, srRaw, hits[0])
		}
		filterOpts := ent
		filterOpts.MinScore = 0.83
		hits83 := idx.SearchWithOptions(q, 1, filterOpts)
		want83 := srDirect.Score >= 0.83
		if (len(hits83) == 1) != want83 {
			t.Errorf("MinScore=0.83 filter mismatch: idx hits=%d wantMatch=%v (score=%.6f)", len(hits83), want83, srDirect.Score)
		}
	}

	// P1 #3: Bidirectional series join ("Кабель USB-C" <-> "Кабель USBC"), word-order invariance
	// ("J Smith" <-> "Smith J"), and context-aware "Type A" vs English article "Rent a Car".
	for _, tc := range []struct {
		a, b   string
		minScr float64
	}{
		{"Кабель USB-C", "Кабель USBC", 0.88},
		{"Кабель Type-C", "Кабель TypeC", 0.88},
		{"J Smith", "Smith J", 0.90},
		{"Rent a Car", "Rent a Car", 0.99},
	} {
		for _, opts := range []MatchOptions{ent, prod} {
			sr := Score(tc.a, tc.b, opts)
			if sr.Score < tc.minScr || sr.Breakdown.NumericPenalty != 0 {
				t.Errorf("series positive (%q, %q): got %+v, want >= %.2f and NumericPenalty=0", tc.a, tc.b, sr, tc.minScr)
			}
		}
	}
	for _, tc := range []struct {
		a, b   string
		maxScr float64
	}{
		{"Кабель USB Type A черный", "Кабель USB Type черный", 0.78},
		{"USB Type A Cable", "USB Type C Cable", 0.70},
		{"USB A", "USB C", 0.65},
	} {
		for _, opts := range []MatchOptions{ent, prod} {
			sr := Score(tc.a, tc.b, opts)
			if sr.Score >= tc.maxScr || sr.Breakdown.NumericPenalty == 0 {
				t.Errorf("series negative (%q, %q): got %+v, want < %.2f with penalty", tc.a, tc.b, sr, tc.maxScr)
			}
		}
	}

	// P2 #1 & #2: Nested/unclosed parens, legal suffix in parens under product profile, and "про" after single digit.
	if sr := Score(
		"Московское государственное законодательное собрание",
		"Московское государственное законодательное собрание ((МГЗС) Восток)",
		ent,
	); sr.Score >= 0.78 || sr.Breakdown.NumericPenalty == 0 {
		t.Errorf("nested paren qualifier must be penalized, got %+v", sr)
	}
	if sr := Score("Государственное Собрание", "Государственное Собрание (Ил Тумэн", ent); sr.Score >= 0.75 || sr.Breakdown.NumericPenalty == 0 {
		t.Errorf("unclosed paren qualifier must be penalized, got %+v", sr)
	}
	if sr := Score("Beta Association (GmbH)", "Beta Association", prod); sr.Breakdown.NumericPenalty != 0 {
		t.Errorf("legal form in parens under product profile must not trigger paren penalty, got %+v", sr)
	}
	if sr := Score("Книга 2 про космос", "Книга 2 о космосе", ent); sr.Breakdown.NumericPenalty != 0 || sr.Score < 0.78 {
		t.Errorf("preposition 'про' after single digit must not trigger modifier penalty, got %+v", sr)
	}
	if sr := Score("поко х7 про черный", "POCO X7 Pro черный", prod); sr.Score < 0.99 || sr.Breakdown.NumericPenalty != 0 {
		t.Errorf("model code + 'про' + color must match without penalty, got %+v", sr)
	}

	// P1 #4: Bounded residual matching stays symmetric and fast on 16/32/64 differing tokens
	// both in direct Score and in Index reranking.
	for _, n := range []int{16, 32, 64} {
		var ba, bb strings.Builder
		ba.WriteString("brand")
		bb.WriteString("brand")
		for i := 0; i < n; i++ {
			ba.WriteString(" tok")
			ba.WriteByte(byte('a' + (i % 26)))
			ba.WriteByte(byte('0' + (i / 10)))
			ba.WriteByte(byte('0' + (i % 10)))
			bb.WriteString(" tok")
			bb.WriteByte(byte('a' + (i % 26)))
			bb.WriteByte(byte('0' + (i / 10)))
			bb.WriteByte(byte('0' + (i % 10)))
			ba.WriteByte('x')
			bb.WriteByte('y')
		}
		a, b := ba.String(), bb.String()
		s1 := Score(a, b, prod)
		s2 := Score(b, a, prod)
		if math.Abs(s1.Score-s2.Score) > 1e-9 {
			t.Errorf("long residual symmetry (n=%d): %.6f vs %.6f", n, s1.Score, s2.Score)
		}
		idx := BuildIndex([]string{b}, ProductIndexOptions())
		hits := idx.Search(a, 1)
		if len(hits) != 1 || math.Abs(hits[0].Score-s1.Score) > 1e-9 {
			t.Errorf("long residual Index/Score parity (n=%d): hits=%+v want=%.6f", n, hits, s1.Score)
		}
	}

	// Spelled acronym after 30+ shared tokens must cancel shared tokens before checking syllables.
	{
		shared := "alpha beta gamma delta epsilon zeta eta theta iota kappa lambda mu nu xi omicron pi rho sigma tau upsilon phi chi psi omega north south east west central global"
		posA, posB := shared+" BBC", shared+" Би-би-си"
		negB := shared + " Би-пи-си"
		for _, opts := range []MatchOptions{ent, prod} {
			if sr := Score(posA, posB, opts); sr.Score < 0.99 || sr.Breakdown.ShortPenalty != 0 {
				t.Errorf("long shared + BBC vs Би-би-си must match cleanly, got %+v", sr)
			}
			if sr := Score(posA, negB, opts); sr.Score >= 0.78 || sr.Breakdown.ShortPenalty == 0 {
				t.Errorf("long shared + BBC vs Би-пи-си must be penalized, got %+v", sr)
			}
		}
	}
}

func TestPhoneticRulesV8(t *testing.T) {
	if PhoneticRulesVersion < 8 {
		t.Fatalf("expected PhoneticRulesVersion>=8, got %d", PhoneticRulesVersion)
	}
	ent := DefaultMatchOptions()
	prod := ProductMatchOptions()

	// 1. Free-Zone legal suffix stripping (FZ-LLC, FZ-CO, FZ CO, FZCO, FZE) without stripping
	// model token "FZ" or bare standalone legal form "FZ-CO".
	for _, tc := range []struct{ in, want string }{
		{"Telegram FZ-LLC", "telegram"},
		{"Acme FZ-CO", "acme"},
		{"Acme FZ CO", "acme"},
		{"Acme FZ CO Ltd", "acme"},
		{"Acme FZCO", "acme"},
		{"Acme FZE", "acme"},
		{"FZ-CO", "fz"},
		{"Yamaha FZ", "yamaha fz"},
		{"Кристиа\u0301н Дио\u0301р", "кристиан диор"},
		{"и\u0306огурт", "йогурт"},
	} {
		if got := NormalizeEntity(tc.in, ent.Normalize); got != tc.want {
			t.Errorf("NormalizeEntity(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
	for _, form := range []string{"Acme FZ-CO", "Acme FZ CO", "Acme FZCO", "Acme FZ CO Ltd"} {
		if sr := Score(form, "Acme", ent); sr.Score < 0.9999 {
			t.Errorf("Score(%q, %q) = %.6f, want 1.0", form, "Acme", sr.Score)
		}
	}

	assertIndexParity := func(label, q, doc string, idxOpts IndexOptions, evalOpts *MatchOptions, want ScoreResult, requireHit bool) {
		t.Helper()
		idx := BuildIndex([]string{doc}, idxOpts)
		var hits []MatchResult
		if evalOpts == nil {
			hits = idx.Search(q, 1)
		} else {
			hits = idx.SearchWithOptions(q, 1, *evalOpts)
		}
		if len(hits) == 0 {
			if requireHit {
				t.Errorf("%s expected 1 hit for %q -> %q (score=%.6f), got 0", label, q, doc, want.Score)
			}
			return
		}
		if len(hits) != 1 || math.Abs(hits[0].Score-want.Score) > 1e-9 || hits[0].Breakdown != want.Breakdown {
			t.Errorf("%s mismatch %q -> %q: got=%+v want=%+v", label, q, doc, hits[0], want)
		}
		// Check MinScore boundary on exact score vs nextafter above it.
		var base MatchOptions
		if evalOpts != nil {
			base = *evalOpts
		} else {
			base = idxOpts.Match
		}
		if want.Score < 1.0 {
			eqOpts := base
			eqOpts.MinScore = want.Score
			if eqHits := idx.SearchWithOptions(q, 1, eqOpts); len(eqHits) != 1 {
				t.Errorf("%s MinScore==score dropped hit for %q -> %q (score=%.12f)", label, q, doc, want.Score)
			}
			hiOpts := base
			hiOpts.MinScore = math.Nextafter(want.Score, 1.0)
			if hiHits := idx.SearchWithOptions(q, 1, hiOpts); len(hiHits) != 0 {
				t.Errorf("%s MinScore>score kept hit for %q -> %q (score=%.12f)", label, q, doc, want.Score)
			}
		}
	}

	// 2. Entity-profile negative regressions (all must stay strictly < 0.80, symmetric, Index == Score).
	entNeg := [][2]string{
		// Single-word English final -er & -quire & consonant skeleton / voicing / length disparity
		{"crossover", "кроссовки"},
		{"Esquire", "Искра"},
		{"FEELZ", "Велес"},
		{"Mere", "мэрия"},
		{"CBOS", "КПСС"},
		{"ECHL", "ИГИЛ"},
		{"ICEYE", "Из.ru"},
		{"BluRadio", "Бурятия"},
		{"Antara", "Анталья"},
		{"BBCNews", "ПГНИУ"},
		{"Levita", "Ливия"},
		{"SOUTHCOM", "Следком"},
		{"Stampa", "Стамбул"},
		{"Parade", "Париж"},
		{"Tefal", "Тайвань"},
		// Cross-script 2-word vs 1-word subset compression
		{"California Post", "Калифорния"},
		{"Premier", "Матч Премьер"},
		{"Daily Карелия", "Карелия"},
		{"FlyOne Armenia", "Армения"},
		{"RT France", "Франция"},
		{"Telegram FZ-LLC", "ЧП Сочи / Telegram"},
		// Cross-script multi-word residual conflict & fused compound conflict
		{"Gemi Trafık", "СитиТрафик"},
		{"RT France", "МИД Франции"},
		{"Daily Карелия", "Daily Caller"},
		{"bank.yuga.ru", "Инго Банк"},
		{"Лос-Анджелес Лейкерс", "Los Angeles Times"},
		{"Alta Banka", "Альфа-банк"},
		{"Taction Technology", "Т-Технологии"},
		{"Kaspersky GReAT", "Красноярский край"},
		{"МТС-банк", "Deutsche Bank"},
		// Same-script distinct acronyms (both UPPER and lowercase consonant forms)
		{"Главное управление МЧС России по Московской области", "Главное управление МВД России по Московской области"},
		{"главное управление мчс россии по московской области", "главное управление мвд россии по московской области"},
		{"МЧС России", "МВД России"},
		{"мчс россии", "мвд россии"},
		// Everyday distinct head nouns (applies in both entity and product)
		{"умные весы xiaomi", "умные часы xiaomi"},
	}
	for _, p := range entNeg {
		ab := Score(p[0], p[1], ent)
		ba := Score(p[1], p[0], ent)
		if math.Abs(ab.Score-ba.Score) > 1e-9 {
			t.Errorf("entity symmetry mismatch %q <-> %q: %.6f vs %.6f", p[0], p[1], ab.Score, ba.Score)
		}
		if ab.Score >= 0.80 {
			t.Errorf("entity FP regression %q <-> %q: got %.4f (want < 0.80), bd=%+v", p[0], p[1], ab.Score, ab.Breakdown)
		}
		// Pairs sharing a normalized token must always be retrieved by the index.
		ta, tb := strings.Fields(NormalizeEntity(p[0], ent.Normalize)), strings.Fields(NormalizeEntity(p[1], ent.Normalize))
		sharedTok := false
		for _, a := range ta {
			for _, b := range tb {
				if a == b && len([]rune(a)) >= 3 {
					sharedTok = true
				}
			}
		}
		assertIndexParity("entity fwd", p[0], p[1], DefaultIndexOptions(), nil, ab, sharedTok)
		assertIndexParity("entity rev", p[1], p[0], DefaultIndexOptions(), nil, ab, sharedTok)
	}

	// 3. Entity-profile positive invariants (true equals, combining accent, OAO, French -er,
	// German v/f, symmetric articles, compounds).
	entPos := []struct {
		a, b string
		min  float64
	}{
		{"Telegram FZ-LLC", "Telegram", 0.99},
		{"Acme FZ-CO", "Acme", 0.99},
		{"Acme FZ CO", "Acme", 0.99},
		{"Кристиа\u0301н Дио\u0301р", "Christian Dior", 0.92},
		{"Čapek", "Чапек", 0.99},
		{"C\u030Capek", "Чапек", 0.99},
		{"S\u030Ckoda", "Шкода", 0.99},
		{"Franc\u0327ois", "Франсуа", 0.85},
		{"Ka\u0308rcher", "Керхер", 0.85},
		{"OAO Атомэнергопром", "Атомэнергопром", 0.95},
		{"ChitaMedia", "chitamedia.su", 0.99},
		{"Doctor Питера", "doctorpiter.ru", 0.90},
		{"ИА UssurMedia", "UssurMedia.ru", 0.90},
		{"ChitaMedia", "ИА ChitaMedia", 0.90},
		{"Financial Times (FT)", "Financial Times", 0.90},
		{"Daily Telegraph", "The Daily Telegraph", 0.88},
		{"Federal Reserve System", "Федеральная резервная система", 0.82},
		{"The Independent", "Индепендент", 0.85},
		{"Суши шоп", "Sushishop", 0.85},
		{"Volkswagen", "Фольксваген", 0.85},
		{"Garnier", "Гарнье", 0.80},
		{"Rocher", "Роше", 0.80},
		{"Peugeot", "пежо", 0.72},
		{"Renault", "рено", 0.75},
		{"LG", "элджи", 0.95},
		{"Лос-Текес", "Los Teques", 0.99},
		{"Ла-Серена", "La Serena", 0.99},
		{"Канзас-Сити", "Kansas City", 0.99},
		{"Соллерс", "Sollers JSC", 0.90},
		{"Коносу", "Kōnosu-shi", 0.90},
		{"Эль-Амара", "Amarah", 0.88},
	}
	for _, tc := range entPos {
		ab := Score(tc.a, tc.b, ent)
		ba := Score(tc.b, tc.a, ent)
		if math.Abs(ab.Score-ba.Score) > 1e-9 {
			t.Errorf("entity pos symmetry mismatch %q <-> %q: %.6f vs %.6f", tc.a, tc.b, ab.Score, ba.Score)
		}
		if ab.Score < tc.min {
			t.Errorf("entity positive regression %q <-> %q: got %.4f (want >= %.2f), bd=%+v", tc.a, tc.b, ab.Score, tc.min, ab.Breakdown)
		}
		if tc.a == "Кристиа\u0301н Дио\u0301р" || tc.a == "C\u030Capek" || tc.a == "Čapek" || tc.a == "S\u030Ckoda" || tc.a == "OAO Атомэнергопром" || tc.a == "Acme FZ-CO" {
			assertIndexParity("entity pos fwd", tc.a, tc.b, DefaultIndexOptions(), nil, ab, true)
			assertIndexParity("entity pos rev", tc.b, tc.a, DefaultIndexOptions(), nil, ab, true)
		}
	}
	// Exact NFC == NFD equivalence for phonetically significant diacritics (both Score and Index.Search).
	for _, pair := range [][3]string{
		{"Čapek", "C\u030Capek", "Чапек"},
		{"Škoda", "S\u030Ckoda", "Шкода"},
		{"Žižek", "Z\u030Ciz\u030Cek", "Жижек"},
		{"Kärcher", "Ka\u0308rcher", "Керхер"},
		{"François", "Franc\u0327ois", "Франсуа"},
	} {
		nfc := Score(pair[0], pair[2], ent)
		nfd := Score(pair[1], pair[2], ent)
		if math.Abs(nfc.Score-nfd.Score) > 1e-9 || nfc.Breakdown != nfd.Breakdown {
			t.Errorf("NFC vs NFD mismatch for %q / %q vs %q: %+v vs %+v", pair[0], pair[1], pair[2], nfc, nfd)
		}
		assertIndexParity("NFD pos fwd", pair[1], pair[2], DefaultIndexOptions(), nil, nfd, true)
		assertIndexParity("NFD pos rev", pair[2], pair[1], DefaultIndexOptions(), nil, nfd, true)
	}

	// 4. Product-profile negative regressions (series code, audience conflict, extra Latin qualifier, role noun).
	prodNeg := [][2]string{
		{"газонокосилка husqvarna", "газонокосилка husqvarna lc"},
		{"adidas кроссовки", "adidas kids кроссовки"},
		{"умные весы xiaomi", "умные часы xiaomi"},
		{"crossover", "кроссовки"},
		{"honor magic 8 pro", "honor 8 pro"},
		{"куртка мужская зима", "куртка женская зима"},
	}
	for _, p := range prodNeg {
		ab := Score(p[0], p[1], prod)
		ba := Score(p[1], p[0], prod)
		if math.Abs(ab.Score-ba.Score) > 1e-9 {
			t.Errorf("product symmetry mismatch %q <-> %q: %.6f vs %.6f", p[0], p[1], ab.Score, ba.Score)
		}
		if ab.Score >= 0.75 {
			t.Errorf("product FP regression %q <-> %q: got %.4f (want < 0.75), bd=%+v", p[0], p[1], ab.Score, ab.Breakdown)
		}
		requireProdHit := p[0] != "crossover"
		assertIndexParity("product fwd", p[0], p[1], ProductIndexOptions(), nil, ab, requireProdHit)
		assertIndexParity("product rev", p[1], p[0], ProductIndexOptions(), nil, ab, requireProdHit)
		// Verify runtime SearchWithOptions switching from entity index to product options.
		assertIndexParity("entity->product fwd", p[0], p[1], DefaultIndexOptions(), &prod, ab, requireProdHit)
	}

	// 6. Long (>32 duplicate tokens) cross-script subset & residual symmetry + bounded complexity.
	{
		rep := strings.Repeat("alpha ", 40)
		a := rep + "California Post"
		b := rep + "Калифорния"
		ab := Score(a, b, ent)
		ba := Score(b, a, ent)
		if math.Abs(ab.Score-ba.Score) > 1e-9 || ab.Breakdown != ba.Breakdown {
			t.Errorf("long cross subset symmetry mismatch: %+v vs %+v", ab, ba)
		}
		assertIndexParity("long cross subset", a, b, DefaultIndexOptions(), nil, ab, true)
	}

	// 5. Product-profile positive invariants (fused audience token, typo + inflection, cross-script category).
	prodPos := []struct {
		a, b string
		min  float64
	}{
		{"кидс бокс", "кидсбокс", 0.80},
		{"подарки для денщин", "подарки женщинам", 0.65},
		{"подарки для женщин", "подарки женщинам", 0.68},
		{"adidas kids", "адидас кидс", 0.90},
		{"Associated Press (AP)", "Associated Press", 0.90},
		{"Lenovo tablet", "Lenovo планшет", 0.65},
		{"Apple watch", "Apple часы", 0.65},
	}
	for _, tc := range prodPos {
		ab := Score(tc.a, tc.b, prod)
		ba := Score(tc.b, tc.a, prod)
		if math.Abs(ab.Score-ba.Score) > 1e-9 {
			t.Errorf("product pos symmetry mismatch %q <-> %q: %.6f vs %.6f", tc.a, tc.b, ab.Score, ba.Score)
		}
		if ab.Score < tc.min {
			t.Errorf("product positive regression %q <-> %q: got %.4f (want >= %.2f), bd=%+v", tc.a, tc.b, ab.Score, tc.min, ab.Breakdown)
		}
	}
}

func TestPhoneticRulesV9(t *testing.T) {
	if PhoneticRulesVersion < 9 {
		t.Fatalf("expected PhoneticRulesVersion>=9, got %d", PhoneticRulesVersion)
	}
	ent := DefaultMatchOptions()
	prod := ProductMatchOptions()

	assertParity := func(label, q, doc string, idxOpts IndexOptions, evalOpts *MatchOptions, want ScoreResult, requireHit bool) {
		t.Helper()
		idx := BuildIndex([]string{doc}, idxOpts)
		var hits []MatchResult
		if evalOpts == nil {
			hits = idx.Search(q, 1)
		} else {
			hits = idx.SearchWithOptions(q, 1, *evalOpts)
		}
		if len(hits) == 0 {
			if requireHit {
				t.Errorf("%s expected 1 hit for %q -> %q (score=%.6f), got 0", label, q, doc, want.Score)
			}
			return
		}
		if len(hits) != 1 || math.Abs(hits[0].Score-want.Score) > 1e-9 || hits[0].Breakdown != want.Breakdown {
			t.Errorf("%s mismatch %q -> %q: got=%+v want=%+v", label, q, doc, hits[0], want)
		}
		base := idxOpts.Match
		if evalOpts != nil {
			base = *evalOpts
		}
		if want.Score < 1.0 {
			eqOpts := base
			eqOpts.MinScore = want.Score
			if len(idx.SearchWithOptions(q, 1, eqOpts)) != 1 {
				t.Errorf("%s MinScore==score dropped hit for %q -> %q", label, q, doc)
			}
			hiOpts := base
			hiOpts.MinScore = math.Nextafter(want.Score, 1.0)
			if len(idx.SearchWithOptions(q, 1, hiOpts)) != 0 {
				t.Errorf("%s MinScore>score kept hit for %q -> %q", label, q, doc)
			}
		}
	}

	// 1. Extended safe domain stripping (only after '.', leaving space-separated "Samsung TV" intact).
	for _, tc := range []struct{ in, want string }{
		{"Tsargrad.tv", "tsargrad"},
		{"example.io", "example"},
		{"t.me", "t.me"}, // 1-rune stem before .me must NOT be stripped
		{"brand.me", "brand"},
		{"radio.fm", "radio"},
		{"shop.by", "shop"},
		{"bank.kz", "bank"},
		{"tool.ai", "tool"},
		{"Samsung TV", "samsung tv"},
	} {
		if got := NormalizeEntity(tc.in, ent.Normalize); got != tc.want {
			t.Errorf("NormalizeEntity(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}

	// 2. Entity false positives fixed in rules v9.
	entNeg := []struct {
		a, b string
		max  float64
		req  bool
	}{
		{"bogart", "Бакор", 0.70, true},
		{"Jacques Bogart", "Бакор", 0.70, false},
		{"WomanHit", "Оман", 0.70, false},
		{"Yonhap", "ЯНАО", 0.70, false},
		{"WABC", "АО «ФПК»", 0.70, false},
		{"valeriya", "Вильярреал", 0.76, false},
		{"Ъ-Волга", "Volga", 0.79, true},
	}
	for _, tc := range entNeg {
		ab := Score(tc.a, tc.b, ent)
		ba := Score(tc.b, tc.a, ent)
		if math.Abs(ab.Score-ba.Score) > 1e-9 || ab.Breakdown != ba.Breakdown {
			t.Errorf("symmetry mismatch %q <-> %q: %+v vs %+v", tc.a, tc.b, ab, ba)
		}
		if ab.Score >= tc.max {
			t.Errorf("v9 FP regression %q <-> %q: got %.4f (want < %.2f), bd=%+v", tc.a, tc.b, ab.Score, tc.max, ab.Breakdown)
		}
		assertParity("ent neg fwd", tc.a, tc.b, DefaultIndexOptions(), nil, ab, tc.req)
		assertParity("ent neg rev", tc.b, tc.a, DefaultIndexOptions(), nil, ab, tc.req)
	}

	// 3. Entity positive invariants (French silent -t, German silent h, .tv domain, non-French -rt/-st).
	entPos := []struct {
		a, b string
		min  float64
	}{
		{"Tsargrad.tv", "Царьград", 0.99},
		{"bogart", "Богарт", 0.99},
		{"Brest", "Брест", 0.99},
		{"Smart", "Смарт", 0.99},
		{"Tissot", "тиссо", 0.99},
		{"Laurent", "лоран", 0.90},
		{"Chevrolet", "шевроле", 0.99},
		{"Peugeot", "пежо", 0.72},
		{"Renault", "рено", 0.75},
		{"Sennheiser", "зенхайзер", 0.99},
		{"Liebherr", "либхер", 0.99},
	}
	for _, tc := range entPos {
		ab := Score(tc.a, tc.b, ent)
		ba := Score(tc.b, tc.a, ent)
		if math.Abs(ab.Score-ba.Score) > 1e-9 {
			t.Errorf("pos symmetry %q <-> %q: %.6f vs %.6f", tc.a, tc.b, ab.Score, ba.Score)
		}
		if ab.Score < tc.min {
			t.Errorf("v9 pos regression %q <-> %q: got %.4f (want >= %.2f)", tc.a, tc.b, ab.Score, tc.min)
		}
	}

	// 4. Product profile fixes: parenthetical acronyms not penalized as 2-letter series;
	// direct-hyphen-bound 2-letter SKU prefixes before >=3 digits ("AS-2000", "IS-250").
	for _, tc := range []struct {
		a, b string
		min  float64
	}{
		{"The Financial Times (FT)", "The Financial Times", 0.90},
		{"Financial Times (FT)", "Financial Times", 0.90},
		{"Electrolux ECH/AS-2000", "Electrolux ECH/AS2000", 0.99},
		{"Electrolux ECH/AS-2000W", "Electrolux ECH/AS2000W", 0.99},
		{"AS-2000W", "AS2000W", 0.99},
		{"AS-2000 K", "AS2000K", 0.99},
		{"Lexus IS-250", "Lexus IS250", 0.99},
	} {
		ab := Score(tc.a, tc.b, prod)
		ba := Score(tc.b, tc.a, prod)
		if math.Abs(ab.Score-ba.Score) > 1e-9 || ab.Breakdown != ba.Breakdown {
			t.Errorf("prod symmetry %q <-> %q: %+v vs %+v", tc.a, tc.b, ab, ba)
		}
		if ab.Score < tc.min {
			t.Errorf("prod pos regression %q <-> %q: got %.4f (want >= %.2f), bd=%+v", tc.a, tc.b, ab.Score, tc.min, ab.Breakdown)
		}
		assertParity("prod pos fwd", tc.a, tc.b, ProductIndexOptions(), nil, ab, true)
		assertParity("prod pos rev", tc.b, tc.a, ProductIndexOptions(), nil, ab, true)
		assertParity("ent->prod", tc.a, tc.b, DefaultIndexOptions(), &prod, ab, true)
	}
	if sr := Score("газонокосилка husqvarna", "газонокосилка husqvarna lc", prod); sr.Score >= 0.70 {
		t.Errorf("husqvarna vs lc should still be penalized, got %.4f", sr.Score)
	}
	// Non-acronym parenthetical series must preserve positional order ("Husqvarna (LC) пила" == "Husqvarna LC пила").
	hqParen := Score("Husqvarna (LC) пила", "Husqvarna пила", prod)
	hqPlain := Score("Husqvarna LC пила", "Husqvarna пила", prod)
	if math.Abs(hqParen.Breakdown.NumericPenalty-hqPlain.Breakdown.NumericPenalty) > 1e-9 || hqParen.Breakdown.NumericPenalty < 0.27 {
		t.Errorf("paren series penalty mismatch: paren=%.4f plain=%.4f (want 0.28)", hqParen.Breakdown.NumericPenalty, hqPlain.Breakdown.NumericPenalty)
	}
	if math.Abs(hqParen.Score-hqPlain.Score) > 1e-9 || hqParen.Score >= 0.70 {
		t.Errorf("paren series score mismatch: paren=%.4f plain=%.4f", hqParen.Score, hqPlain.Score)
	}
	// Mixed acronym + non-acronym parentheses keep positional context for the series token.
	ftMix := Score("Financial Times (FT) (LC) edition", "Financial Times edition", prod)
	if ftMix.Breakdown.NumericPenalty < 0.27 {
		t.Errorf("mixed (FT) (LC) series penalty lost: got %.4f (want 0.28)", ftMix.Breakdown.NumericPenalty)
	}
	if sr := Score("2-in-1", "2in1", prod); sr.Score >= 0.70 {
		t.Errorf("2-in-1 must not compact 'in-1', got %.4f", sr.Score)
	}
	if sr := Score("Electrolux ECH/AS-2000", "Electrolux ECH/AS-2500", prod); sr.Score >= 0.70 {
		t.Errorf("different AS model numbers must still conflict, got %.4f", sr.Score)
	}
	if sr := Score("AS-2000W", "AS-2500W", prod); sr.Score >= 0.70 {
		t.Errorf("different AS-2000W/AS-2500W numbers must still conflict, got %.4f", sr.Score)
	}
	// Direct monotonicity check around 0.64 and 0.74 for crossMediumConsonantCompress.
	pa := Prepare("bogart", ent)
	pb := Prepare("Бакор", ent)
	prev := -1.0
	for step := 60; step <= 100; step++ {
		raw := float64(step) / 100.0
		got := crossMediumConsonantCompress(pa, pb, raw)
		if got < prev-1e-12 {
			t.Fatalf("crossMediumConsonantCompress non-monotonic at %.2f: %.6f < %.6f", raw, got, prev)
		}
		prev = got
	}
}

func TestPhoneticRulesV10(t *testing.T) {
	if PhoneticRulesVersion < 10 {
		t.Fatalf("expected PhoneticRulesVersion>=10, got %d", PhoneticRulesVersion)
	}
	ent := DefaultMatchOptions()
	prod := ProductMatchOptions()

	assertParity := func(label, q, doc string, idxOpts IndexOptions, evalOpts *MatchOptions, want ScoreResult, requireHit bool) {
		t.Helper()
		idx := BuildIndex([]string{doc}, idxOpts)
		var hits []MatchResult
		if evalOpts == nil {
			hits = idx.Search(q, 1)
		} else {
			hits = idx.SearchWithOptions(q, 1, *evalOpts)
		}
		if len(hits) == 0 {
			if requireHit {
				t.Errorf("%s: Index.Search(%q -> %q) returned 0 hits (Score=%.4f)", label, q, doc, want.Score)
			}
			return
		}
		if len(hits) != 1 || math.Abs(hits[0].Score-want.Score) > 1e-9 || hits[0].Breakdown != want.Breakdown {
			t.Errorf("%s: parity mismatch %q -> %q: idx=%.6f (%+v) vs score=%.6f (%+v)",
				label, q, doc, hits[0].Score, hits[0].Breakdown, want.Score, want.Breakdown)
		}
		base := idxOpts.Match
		if evalOpts != nil {
			base = *evalOpts
		}
		if want.Score < 1.0 {
			eqOpts := base
			eqOpts.MinScore = want.Score
			if len(idx.SearchWithOptions(q, 1, eqOpts)) != 1 {
				t.Errorf("%s MinScore==score dropped hit for %q -> %q", label, q, doc)
			}
			hiOpts := base
			hiOpts.MinScore = math.Nextafter(want.Score, 1.0)
			if len(idx.SearchWithOptions(q, 1, hiOpts)) != 0 {
				t.Errorf("%s MinScore>score kept hit for %q -> %q", label, q, doc)
			}
		}
	}

	// 1. Mid-phrase prefix parenthetical acronyms & compound single-extra-letter acronyms.
	acronymPos := []struct {
		a, b string
		min  float64
	}{
		{"Ассоциация туроператоров России", "Ассоциация туроператоров России (АТОР)", 0.90},
		{"ассоциация туроператоров россии", "ассоциация туроператоров россии (атор)", 0.90},
		{"Верховный суд (ВС) России", "Верховный суд России", 0.90},
		{"верховный суд (вс) россии", "верховный суд россии", 0.90},
		{"Центральный банк (ЦБ) России", "Центральный банк России", 0.90},
		{"Московский нефтеперерабатывающий завод (МНПЗ)", "Московский нефтеперерабатывающий завод", 0.90},
		{"Амурский газохимический комплекс (АГХК)", "Амурский газохимический комплекс", 0.90},
		{"Центральный аэрогидродинамический институт (ЦАГИ)", "Центральный аэрогидродинамический институт", 0.90},
		{"Уральский электромеханический завод (УЭМЗ)", "Уральский электромеханический завод", 0.90},
		{"Федеральная служба охраны (ФСО)", "Федеральная служба охраны", 0.90},
		{"Financial Times (FT) edition", "Financial Times edition", 0.90},
		{"Государственное Собрание (Ил Тумэн)", "Государственное Собрание (Ил Тумен)", 0.98},
		{"Государственное Собрание (ИЛ ТУМЭН)", "Государственное Собрание (ИЛ ТУМЕН)", 0.98},
		{"ГОСУДАРСТВЕННОЕ СОБРАНИЕ (ИЛ ТУМЭН)", "ГОСУДАРСТВЕННОЕ СОБРАНИЕ (ИЛ ТУМЕН)", 0.98},
		{"Государственное Собрание (ЛОНДОН)", "Государственное Собрание (LONDON)", 0.99},
		{"Московский государственный университет имени М.В. Ломоносова", "Московский государственный университет имени Ломоносова", 0.95},
		{"Московский государственный университет имени Ломоносова", "Московский государственный университет имени Ломаносова", 0.95},
		{"Московский государственный университет имени Михаила Ломоносова", "Московский государственный университет имени Ломоносова", 0.90},
		{"Московский государственный университет", "Московский государственный университет имени М.В. Ломоносова", 0.80},
		{"Московский государственный университет", "Московский государственный университет им. Ломоносова", 0.84},
	}
	for _, tc := range acronymPos {
		for _, mode := range []struct {
			name    string
			m       MatchOptions
			idxOpts IndexOptions
		}{
			{"ent", ent, DefaultIndexOptions()},
			{"prod", prod, ProductIndexOptions()},
		} {
			ab := Score(tc.a, tc.b, mode.m)
			ba := Score(tc.b, tc.a, mode.m)
			if math.Abs(ab.Score-ba.Score) > 1e-9 || ab.Breakdown != ba.Breakdown {
				t.Errorf("%s symmetry %q <-> %q: %+v vs %+v", mode.name, tc.a, tc.b, ab, ba)
			}
			if ab.Score < tc.min || ab.Breakdown.NumericPenalty != 0 {
				t.Errorf("%s acronym pos %q <-> %q: got %.4f (numP=%.2f, want >= %.2f and numP=0)",
					mode.name, tc.a, tc.b, ab.Score, ab.Breakdown.NumericPenalty, tc.min)
			}
			assertParity(mode.name+" fwd", tc.a, tc.b, mode.idxOpts, nil, ab, true)
			assertParity(mode.name+" rev", tc.b, tc.a, mode.idxOpts, nil, ab, true)
		}
	}

	// Non-acronym parenthetical tokens (mid-phrase, wrong internal letter, trailing, repeated
	// acronyms, and 32 distinct shared tokens before a trailing diff) remain penalized.
	repAP := strings.Repeat("AP ", 32)
	var shared32 strings.Builder
	for i := 0; i < 32; i++ {
		shared32.WriteString("tok")
		shared32.WriteByte(byte('a' + i/26))
		shared32.WriteByte(byte('a' + i%26))
		shared32.WriteByte(' ')
	}
	for _, tc := range [][2]string{
		{"Ассоциация туроператоров России (ИТЭР)", "Ассоциация туроператоров России"},
		{"Ассоциация туроператоров России (АТЕР)", "Ассоциация туроператоров России"},
		{"Ассоциация туроператоров России (АТПР)", "Ассоциация туроператоров России"},
		{"Ассоциация туроператоров России (АТЕР)", "Ассоциация туроператоров России (АТОР)"},
		{"ассоциация туроператоров россии (атер)", "ассоциация туроператоров россии (атор)"},
		{"Ассоциация туроператоров России (АТАР)", "Ассоциация туроператоров России (АТОР)"},
		{"ассоциация туроператоров россии (атар)", "ассоциация туроператоров россии (атор)"},
		{"Московский государственный университет (МГУУ)", "Московский государственный университет"},
		{"Верховный суд (СП) России", "Верховный суд России"},
		{"Ассоциация туроператоров России (АТРМ)", "Ассоциация туроператоров России"},
		{"Государственное Собрание", "Государственное Собрание (Ил Тумэн)"},
		{"Financial Times (FT) (LC) edition", "Financial Times edition"},
		{"Associated Press (" + repAP + "North)", "Associated Press (" + repAP + "South)"},
		{"Associated Press (" + shared32.String() + "North)", "Associated Press (" + shared32.String() + "South)"},
	} {
		ab := Score(tc[0], tc[1], ent)
		ba := Score(tc[1], tc[0], ent)
		if math.Abs(ab.Score-ba.Score) > 1e-9 || ab.Breakdown != ba.Breakdown {
			t.Errorf("paren neg symmetry %q <-> %q: %+v vs %+v", tc[0], tc[1], ab, ba)
		}
		if ab.Score >= 0.78 || ab.Breakdown.NumericPenalty < 0.21 {
			t.Errorf("non-acronym paren must be penalized %q <-> %q: got %.4f (numP=%.2f)",
				tc[0], tc[1], ab.Score, ab.Breakdown.NumericPenalty)
		}
		assertParity("paren neg fwd", tc[0], tc[1], DefaultIndexOptions(), nil, ab, true)
	}

	// 2. Short cross-script M<->N restricted to labial assimilation before 'P', plus pronounced "dh".
	crossNeg := []struct {
		a, b string
		max  float64
		req  bool
	}{
		{"Атом", "Atan", 0.75, true},
		{"Bam", "Бан", 0.72, false},
		{"АО «Тандер»", "HeadHunter", 0.76, false},
	}
	for _, tc := range crossNeg {
		for _, mode := range []struct {
			name    string
			m       MatchOptions
			idxOpts IndexOptions
		}{
			{"ent", ent, DefaultIndexOptions()},
			{"prod", prod, ProductIndexOptions()},
		} {
			ab := Score(tc.a, tc.b, mode.m)
			ba := Score(tc.b, tc.a, mode.m)
			if math.Abs(ab.Score-ba.Score) > 1e-9 || ab.Breakdown != ba.Breakdown {
				t.Errorf("%s cross neg symmetry %q <-> %q: %+v vs %+v", mode.name, tc.a, tc.b, ab, ba)
			}
			if ab.Score >= tc.max {
				t.Errorf("%s cross neg %q <-> %q: got %.4f (want < %.2f), bd=%+v",
					mode.name, tc.a, tc.b, ab.Score, tc.max, ab.Breakdown)
			}
			assertParity(mode.name+" cneg fwd", tc.a, tc.b, mode.idxOpts, nil, ab, tc.req)
			assertParity(mode.name+" cneg rev", tc.b, tc.a, mode.idxOpts, nil, ab, tc.req)
		}
	}
	if sr := Score("Атом", "Atan", ent); sr.Breakdown.ShortPenalty < 0.19 {
		t.Errorf("Атом vs Atan ShortPenalty=%.2f, want >= 0.20", sr.Breakdown.ShortPenalty)
	}
	for _, tc := range []struct {
		a, b string
		min  float64
		req  bool
	}{
		{"HeadHunter", "Хэдхантер", 0.95, true},
		{"Dhaka", "Дакка", 0.99, true},
		{"Buddha", "Будда", 0.99, true},
		{"Dharwad", "Дхарвад", 0.99, true},
		{"Eindhoven", "Эйндховен", 0.99, true},
		{"Goldhofer", "Гольдхофер", 0.99, true},
		{"Gandhi", "Ганди", 0.80, true},
		{"Gandhinagar", "Гандинагар", 0.88, true},
		{"Simba", "Синба", 0.90, false}, // SIMPA vs SINPA shares no 3-gram in candidate retrieval
		{"Samba", "Санба", 0.90, false},
	} {
		for _, mode := range []struct {
			name    string
			m       MatchOptions
			idxOpts IndexOptions
		}{
			{"ent", ent, DefaultIndexOptions()},
			{"prod", prod, ProductIndexOptions()},
		} {
			ab := Score(tc.a, tc.b, mode.m)
			if ab.Score < tc.min {
				t.Errorf("%s cross pos %q <-> %q: got %.4f (want >= %.2f)", mode.name, tc.a, tc.b, ab.Score, tc.min)
			}
			assertParity(mode.name+" cpos fwd", tc.a, tc.b, mode.idxOpts, nil, ab, tc.req)
		}
	}

	// 3. Institutional role extra qualifiers (shared Russian public-institution nouns).
	instNeg := []struct {
		a, b string
		max  float64
	}{
		{"администрация Сочи", "администрация", 0.72},
		{"Алтайский государственный технический университет", "Алтайский государственный университет", 0.75},
		{"Апелляционный военный суд", "Апелляционный суд", 0.73},
		{"Арбитражный суд республики", "Арбитражный суд Республики Дагестан", 0.73},
		{"Аварийно-спасательная служба", "Аварийно-спасательная служба Ленобласти", 0.72},
		{"Береговая охрана", "Береговая охрана США", 0.76},
		{"береговая охрана", "береговая охрана сша", 0.76},
		{"Университет", "Университет ИТМО", 0.72},
		{"университет", "университет имени Ломоносова", 0.65},
		{"Алтайский государственный университет", "Алтайский государственный технический университет им. Ползунова", 0.70},
	}
	for _, tc := range instNeg {
		ab := Score(tc.a, tc.b, ent)
		ba := Score(tc.b, tc.a, ent)
		if math.Abs(ab.Score-ba.Score) > 1e-9 || ab.Breakdown != ba.Breakdown {
			t.Errorf("inst symmetry %q <-> %q: %+v vs %+v", tc.a, tc.b, ab, ba)
		}
		if ab.Score >= tc.max || ab.Breakdown.NumericPenalty < 0.11 {
			t.Errorf("inst neg %q <-> %q: got %.4f (numP=%.2f, want < %.2f)",
				tc.a, tc.b, ab.Score, ab.Breakdown.NumericPenalty, tc.max)
		}
		assertParity("inst fwd", tc.a, tc.b, DefaultIndexOptions(), nil, ab, true)
		assertParity("inst rev", tc.b, tc.a, DefaultIndexOptions(), nil, ab, true)
	}
	// 4. Canonical Russian eponymous dedication matrix ("имени" / "им."):
	// joined "М.В." vs spaced "М. В.", reversed "Ломоносова М.В.", full names, omitted vs conflicting initials,
	// multi-person conjunctions, leading initial "И.", single-side specific vs generic bases, and numeric phrases.
	const msuBase = "Московский государственный университет имени "
	dedPos := []struct {
		a, b string
		min  float64
	}{
		{msuBase + "М.В. Ломоносова", msuBase + "М. В. Ломоносова", 0.90},
		{msuBase + "М.В. Ломоносова", msuBase + "Ломоносова М.В.", 0.90},
		{msuBase + "М. В. Ломоносова", msuBase + "Ломоносова М. В.", 0.90},
		{msuBase + "Михаила Васильевича Ломоносова", msuBase + "М.В. Ломоносова", 0.80},
		{msuBase + "Михаила Васильевича Ломоносова", msuBase + "М. В. Ломоносова", 0.80},
		{msuBase + "Михаила Васильевича Ломоносова", msuBase + "Ломоносова М.В.", 0.80},
		{msuBase + "Михаила Васильевича Ломоносова", msuBase + "М. Ломоносова", 0.80},
		{msuBase + "Михаила Васильевича Ломоносова", msuBase + "Ломоносова", 0.80},
		{msuBase + "Михаила Ломоносова", msuBase + "М.В. Ломоносова", 0.80},
		{msuBase + "Михаила Ломоносова", msuBase + "Ломоносова", 0.90},
		{msuBase + "М. Ломоносова", msuBase + "М.В. Ломоносова", 0.80},
		{msuBase + "М. Ломоносова", msuBase + "Ломоносова", 0.80},
		{msuBase + "М.В. Ломоносова", msuBase + "Ломоносова", 0.90},
		{msuBase + "И. В. Ломоносова", msuBase + "Ивана Васильевича Ломоносова", 0.80},
		{"Детская музыкальная школа имени Михаила Ивановича Глинки", "Детская музыкальная школа имени Михаила И. Глинки", 0.90},
		{"Детская музыкальная школа имени Михаила И. Глинки", "Детская музыкальная школа имени М. И. Глинки", 0.90},
		{"Детская музыкальная школа им. Михаила И. Глинки", "Детская музыкальная школа им. М.И. Глинки", 0.90},
		{"Детская музыкальная школа имени Михаила И. Глинки (ДМШ)", "Детская музыкальная школа имени Михаила Ивановича Глинки (ДМШ)", 0.90},
		{msuBase + "Фёдора Достоевского", msuBase + "Федора Достоевского", 0.90},
		{msuBase + "Ломоносова", msuBase + "Ломаносова", 0.95},
		{"МГУ", "МГУ имени М.В. Ломоносова", 0.80},
		{"РЭУ", "РЭУ им. Г.В. Плеханова", 0.80},
		{"МГУ имени М.В. Ломоносова", "МГУ имени Ломоносова", 0.90},
		{"РЭУ им. Г.В. Плеханова", "РЭУ им. Плеханова", 0.90},
		{"РЭУ имени Г.В. Плеханова", "РЭУ имени Плеханова", 0.90},
		{"Московский государственный университет", "Московский государственный университет имени М.В. Ломоносова", 0.80},
		{"Московский государственный университет", "Московский государственный университет им. Ломоносова", 0.84},
	}
	for _, tc := range dedPos {
		for _, cased := range [][2]string{{tc.a, tc.b}, {strings.ToLower(tc.a), strings.ToLower(tc.b)}} {
			for _, mode := range []struct {
				name    string
				m       MatchOptions
				idxOpts IndexOptions
			}{
				{"ent", ent, DefaultIndexOptions()},
				{"prod", prod, ProductIndexOptions()},
			} {
				ab := Score(cased[0], cased[1], mode.m)
				ba := Score(cased[1], cased[0], mode.m)
				if math.Abs(ab.Score-ba.Score) > 1e-9 || ab.Breakdown != ba.Breakdown {
					t.Errorf("%s ded pos symmetry %q <-> %q: %+v vs %+v", mode.name, cased[0], cased[1], ab, ba)
				}
				if ab.Score < tc.min || ab.Breakdown.NumericPenalty != 0 {
					t.Errorf("%s ded pos %q <-> %q: got %.4f (numP=%.2f, want >= %.2f and numP=0)",
						mode.name, cased[0], cased[1], ab.Score, ab.Breakdown.NumericPenalty, tc.min)
				}
				// Exact parity when Raw is stripped on Prepared (for inputs without parentheses or dotted middle "И.").
				needsRaw := strings.Contains(cased[0], "(") || strings.Contains(cased[1], "(") ||
					strings.Contains(strings.ToLower(cased[0]), " и. ") || strings.Contains(strings.ToLower(cased[1]), " и. ")
				if !needsRaw {
					paNoRaw := Prepare(cased[0], mode.m)
					pbNoRaw := Prepare(cased[1], mode.m)
					paNoRaw.Raw = ""
					if got := ScorePrepared(paNoRaw, pbNoRaw, mode.m); math.Abs(got.Score-ab.Score) > 1e-9 {
						t.Errorf("%s ded pos no-Raw(a) mismatch %q <-> %q: %.6f vs %.6f", mode.name, cased[0], cased[1], got.Score, ab.Score)
					}
					pbNoRaw.Raw = ""
					if got := ScorePrepared(paNoRaw, pbNoRaw, mode.m); math.Abs(got.Score-ab.Score) > 1e-9 {
						t.Errorf("%s ded pos no-Raw(ab) mismatch %q <-> %q: %.6f vs %.6f", mode.name, cased[0], cased[1], got.Score, ab.Score)
					}
				}
				assertParity(mode.name+" ded pos fwd", cased[0], cased[1], mode.idxOpts, nil, ab, true)
				assertParity(mode.name+" ded pos rev", cased[1], cased[0], mode.idxOpts, nil, ab, true)
			}
		}
	}

	dedNeg := [][2]string{
		{"Университет имени Ломоносова", "Университет имени Баумана"},
		{msuBase + "Ломоносова", msuBase + "Баумана"},
		{msuBase + "М.В. Ломоносова", msuBase + "Н.Э. Баумана"},
		{msuBase + "М. В. Ломоносова", msuBase + "Н. Э. Ломоносова"},
		{msuBase + "М.В. Ломоносова", msuBase + "Н.Э. Ломоносова"},
		{msuBase + "М. В. Ломоносова", msuBase + "М. Э. Ломоносова"},
		{msuBase + "В. Ломоносова", msuBase + "М. Ломоносова"},
		{msuBase + "Петра Ломоносова", msuBase + "М. Ломоносова"},
		{msuBase + "Михаила Ломоносова", msuBase + "Максима Ломоносова"},
		{msuBase + "Ивана Ломоносова", msuBase + "Петра Ломоносова"},
		{msuBase + "Александра Довженко", msuBase + "Александры Довженко"},
		{msuBase + "Валентина Серова", msuBase + "Валентины Серова"},
		{msuBase + "Ивана Васильевича Глинки", msuBase + "Ивана Васильевны Глинки"},
		{"Детская музыкальная школа имени Михаила И. Глинки", "Детская музыкальная школа имени Михаила А. Глинки"},
		{"Детская музыкальная школа имени Михаила И. Глинки", "Детская музыкальная школа имени Михаила Петровича Глинки"},
		{msuBase + "Ломоносова", msuBase + "Ломоносова и Баумана"},
		{msuBase + "Баумана", msuBase + "Ломоносова и Баумана"},
		{"Московский государственный университет им. Ломоносова (МГУ)", "Московский государственный университет им. Баумана (МГУ)"},
	}
	for _, tc := range dedNeg {
		for _, cased := range [][2]string{{tc[0], tc[1]}, {strings.ToLower(tc[0]), strings.ToLower(tc[1])}} {
			for _, mode := range []struct {
				name    string
				m       MatchOptions
				idxOpts IndexOptions
			}{
				{"ent", ent, DefaultIndexOptions()},
				{"prod", prod, ProductIndexOptions()},
			} {
				ab := Score(cased[0], cased[1], mode.m)
				ba := Score(cased[1], cased[0], mode.m)
				if math.Abs(ab.Score-ba.Score) > 1e-9 || ab.Breakdown != ba.Breakdown {
					t.Errorf("%s ded neg symmetry %q <-> %q: %+v vs %+v", mode.name, cased[0], cased[1], ab, ba)
				}
				if ab.Score >= 0.78 || ab.Breakdown.NumericPenalty < 0.24 {
					t.Errorf("%s ded neg must be penalized %q <-> %q: got %.4f (numP=%.2f)",
						mode.name, cased[0], cased[1], ab.Score, ab.Breakdown.NumericPenalty)
				}
				if !strings.Contains(cased[0], "(") && !strings.Contains(cased[1], "(") {
					paNoRaw := Prepare(cased[0], mode.m)
					pbNoRaw := Prepare(cased[1], mode.m)
					paNoRaw.Raw, pbNoRaw.Raw = "", ""
					if got := ScorePrepared(paNoRaw, pbNoRaw, mode.m); math.Abs(got.Score-ab.Score) > 1e-9 {
						t.Errorf("%s ded neg no-Raw mismatch %q <-> %q: %.6f vs %.6f", mode.name, cased[0], cased[1], got.Score, ab.Score)
					}
				}
				assertParity(mode.name+" ded neg fwd", cased[0], cased[1], mode.idxOpts, nil, ab, true)
				assertParity(mode.name+" ded neg rev", cased[1], cased[0], mode.idxOpts, nil, ab, true)
			}
		}
	}
	// Bare generic single-word nouns do NOT absorb a dedication; numeric anniversary phrases keep numeric penalty.
	if sr := Score("завод", "завод имени Урицкого", ent); sr.Score >= 0.78 {
		t.Errorf("bare generic noun завод vs завод имени Урицкого should stay < 0.78, got %.4f", sr.Score)
	}
	if sr := Score("Завод имени 50-летия Октября", "Завод имени 60-летия Октября", ent); sr.Score >= 0.65 || sr.Breakdown.NumericPenalty < 0.44 {
		t.Errorf("numeric anniversary phrase lost numeric penalty: %.4f (numP=%.2f)", sr.Score, sr.Breakdown.NumericPenalty)
	}
	if sr := Score("Театр имени де Голля", "Театр имени Шарля Голля", ent); sr.Breakdown.NumericPenalty != 0 {
		t.Errorf("nobiliary particle 'де' must fall through without spurious dedication conflict, got numP=%.2f", sr.Breakdown.NumericPenalty)
	}

	// Institutional nouns must NOT trigger a 0.42 conflicting-role penalty against distinctRoleTokens.
	if sr := Score("Яндекс Такси", "Служба такси Яндекс", ent); sr.Breakdown.NumericPenalty != 0 {
		t.Errorf("Яндекс Такси vs Служба такси Яндекс triggered NumericPenalty=%.2f, want 0", sr.Breakdown.NumericPenalty)
	}
	// Preserved positive agency/prefix/legal pairs.
	// Note: "Министерство ..." + sovereign/regional qualifier moved to institutionalRoleTokens
	// in v0.5.8 (rules v13, aligned with суд/прокуратура/госдума/департамент/госавтоинспекция)
	// and is verified in TestPhoneticRulesV13.
	for _, tc := range []struct {
		a, b string
		min  float64
	}{
		{"Ассоциация туроператоров РФ", "Ассоциация туроператоров", 0.90},
		{"Альфа-Капитал", "УК «Альфа-Капитал»", 0.88},
		{"Безопасный город", "АПК «Безопасный город»", 0.86},
		{"ПАО Сбербанк", "Сбербанк", 0.99},
	} {
		if sr := Score(tc.a, tc.b, ent); sr.Score < tc.min {
			t.Errorf("preserved pos %q <-> %q: got %.4f (want >= %.2f)", tc.a, tc.b, sr.Score, tc.min)
		}
	}
}

func TestPhoneticRulesV11(t *testing.T) {
	if PhoneticRulesVersion < 11 {
		t.Fatalf("expected PhoneticRulesVersion>=11, got %d", PhoneticRulesVersion)
	}
	ent := DefaultMatchOptions()
	prod := ProductMatchOptions()

	assertParity := func(label, q, doc string, idxOpts IndexOptions, want ScoreResult, requireHit bool) {
		t.Helper()
		idx := BuildIndex([]string{doc}, idxOpts)
		hits := idx.Search(q, 1)
		if len(hits) == 0 {
			if requireHit {
				t.Errorf("%s Index.Search(%q -> %q): 0 hits, want score %.4f", label, q, doc, want.Score)
			}
			return
		}
		if len(hits) != 1 || math.Abs(hits[0].Score-want.Score) > 1e-9 || hits[0].Breakdown != want.Breakdown {
			t.Errorf("%s Index.Search(%q -> %q): got %+v, want %+v", label, q, doc, hits[0], want)
		}
	}

	assertNoRawParity := func(label, a, b string, m MatchOptions, want ScoreResult) {
		t.Helper()
		pa := Prepare(a, m)
		pb := Prepare(b, m)
		paEmpty := pa
		paEmpty.Raw = ""
		if got := ScorePrepared(paEmpty, pb, m); math.Abs(got.Score-want.Score) > 1e-9 || got.Breakdown != want.Breakdown {
			t.Errorf("%s no-Raw(a) %q <-> %q: got %+v, want %+v", label, a, b, got, want)
		}
		pbEmpty := pb
		pbEmpty.Raw = ""
		if got := ScorePrepared(pa, pbEmpty, m); math.Abs(got.Score-want.Score) > 1e-9 || got.Breakdown != want.Breakdown {
			t.Errorf("%s no-Raw(b) %q <-> %q: got %+v, want %+v", label, a, b, got, want)
		}
		if got := ScorePrepared(paEmpty, pbEmpty, m); math.Abs(got.Score-want.Score) > 1e-9 || got.Breakdown != want.Breakdown {
			t.Errorf("%s no-Raw(ab) %q <-> %q: got %+v, want %+v", label, a, b, got, want)
		}
	}

	// 1. Long Latin words (>= 6 runes) ending in consonant + "-is" pronounce final 's'
	// (no silent French "-s" key "SALARI" / "PALARI").
	for _, tc := range []struct {
		a, b string
		max  float64
	}{
		{`ГК "Солар"`, "Solaris", 0.79},
		{"Солар", "Solaris", 0.79},
		{"Полар", "Polaris", 0.79},
	} {
		for _, mode := range []struct {
			name    string
			m       MatchOptions
			idxOpts IndexOptions
		}{
			{"ent", ent, DefaultIndexOptions()},
			{"prod", prod, ProductIndexOptions()},
		} {
			ab := Score(tc.a, tc.b, mode.m)
			ba := Score(tc.b, tc.a, mode.m)
			if math.Abs(ab.Score-ba.Score) > 1e-9 || ab.Breakdown != ba.Breakdown {
				t.Errorf("%s long-is neg symmetry %q <-> %q: %+v vs %+v", mode.name, tc.a, tc.b, ab, ba)
			}
			if ab.Score >= tc.max {
				t.Errorf("%s long-is neg %q <-> %q: got %.4f (want < %.2f)", mode.name, tc.a, tc.b, ab.Score, tc.max)
			}
			assertNoRawParity(mode.name+" long-is neg", tc.a, tc.b, mode.m, ab)
			assertParity(mode.name+" long-is neg fwd", tc.a, tc.b, mode.idxOpts, ab, false)
			assertParity(mode.name+" long-is neg rev", tc.b, tc.a, mode.idxOpts, ab, false)
		}
	}

	for _, tc := range []struct {
		a, b string
		min  float64
	}{
		{"Солярис", "Solaris", 0.99},
		{"Поларис", "Polaris", 0.99},
		{"Новартис", "Novartis", 0.99},
		{"Генезис", "Genesis", 0.99},
		{"Луи", "Louis", 0.99},
		{"Пари", "Paris", 0.99},
		{"Париж", "Paris", 0.90},
		{"Дени", "Denis", 0.99},
		{"Кале", "Calais", 0.99},
		{"Дюбуа", "Dubois", 0.88},
		{"Франсуа", "François", 0.90},
		{"Ив Роше", "Yves Rocher", 0.82},
	} {
		ab := Score(tc.a, tc.b, ent)
		ba := Score(tc.b, tc.a, ent)
		if math.Abs(ab.Score-ba.Score) > 1e-9 || ab.Breakdown != ba.Breakdown {
			t.Errorf("is pos symmetry %q <-> %q: %+v vs %+v", tc.a, tc.b, ab, ba)
		}
		if ab.Score < tc.min {
			t.Errorf("is pos %q <-> %q: got %.4f (want >= %.2f)", tc.a, tc.b, ab.Score, tc.min)
		}
		assertParity("is pos fwd", tc.a, tc.b, DefaultIndexOptions(), ab, true)
		assertParity("is pos rev", tc.b, tc.a, DefaultIndexOptions(), ab, true)
	}
	if sr := Score(`ГК "Солар"`, "Solar", ent); sr.Score < 0.99 {
		t.Errorf("ГК Солар <-> Solar: got %.4f, want >= 0.99", sr.Score)
	}

	// 2. Compound combining stem "само-" in parenthetical initialisms (with non-compound guards).
	samoPos := []struct {
		a, b string
		min  float64
	}{
		{"Всероссийская ассоциация развития местного самоуправления (ВАРМСУ)", "Всероссийская ассоциация развития местного самоуправления", 0.93},
		{"Ассоциация саморегулируемых организаций (АСРО)", "Ассоциация саморегулируемых организаций", 0.93},
		{"Ассоциация самостоятельных торговых сетей (АСТС)", "Ассоциация самостоятельных торговых сетей", 0.93},
	}
	for _, tc := range samoPos {
		ab := Score(tc.a, tc.b, ent)
		ba := Score(tc.b, tc.a, ent)
		if math.Abs(ab.Score-ba.Score) > 1e-9 || ab.Breakdown != ba.Breakdown {
			t.Errorf("samo pos symmetry %q <-> %q: %+v vs %+v", tc.a, tc.b, ab, ba)
		}
		if ab.Score < tc.min || ab.Breakdown.NumericPenalty != 0 {
			t.Errorf("samo pos %q <-> %q: got %.4f (numP=%.2f, want >= %.2f and numP=0)",
				tc.a, tc.b, ab.Score, ab.Breakdown.NumericPenalty, tc.min)
		}
		assertNoRawParity("samo pos", tc.a, tc.b, ent, ab)
		assertNoRawParity("samo pos rev", tc.b, tc.a, ent, ba)
		assertParity("samo pos fwd", tc.a, tc.b, DefaultIndexOptions(), ab, true)
		assertParity("samo pos rev", tc.b, tc.a, DefaultIndexOptions(), ab, true)
	}
	for _, tc := range [][2]string{
		{"Всероссийская ассоциация развития местного самоуправления (ВАРМСА)", "Всероссийская ассоциация развития местного самоуправления"},
		{"Ассоциация самостоятельных торговых сетей (АССТС)", "Ассоциация самостоятельных торговых сетей"},
		{"Группа Самойловских компаний (ГСЙК)", "Группа Самойловских компаний"},
	} {
		ab := Score(tc[0], tc[1], ent)
		ba := Score(tc[1], tc[0], ent)
		if math.Abs(ab.Score-ba.Score) > 1e-9 || ab.Breakdown != ba.Breakdown {
			t.Errorf("samo neg symmetry %q <-> %q: %+v vs %+v", tc[0], tc[1], ab, ba)
		}
		if ab.Score >= 0.78 || ab.Breakdown.NumericPenalty < 0.21 {
			t.Errorf("samo neg %q <-> %q: got %.4f (numP=%.2f, want < 0.78 and numP>=0.22)",
				tc[0], tc[1], ab.Score, ab.Breakdown.NumericPenalty)
		}
		assertNoRawParity("samo neg", tc[0], tc[1], ent, ab)
		assertNoRawParity("samo neg rev", tc[1], tc[0], ent, ba)
		assertParity("samo neg fwd", tc[0], tc[1], DefaultIndexOptions(), ab, true)
		assertParity("samo neg rev", tc[1], tc[0], DefaultIndexOptions(), ab, true)
	}

	// 3. Expanded Russian institutional role nouns, canonical inflection matching, and 2-letter acronyms.
	instNeg := []struct {
		a, b string
		max  float64
	}{
		{"ВМС Корпуса стражей исламской революции", "Корпус стражей исламской революции", 0.78},
		{"Верховный суд РФ", "Верховный суд", 0.76},
		{"Военно-воздушные силы", "Военно-воздушные силы США", 0.78},
		{"Воздушно-космические силы", "Воздушно-космические силы России", 0.76},
		{"Вооруженные силы", "Вооруженные силы РФ", 0.78},
		{"Вооруженные силы Йемена", "Вооруженные силы", 0.68},
		{"Генеральная прокуратура Германии", "Генеральная прокуратура", 0.71},
		{"Генеральная прокуратура РФ", "Генеральная прокуратура", 0.80},
		{"Генеральная прокуратура Словакии", "Генеральная прокуратура", 0.70},
		{"Генеральный штаб ВС РФ", "Генеральный штаб", 0.70},
		{"Генпрокуратура ФРГ", "Генпрокуратура", 0.73},
		{"Генштаб РФ", "Генштаб", 0.68},
		{"Генштаб РФ", "Генштаб ВС РФ", 0.73},
		{"Гидрометцентр России", "Гидрометцентр", 0.68},
		{"Главное следственное управление СК России по Москве", "Главное следственное управление СК России", 0.75},
		{"Суд ЕС", "Суд", 0.60},
		{"Генеральный штаб МО", "Генеральный штаб", 0.78},
		{"Прокуратура ЛО", "Прокуратура", 0.74},
		{"Верховный суд ЮО", "Верховный суд", 0.76},
		{"Военная прокуратура ЮВО", "Военная прокуратура", 0.77},
		{"Главное управление ФСО", "Главное управление", 0.77},
		{"суда РФ", "суд", 0.50},
	}
	for _, tc := range instNeg {
		baseRes := Score(tc.a, tc.b, ent)
		for _, cased := range [][2]string{
			{tc.a, tc.b},
			{strings.ToLower(tc.a), strings.ToLower(tc.b)},
			{strings.ToUpper(tc.a), strings.ToUpper(tc.b)},
		} {
			ab := Score(cased[0], cased[1], ent)
			ba := Score(cased[1], cased[0], ent)
			if math.Abs(ab.Score-ba.Score) > 1e-9 || ab.Breakdown != ba.Breakdown {
				t.Errorf("inst v11 symmetry %q <-> %q: %+v vs %+v", cased[0], cased[1], ab, ba)
			}
			if math.Abs(ab.Score-baseRes.Score) > 1e-9 || ab.Breakdown != baseRes.Breakdown {
				t.Errorf("inst v11 case parity %q <-> %q: %+v vs %+v", cased[0], cased[1], ab, baseRes)
			}
			if ab.Score >= tc.max || ab.Breakdown.NumericPenalty < 0.11 {
				t.Errorf("inst v11 neg %q <-> %q: got %.4f (numP=%.2f, want < %.2f and numP>=0.12)",
					cased[0], cased[1], ab.Score, ab.Breakdown.NumericPenalty, tc.max)
			}
			assertNoRawParity("inst v11 neg", cased[0], cased[1], ent, ab)
		}
		assertParity("inst v11 fwd", tc.a, tc.b, DefaultIndexOptions(), baseRes, true)
		assertParity("inst v11 rev", tc.b, tc.a, DefaultIndexOptions(), baseRes, true)
	}
	// Arbitrary unlisted 2-letter vowel-bearing token must also stay strictly case- and Raw-invariant.
	arbUp := Score("Генеральный штаб АБ", "Генеральный штаб", ent)
	arbLo := Score("генеральный штаб аб", "генеральный штаб", ent)
	if math.Abs(arbUp.Score-arbLo.Score) > 1e-9 || arbUp.Breakdown != arbLo.Breakdown {
		t.Errorf("inst v11 unlisted 2-letter case drift: up=%+v lo=%+v", arbUp, arbLo)
	}
	assertNoRawParity("inst v11 unlisted 2-letter", "Генеральный штаб АБ", "Генеральный штаб", ent, arbUp)
	assertParity("inst v11 unlisted 2-letter fwd", "Генеральный штаб АБ", "Генеральный штаб", DefaultIndexOptions(), arbUp, true)
	assertParity("inst v11 unlisted 2-letter lo fwd", "генеральный штаб аб", "генеральный штаб", DefaultIndexOptions(), arbLo, true)

	// 4. Preserved true matches (parenthetical acronyms and full org titles).
	for _, tc := range []struct {
		a, b string
		min  float64
	}{
		{"Военно-воздушные силы (ВВС)", "Военно-воздушные силы", 0.92},
		{"Воздушно-космические силы (ВКС)", "Воздушно-космические силы", 0.92},
		{"Вооруженные силы Украины (ВСУ)", "Вооруженные силы Украины", 0.92},
		{"Восточный военный округ (ВВО)", "Восточный военный округ", 0.92},
		{"Восточный экономический форум (ВЭФ)", "Восточный экономический форум", 0.92},
		{"Генеральная прокуратура (ГП) РФ", "Генеральная прокуратура РФ", 0.94},
		{"ВПП «Единая Россия»", "Единая Россия", 0.87},
		{"Всемирная метеорологическая организация ООН", "Всемирная метеорологическая организация", 0.95},
	} {
		ab := Score(tc.a, tc.b, ent)
		ba := Score(tc.b, tc.a, ent)
		if math.Abs(ab.Score-ba.Score) > 1e-9 || ab.Breakdown != ba.Breakdown {
			t.Errorf("preserved v11 symmetry %q <-> %q: %+v vs %+v", tc.a, tc.b, ab, ba)
		}
		if ab.Score < tc.min || ab.Breakdown.NumericPenalty != 0 {
			t.Errorf("preserved v11 %q <-> %q: got %.4f (numP=%.2f, want >= %.2f and numP=0)",
				tc.a, tc.b, ab.Score, ab.Breakdown.NumericPenalty, tc.min)
		}
		assertNoRawParity("preserved v11", tc.a, tc.b, ent, ab)
		assertParity("preserved v11 fwd", tc.a, tc.b, DefaultIndexOptions(), ab, true)
		assertParity("preserved v11 rev", tc.b, tc.a, DefaultIndexOptions(), ab, true)
	}
}

func TestInspectionInstitutionalRoles(t *testing.T) {
	ent := DefaultMatchOptions()
	prod := ProductMatchOptions()

	assertParity := func(label, q, doc string, idxOpts IndexOptions, want ScoreResult, requireHit bool) {
		t.Helper()
		idx := BuildIndex([]string{doc}, idxOpts)
		hits := idx.Search(q, 1)
		if len(hits) == 0 {
			if requireHit {
				t.Errorf("%s Index.Search(%q -> %q): 0 hits, want score %.4f", label, q, doc, want.Score)
			}
			return
		}
		if len(hits) != 1 || math.Float64bits(hits[0].Score) != math.Float64bits(want.Score) || hits[0].Breakdown != want.Breakdown {
			t.Errorf("%s Index.Search(%q -> %q): got %+v, want %+v", label, q, doc, hits[0], want)
		}
	}

	assertNoRawParity := func(label, a, b string, m MatchOptions, want ScoreResult) {
		t.Helper()
		pa := Prepare(a, m)
		pb := Prepare(b, m)
		paEmpty := pa
		paEmpty.Raw = ""
		if got := ScorePrepared(paEmpty, pb, m); math.Float64bits(got.Score) != math.Float64bits(want.Score) || got.Breakdown != want.Breakdown {
			t.Errorf("%s no-Raw(a) %q <-> %q: got %+v, want %+v", label, a, b, got, want)
		}
		pbEmpty := pb
		pbEmpty.Raw = ""
		if got := ScorePrepared(pa, pbEmpty, m); math.Float64bits(got.Score) != math.Float64bits(want.Score) || got.Breakdown != want.Breakdown {
			t.Errorf("%s no-Raw(b) %q <-> %q: got %+v, want %+v", label, a, b, got, want)
		}
		if got := ScorePrepared(paEmpty, pbEmpty, m); math.Float64bits(got.Score) != math.Float64bits(want.Score) || got.Breakdown != want.Breakdown {
			t.Errorf("%s no-Raw(ab) %q <-> %q: got %+v, want %+v", label, a, b, got, want)
		}
	}

	// 1. Institutional role nouns "инспекция" and "госавтоинспекция" keep distinct canonical keys
	// and are recognized as bare role tokens across inflections.
	if institutionalRoleTokens["инспекция"] == institutionalRoleTokens["госавтоинспекция"] {
		t.Fatal("инспекция and госавтоинспекция must have distinct canonical role keys")
	}
	for _, tok := range []string{
		"инспекция", "инспекции", "инспекцию", "инспекцией", "инспекциею", "инспекций", "инспекциям", "инспекциями", "инспекциях",
		"госавтоинспекция", "госавтоинспекции", "госавтоинспекцию", "госавтоинспекцией", "госавтоинспекциею", "госавтоинспекций", "госавтоинспекциям", "госавтоинспекциями", "госавтоинспекциях",
	} {
		if !isBareRoleToken(tok) {
			t.Errorf("isBareRoleToken(%q) = false, want true", tok)
		}
	}
	if got := hasRoleOrgExtraQualifier(Prepare("Инспекция труда", ent), Prepare("Госавтоинспекция труда России", ent), ent); got != roleQualNone {
		t.Errorf("distinct roles инспекция vs госавтоинспекция must not trigger shared-role qualifier, got %v", got)
	}

	// 2. Asymmetric qualifiers and non-city adjective chains after "город*" are penalized with
	// exact NumericPenalty == 0.12 across profiles, case, argument order, stripped Raw, and Index.Search.
	negCases := []struct {
		a, b string
		max  float64
	}{
		{"Госавтоинспекции России", "Госавтоинспекции", 0.72},
		{"Госавтоинспекции края", "Госавтоинспекции", 0.72},
		{"Госавтоинспекция России", "Госавтоинспекция МВД России", 0.78},
		{"Госавтоинспекции России", "Госавтоинспекция", 0.72},
		{"Госавтоинспекцией края", "Госавтоинспекция", 0.72},
		{"Госавтоинспекция РФ", "Госавтоинспекция", 0.79},
		{"Инспекция ФНС", "Инспекция", 0.67},
		{"Инспекции ФНС", "Инспекция", 0.67},
		{"Налоговая инспекция Москвы", "Налоговая инспекция", 0.70},
		{"Жилищная инспекция", "Жилищная инспекция Татарстана", 0.62},
		{"Администрация города", "Администрация", 0.72},
		{"Госавтоинспекция города Москвы", "Госавтоинспекция", 0.65},
		{"Администрация города Москвы", "Администрация города", 0.72},
		{"Госавтоинспекция по городу", "Госавтоинспекция", 0.72},
		{"Администрация города Санкт", "Администрация Санкт", 0.72},
		{"Администрация города, области", "Администрация области", 0.75},
		{"Администрация города и области", "Администрация области", 0.75},
		{"Администрация города Московской области", "Администрация Московской области", 0.76},
		{"Прокуратура города Свердловской области", "Прокуратура Свердловской области", 0.76},
		{"Гидрометцентр города Красноярского края", "Гидрометцентр Красноярского края", 0.76},
		{"Прокуратура города Московского района", "Прокуратура Московского района", 0.76},
		{"Управление города Центрального федерального округа", "Управление Центрального федерального округа", 0.80},
		{"Штаб города Южного военного округа", "Штаб Южного военного округа", 0.76},
		{"Инспекция города Северного административного округа", "Инспекция Северного административного округа", 0.80},
		{"Суд города Еврейской автономной области", "Суд Еврейской автономной области", 0.78},
		{"Администрация города Ханты-Мансийского автономного округа", "Администрация Ханты-Мансийского автономного округа", 0.80},
		{"Прокуратура города Ямало-Ненецкого автономного округа", "Прокуратура Ямало-Ненецкого автономного округа", 0.80},
		{"Управление города Северо-Западного федерального округа", "Управление Северо-Западного федерального округа", 0.80},
		{"Суд города Южно-Сахалинского городского округа", "Суд Южно-Сахалинского городского округа", 0.80},
		{"Прокуратура города Российской Федерации", "Прокуратура Российской Федерации", 0.77},
		{"Управление города Республики Татарстан", "Управление Республики Татарстан", 0.77},
		{"Администрация города сельского поселения", "Администрация сельского поселения", 0.77},
		{"Прокуратура города городского поселения", "Прокуратура городского поселения", 0.77},
		{"Администрация города муниципального округа", "Администрация муниципального округа", 0.77},
		{"Управление города Московской городской думы", "Управление Московской городской думы", 0.78},
		{"Управление города Московской городской прокуратуры", "Управление Московской городской прокуратуры", 0.80},
		{"Инспекция города Федеральной налоговой службы", "Инспекция Федеральной налоговой службы", 0.80},
		{"Управление города внутренних дел", "Управление внутренних дел", 0.74},
		{"Госавтоинспекция города дорожного движения", "Госавтоинспекция дорожного движения", 0.78},
		{"Администрация города России", "Администрация России", 0.75},
		{"Прокуратура города РФ", "Прокуратура РФ", 0.72},
		{"Суд города США", "Суд США", 0.60},
		{"Администрация городов России", "Администрация России", 0.75},
		{"Прокуратура городов Москвы и Санкт-Петербурга", "Прокуратура Москвы и Санкт-Петербурга", 0.80},
		{"Городской суд Москвы", "Суд Москвы", 0.68},
		{"Госавтоинспекция по городу городу Москве", "Госавтоинспекция по Москве", 0.72},
		{"Госавтоинспекция по городу городу Москве", "Госавтоинспекция по городу Москве", 0.79},
	}
	for _, mode := range []struct {
		name    string
		m       MatchOptions
		idxOpts IndexOptions
	}{
		{"ent", ent, DefaultIndexOptions()},
		{"prod", prod, ProductIndexOptions()},
	} {
		for _, tc := range negCases {
			baseRes := Score(tc.a, tc.b, mode.m)
			for _, cased := range [][2]string{
				{tc.a, tc.b},
				{strings.ToLower(tc.a), strings.ToLower(tc.b)},
				{strings.ToUpper(tc.a), strings.ToUpper(tc.b)},
			} {
				ab := Score(cased[0], cased[1], mode.m)
				ba := Score(cased[1], cased[0], mode.m)
				if math.Float64bits(ab.Score) != math.Float64bits(ba.Score) || ab.Breakdown != ba.Breakdown {
					t.Errorf("%s inst inspection symmetry %q <-> %q: %+v vs %+v", mode.name, cased[0], cased[1], ab, ba)
				}
				if math.Float64bits(ab.Score) != math.Float64bits(baseRes.Score) || ab.Breakdown != baseRes.Breakdown {
					t.Errorf("%s inst inspection case parity %q <-> %q: %+v vs %+v", mode.name, cased[0], cased[1], ab, baseRes)
				}
				if ab.Score >= tc.max || ab.Breakdown.NumericPenalty != 0.12 {
					t.Errorf("%s inst inspection neg %q <-> %q: got %.4f (numP=%.2f, want < %.2f and numP==0.12)",
						mode.name, cased[0], cased[1], ab.Score, ab.Breakdown.NumericPenalty, tc.max)
				}
				assertNoRawParity(mode.name+" inst inspection neg", cased[0], cased[1], mode.m, ab)
			}
			assertParity(mode.name+" inst inspection fwd", tc.a, tc.b, mode.idxOpts, baseRes, true)
			assertParity(mode.name+" inst inspection rev", tc.b, tc.a, mode.idxOpts, baseRes, true)
		}
	}

	// 2b. Optional singular city appositive ("город/города/городу/городом/городе") before an
	// already-matched Cyrillic city name (single-word, indeclinable, hyphenated, adjective+noun,
	// instrumental/substantivized, or followed by a region qualifier) stays unpenalized across both
	// profiles, case, argument order, stripped Raw, and Index.Search.
	cityAppPos := []struct {
		a, b string
		min  float64
	}{
		{"Госавтоинспекция по городу Москве", "Госавтоинспекция по Москве", 0.90},
		{"Государственная инспекция труда в городе Москве", "Государственная инспекция труда в Москве", 0.92},
		{"Инспекция города Москвы", "Инспекция Москвы", 0.84},
		{"Госавтоинспекция по городу Уфе", "Госавтоинспекция по Уфе", 0.89},
		{"Администрация города Сочи", "Администрация Сочи", 0.85},
		{"Университет города Иваново", "Университет Иваново", 0.85},
		{"Гидрометцентр города Кемерово", "Гидрометцентр Кемерово", 0.85},
		{"Охрана города Улан-Удэ", "Охрана Улан-Удэ", 0.82},
		{"Госавтоинспекция по городу Санкт-Петербургу", "Госавтоинспекция по Санкт-Петербургу", 0.91},
		{"Штаб по городу Ростову-на-Дону", "Штаб по Ростову-на-Дону", 0.87},
		{"Управление по городу Комсомольску-на-Амуре", "Управление по Комсомольску-на-Амуре", 0.90},
		{"Прокуратура по городу Йошкар-Оле", "Прокуратура по Йошкар-Оле", 0.88},
		{"Управление по городу Нижнему Новгороду", "Управление по Нижнему Новгороду", 0.90},
		{"Служба по городу Великому Новгороду", "Служба по Великому Новгороду", 0.89},
		{"Служба по городу Старому Осколу", "Служба по Старому Осколу", 0.88},
		{"Прокуратура по городу Набережным Челнам", "Прокуратура по Набережным Челнам", 0.90},
		{"Прокуратура по городу Минеральным Водам", "Прокуратура по Минеральным Водам", 0.90},
		{"Инспекция по городу Сергиеву Посаду", "Инспекция по Сергиеву Посаду", 0.89},
		{"Инспекция по городу Новому Уренгою", "Инспекция по Новому Уренгою", 0.89},
		{"Инспекция по городу Нижнему Тагилу", "Инспекция по Нижнему Тагилу", 0.89},
		{"Суд города Южно-Сахалинска", "Суд Южно-Сахалинска", 0.85},
		{"Администрация города Химки Московской области", "Администрация Химки Московской области", 0.90},
		{"Госавтоинспекция по городу Дмитрову Московской области", "Госавтоинспекция по Дмитрову Московской области", 0.91},
		{"Инспекция по городу Подольску Московской области", "Инспекция Подольска Московской области", 0.78},
		{"Администрация города Раменское Московской области", "Администрация Раменское Московской области", 0.90},
		{"Администрация города Долгопрудного Московской области", "Администрация Долгопрудного Московской области", 0.91},
		{"Прокуратура города Новый Уренгой Ямало-Ненецкого автономного округа", "Прокуратура Новый Уренгой Ямало-Ненецкого автономного округа", 0.93},
		{"Прокуратура города Москвы", "Прокуратура Москвы", 0.85},
		{"Управление городом Москвой", "Управление Москвой", 0.83},
		{"Управление городом Омском", "Управление Омском", 0.83},
		{"Администрация города Муром", "Администрация Муром", 0.85},
		{"Администрация города Грозного", "Администрация Грозного", 0.86},
		{"Администрация города Новгорода и города Пскова", "Администрация Новгорода и Пскова", 0.80},
	}
	for _, mode := range []struct {
		name    string
		m       MatchOptions
		idxOpts IndexOptions
	}{
		{"ent", ent, DefaultIndexOptions()},
		{"prod", prod, ProductIndexOptions()},
	} {
		for _, tc := range cityAppPos {
			baseRes := Score(tc.a, tc.b, mode.m)
			for _, cased := range [][2]string{
				{tc.a, tc.b},
				{strings.ToLower(tc.a), strings.ToLower(tc.b)},
				{strings.ToUpper(tc.a), strings.ToUpper(tc.b)},
			} {
				ab := Score(cased[0], cased[1], mode.m)
				ba := Score(cased[1], cased[0], mode.m)
				if math.Float64bits(ab.Score) != math.Float64bits(ba.Score) || ab.Breakdown != ba.Breakdown {
					t.Errorf("%s city appositive symmetry %q <-> %q: %+v vs %+v", mode.name, cased[0], cased[1], ab, ba)
				}
				if math.Float64bits(ab.Score) != math.Float64bits(baseRes.Score) || ab.Breakdown != baseRes.Breakdown {
					t.Errorf("%s city appositive case parity %q <-> %q: %+v vs %+v", mode.name, cased[0], cased[1], ab, baseRes)
				}
				if ab.Score < tc.min || ab.Breakdown.NumericPenalty != 0 {
					t.Errorf("%s city appositive pos %q <-> %q: got %.4f (numP=%.2f, want >= %.2f and numP=0)",
						mode.name, cased[0], cased[1], ab.Score, ab.Breakdown.NumericPenalty, tc.min)
				}
				assertNoRawParity(mode.name+" city appositive pos", cased[0], cased[1], mode.m, ab)
			}
			assertParity(mode.name+" city appositive fwd", tc.a, tc.b, mode.idxOpts, baseRes, true)
			assertParity(mode.name+" city appositive rev", tc.b, tc.a, mode.idxOpts, baseRes, true)
		}
	}

	// 3. Preserved true matches (preposition/case variants, single-letter abbrev, parenthetical acronyms, regional organs).
	for _, tc := range []struct {
		a, b string
		min  float64
	}{
		{"Госавтоинспекции по Свердловской области", "Госавтоинспекция Свердловской области", 0.90},
		{"Госавтоинспекция по Свердловской области", "Госавтоинспекция Свердловской области", 0.95},
		{"Госавтоинспекция по г. Москве", "Госавтоинспекция по Москве", 0.94},
		{"Государственная инспекция безопасности дорожного движения (ГИБДД)", "Государственная инспекция безопасности дорожного движения", 0.94},
		{"Главное управление разведки (ГУР) Минобороны Украины", "Главное управление разведки Минобороны Украины", 0.95},
		{"ГСУ СК РФ по Красноярскому краю и Хакасии", "ГСУ СК России по Красноярскому краю и Хакасии", 0.90},
		{"ГСУ СК России по Санкт-Петербургу", "ГСУ СК России по Петербургу", 0.90},
		{"ГУ МВД РФ по Московской области", "ГУ МВД по Московской области", 0.94},
		{"ГУ МВД России по Пермскому краю", "ГУ МВД по Пермскому краю", 0.88},
		{"ГУ МВД России по г. Москве", "ГУ МВД России по Москве", 0.95},
		{"ГУ МВД России по городу Москве", "ГУ МВД России по Москве", 0.87},
		{"ГУ МЧС по Ленинградской области", "МЧС Ленинградской области", 0.88},
		{"ГУ МЧС по Москве", "МЧС по Москве", 0.88},
	} {
		ab := Score(tc.a, tc.b, ent)
		ba := Score(tc.b, tc.a, ent)
		if math.Abs(ab.Score-ba.Score) > 1e-9 || ab.Breakdown != ba.Breakdown {
			t.Errorf("preserved inspection symmetry %q <-> %q: %+v vs %+v", tc.a, tc.b, ab, ba)
		}
		if ab.Score < tc.min || ab.Breakdown.NumericPenalty != 0 {
			t.Errorf("preserved inspection %q <-> %q: got %.4f (numP=%.2f, want >= %.2f and numP=0)",
				tc.a, tc.b, ab.Score, ab.Breakdown.NumericPenalty, tc.min)
		}
		assertNoRawParity("preserved inspection", tc.a, tc.b, ent, ab)
		assertParity("preserved inspection fwd", tc.a, tc.b, DefaultIndexOptions(), ab, true)
		assertParity("preserved inspection rev", tc.b, tc.a, DefaultIndexOptions(), ab, true)
	}
}

func TestPhoneticRulesV12(t *testing.T) {
	if PhoneticRulesVersion < 12 {
		t.Fatalf("expected PhoneticRulesVersion>=12, got %d", PhoneticRulesVersion)
	}
	ent := DefaultMatchOptions()
	prod := ProductMatchOptions()

	assertParity := func(label, q, doc string, idxOpts IndexOptions, want ScoreResult, requireHit bool) {
		t.Helper()
		idx := BuildIndex([]string{doc}, idxOpts)
		hits := idx.Search(q, 1)
		if len(hits) == 0 {
			if requireHit {
				t.Errorf("%s Index.Search(%q -> %q): 0 hits, want score %.4f", label, q, doc, want.Score)
			}
			return
		}
		if len(hits) != 1 || math.Float64bits(hits[0].Score) != math.Float64bits(want.Score) || hits[0].Breakdown != want.Breakdown {
			t.Errorf("%s Index.Search(%q -> %q): got %+v, want %+v", label, q, doc, hits[0], want)
		}
	}

	assertNoRawParity := func(label, a, b string, m MatchOptions, want ScoreResult) {
		t.Helper()
		pa := Prepare(a, m)
		pb := Prepare(b, m)
		paEmpty := pa
		paEmpty.Raw = ""
		if got := ScorePrepared(paEmpty, pb, m); math.Float64bits(got.Score) != math.Float64bits(want.Score) || got.Breakdown != want.Breakdown {
			t.Errorf("%s no-Raw(a) %q <-> %q: got %+v, want %+v", label, a, b, got, want)
		}
		pbEmpty := pb
		pbEmpty.Raw = ""
		if got := ScorePrepared(pa, pbEmpty, m); math.Float64bits(got.Score) != math.Float64bits(want.Score) || got.Breakdown != want.Breakdown {
			t.Errorf("%s no-Raw(b) %q <-> %q: got %+v, want %+v", label, a, b, got, want)
		}
		if got := ScorePrepared(paEmpty, pbEmpty, m); math.Float64bits(got.Score) != math.Float64bits(want.Score) || got.Breakdown != want.Breakdown {
			t.Errorf("%s no-Raw(ab) %q <-> %q: got %+v, want %+v", label, a, b, got, want)
		}
	}

	// 1. Word-final '-x' projects cleanly to KS without spurious 'S' fallback (rules v12).
	if ks := CrossScriptKeys("INTERFAX.RU"); len(ks) != 1 || ks[0] != "INTIRFAKS" {
		t.Fatalf("CrossScriptKeys(INTERFAX.RU) = %v, want [INTIRFAKS]", ks)
	}
	if ks := CrossScriptKeys("Bordeaux"); len(ks) == 0 || ks[0] != "PARTA" {
		t.Fatalf("CrossScriptKeys(Bordeaux) = %v, want [PARTA]", ks)
	}
	for _, tc := range []struct {
		a, b string
		min  float64
	}{
		{"Интерфакс", "INTERFAX.RU", 0.99},
		{"Яндекс", "Yandex", 0.99},
		{"Электролюкс", "Electrolux", 0.99},
		{"Финикс", "Phoenix", 0.90},
		{"Макс", "Max", 0.99},
		{"Бордо", "Bordeaux", 0.99},
		{"Су-Фолс", "Sioux Falls", 0.74},
	} {
		if r := Score(tc.a, tc.b, ent); r.Score < tc.min {
			t.Errorf("final-x positive %q <-> %q: got %.4f, want >= %.2f", tc.a, tc.b, r.Score, tc.min)
		}
	}

	// 2. Cross-script false positives: word-final -x, shared-ignorable 1-vs-1 core conflict,
	// and short non-final opposite-voicing stop clusters.
	crossNeg := []struct {
		a, b string
		max  float64
	}{
		{"Интеррос", "INTERFAX.RU", 0.77},
		{"ЗАЭС", "RAEX", 0.55},
		{"ДМ Групп", "DSM Group", 0.75},
		{"ФК Спартак", "FC Zenit", 0.75},
		{"Лос-Анджелес", "Los Alamos", 0.75},
		{"КГЭУ", "Kaiyi", 0.68},
		{"КГБ", "Kabi", 0.65},
	}
	for _, tc := range crossNeg {
		for _, m := range []MatchOptions{ent, prod} {
			ab := Score(tc.a, tc.b, m)
			ba := Score(tc.b, tc.a, m)
			if math.Float64bits(ab.Score) != math.Float64bits(ba.Score) || ab.Breakdown != ba.Breakdown {
				t.Errorf("v12 cross neg symmetry %q <-> %q: %+v vs %+v", tc.a, tc.b, ab, ba)
			}
			if ab.Score >= tc.max {
				t.Errorf("v12 cross neg %q <-> %q: got %.4f (want < %.2f, bd=%+v)", tc.a, tc.b, ab.Score, tc.max, ab.Breakdown)
			}
			assertNoRawParity("v12 cross neg", tc.a, tc.b, m, ab)
		}
		assertParity("v12 cross neg fwd", tc.a, tc.b, DefaultIndexOptions(), Score(tc.a, tc.b, ent), false)
	}
	if r := Score("КГЭУ", "Kaiyi", ent); r.Breakdown.ShortPenalty != 0.22 {
		t.Errorf("КГЭУ <-> Kaiyi ShortPenalty = %.2f, want 0.22", r.Breakdown.ShortPenalty)
	}
	for _, tc := range []struct {
		a, b string
		min  float64
	}{
		{"ДМ Групп", "DM Group", 0.99},
		{"ДСМ Групп", "DSM Group", 0.99},
		{"Ле-Ман", "Le Mans", 0.84},
		{"Сан-Хосе", "San Jose", 0.90},
		{"КГЭУ", "KGEU", 0.81},
		{"КГБ", "KGB", 0.99},
		{"ГК", "GK", 0.99},
	} {
		ab := Score(tc.a, tc.b, ent)
		ba := Score(tc.b, tc.a, ent)
		if math.Float64bits(ab.Score) != math.Float64bits(ba.Score) || ab.Breakdown != ba.Breakdown {
			t.Errorf("v12 cross pos symmetry %q <-> %q: %+v vs %+v", tc.a, tc.b, ab, ba)
		}
		if ab.Score < tc.min {
			t.Errorf("v12 cross pos %q <-> %q: got %.4f (want >= %.2f, bd=%+v)", tc.a, tc.b, ab.Score, tc.min, ab.Breakdown)
		}
		assertNoRawParity("v12 cross pos", tc.a, tc.b, ent, ab)
	}
	if hasNonFinalOppositeVoicingStopPair("lindt", true) || hasNonFinalOppositeVoicingStopPair("линдт", false) {
		t.Error("word-final -dt/-дт must not trigger non-final opposite-voicing stop pair")
	}
	// Verify soft c/g, qu, digraphs (ch/ph/th), and short mixed-script tokens do not falsely trigger.
	for _, tok := range []string{"cent", "cell", "gene", "gina", "quiz", "chat", "chip", "phil", "this", "clock"} {
		if hasNonFinalOppositeVoicingStopPair(tok, true) {
			t.Errorf("hasNonFinalOppositeVoicingStopPair(%q, true) = true, want false", tok)
		}
	}
	if shortCrossStopVoicingConflict(Prepare("w1к", ent), Prepare("kgeu", ent)) {
		t.Error("shortCrossStopVoicingConflict must ignore mixed-script tokens")
	}

	// 3. Compound/unspaced Russian agency acronym conflicts (case-insensitive, Raw-independent, symmetric).
	agencyNeg := []struct {
		a, b string
		max  float64
	}{
		{"ГУ МЧС России по Сахалинской области", "УМВД России по Сахалинской области", 0.65},
		{"ГУМЧС по Самарской области", "ГУ МВД по Самарской области", 0.65},
		{"ГУФССП России по Самарской области", "ГУ МВД России по Самарской области", 0.65},
		{"ГУФССП России по Самарской области", "ГУ МЧС России по Самарской области", 0.65},
		{"ГУФССП России по Самарской области", "УФСБ России по Самарской области", 0.66},
		{"ГУФССП России по Челябинской области", "ГУ МВД России по Челябинской области", 0.65},
		{"ГУФССП России по Самарской области", "УФСБ России по Самарской область", 0.66},
		{"УФСБ России по Самарской области", "УФНС России по Самарской области", 0.68},
	}
	for _, mode := range []struct {
		name    string
		m       MatchOptions
		idxOpts IndexOptions
	}{
		{"ent", ent, DefaultIndexOptions()},
		{"prod", prod, ProductIndexOptions()},
	} {
		for _, tc := range agencyNeg {
			baseRes := Score(tc.a, tc.b, mode.m)
			for _, cased := range [][2]string{
				{tc.a, tc.b},
				{strings.ToLower(tc.a), strings.ToLower(tc.b)},
				{strings.ToUpper(tc.a), strings.ToUpper(tc.b)},
			} {
				ab := Score(cased[0], cased[1], mode.m)
				ba := Score(cased[1], cased[0], mode.m)
				if math.Float64bits(ab.Score) != math.Float64bits(ba.Score) || ab.Breakdown != ba.Breakdown {
					t.Errorf("%s agency neg symmetry %q <-> %q: %+v vs %+v", mode.name, cased[0], cased[1], ab, ba)
				}
				if math.Float64bits(ab.Score) != math.Float64bits(baseRes.Score) || ab.Breakdown != baseRes.Breakdown {
					t.Errorf("%s agency neg case parity %q <-> %q: %+v vs %+v", mode.name, cased[0], cased[1], ab, baseRes)
				}
				if ab.Score >= tc.max || ab.Breakdown.NumericPenalty != 0.30 {
					t.Errorf("%s agency neg %q <-> %q: got %.4f (numP=%.2f, want < %.2f and numP==0.30)",
						mode.name, cased[0], cased[1], ab.Score, ab.Breakdown.NumericPenalty, tc.max)
				}
				assertNoRawParity(mode.name+" agency neg", cased[0], cased[1], mode.m, ab)
			}
			assertParity(mode.name+" agency neg fwd", tc.a, tc.b, mode.idxOpts, baseRes, true)
			assertParity(mode.name+" agency neg rev", tc.b, tc.a, mode.idxOpts, baseRes, true)
		}
	}
	// Preserved same-agency variants, ordinary ALL-CAPS 2-word phrases, and cross-script acronyms.
	for _, tc := range []struct {
		a, b string
		min  float64
	}{
		{"ГУМЧС по Самарской области", "ГУ МЧС по Самарской области", 0.93},
		{"ГУ МВД по Самарской области", "УМВД по Самарской области", 0.88},
		{"ГУФССП России по Самарской области", "УФССП России по Самарской области", 0.94},
		{"ГУМЧС по Самарской области", "МЧС по Самарской области", 0.85},
		{"УФСБ России по Самарской области", "ФСБ России по Самарской области", 0.90},
		{"ГУ МЧС России по Рязанской области", "ГУ МЧС по Рязанской области", 0.90},
		{"ГУ МЧС России", "ГУ MCHS России", 0.90},
		// Mixed-script context with shared Latin token ("LIVE"): crossPair is false on the whole
		// phrase, yet "МЧС" <-> "MCHS" remains a cross-script acronym pair and must NOT receive 0.30.
		{"ГУ МЧС России по Самарской области LIVE", "ГУ MCHS России по Самарской область LIVE", 0.85},
		{"ГУ МЧС России по Самарской области LIVE", "ГУ MCHS России по Самарской области LIVE", 0.88},
	} {
		for _, m := range []MatchOptions{ent, prod} {
			ab := Score(tc.a, tc.b, m)
			ba := Score(tc.b, tc.a, m)
			if math.Float64bits(ab.Score) != math.Float64bits(ba.Score) || ab.Breakdown != ba.Breakdown {
				t.Errorf("agency pos symmetry %q <-> %q: %+v vs %+v", tc.a, tc.b, ab, ba)
			}
			if ab.Score < tc.min || ab.Breakdown.NumericPenalty != 0 {
				t.Errorf("agency pos %q <-> %q: got %.4f (numP=%.2f, want >= %.2f and numP=0)",
					tc.a, tc.b, ab.Score, ab.Breakdown.NumericPenalty, tc.min)
			}
			assertNoRawParity("agency pos", tc.a, tc.b, m, ab)
		}
	}
	// Ordinary ALL-CAPS Cyrillic words must never trigger acronym penalty in either uppercase
	// or lowercase across profiles, symmetry, and stripped Prepared.Raw.
	for _, tc := range [][2]string{
		{"ЗАВОД СЕВЕР ВОСТОК", "ЗАВОД ЮГ ЗАПАД"},
		{"ЗАВОД СЕВЕР", "ЗАВОД ЗАПАД"},
		{"ЗАВОД СЕВЕР МОСКВА", "ЗАВОД ЗАПАД МОСКВЫ"},
		{"ЦЕНТР ГОРОДСКОЙ КУЛЬТУРЫ ЗАЛ ПЕРВЫЙ", "ЦЕНТР ГОРОДСКОЙ КУЛЬТУРЫ ДОМ ПЕРВОЙ"},
	} {
		for _, m := range []MatchOptions{ent, prod} {
			up := Score(tc[0], tc[1], m)
			upRev := Score(tc[1], tc[0], m)
			low := Score(strings.ToLower(tc[0]), strings.ToLower(tc[1]), m)
			if math.Float64bits(up.Score) != math.Float64bits(upRev.Score) || up.Breakdown != upRev.Breakdown {
				t.Errorf("all-caps ordinary symmetry %q <-> %q: %+v vs %+v", tc[0], tc[1], up, upRev)
			}
			if math.Float64bits(up.Score) != math.Float64bits(low.Score) || up.Breakdown != low.Breakdown {
				t.Errorf("all-caps ordinary case parity %q <-> %q: upper=%+v vs lower=%+v", tc[0], tc[1], up, low)
			}
			if up.Breakdown.NumericPenalty != 0 {
				t.Errorf("all-caps ordinary %q <-> %q must not trigger acronym penalty, got numP=%.2f", tc[0], tc[1], up.Breakdown.NumericPenalty)
			}
			assertNoRawParity("all-caps ordinary", tc[0], tc[1], m, up)
		}
	}

	// 4. Compound stem "дальне-" for parenthetical acronyms (ДВФУ) with non-compound exclusion ("дальнейший").
	dvfu := Score("Дальневосточный федеральный университет (ДВФУ)", "Дальневосточный федеральный университет", ent)
	if dvfu.Score < 0.94 || dvfu.Breakdown.NumericPenalty != 0 {
		t.Errorf("ДВФУ paren acronym: got %.4f (numP=%.2f, want >= 0.94 and numP=0)", dvfu.Score, dvfu.Breakdown.NumericPenalty)
	}
	assertNoRawParity("dvfu pos", "Дальневосточный федеральный университет (ДВФУ)", "Дальневосточный федеральный университет", ent, dvfu)
	assertParity("dvfu fwd", "Дальневосточный федеральный университет (ДВФУ)", "Дальневосточный федеральный университет", DefaultIndexOptions(), dvfu, true)
	for _, bad := range []string{"(ДВФС)", "(ДНФУ)"} {
		r := Score("Дальневосточный федеральный университет "+bad, "Дальневосточный федеральный университет", ent)
		if r.Score >= 0.75 || r.Breakdown.NumericPenalty != 0.22 {
			t.Errorf("bad ДВФУ acronym %s: got %.4f (numP=%.2f, want < 0.75 and numP=0.22)", bad, r.Score, r.Breakdown.NumericPenalty)
		}
	}
	if _, ok := compoundSecondStemInitial("дальнейший"); ok {
		t.Error("non-compound word 'дальнейший' must not split on prefix 'дальне'")
	}

	// 5. Expanded institutional role nouns (12 new canonical roles with full paradigms).
	instPairs := [][2]string{
		{"департамент", "госдепартамент"},
		{"дума", "госдума"},
		{"совет", "госсовет"},
	}
	for _, pair := range instPairs {
		if institutionalRoleTokens[pair[0]] == institutionalRoleTokens[pair[1]] {
			t.Errorf("roles %q and %q must have distinct canonical keys", pair[0], pair[1])
		}
	}
	for _, tok := range []string{
		"департамент", "департамента", "госдепартамент", "дума", "думы", "госдума",
		"совет", "совета", "госсовет", "собрание", "собрания", "гвардия", "гвардии",
		"больница", "больницы", "коллегия", "коллегии", "фонд", "фонда", "институт", "института",
	} {
		if !isBareRoleToken(tok) {
			t.Errorf("isBareRoleToken(%q) = false, want true", tok)
		}
	}
	instNeg := []struct {
		a, b string
		max  float64
	}{
		{"Госдепартамент", "Госдепартамент США", 0.74},
		{"Госдума РФ", "Госдума", 0.70},
		{"Госсовет РТ", "Госсовет", 0.70},
		{"Госсовет Республики Крым", "Госсовет республики", 0.74},
		{"Государственная Дума РФ", "Государственная Дума", 0.79},
		{"Гражданской гвардии Испании", "Гражданской гвардии", 0.72},
		{"Департамент градостроительной политики Москвы", "Департамент градостроительной политики", 0.78},
		{"Департамент градостроительства Самары", "департамент градостроительства", 0.76},
		{"Департамент здравоохранения Нью-Йорка", "департамент здравоохранения", 0.72},
		{"Департамент транспорта города", "департамент транспорта", 0.72},
		{"Законодательное собрание Камчатского края", "Законодательное собрание края", 0.70},
		{"Законодательное собрание города", "Законодательное собрание", 0.74},
		{"Институт солнечно-земной физики СО РАН", "Институт солнечно-земной физики", 0.77},
		{"Иркутская областная детская клиническая больница", "детская областная клиническая больница", 0.74},
		{"Иркутская областная клиническая больница", "областная клиническая больница", 0.72},
		{"Квалификационная коллегия судей", "Высшая квалификационная коллегия судей", 0.75},
		{"Краевой Фонд развития промышленности", "Фонд развития промышленности", 0.73},
	}
	for _, mode := range []struct {
		name    string
		m       MatchOptions
		idxOpts IndexOptions
	}{
		{"ent", ent, DefaultIndexOptions()},
		{"prod", prod, ProductIndexOptions()},
	} {
		for _, tc := range instNeg {
			baseRes := Score(tc.a, tc.b, mode.m)
			for _, cased := range [][2]string{
				{tc.a, tc.b},
				{strings.ToLower(tc.a), strings.ToLower(tc.b)},
				{strings.ToUpper(tc.a), strings.ToUpper(tc.b)},
			} {
				ab := Score(cased[0], cased[1], mode.m)
				ba := Score(cased[1], cased[0], mode.m)
				if math.Float64bits(ab.Score) != math.Float64bits(ba.Score) || ab.Breakdown != ba.Breakdown {
					t.Errorf("%s v12 inst symmetry %q <-> %q: %+v vs %+v", mode.name, cased[0], cased[1], ab, ba)
				}
				if math.Float64bits(ab.Score) != math.Float64bits(baseRes.Score) || ab.Breakdown != baseRes.Breakdown {
					t.Errorf("%s v12 inst case parity %q <-> %q: %+v vs %+v", mode.name, cased[0], cased[1], ab, baseRes)
				}
				if ab.Score >= tc.max || ab.Breakdown.NumericPenalty != 0.12 {
					t.Errorf("%s v12 inst neg %q <-> %q: got %.4f (numP=%.2f, want < %.2f and numP==0.12)",
						mode.name, cased[0], cased[1], ab.Score, ab.Breakdown.NumericPenalty, tc.max)
				}
				assertNoRawParity(mode.name+" v12 inst neg", cased[0], cased[1], mode.m, ab)
			}
			assertParity(mode.name+" v12 inst fwd", tc.a, tc.b, mode.idxOpts, baseRes, true)
			assertParity(mode.name+" v12 inst rev", tc.b, tc.a, mode.idxOpts, baseRes, true)
		}
	}
	// Preserved true matches with new institutional roles (city appositive, paren acronyms, dedications).
	for _, tc := range []struct {
		a, b string
		min  float64
	}{
		{"Департамент здравоохранения города Москвы", "Департамент здравоохранения Москвы", 0.90},
		{"Департамент транспорта и развития дорожно-транспортной инфраструктуры города Москвы", "департамент транспорта и развития дорожно-транспортной инфраструктуры Москвы", 0.95},
		{"Институт космических исследований (ИКИ) РАН", "Институт космических исследований РАН", 0.95},
		{"Институт развития интернета (АНО «ИРИ»)", "Институт развития интернета", 0.93},
		{"Институт содержания и методов обучения имени В. С. Леднева", "Институт содержания и методов обучения имени Леднева", 0.96},
		{"Институт солнечно-земной физики (ИСЗФ)", "Институт солнечно-земной физики", 0.93},
		{"Российский фонд прямых инвестиций (РФПИ)", "Российский фонд прямых инвестиций", 0.93},
		{"Международный валютный фонд (МВФ)", "Международный валютный фонд", 0.93},
	} {
		ab := Score(tc.a, tc.b, ent)
		ba := Score(tc.b, tc.a, ent)
		if math.Float64bits(ab.Score) != math.Float64bits(ba.Score) || ab.Breakdown != ba.Breakdown {
			t.Errorf("v12 inst pos symmetry %q <-> %q: %+v vs %+v", tc.a, tc.b, ab, ba)
		}
		if ab.Score < tc.min || ab.Breakdown.NumericPenalty != 0 {
			t.Errorf("v12 inst pos %q <-> %q: got %.4f (numP=%.2f, want >= %.2f and numP=0)",
				tc.a, tc.b, ab.Score, ab.Breakdown.NumericPenalty, tc.min)
		}
		assertNoRawParity("v12 inst pos", tc.a, tc.b, ent, ab)
		assertParity("v12 inst pos fwd", tc.a, tc.b, DefaultIndexOptions(), ab, true)
		assertParity("v12 inst pos rev", tc.b, tc.a, DefaultIndexOptions(), ab, true)
	}

	// 6. Unified canonical acronym classifier (vowel-bearing & consonant agencies, distance-1 KnownxKnown,
	// extra unshared tokens in remA/remB, multi-acronym permutations, typos, homonyms, and O(N+M) diff).
	unifiedNeg := []struct {
		a, b string
		max  float64
	}{
		// Astra Round 2 reproducers (vowel-bearing agencies)
		{"УФАС России по Самарской области", "УМВД России по Самарской области", 0.65},
		{"УФАС России", "УМВД России", 0.65},
		{"Пресс-служба МЧС России", "Пресс-служба МИД России", 0.68},
		{"ФАС России", "МВД России", 0.66},
		// Additional vowel-bearing & prefixed agencies
		{"УФСИН России по Московской области", "УФНС России по Московской области", 0.66},
		{"ГУФСИН по Самарской области", "ГУФССП по Самарской области", 0.66},
		{"УГИБДД по Самарской области", "УФАС по Самарской области", 0.65},
		{"ГИБДД России по Самарской области", "МВД России по Самарской области", 0.65},
		{"ОМВД России по Самарской области", "УФСБ России по Самарской области", 0.66},
		{"ЗАГС Самарской области", "МФЦ Самарской области", 0.65},
		{"Представительство ООН в России", "Представительство НАТО в России", 0.65},
		{"Посольство США в Москве", "Посольство ОАЭ в Москве", 0.65},
		// Known x Known at Damerau distance 1
		{"ФАС России", "ФТС России", 0.70},
		{"ФАС России", "ФМС России", 0.70},
		{"ФСБ России", "ФСО России", 0.70},
		{"ФСБ России", "ФСС России", 0.70},
		{"ФНС России", "ФТС России", 0.70},
		{"МВД России", "МИД России", 0.70},
		{"УФАС по Самарской области", "УФТС по Самарской области", 0.70},
		{"УФСБ по Самарской области", "УФСО по Самарской области", 0.70},
		{"Модуль CPU Intel", "Модуль GPU Intel", 0.72},
		// Extra unshared residual words alongside conflicting acronyms
		{"ГУ МЧС России по Самарской области", "УФАС по Самарской области", 0.65},
		{"ГУМЧС по г. Москве", "УМВД по городу Москве", 0.65},
		// Multiple acronyms: partial conflict
		{"МВД ФСБ России", "МВД ФСО России", 0.72},
		{"ГУ МВД УФСБ России", "УМВД ФТС России", 0.72},
		// One-sided Latin tag or acronym (crossPair==true) must NOT disable Cyrillic agency conflict
		// nor let a stray Latin token/acronym absorb a conflicting Cyrillic agency.
		{"УФАС России по Самарской области LIVE", "УФНС России по Самарской области", 0.72},
		{"УФАС России по Самарской области TV", "УФНС России по Самарской области", 0.72},
		{"УФАС России по Самарской области HD", "УФНС России по Самарской области", 0.72},
		{"УФАС России по Самарской области BBC", "УФНС России по Самарской области", 0.72},
		{"УФСБ России по Самарской области LIVE", "УФССП России по Самарской области", 0.72},
		{"УФСБ России по Самарской области TV", "УФССП России по Самарской области", 0.72},
		{"УФСБ России по Самарской области HD", "УФССП России по Самарской области", 0.72},
		{"УФСБ России по Самарской области BBC", "УФССП России по Самарской области", 0.72},
		{"ФНС России по Самарской области LIVE", "ФТС России по Самарской области", 0.72},
		{"ФСБ России по Самарской области LIVE", "ФСС России по Самарской области", 0.72},
		{"ФАС России по Самарской области FAS", "ФТС России по Самарской области", 0.72},
		{"ФСБ России по Самарской области FPS", "ФСС России по Самарской области", 0.72},
	}
	for _, mode := range []struct {
		name    string
		m       MatchOptions
		idxOpts IndexOptions
	}{
		{"ent", ent, DefaultIndexOptions()},
		{"prod", prod, ProductIndexOptions()},
	} {
		for _, tc := range unifiedNeg {
			baseRes := Score(tc.a, tc.b, mode.m)
			for _, cased := range [][2]string{
				{tc.a, tc.b},
				{strings.ToLower(tc.a), strings.ToLower(tc.b)},
				{strings.ToUpper(tc.a), strings.ToUpper(tc.b)},
				{strings.ToLower(tc.a), strings.ToUpper(tc.b)},
			} {
				ab := Score(cased[0], cased[1], mode.m)
				ba := Score(cased[1], cased[0], mode.m)
				if math.Float64bits(ab.Score) != math.Float64bits(ba.Score) || ab.Breakdown != ba.Breakdown {
					t.Errorf("%s unified neg symmetry %q <-> %q: %+v vs %+v", mode.name, cased[0], cased[1], ab, ba)
				}
				if math.Float64bits(ab.Score) != math.Float64bits(baseRes.Score) || ab.Breakdown != baseRes.Breakdown {
					t.Errorf("%s unified neg case parity %q <-> %q: %+v vs %+v", mode.name, cased[0], cased[1], ab, baseRes)
				}
				if ab.Score >= tc.max || ab.Breakdown.NumericPenalty < 0.30 {
					t.Errorf("%s unified neg %q <-> %q: got %.4f (numP=%.2f, want < %.2f and numP>=0.30)",
						mode.name, cased[0], cased[1], ab.Score, ab.Breakdown.NumericPenalty, tc.max)
				}
				assertNoRawParity(mode.name+" unified neg", cased[0], cased[1], mode.m, ab)
			}
			assertParity(mode.name+" unified neg fwd", tc.a, tc.b, mode.idxOpts, baseRes, true)
			assertParity(mode.name+" unified neg rev", tc.b, tc.a, mode.idxOpts, baseRes, true)
		}
	}

	// Preserved same-agency variants (including vowel-bearing & ОМВД), permutations, and 1-char typos.
	for _, tc := range []struct {
		a, b string
	}{
		{"УФАС России по Самарской области", "ФАС России по Самарской области"},
		{"У ФАС России по Самарской области", "УФАС России по Самарской области"},
		{"УФСИН России по Самарской области", "ФСИН России по Самарской области"},
		{"ГУФСИН России по Самарской области", "УФСИН России по Самарской области"},
		{"УГИБДД России по Самарской области", "ГИБДД России по Самарской области"},
		{"У ГИБДД России по Самарской области", "УГИБДД России по Самарской области"},
		{"ОМВД России по Самарской области", "МВД России по Самарской области"},
		{"ОМВД России по Самарской области", "УМВД России по Самарской области"},
		{"О МВД России по Самарской области", "ОМВД России по Самарской области"},
		{"ГСУ СК по Самарской области", "СУ СК по Самарской области"},
		{"СК по Самарской области", "СКР по Самарской области"},
		{"ЦБ России", "ЦБР России"},
		{"МВД ФСБ России", "ФСБ МВД России"},
		{"ГУ МВД УФСБ России", "УМВД ФСБ России"},
		// 1-char typos & transpositions
		{"УФСБ России по Самарской области", "УФСВ России по Самарской области"},
		{"ФАС России", "ФАЗ России"},
		{"МЧС России", "МЧЗ России"},
		{"МЧС России", "МСЧ России"},
		{"ГИБДД России", "ГБДД России"},
		{"УГИБДД России", "УГБДД России"},
		{"ФСИН России", "ФСИМ России"},
		// Mixed-script acronyms & one-sided Latin tags with the SAME agency must remain unpenalized
		{"ФАС России LIVE", "FAS России LIVE"},
		{"НАТО Новости LIVE", "NATO Новости LIVE"},
		{"УФАС России по Самарской области LIVE", "ФАС России по Самарской области"},
		{"УФАС России по Самарской области TV", "ФАС России по Самарской области"},
		{"УФАС России по Самарской области HD", "УФАС России по Самарской области"},
		{"УФАС России по Самарской области LIVE", "УФАС России по Самарской области"},
		{"МЧС России по Самарской области LIVE", "MCHS России по Самарской области"},
		// Homonyms, legal/institution forms, and non-acronyms must remain unpenalized
		{"лечение ран пациента", "лечение травм пациента"},
		{"нервный тик глаза", "нервный срыв глаза"},
		{"команда фас собаки", "команда голос собаки"},
		{"МБОУ СОШ № 5", "МАОУ СОШ № 5"},
		{"ГБУ Больница Москвы", "ГАУ Больница Москвы"},
	} {
		for _, m := range []MatchOptions{ent, prod} {
			ab := Score(tc.a, tc.b, m)
			ba := Score(tc.b, tc.a, m)
			if math.Float64bits(ab.Score) != math.Float64bits(ba.Score) || ab.Breakdown != ba.Breakdown {
				t.Errorf("unified pos symmetry %q <-> %q: %+v vs %+v", tc.a, tc.b, ab, ba)
			}
			if ab.Breakdown.NumericPenalty != 0 {
				t.Errorf("unified pos %q <-> %q: got numP=%.2f (score=%.4f), want numP=0",
					tc.a, tc.b, ab.Breakdown.NumericPenalty, ab.Score)
			}
			assertNoRawParity("unified pos", tc.a, tc.b, m, ab)
		}
	}

	// Ensure existing 0.35 product/Latin residual penalty is never weakened to 0.30.
	if pen := residualTokenConflictPenalty(Prepare("Кабель USB Type", prod), Prepare("Кабель HDMI Type", prod), prod, false); pen != 0.35 {
		t.Errorf("Кабель USB Type <-> Кабель HDMI Type residual penalty = %.2f, want 0.35", pen)
	}
	// Cross-script acronym pair in mixed-script phrase must never trigger same-script acronym conflict.
	if distinctAcronymSpanConflict([]string{"мчс"}, []string{"ibm"}) ||
		acronymConflict(classifyAcronymToken("мчс"), classifyAcronymToken("mchs")) ||
		acronymConflict(classifyAcronymToken("нато"), classifyAcronymToken("nato")) {
		t.Error("cross-script acronym spans must never conflict")
	}

	// Ordinary Russian words, ordinary English words, legal/institution forms, units, and
	// mixed-script tokens must always classify as acronymUnknown.
	ordinaryTokens := strings.Fields(
		"дом зал мир суд сад год лес сын ток сок код род вид ряд " +
			"час шаг вес газ пар бар рак мак лак бак лук жук сон тон " +
			"фон дон кол пол мел вол дол бор вор сор хор дар жар шар " +
			"фар мат пат кат ват лат бит кит хит щит рот пот кот лот " +
			"бот зот мод под ход мед дед лед бед кед суп дуб зуб куб " +
			"луб чуб тип шип кип чип грип флаг блок срок урок парк " +
			"банк фонд порт сорт торт борт форт корт мост пост рост " +
			"лист тест жест текст центр пункт спорт фильм штурм груз " +
			"вкус клуб хлеб град край счет план знак звук свет цвет " +
			"совет отдел завод город север запад восток юг " +
			"учет угол устав гусь губа гул умид остр откр омс уик ран тик гур гаи про " +
			"гбу фгбу фгуп гуп муп мбоу маоу сош доу ооо оао пао гк тд нпо нии llc gmbh ltd plc кг гб " +
			"the and for with from live news east west north south " +
			"bank shop home house city world book room park port " +
			"test text best next last first time unit area road " +
			"land club team game work art arts arm arms end old " +
			"new red blue black green gold good food sun day night " +
			"omsk orsk brno dlya chto kto vse gde dva",
	)
	for _, tok := range ordinaryTokens {
		if sp := classifyAcronymToken(tok); sp.kind != acronymUnknown {
			t.Errorf("classifyAcronymToken(%q) = %+v, want acronymUnknown", tok, sp)
		}
	}
	for _, mixed := range []string{"мчc", "фcб", "mвд", "гуmчс", "fсb", "hдmi"} {
		if sp := classifyAcronymToken(mixed); sp.kind != acronymUnknown {
			t.Errorf("mixed-script classifyAcronymToken(%q) = %+v, want acronymUnknown", mixed, sp)
		}
	}

	// Differential & long-string test for linear residualTokenDiff (P2 #2).
	naiveResidualDiff := func(ta, tb []string) ([]string, []string, bool, bool) {
		var da, db []string
		hasShared, sharedCyr := false, false
		for _, t := range ta {
			if containsToken(tb, t) {
				hasShared = true
				if HasCyrillic(t) {
					sharedCyr = true
				}
				continue
			}
			if _, fn := residualFunctionWords[t]; fn {
				continue
			}
			if !containsToken(da, t) {
				da = append(da, t)
			}
		}
		if !hasShared || len(da) == 0 {
			return da, db, hasShared, sharedCyr
		}
		for _, t := range tb {
			if containsToken(ta, t) {
				continue
			}
			if _, fn := residualFunctionWords[t]; fn {
				continue
			}
			if !containsToken(db, t) {
				db = append(db, t)
			}
		}
		if len(da) > maxResidualTokens {
			da = da[:maxResidualTokens]
		}
		if len(db) > maxResidualTokens {
			db = db[:maxResidualTokens]
		}
		return da, db, hasShared, sharedCyr
	}
	// Test exact fast/map switch boundary len(ta)+len(tb) == 31, 32, 33 plus larger slices.
	for _, total := range []int{10, 31, 32, 33, 80, 200} {
		prefixTotal := total - 6
		half := prefixTotal / 2
		ta := make([]string, 0, half+3)
		tb := make([]string, 0, prefixTotal-half+3)
		for i := 0; i < half; i++ {
			ta = append(ta, fmt.Sprintf("alpha%d", i%40))
		}
		for i := 0; i < prefixTotal-half; i++ {
			tb = append(tb, fmt.Sprintf("beta%d", i%40))
		}
		// Place shared Cyrillic token at the very end so truncation cannot hide it.
		ta = append(ta, "по", "уфас", "общий")
		tb = append(tb, "по", "умвд", "общий")
		if len(ta)+len(tb) != total {
			t.Fatalf("unexpected differential total %d != %d", len(ta)+len(tb), total)
		}
		var bA, bB [maxResidualTokens]string
		gotA, gotB, gotS, gotC := residualTokenDiff(ta, tb, bA[:0], bB[:0])
		wantA, wantB, wantS, wantC := naiveResidualDiff(ta, tb)
		if gotS != wantS || gotC != wantC || strings.Join(gotA, ",") != strings.Join(wantA, ",") || strings.Join(gotB, ",") != strings.Join(wantB, ",") {
			t.Errorf("residualTokenDiff(total=%d) mismatch:\ngot  (%v,%v) %v vs %v\nwant (%v,%v) %v vs %v",
				total, gotS, gotC, gotA, gotB, wantS, wantC, wantA, wantB)
		}
	}
	// Long-string integration checks (1000 & 10000 shared tokens + acronym at tail).
	var longShared1k, longShared10k []string
	for i := 0; i < 1000; i++ {
		longShared1k = append(longShared1k, fmt.Sprintf("токен%d", i))
	}
	paLongNeg := Prepare(strings.Join(append(append([]string{}, longShared1k...), "УФАС"), " "), ent)
	pbLongNeg := Prepare(strings.Join(append(append([]string{}, longShared1k...), "УМВД"), " "), ent)
	if pen := residualTokenConflictPenalty(paLongNeg, pbLongNeg, ent, false); pen != 0.30 {
		t.Errorf("1k-token residual acronym conflict = %.2f, want 0.30", pen)
	}
	for i := 0; i < 10000; i++ {
		longShared10k = append(longShared10k, fmt.Sprintf("слово%d", i))
	}
	paLongPos := Prepare(strings.Join(append(append([]string{}, longShared10k...), "ГУМЧС"), " "), ent)
	pbLongPos := Prepare(strings.Join(append(append([]string{}, longShared10k...), "МЧС"), " "), ent)
	if pen := residualTokenConflictPenalty(paLongPos, pbLongPos, ent, false); pen != 0.0 {
		t.Errorf("10k-token residual same-agency = %.2f, want 0.0", pen)
	}
}

func TestPhoneticRulesV13(t *testing.T) {
	if PhoneticRulesVersion < 13 {
		t.Fatalf("expected PhoneticRulesVersion>=13, got %d", PhoneticRulesVersion)
	}
	ent := DefaultMatchOptions()
	prod := ProductMatchOptions()
	entIdx := DefaultIndexOptions()
	prodIdx := DefaultIndexOptions()
	prodIdx.Match = prod

	assertSymAndIndex := func(label, a, b string, opts MatchOptions, idxOpts IndexOptions, checkMin, checkMax float64) {
		t.Helper()
		ab := Score(a, b, opts)
		ba := Score(b, a, opts)
		if math.Abs(ab.Score-ba.Score) > 1e-9 {
			t.Errorf("%s symmetry %q <-> %q: %.6f vs %.6f", label, a, b, ab.Score, ba.Score)
		}
		if checkMin > 0 && ab.Score < checkMin {
			t.Errorf("%s %q <-> %q = %.4f, want >= %.2f (bd=%+v)", label, a, b, ab.Score, checkMin, ab.Breakdown)
		}
		if checkMax > 0 && ab.Score >= checkMax {
			t.Errorf("%s %q <-> %q = %.4f, want < %.2f (bd=%+v)", label, a, b, ab.Score, checkMax, ab.Breakdown)
		}
		// Prepared.Raw = "" parity after Prepare (verifies cached paren/direction metadata).
		pa := Prepare(a, opts)
		pb := Prepare(b, opts)
		pa.Raw = ""
		pb.Raw = ""
		noRaw := ScorePrepared(pa, pb, opts)
		if math.Abs(noRaw.Score-ab.Score) > 1e-9 {
			t.Errorf("%s Prepared.Raw=\"\" drift %q <-> %q: %.6f vs %.6f", label, a, b, noRaw.Score, ab.Score)
		}
		// Index.Search and prepareDocFromArena exact parity with Score and MatchTopK in both directions.
		idxB := BuildIndex([]string{b}, idxOpts)
		pqA := Prepare(a, opts)
		docB := idxB.prepareDocFromArena(0, pqA, opts)
		if arenaFwd := ScorePrepared(pqA, docB, opts); math.Abs(arenaFwd.Score-ab.Score) > 1e-9 {
			t.Errorf("%s prepareDocFromArena fwd parity %q -> %q: %.6f vs %.6f", label, a, b, arenaFwd.Score, ab.Score)
		}
		hitsFwd := idxB.Search(a, 1)
		if checkMin > 0 && len(hitsFwd) == 0 {
			t.Errorf("%s Index fwd candidate miss for positive pair %q -> %q", label, a, b)
		}
		if len(hitsFwd) > 0 && math.Abs(hitsFwd[0].Score-ab.Score) > 1e-9 {
			t.Errorf("%s Index fwd parity %q -> %q: %.6f vs %.6f", label, a, b, hitsFwd[0].Score, ab.Score)
		}
		idxA := BuildIndex([]string{a}, idxOpts)
		pqB := Prepare(b, opts)
		docA := idxA.prepareDocFromArena(0, pqB, opts)
		if arenaRev := ScorePrepared(pqB, docA, opts); math.Abs(arenaRev.Score-ba.Score) > 1e-9 {
			t.Errorf("%s prepareDocFromArena rev parity %q -> %q: %.6f vs %.6f", label, b, a, arenaRev.Score, ba.Score)
		}
		hitsRev := idxA.Search(b, 1)
		if checkMin > 0 && len(hitsRev) == 0 {
			t.Errorf("%s Index rev candidate miss for positive pair %q -> %q", label, b, a)
		}
		if len(hitsRev) > 0 && math.Abs(hitsRev[0].Score-ba.Score) > 1e-9 {
			t.Errorf("%s Index rev parity %q -> %q: %.6f vs %.6f", label, b, a, hitsRev[0].Score, ba.Score)
		}
		if mt := MatchTopK(a, []string{b}, 1, opts); len(mt) == 0 || math.Abs(mt[0].Score-ab.Score) > 1e-9 {
			t.Errorf("%s MatchTopK fwd parity %q -> %q: %+v vs %.6f", label, a, b, mt, ab.Score)
		}
		if mt := MatchTopK(b, []string{a}, 1, opts); len(mt) == 0 || math.Abs(mt[0].Score-ba.Score) > 1e-9 {
			t.Errorf("%s MatchTopK rev parity %q -> %q: %+v vs %.6f", label, b, a, mt, ba.Score)
		}
	}

	// 1. Recovered true positives: parenthetical acronym no longer conflicts with РФ,
	// composite "(СК России)", regional "по <region>" + "России", English -ture, non-romance gn.
	for _, tc := range []struct {
		a, b string
		min  float64
	}{
		{"Министерство иностранных дел России (МИД)", "Министерство иностранных дел РФ", 0.84},
		{"Следственный комитет России (СК России)", "Следственный комитет России", 0.90},
		{"Следственный комитет по Самарской области", "Следственный комитет России по Самарской области", 0.90},
		{"ГУ МЧС России по Республике Крым", "МЧС России по Республике Крым", 0.90},
		{"МЧС по Республике Крым", "ГУ МЧС России по Республике Крым", 0.82},
		{"Outventure", "Аутвенчур", 0.93},
		{"Signature", "Сигнейчер", 0.85},
		{"Magnum", "Магнум", 0.95},
		{"Magnolia", "Магнолия", 0.95},
		{"Signal", "Сигнал", 0.95},
		{"Design", "Дизайн", 0.80},
		{"Bologna", "Болонья", 0.95},
		{"Champagne", "Шампань", 0.95},
		{"Cognac", "Коньяк", 0.95},
		{"Perpignan", "Перпиньян", 0.95},
		{"Вфл вольфсбург", "Вольфсбург", 0.84},
		{"г. Москва", "Москва", 0.85},
		{"Газпромбанк", "банк Газпромбанк", 0.84},
		{"ФК «Локомотив»", "Локомотив", 0.85},
		{"Авиалесоохрана", "ФГБУ «Авиалесоохрана»", 0.85},
		{"Шехре-Корд", "Shahr-e Kord", 0.88},
		{"Пули-Хумри", "Pul-e Khomri", 0.88},
	} {
		assertSymAndIndex("v13 ent pos", tc.a, tc.b, ent, entIdx, tc.min, 0)
	}

	// 2. Closed entity false positives (cross-script, inflected org suffixes, institutional roles,
	// single-word postposed qualifiers, mixed-script single-letter series).
	for _, tc := range []struct {
		a, b string
		max  float64
	}{
		{"О'кей", "Okko", 0.78},
		{"МAGA", "Маяк", 0.78},
		{"МОНИИАГ", "magnific.com", 0.78},
		{"КРЭТ", "Hürriyet", 0.78},
		{"Shein", "Дзен", 0.78},
		{"УК или ТСЖ", "Geely", 0.78},
		{"ММВЗ", "MWS AI", 0.78},
		{"ССМП", "SCMP", 0.78},
		{"МУП «Экспресс»", "AliExpress", 0.78},
		{"СберСтрахования жизни", "СберСтрахования", 0.78},
		{"Санкт-Петербургский госуниверситет", "Санкт-Петербургский горный университет", 0.78},
		{"Московский", "Московский суд", 0.78},
		{"Московский", "Московский НПЗ", 0.78},
		{"Р-школа", "школа", 0.78},
		{"Город N", "Город", 0.78},
		{"Министерство иностранных дел Венгрии", "Министерство иностранных дел", 0.78},
		{"Министерство обороны США", "Министерство обороны", 0.78},
		{"Министерство финансов РФ", "Министерство финансов", 0.79},
		{"Минобороны", "Минобороны РФ", 0.78},
		{"Минспорт", "Минспорт РД", 0.78},
		{"Минстрой РТ", "Минстрой", 0.78},
		{"МВД по Республике Коми", "МВД по республике", 0.78},
		{"МЧС Республики Алтай", "МЧС республики", 0.78},
		{"Международная федерация", "Международная федерация хоккея", 0.78},
		{"Международная федерация хоккея на траве", "Международная федерация хоккея", 0.78},
		{"Общественная палата России", "Общественная палата", 0.78},
		{"Палата представителей США", "Палата представителей", 0.78},
		{"Петербургский международный форум", "Петербургский международный экономический форум", 0.78},
		{"Правительство", "Правительство РФ", 0.78},
		{"Следственный комитет Армении", "Следственный комитет", 0.78},
		{"Нефтеперерабатывающий завод", "Тюменский нефтеперерабатывающий завод", 0.78},
		// Non-matching parenthetical acronyms still trigger full conflict/qualifier penalties.
		{"Управление по области (МВД)", "Управление по области (МЧС)", 0.75},
		{"Следственный комитет России (ФСБ России)", "Следственный комитет России", 0.75},
		{"Комитет РФ по делам молодежи", "Комитет по делам молодежи", 0.85},
	} {
		assertSymAndIndex("v13 ent neg", tc.a, tc.b, ent, entIdx, 0, tc.max)
	}

	// 3. Product-profile guards: prepositional head-category fix, bidirectional polarity
	// ("без X" vs "с X", Latin specs, explicit "не поставляется"/"не входит", reordered identical specs),
	// and symmetric unidirectional pivot inversion ("A → B" vs "B → A", "USB-C ↔ USB-A", reverse "←",
	// bidirectional "↔" exclusion), without penalizing underspecified ("unknown") pairs or multi-output hubs.
	for _, tc := range []struct {
		a, b string
		min  float64
	}{
		{"Bosch GSR 18V-55", "Bosch GSR 18V-55 без аккумулятора", 0.70},
		{"переходник DisplayPort → HDMI", "переходник с DisplayPort на HDMI", 0.88},
		{"переходник DisplayPort → HDMI", "переходник DisplayPort HDMI", 0.95},
		{"переходник USB-C → HDMI + VGA", "переходник USB-C → VGA + HDMI", 0.90},
		{"кабель USB-C → HDMI", "кабель с USB Type C на HDMI", 0.65},
		{"переходник с HDMI на VGA ↔ DVI", "переходник с VGA на HDMI ↔ DVI", 0.85},
		{"витамин C 1000 мг", "витамин C 1000 мг без сахара", 0.72},
		{"Куртка с натуральным мехом без натуральной кожи", "Куртка без натуральной кожи с натуральным мехом", 0.90},
		{"Куртка с утепленной подкладкой без утепленного капюшона", "Куртка без утепленного капюшона с утепленной подкладкой", 0.90},
	} {
		assertSymAndIndex("v13 prod pos", tc.a, tc.b, prod, prodIdx, tc.min, 0)
	}
	for _, tc := range []struct {
		a, b string
		max  float64
	}{
		{"Bosch GSR 18V-55 без АКБ и ЗУ", "Bosch GSR 18V-55 с АКБ и ЗУ", 0.65},
		{"Bosch GSR 18V-55 без зарядного, с аккумулятором", "Bosch GSR 18V-55 с зарядным, без аккумулятора", 0.65},
		{"Bosch GSR 18V-55 с аккумулятором", "Bosch GSR 18V-55 с аккумулятором не поставляется", 0.65},
		{"Bosch GSR 18V-55 с аккумулятором", "Bosch GSR 18V-55 аккумулятор не входит в комплект", 0.65},
		{"ноутбук с Windows 11", "ноутбук без Windows 11", 0.65},
		{"ноутбук с Bluetooth", "ноутбук без Bluetooth", 0.65},
		{"кофе без сахара с молоком", "кофе с сахаром без молока", 0.65},
		{"молоко без лактозы", "молоко с лактозой", 0.65},
		{"куртка без капюшона с карманами", "куртка с капюшоном без карманов", 0.65},
		{"переходник DisplayPort → HDMI", "переходник HDMI → DisplayPort", 0.60},
		{"переходник DisplayPort -> HDMI", "переходник HDMI -> DisplayPort", 0.60},
		{"переходник HDMI → VGA", "переходник HDMI ← VGA", 0.70},
		{"переходник с DisplayPort на HDMI", "переходник с HDMI на DisplayPort", 0.60},
		{"переходник с DisplayPort на HDMI", "переходник HDMI → DisplayPort", 0.60},
		{"кабель USB-C → HDMI", "кабель HDMI → USB-C", 0.60},
		{"кабель USB-C → HDMI", "кабель с HDMI на USB Type C", 0.55},
		{"кабель USB-C → USB-A", "кабель USB-A → USB-C", 0.70},
		{"кабель USB-С → USB-А", "кабель USB-А → USB-С", 0.70},
		{"кабель USB-С → USB-А черный", "кабель USB-А → USB-С черный", 0.70},
		{"кабель Type-С → HDMI длина 1 м", "кабель HDMI → Type-С длина 1 м", 0.70},
		{"переходник с USB-С на USB-А", "переходник с USB-А на USB-С", 0.70},
		{"переходник с USB-С черный на USB-А белый", "переходник с USB-А белый на USB-С черный", 0.70},
		{"кабель Type C → Type A", "кабель Type A → Type C", 0.70},
		{"кабель Type-C → HDMI", "кабель HDMI → Type-C", 0.70},
		{"кабель Type-C → HDMI", "кабель HDMI → USB Type C", 0.70},
		{"кабель Тип С → Тип А", "кабель USB-A → USB-C", 0.70},
		{"Cable Type C → HDMI", "Cable HDMI → Type C", 0.70},
		{"переходник с USB-C на USB-A", "переходник с USB-A на USB-C", 0.70},
		{"Кабель с USB Type C на USB Type A", "Кабель с USB Type A на USB Type C", 0.70},
		{"переходник с 3.5 мм на 6.3 мм", "переходник с 6.3 мм на 3.5 мм", 0.70},
		{"адаптер с 220V на 12V", "адаптер с 12V на 220V", 0.70},
		{"преобразователь с 220 В на 12 В для автомобиля", "преобразователь с 12 В на 220 В для автомобиля", 0.70},
		{"Bosch GSR 18V-55 с АКБ 18 В на 2 Ач", "Bosch GSR 18V-55 без АКБ 18 В на 2 Ач", 0.65},
		{"Bosch GSR 18V-55 с АКБ 18 В на 2 скорости", "Bosch GSR 18V-55 без АКБ 18 В на 2 скорости", 0.65},
		{"Bosch GSR 18V-55 с АКБ 18 В на подставке", "Bosch GSR 18V-55 без АКБ 18 В на подставке", 0.65},
		{"Bosch GSR 18V-55 с АКБ 18 В на платформе LXT", "Bosch GSR 18V-55 без АКБ 18 В на платформе LXT", 0.65},
		{"Bosch GSR 18V-55 с АКБ на 2 Ач", "Bosch GSR 18V-55 без АКБ на 2 Ач", 0.65},
		{"Bosch GSR 18V-55 с аккумулятором на 4 Ач", "Bosch GSR 18V-55 без аккумулятора на 4 Ач", 0.65},
		{"Bosch GSR 18V-55 с АКБ и ЗУ на 18 В", "Bosch GSR 18V-55 без АКБ и ЗУ на 18 В", 0.65},
		{"Bosch GSR 18V-55 с АКБ на 2 Ач в комплекте", "Bosch GSR 18V-55 без АКБ на 2 Ач в комплекте", 0.65},
		{"Bosch GSR 18V-55 с АКБ на 2,5 Ач", "Bosch GSR 18V-55 без АКБ на 2,5 Ач", 0.65},
		{"Bosch GSR 18V-55 с АКБ на 2Ah", "Bosch GSR 18V-55 без АКБ на 2Ah", 0.65},
		{"Bosch GSR 18V-55 с двигателем на 500 Вт", "Bosch GSR 18V-55 без двигателя на 500 Вт", 0.65},
		{"Цифровой переходник для телевизора с HDMI на порт USB", "Цифровой переходник для телевизора с порта USB на HDMI с двумя портами USB", 0.65},
		{"поезд из Омска в Томск", "поезд из Томска в Омск", 0.68},
		{"перевод с английского на русский", "перевод с русского на английский", 0.65},
	} {
		assertSymAndIndex("v13 prod neg", tc.a, tc.b, prod, prodIdx, 0, tc.max)
	}

	// 4. Regression for symmetric threshold filtering + .rfz persistence (both directions of P0.1
	// + positive multi-output hub), P1.8/P1.9 directional/quantity invariants, and bounded memory (P1.3).
	p0a := "Цифровой переходник для телевизора с HDMI на порт USB"
	p0b := "Цифровой переходник для телевизора с порта USB на HDMI с двумя портами USB"
	prodMin80 := prodIdx
	prodMin80.Match.MinScore = 0.80
	idxP0B := BuildIndex([]string{p0b}, prodMin80)
	idxP0A := BuildIndex([]string{p0a}, prodMin80)
	if len(idxP0B.Search(p0a, 1)) != 0 || len(idxP0A.Search(p0b, 1)) != 0 {
		t.Errorf("P0.1 MinScore=0.80 asymmetric or leaked hit for direction inversion pair")
	}
	for _, tc := range []struct {
		name  string
		idx   *Index
		query string
		want  int
	}{
		{"p0_a_to_b", idxP0B, p0a, 0},
		{"p0_b_to_a", idxP0A, p0b, 0},
		{"hub_pos", BuildIndex([]string{"переходник USB-C → VGA + HDMI"}, prodMin80), "переходник USB-C → HDMI + VGA", 1},
		{"typec_inv", BuildIndex([]string{"кабель Type A → Type C"}, prodMin80), "кабель Type C → Type A", 0},
		{"cyr_usb_c_inv", BuildIndex([]string{"кабель USB-А → USB-С черный"}, prodMin80), "кабель USB-С → USB-А черный", 0},
		{"volt_ru_inv", BuildIndex([]string{"преобразователь с 12 В на 220 В для автомобиля"}, prodMin80), "преобразователь с 220 В на 12 В для автомобиля", 0},
	} {
		var rfzBuf bytes.Buffer
		if _, err := tc.idx.WriteTo(&rfzBuf); err != nil {
			t.Fatalf("WriteTo %s: %v", tc.name, err)
		}
		loaded, err := LoadIndexMemory(rfzBuf.Bytes())
		if err != nil {
			t.Fatalf("LoadIndexMemory %s: %v", tc.name, err)
		}
		if got := len(loaded.Search(tc.query, 1)); got != tc.want {
			t.Errorf("%s loaded .rfz hits=%d, want %d", tc.name, got, tc.want)
		}
	}
	// Verify non-inverted directional forms & non-pivots (P1.8) and quantity vs direction classifier (P1.9).
	for _, nonInv := range [][2]string{
		{"USB-C → HDMI", "HDMI ← Тип С"},
		{"USB-C → HDMI", "с USB Type C на HDMI"},
		{"USB-C → HDMI + VGA", "USB-C → VGA + HDMI"},
		{"USB-C ↔ HDMI", "HDMI ↔ USB-C"},
		{"USB-C → HDMI → VGA", "VGA → HDMI → USB-C"},
		{"переходник с USB с кабелем на HDMI", "переходник с USB с кабелем на HDMI"},
	} {
		pa, pb := Prepare(nonInv[0], prod), Prepare(nonInv[1], prod)
		if hasProductDirectionInversion(pa, pb, prod.Normalize) || hasProductDirectionInversion(pb, pa, prod.Normalize) {
			t.Errorf("unexpected direction inversion for %q <-> %q", nonInv[0], nonInv[1])
		}
	}
	for _, noPivot := range []string{
		"USB-C ↔ HDMI",
		"USB-C → HDMI → VGA",
		"Bosch GSR 18V-55 с АКБ на 2 Ач",
		"Bosch GSR 18V-55 с АКБ на 18В",
		"Bosch GSR 18V-55 с мотором на 500Вт",
		"Bosch GSR 18V-55 с АКБ на 2.5Ah",
		"гарантия с сервисом на 12 мес",
		"палатка с тамбуром на 5 персон",
		"термос с колбой на 2 литра",
	} {
		if dp := preparedDirPivot(Prepare(noPivot, prod), prod.Normalize); dp.valid {
			t.Errorf("expected no directional pivot for %q, got %+v", noPivot, dp)
		}
	}
	for _, yesPivot := range []string{
		"переходник с USB на HDMI",
		"кабель с HDMI на USB Type C",
		"адаптер с USB на RJ45",
		"кабель с DP на HDMI2",
		"адаптер с FullHD на 4K",
		"перевод с английского на русский",
		"роутер с 4G на 5G",
		"док-станция с АКБ на 2 Ач с DisplayPort на HDMI",
	} {
		if dp := preparedDirPivot(Prepare(yesPivot, prod), prod.Normalize); !dp.valid {
			t.Errorf("expected valid directional pivot for %q", yesPivot)
		}
	}
	// Documented English silent-g baseline ("Design" >= 0.80, short 4-letter "Sign" symmetric & bounded).
	if signAB, signBA := Score("Sign", "Сайн", ent), Score("Сайн", "Sign", ent); math.Abs(signAB.Score-signBA.Score) > 1e-9 || signAB.Score < 0.55 {
		t.Errorf("Sign <-> Сайн unexpected score: %.4f / %.4f", signAB.Score, signBA.Score)
	}
	// Long Cyrillic token (> 32 runes) must not trigger O(n^2) Damerau matrix allocation.
	longA := "товар без " + strings.Repeat("абвг", 2000) + "я"
	longB := "товар с " + strings.Repeat("абвг", 2000) + "ю"
	if hasProductPrepPolarityConflict(Prepare(longA, prod), Prepare(longB, prod)) {
		t.Errorf("unexpected fuzzy polarity conflict on >32-rune distinct tokens")
	}
	longSameA := "товар без " + strings.Repeat("абвг", 500)
	longSameB := "товар с " + strings.Repeat("абвг", 500)
	if !hasProductPrepPolarityConflict(Prepare(longSameA, prod), Prepare(longSameB, prod)) {
		t.Errorf("expected exact polarity conflict on identical long tokens")
	}
}
