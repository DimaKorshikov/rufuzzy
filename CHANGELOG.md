# Changelog

Все заметные изменения в `rufuzzy` фиксируются в этом файле.
Формат основан на [Keep a Changelog](https://keepachangelog.com/ru/1.1.0/), а проект следует [Semantic Versioning 2.0.0](https://semver.org/lang/ru/).

## [Unreleased]

## [0.1.0] - 2026-11-29

Первый публичный релиз Go-ядра `rufuzzy` (`stdlib`, 0 внешних зависимостей, MIT).

### Добавлено

- Контракт версионирования в `version.go` (`Version = "0.1.0"`, `ABIVersion = 1`, `IndexSchemaVersion = 1`, `PhoneticRulesVersion = 1`) и smoke-тест `version_test.go`.
- **Go-ядро `v0.1.0` (`stdlib`, 0 зависимостей):**
  - `normalize.go` — `Normalize`, `NormalizeEntity`, `Tokenize`, ремонт смешанных омоглифов (с защитой ГОСТ-индексов `Iа`/`IIб`), фолдинг диакритики, очистка RU/EN/DE/FR юрсуффиксов и доменов (с сохранением модельных модификаторов вроде `SE` в `iPhone SE` и собственных имён организаций), `ExtractNumericTokens`;
  - `phonetic_ru.go` — улучшенный пословный `RuMetaphone` / `RuMetaphoneWithOptions`;
  - `phonetic_cross.go` — мультиключевой кросс-языковой проектор `CrossScriptKey` / `CrossScriptKeys` / `CrossScriptSimilarity` (единый ASCII фонетический алфавит без хардкода брендов и 1-к-1 сопоставление многословных токенов с весом длины);
  - `metrics.go` — битовый Myers `uint64` `Levenshtein`, `OSADistance`, истинный `DamerauLevenshtein`, симметричный `WeightedDamerau` (фонетика + удвоения + ЙЦУКЕН/QWERTY), `JaroWinkler`, `TrigramJaccard`, `TokenSortRatio`, `TokenSetRatio`;
  - `score.go` — `Prepare`, `Score`, `ScorePrepared`, `MatchTopK` с объяснимым `ScoreBreakdown` и защитой числовых моделей (`iPhone 14 ≠ 15`, `iPhone SE ≠ iPhone`, `RTX 4060 ≠ 4070`) и коротких корней (`Омск ≠ Томск`, `Bosch ≠ Boss`, `тверь ≠ дверь`).
- Архитектурное исследование рынка, алгоритмов русской и кросс-языковой фонетики и выбора языка: `docs/research/2026-11-29-landscape-and-architecture.md`.
- Открытый контрольный набор [`tests/golden/golden_pairs.tsv`](tests/golden/golden_pairs.tsv) (`325` пар по 5 срезам, включая `120` EN↔RU брендов и `65` трудных отрицательных пар) + Go-валидация и автоматический тест качества `golden_test.go` (`TestGoldenPairsQualityGate`).
- Воспроизводимое **сравнение с 12 вариантами конкурентов** в изолированных подпроцессах (`cmd/rufuzzy-bench`, `benchmarks/fetch_open_datasets.py`, `benchmarks/compare_models.py`, `benchmarks/results.json`, `benchmarks/RESULTS.md`, `benchmarks/requirements.txt`, `tests/test_benchmark.py`):
  - `100.0%` `Golden R@5` и `0.0%` `FPR@0.80` (`ROC-AUC = 0.999`);
  - **`91.9%`** `RU→EN R@5` (`R@1 = 83.9%`, `MRR@10 = 0.874`, `FPR@0.80 = 4.0%`, `ROC-AUC = 0.917`) на независимом контрольном `Wikidata Aliases CC0 test` (`1 748` Q-ID, 0 пересечений с `dev`) против `87.6%` / `27.8%` `FPR` у `AnyAscii + RapidFuzz ratio` и `0.7%` / `28.0%` у `RapidFuzz WRatio` на исходном тексте; преимущество на всех шести типах сущностей (`92.9%` бренды, `89.4%` торговые марки, `78.2%` предприятия, `76.7%` бизнес, `66.7%` автопроизводители, `96.5%` города).
- Проверяемые примеры `examples/01..04`, интерактивная Jupyter/Colab-тетрадка `examples/notebooks/01_rufuzzy_vs_rapidfuzz.ipynb` и автотест `tests/test_examples.py` (включая живой прогон ячеек тетрадки).
- Генератор Light/Dark SVG-графиков (`benchmarks/render_charts.py` → `assets/benchmark-*.svg`, `assets/pipeline-*.svg`), акварельная обложка `assets/cover.jpg`, проверка целостности `tools/release_check.py`, `CONTRIBUTING.md` и GitHub Actions CI (`.github/workflows/ci.yml`).
- Дорожная карта `ROADMAP.md` с зафиксированными замерами, волнами мультиязычных биндингов (`npm WASM`, `Composer`, `NuGet`, `Maven`), настройкой PyPI/`conda-forge` и полной матрицей конкурентов.

[Unreleased]: https://github.com/DimaKorshikov/rufuzzy/compare/v0.1.0...HEAD
[0.1.0]: https://github.com/DimaKorshikov/rufuzzy/releases/tag/v0.1.0
