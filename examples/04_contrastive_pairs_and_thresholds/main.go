package main

import (
	"fmt"

	"github.com/DimaKorshikov/rufuzzy"
)

func main() {
	opts := rufuzzy.DefaultMatchOptions()
	threshold := 0.80

	fmt.Println("=== Контрастные пары: верные совпадения против трудных отрицательных пар (порог 0.80) ===")
	cases := []struct {
		wantMatch bool
		a, b      string
		kind      string
	}{
		{true, "сяоми", "Xiaomi", "EN<->RU бренд"},
		{true, "грюндфос", "Grundfos", "EN<->RU умлаут"},
		{true, "ООО «ТехноМир»", "Техномир ГК", "юрсуффикс"},
		{true, "збербанк", "сбербанк", "фонетика RU"},
		{false, "омск", "томск", "короткий топоним"},
		{false, "Bosch", "Boss", "короткий бренд"},
		{false, "Miele", "Milka", "короткий бренд"},
		{false, "тверь", "дверь", "начальная согласная"},
		{false, "iPhone 14", "iPhone 15", "номер модели"},
		{false, "RTX 4060", "RTX 4060 Ti", "модификатор модели"},
		{false, "205/55 R16", "205/65 R16", "размер шины"},
		{false, "чехол для Samsung", "смартфон Samsung", "аксессуар vs товар"},
		{false, "ООО Альфа-Банк", "ООО Альфа-Страхование", "разные подразделения"},
	}

	for _, c := range cases {
		res := rufuzzy.Score(c.a, c.b, opts)
		gotMatch := res.Score >= threshold
		status := "OK"
		if gotMatch != c.wantMatch {
			status = "DIFF"
		}
		fmt.Printf("  [%s] %-22s vs %-22s (%-20s) -> score=%.3f (numPen=%.2f shortPen=%.2f)\n",
			status, c.a, c.b, c.kind, res.Score, res.Breakdown.NumericPenalty, res.Breakdown.ShortPenalty)
	}
}
