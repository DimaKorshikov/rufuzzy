package main

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/DimaKorshikov/rufuzzy"
)

func main() {
	corpus := []string{
		"Xiaomi",
		"Grundfos",
		"Kärcher",
		"ООО «ТехноМир»",
		"ПАО Сбербанк",
		"Siemens AG",
		"5 kg",
	}

	idx := rufuzzy.BuildIndex(corpus, rufuzzy.ProductIndexOptions())

	tmpDir, err := os.MkdirTemp("", "rufuzzy-save-load-*")
	if err != nil {
		panic(err)
	}
	defer os.RemoveAll(tmpDir)

	idxPath := filepath.Join(tmpDir, "catalog.rfz")
	if err := idx.Save(idxPath); err != nil {
		panic(err)
	}
	fi, err := os.Stat(idxPath)
	if err != nil {
		panic(err)
	}

	loaded, err := rufuzzy.LoadIndex(idxPath)
	if err != nil {
		panic(err)
	}
	fmt.Printf("Сохранён и проверен по SHA-256 файл %s (%d байт, schema=%d, rules=%d)\n",
		filepath.Base(idxPath), fi.Size(), rufuzzy.IndexSchemaVersion, rufuzzy.PhoneticRulesVersion)

	for _, q := range []string{"ксяоми", "5кг", "Техномир"} {
		a := idx.Search(q, 3)
		b := loaded.Search(q, 3)
		same := len(a) == len(b)
		for i := 0; same && i < len(a); i++ {
			if a[i] != b[i] {
				same = false
			}
		}
		status := "[OK]"
		if !same {
			status = "[DIFF]"
		}
		fmt.Printf("  %s %-10q -> Top-1=%q (score=%.3f, совпадение с исходным=%v)\n",
			status, q, b[0].Text, b[0].Score, same)
	}
}
