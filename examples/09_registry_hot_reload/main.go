package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/DimaKorshikov/rufuzzy"
)

func main() {
	opts := rufuzzy.DefaultRegistryOptions()
	opts.MaxIndexes = 16
	opts.MaxBatchSize = 1000
	reg := rufuzzy.NewRegistry(opts)
	defer reg.Close()

	// 1. Первичная регистрация двух независимых справочников в одном процессе
	brandsV1 := []string{"Xiaomi", "Grundfos", "Kärcher", "Bosch"}
	metaV1, err := reg.BuildAndRegister("brands", brandsV1, rufuzzy.DefaultIndexOptions())
	if err != nil {
		panic(err)
	}
	products := []string{"Nike P-6000", "Блендер BM-2300W", "iPhone 14", "iPhone 15"}
	if _, err := reg.BuildAndRegister("products", products, rufuzzy.ProductIndexOptions()); err != nil {
		panic(err)
	}
	fmt.Printf("[OK] Зарегистрировано индексов: %d (brands fp=%s...)\n",
		reg.Stats().Indexes, metaV1.Fingerprint[:12])

	// 2. Пакетный поиск с контекстным таймаутом (как в HTTP-обработчиках)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	batch, err := reg.SearchBatch(ctx, "products", []string{"Nike P6000", "Блендер BM2300W"}, 2, 2, nil)
	if err != nil {
		panic(err)
	}
	for i, q := range []string{"Nike P6000", "Блендер BM2300W"} {
		if len(batch[i]) == 0 || batch[i][0].Score < 0.90 {
			fmt.Printf("[DIFF] неожиданный ответ для %q\n", q)
			os.Exit(1)
		}
		fmt.Printf("  [OK] products: %-18q -> %q (score=%.3f)\n", q, batch[i][0].Text, batch[i][0].Score)
	}

	// 3. Атомарное обновление (hot-reload) индекса brands из нового бинарного файла .rfz
	tmpDir, err := os.MkdirTemp("", "rufuzzy-registry-*")
	if err != nil {
		panic(err)
	}
	defer os.RemoveAll(tmpDir)

	brandsV2Path := filepath.Join(tmpDir, "brands-v2.rfz")
	brandsV2 := rufuzzy.BuildIndex(append(brandsV1, "DeLonghi", "Makita"), rufuzzy.DefaultIndexOptions())
	if err := brandsV2.Save(brandsV2Path); err != nil {
		panic(err)
	}

	metaV2, err := reg.LoadAndRegister("brands", brandsV2Path)
	if err != nil {
		panic(err)
	}
	if metaV2.Fingerprint == metaV1.Fingerprint {
		fmt.Println("[DIFF] отпечаток не обновился после hot-reload")
		os.Exit(1)
	}
	hits, err := reg.Search(ctx, "brands", "делонги", 2, nil)
	if err != nil || len(hits) == 0 || hits[0].Text != "DeLonghi" {
		fmt.Printf("[DIFF] hot-reload не нашёл новый бренд DeLonghi: %+v (err=%v)\n", hits, err)
		os.Exit(1)
	}
	st := reg.Stats()
	fmt.Printf("[OK] Hot-reload brands: %d -> %d сущностей (fp=%s..., Top-1=%q score=%.3f, суммарные арены=%d Б)\n",
		metaV1.Docs, metaV2.Docs, metaV2.Fingerprint[:12], hits[0].Text, hits[0].Score, st.TotalArenaBytes)
}
