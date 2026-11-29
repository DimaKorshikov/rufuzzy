# Примеры использования `rufuzzy`

В папке собраны два формата проверяемых примеров:

1. **Локальные примеры (`01..04`)** на чистом Go (`stdlib`, 0 зависимостей) — работают полностью офлайн и автоматически запускаются в CI (`make test-examples`).
2. **Jupyter-тетрадки ([`notebooks/`](notebooks/README.md))** для Google Colab и локального Jupyter — интерактивное сравнение `rufuzzy` с `RapidFuzz` на кросс-языковых брендах, опечатках и трудных отрицательных парах.

---

## Jupyter-тетрадки (Google Colab и локальный Jupyter)

| Тетрадка | Что показывает | Colab |
|---|---|---|
| [01 · Сравнение rufuzzy и RapidFuzz](notebooks/01_rufuzzy_vs_rapidfuzz.ipynb) | Сравнение RapidFuzz с транслитерацией и без неё на названиях и моделях (`iPhone 14` vs `15`), запуск Go-ядра `rufuzzy` и сравнение метрик по 5 срезам `tests/golden/` | [Открыть](https://colab.research.google.com/github/DimaKorshikov/rufuzzy/blob/main/examples/notebooks/01_rufuzzy_vs_rapidfuzz.ipynb) |

---

## Локальные примеры (`01..04`, без сети)

Запуск любого примера из корня репозитория:

```bash
go run ./examples/01_phonetic_ru_and_cross_script
```

| Пример | Язык | Что показывает |
|---|---|---|
| [`01_phonetic_ru_and_cross_script`](01_phonetic_ru_and_cross_script/) | Go | Улучшенный `RuMetaphone` (оглушение, редукция, аффрикаты) и мультиключевой проектор `CrossScriptKeys` для сопоставления брендов на русском и английском (`Xiaomi`, `Grundfos`, `Kärcher`, `Yves Rocher`, `Peugeot`) |
| [`02_string_metrics_and_weights`](02_string_metrics_and_weights/) | Go | Сравнение всех строковых метрик: битовый `Levenshtein` (Myers u64), истинный `DamerauLevenshtein`, `WeightedDamerau`, `JaroWinkler`, `TrigramJaccard`, `TokenSortRatio`, `TokenSetRatio`, `CrossScriptSimilarity` |
| [`03_entity_normalization_and_legal_suffixes`](03_entity_normalization_and_legal_suffixes/) | Go | Удаление юридических суффиксов (`ООО`, `ПАО`, `ГК`, `GmbH`, `Inc`, `Co., Ltd.`), доменов (`.ру`) и исправление смешанных русско-латинских омоглифов с защитой обозначений ГОСТ (`IIа`, `Iб`) |
| [`04_contrastive_pairs_and_thresholds`](04_contrastive_pairs_and_thresholds/) | Go | Контрастная проверка на пороге `0.80`: верные совпадения против трудных отрицательных пар (`Омск` ≠ `Томск`, `Bosch` ≠ `Boss`, `тверь` ≠ `дверь`, `iPhone 14` ≠ `15`, `RTX 4060` ≠ `4060 Ti`, аксессуары и подразделения) |
