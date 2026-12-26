# Примеры использования `rufuzzy`

> Часть открытой экосистемы [rulemma.ru](https://rulemma.ru/) · [Документация `rufuzzy`](../README.md) · [Инструменты в браузере](https://rulemma.ru/tools/)

В папке собраны два формата проверяемых примеров:

1. **Локальные примеры (`01..11`)** на чистом Go (`stdlib`, 0 зависимостей), Python (`ctypes`), bash для потокового CLI и JavaScript/HTML для браузерного WebAssembly — работают полностью офлайн и автоматически проверяются в CI (`make test-examples`).
2. **Jupyter-тетрадки ([`notebooks/`](notebooks/README.md))** для Google Colab и локального Jupyter — интерактивное сравнение `rufuzzy` с `RapidFuzz`, разбор индексного поиска на 200 тыс. записей и двухслойная связка `rulemma + rufuzzy` в Python.

---

## Jupyter-тетрадки (Google Colab и локальный Jupyter)

| Тетрадка | Что показывает | Colab |
|---|---|---|
| [01 · Сравнение rufuzzy и RapidFuzz](notebooks/01_rufuzzy_vs_rapidfuzz.ipynb) | Сравнение RapidFuzz с транслитерацией и без неё на названиях и моделях (`iPhone 14` vs `15`), запуск Go-ядра `rufuzzy` и сравнение метрик по 6 срезам `tests/golden/` | [Открыть](https://colab.research.google.com/github/DimaKorshikov/rufuzzy/blob/main/examples/notebooks/01_rufuzzy_vs_rapidfuzz.ipynb) |
| [02 · Байтовый индекс на 200 тыс. строк и CLI](notebooks/02_index_200k_and_cli.ipynb) | Замеры задержки p50/p99, памяти и доли попаданий Top-5 на 200 000 организациях, сравнение индекса с полным перебором и `PostgreSQL pg_trgm`, локальный запуск `.rfz` и потокового CLI | [Открыть](https://colab.research.google.com/github/DimaKorshikov/rufuzzy/blob/main/examples/notebooks/02_index_200k_and_cli.ipynb) |
| [03 · Связка морфологии (`rulemma`) и `rufuzzy` в Python](notebooks/03_rulemma_and_rufuzzy.ipynb) | Двухслойная обработка каталога: точная морфология → байтовый индекс `RuFuzzyIndex` (`ctypes`), 3-буквенные артикулы (`BWS-900`, `DWE-560K`) и защита от ложных склеек | [Открыть](https://colab.research.google.com/github/DimaKorshikov/rufuzzy/blob/main/examples/notebooks/03_rulemma_and_rufuzzy.ipynb) |

---

## Локальные примеры (`01..11`, без сети)

Запуск любого Go-, Python-, CLI- или WebAssembly-примера из корня репозитория:

```bash
go run ./examples/01_phonetic_ru_and_cross_script
go run ./examples/09_registry_hot_reload
bash examples/07_cli_tsv_matching/pipeline.sh
make build-capi && PYTHONPATH=python python3 examples/08_python_ctypes_bindings/demo.py
make build-capi && PYTHONPATH=python python3 examples/11_sku_kit_and_direction_gate/main.py
make build-wasm && node examples/10_browser_wasm/demo_node.mjs
```

| Пример | Язык | Что показывает |
|---|---|---|
| [`01_phonetic_ru_and_cross_script`](01_phonetic_ru_and_cross_script/) | Go | Улучшенный `RuMetaphone` (оглушение, редукция, аффрикаты) и мультиключевой проектор `CrossScriptKeys` для сопоставления брендов на русском и английском (`Xiaomi`, `Grundfos`, `Kärcher`, `Yves Rocher`, `Peugeot`) |
| [`02_string_metrics_and_weights`](02_string_metrics_and_weights/) | Go | Сравнение всех строковых метрик: битовый `Levenshtein` (Myers u64), истинный `DamerauLevenshtein`, `WeightedDamerau`, `JaroWinkler`, `TrigramJaccard`, `TokenSortRatio`, `TokenSetRatio`, `CrossScriptSimilarity` |
| [`03_entity_normalization_and_legal_suffixes`](03_entity_normalization_and_legal_suffixes/) | Go | Удаление юридических суффиксов (`ООО`, `ПАО`, `ГК`, `GmbH`, `Inc`, `Co., Ltd.`), доменов (`.ру`) и исправление смешанных русско-латинских омоглифов с защитой обозначений ГОСТ (`IIа`, `Iб`) |
| [`04_contrastive_pairs_and_thresholds`](04_contrastive_pairs_and_thresholds/) | Go | Контрастная проверка на пороге `0.80`: верные совпадения против трудных отрицательных пар (`Омск` ≠ `Томск`, `Bosch` ≠ `Boss`, `тверь` ≠ `дверь`, `iPhone 14` ≠ `15`, `RTX 4060` ≠ `4060 Ti`, аксессуары и подразделения) |
| [`05_index_top_k_and_breakdown`](05_index_top_k_and_breakdown/) | Go | Построение инвертированного индекса на байтовых аренах (`BuildIndex`), статистика памяти (`Stats`), поиск Top-K (`Search`) с разбором оценки и параллельный пакетный поиск (`SearchBatch`) |
| [`06_index_save_load`](06_index_save_load/) | Go | Атомарное сохранение (`Save`) и потоковая загрузка (`LoadIndex`) бинарного индекса `.rfz` с проверкой SHA-256 и контролем идентичности выдачи |
| [`07_cli_tsv_matching`](07_cli_tsv_matching/) | CLI / Bash | Сборка бинарного CLI `cmd/rufuzzy`, индексация TSV-справочника (`rufuzzy index`) и потоковый многопоточный поиск с сохранением порядка строк (`rufuzzy match`) |
| [`08_python_ctypes_bindings`](08_python_ctypes_bindings/) | Python | Локальный `RuFuzzy` / `RuFuzzyIndex` через C-ABI (`ctypes`, `.rfz`, `search_batch`, проверка версий, профилей и компактных артикулов) |
| [`09_registry_hot_reload`](09_registry_hot_reload/) | Go | Многоиндексный потокобезопасный `Registry`, атомарное обновление индекса `.rfz`, `SearchBatch` с `context.WithTimeout`, отпечатки `Fingerprint()` и статистика лимитов |
| [`10_browser_wasm`](10_browser_wasm/) | JS / HTML / WASM | Сборка `cmd/rufuzzy-wasm`, тонкая обёртка `wasm/rufuzzy.js` (0 зависимостей), браузерное демо и Node.js-скрипт с бинарным `.rfz` |
| [`11_sku_kit_and_direction_gate`](11_sku_kit_and_direction_gate/) | Python | Двухступенчатая проверка товарных позиций: поиск модели через `RuFuzzyIndex` (`ключ → список SKU`) и трёхисходная проверка комплектности и направленности (`MERGE / REJECT / ABSTAIN`) без транзитивных склеек через `unknown` |
