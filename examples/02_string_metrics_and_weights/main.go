package main

import (
	"fmt"

	"github.com/DimaKorshikov/rufuzzy"
)

func main() {
	w := rufuzzy.DefaultWeightOptions()
	pairs := [][2]string{
		{"аккумулятор", "акумулятор"},
		{"холодильник", "холдоильник"},
		{"молоко", "малако"},
		{"Рога и Копыта", "Копыта и Рога"},
		{"Bosch", "Robert Bosch"},
		{"Bosch", "Бош"},
	}

	fmt.Println("=== Строковые метрики rufuzzy ===")
	for _, p := range pairs {
		a, b := rufuzzy.Normalize(p[0]), rufuzzy.Normalize(p[1])
		fmt.Printf(
			"  %-16s <-> %-16s | Lev=%d Dam=%d | WD=%.3f JW=%.3f 3gr=%.3f Sort=%.3f Set=%.3f Cross=%.3f\n",
			p[0], p[1],
			rufuzzy.Levenshtein(a, b),
			rufuzzy.DamerauLevenshtein(a, b),
			rufuzzy.WeightedDamerau(a, b, w),
			rufuzzy.JaroWinkler(a, b),
			rufuzzy.TrigramJaccard(a, b),
			rufuzzy.TokenSortRatio(p[0], p[1]),
			rufuzzy.TokenSetRatio(p[0], p[1]),
			rufuzzy.CrossScriptSimilarity(p[0], p[1]),
		)
	}
}
