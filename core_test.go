package rufuzzy

import (
	"math"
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
