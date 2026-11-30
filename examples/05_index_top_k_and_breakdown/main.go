package main

import (
	"fmt"

	"github.com/DimaKorshikov/rufuzzy"
)

func main() {
	corpus := []string{
		"Xiaomi",
		"Grundfos",
		"Kärcher",
		"Bosch",
		"Boss",
		"Leroy Merlin",
		"Kazakhstan Stock Exchange",
		"ООО «ТехноМир»",
		"ПАО Сбербанк",
		"iPhone 14",
		"iPhone 15",
		"iPhone SE",
	}

	idx := rufuzzy.BuildIndex(corpus, rufuzzy.DefaultIndexOptions())
	st := idx.Stats()
	fmt.Printf("Индекс построен: %d сущностей, арена=%d байт, постинги=%d байт (%d записей)\n\n",
		st.Docs, st.ArenaBytes, st.PostingBytes, st.TotalPostings)

	queries := []string{
		"ксяоми",
		"грюндфос",
		"Казахстанская фондовая биржа",
		"Техномир ГК",
		"iPhone 14",
	}
	for _, q := range queries {
		hits := idx.Search(q, 3)
		fmt.Printf("Запрос: %q\n", q)
		for rank, h := range hits {
			fmt.Printf("  #%d %-28s score=%.3f (edit=%.2f phon=%.2f cross=%.2f num_pen=%.2f)\n",
				rank+1, h.Text, h.Score, h.Breakdown.Edit, h.Breakdown.Phonetic, h.Breakdown.CrossScript, h.Breakdown.NumericPenalty)
		}
	}

	batch := idx.SearchBatch(queries, 1, 4)
	fmt.Printf("\nПакетный поиск (%d запросов, 4 воркера): Top-1 совпал со списком [%s, %s, ...]\n",
		len(batch), batch[0][0].Text, batch[1][0].Text)
}
