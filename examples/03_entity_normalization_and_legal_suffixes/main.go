package main

import (
	"fmt"

	"github.com/DimaKorshikov/rufuzzy"
)

func main() {
	entOpts := rufuzzy.EntityNormalizeOptions()
	matchOpts := rufuzzy.DefaultMatchOptions()

	fmt.Println("=== 1. Нормализация организаций и снятие юрсуффиксов ===")
	orgs := [][2]string{
		{"ООО «ТехноМир»", "Техномир ГК"},
		{"ПАО «Сбербанк России»", "Сбербанк России"},
		{"Robert Bosch GmbH", "Bosch"},
		{"Samsung Electronics Co., Ltd.", "Samsung Electronics"},
		{"ООО «ВсеИнструменты.ру»", "ВсеИнструменты"},
	}
	for _, p := range orgs {
		na := rufuzzy.NormalizeEntity(p[0], entOpts)
		nb := rufuzzy.NormalizeEntity(p[1], entOpts)
		sc := rufuzzy.Score(p[0], p[1], matchOpts).Score
		fmt.Printf("  %-32s -> %-20s | vs %-20s | score=%.3f\n", p[0], na, nb, sc)
	}

	fmt.Println("\n=== 2. Ремонт смешанных омоглифов (с защитой ГОСТ IIа) ===")
	for _, s := range []string{"Кабель 5cм intеl рrо", "Категория IIа и Iб"} {
		fmt.Printf("  %q -> %q\n", s, rufuzzy.Normalize(s))
	}
}
