package main

import (
	"fmt"

	"github.com/DimaKorshikov/rufuzzy"
)

func main() {
	fmt.Println("=== 1. Улучшенный Русский Metaphone (RuMetaphone) ===")
	ruPairs := [][2]string{
		{"молоко", "малако"},
		{"дуб", "дуп"},
		{"сбербанк", "збербанк"},
		{"детский мир", "децкий мир"},
		{"подшипник", "пачипник"},
		{"пятёрочка", "питерочка"},
	}
	for _, p := range ruPairs {
		ka := rufuzzy.RuMetaphone(p[0])
		kb := rufuzzy.RuMetaphone(p[1])
		fmt.Printf("  %-14s (%s) <-> %-14s (%s) | eq=%v\n", p[0], ka, p[1], kb, ka == kb)
	}

	fmt.Println("\n=== 2. Кросс-языковой проектор EN<->RU (CrossScriptKeys) ===")
	opts := rufuzzy.DefaultMatchOptions()
	crossPairs := [][2]string{
		{"ксяоми", "Xiaomi"},
		{"сяоми", "Xiaomi"},
		{"грюндфос", "Grundfos"},
		{"керхер", "Kärcher"},
		{"бош", "Bosch"},
		{"ив роше", "Yves Rocher"},
		{"пежо", "Peugeot"},
		{"шварцкопф", "Schwarzkopf"},
	}
	for _, p := range crossPairs {
		res := rufuzzy.Score(p[0], p[1], opts)
		fmt.Printf("  %-14s <-> %-14s | score=%.3f | keys=%v\n",
			p[0], p[1], res.Score, rufuzzy.CrossScriptKeys(p[1]))
	}
}
