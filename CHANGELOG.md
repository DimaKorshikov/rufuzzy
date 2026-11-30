# Changelog

Все заметные изменения в `rufuzzy` фиксируются в этом файле.
Формат основан на [Keep a Changelog](https://keepachangelog.com/ru/1.1.0/), а проект следует [Semantic Versioning 2.0.0](https://semver.org/lang/ru/).

## [Unreleased]

## [0.2.0] - 2026-11-30

Плоский инвертированный индекс на байтовых аренах без GC-указателей, самопроверяемый бинарный формат `.rfz` (`Save` / `LoadIndex` / `LoadIndexMemory`, `IndexSchemaVersion = 1`), потоковый CLI (`cmd/rufuzzy`) и полный замер на `200 000` организаций против `RapidFuzz`, `PostgreSQL 17.10 pg_trgm` и Go-библиотек.

### Добавлено

- **Байтовые арены и индекс Top-K (`arena.go`, `index.go`, `index_test.go`):**
  - Плоский инвертированный индекс `BuildIndex`, `(*Index).Search`, `(*Index).SearchWithOptions`, `(*Index).SearchBatch`, `Len`, `Options`, `Text`, `Stats`, а также профили `DefaultIndexOptions()` и `ProductIndexOptions()`.
  - 20-байтовые заголовки документов (`docMeta`) и 4 плоских таблицы постингов (`uint32`, 0 указателей для сборщика мусора): символьные 3-граммы, `RuMetaphone` (полные и пословные), кросс-языковые ключи `CrossScriptKeys` и фонетические 3/4-граммы с отсечением частых ключей (`MaxPostingDF`) и ограничением числа просмотренных записей (редкие списки обрабатываются в первую очередь).
  - Конкурентная работа `Search` и `SearchBatch` без блокировок (рабочие буферы в `sync.Pool`) проверена под `go test -count=1 -race ./...`, детерминированное разрешение ничьих по возрастанию ID и защита от переполнения `k` и 32-битных границ индекса.
- **Бинарная сериализация `.rfz` (`index_io.go`, `IndexSchemaVersion = 1`):**
  - Атомарная запись `(*Index).Save` (`temp -> fsync -> rename`), потоковая запись `WriteTo` (с проверкой 32-битных границ арен и настроек до записи), потоковый двухпроходный `LoadIndex` / `LoadIndexFile` (пик RSS на загрузке равен размеру арены без дублирующей копии файла и с защитой от подмены файла во время чтения) и `LoadIndexMemory` (с копированием арен для изоляции от мутаций входного буфера).
  - Полная проверка заголовка, версий `IndexSchemaVersion` / `PhoneticRulesVersion`, контрольной суммы SHA-256 и всех границ секций/смещений/docID **до выделения памяти** (`ErrInvalidIndex`, `ErrCorruptedIndex`, `ErrIncompatibleSchema`, `ErrIncompatiblePhoneticRules`).
- **Потоковый CLI (`cmd/rufuzzy/main.go`, `cmd/rufuzzy/main_test.go`, `Makefile: build-cli`):**
  - Подкоманды `version`, `phonetic`, `distance`, `score`, `index`, `match` (потоковый TSV/строгий RFC 4180 CSV/stdin в пуле воркеров с сохранением строгого порядка вывода, ограниченным окном активных заданий `O(workers)`, немедленной остановкой чтения при ошибке записи, проверкой ошибок вывода во всех командах и защитой от перезаписи входных файлов через `os.SameFile`).
- **Примеры, тетрадка и воспроизводимые сравнения:**
  - Локальные проверяемые примеры `examples/05_index_top_k_and_breakdown`, `examples/06_index_save_load`, `examples/07_cli_tsv_matching/pipeline.sh` и вторая интерактивная Jupyter/Colab-тетрадка `examples/notebooks/02_index_200k_and_cli.ipynb` (все проверяются в CI через `tests/test_examples.py`).
  - Скрипт сравнения с настоящим `PostgreSQL 17.10 pg_trgm` (`GIN %` и `GiST KNN`, SQL, `EXPLAIN (ANALYZE, BUFFERS)` и дайджест образа) — `benchmarks/bench_pg_trgm.py` и изолированный подмодуль сравнения с нативными Go-библиотеками (`benchmarks/go_competitors/`).

### Изменено

- **Одноалфавитная фонетическая формула `Score` (`score.go`, `phonetic_cross.go`):** для пар внутри одного алфавита (например, кириллица ↔ кириллица) фонетический канал теперь сравнивает первичные склеенные ключи `CrossScriptKeys` без пробелов вместо попарного перебора всех веток (`crossCyrillicPrimary` с сохранением всех Unicode-цифр и полным совпадением `Score` и `Index.Search`). На эталонах `Wikidata` (`91.6%`) и `tests/golden/` (`100.0%`, `FPR = 0.0%`) показатели не изменились, но у потребителей с тонкой калибровкой порогов на одноалфавитных парах оценки могут незначительно сместиться.

### Ускорение и исправления методики замеров

- `metrics.go`, `phonetic_cross.go`, `score.go`: L1-таблица пар символов `[60][60]uint8` и стековые буферы в `WeightedDamerau`, `DamerauLevenshtein` (с проверкой переполнения размера матрицы), `JaroWinkler` и `weightedASCIIKeySim`, `trigramMapAgainstNorm` без аллокации `map`, стековый `tokenSetRatioFromTokens` и быстрый `crossCyrillicPrimary` для одноалфавитной кириллицы.
- `benchmarks/compare_models.py`, `benchmarks/render_charts.py`, `cmd/rufuzzy-bench/main.go`: единый фиксированный пул запросов с явным выводом числа запросов (`n_queries`) в каждой строке таблиц, проверка `Top-5 hit` без лишней копии каталога в памяти, единый источник `Base/Peak RSS` (`/proc/self/status`), округление разниц полноты `math.Round` по исходным счётчикам, сверка `catalog_sha256`/`rufuzzy_version` при переносе блоков и раздельные строки `Index` и `MatchTopK` на Light/Dark SVG-графиках.

### Фактические замеры `v0.2.0` (`200 000` организаций Yandex Geo Reviews MIT + Wikidata CC0)

- **`rufuzzy 0.2.0 Index` (1 поток, `LoadIndex` с диска `.rfz` `48.0 МБ`):** `p50 = 1.16 мс`, `p99 = 8.65 мс`, `565.5 запр/с`, `Top-5 hit = 98%`, `LoadIndex = 96 мс`, `Base RSS = 50.5 МБ`, `Peak RSS = 72.4 МБ` (`BuildIndex = 2 817 мс`).
- **`rufuzzy 0.2.0 Index batch` (32 ядра):** `1.04 мс / запрос`, `959.2 запр/с`, `Peak RSS = 85.7 МБ` (против `44.56 мс` / `22.4 запр/с` / `322.2 МБ` у `RapidFuzz WRatio cdist`).
- **`PostgreSQL 17.10 pg_trgm` (те же 200k и 100 запросов):** `GIN %` — `p50 = 8.98 мс`, `p99 = 140.69 мс`, `53.4 запр/с`, `13.6 МБ` индекс, `Top-5 hit = 97%`; `GiST KNN` — `p50 = 54.46 мс`, `p99 = 193.03 мс`, `13.1 запр/с`, `23.6 МБ` индекс, `Top-5 hit = 98%`.
- **Полнота индекса против полного перебора `MatchTopK`:** `Wikidata RU→EN` `90.7%` vs `91.6%` (`-0.9 п.п.`, `R@1 = 84.6%`), `EN→RU` `90.3%`, `RU→RU` `65.3%` vs `63.9%` (`+1.5 п.п.`), `golden` `98.8%` vs `100.0%` (`-1.2 п.п.`, `EN↔RU = 97.5%`).

## [0.1.1] - 2026-11-30

Укрепление защит, контрактов API и гигиены по итогам независимого аудита (`gpt-6.2-astra`).

### Добавлено

- Профили для товарных карточек и характеристик: `ProductNormalizeOptions()` (`normalize.go`) и `ProductMatchOptions()` (`score.go`), сохраняющие неоднозначные короткие токены (`kg`, `ag`, `co`).
- `CrossScriptKeysWithOptions(s, opts)` (`phonetic_cross.go`) — кросс-языковая проекция теперь уважает выбранный профиль нормализации (`Prepare` передаёт `opts.Normalize`).
- Защита связанных пар «число + каноническая единица» (`5kg == 5 kg == 5 кг`, `16gb == 16 gb == 16 гб`, но `5 kg ≠ 5`, `5 kg 10 g ≠ 10 kg 5 g`, `16gb ≠ 16 mb`; предлог «в» перед кириллическим словом не принимается за вольты) и асимметричных товарных категорий (`ПК Альфа ≠ Альфа`) в `score.go`.
- Кросс-языковая защита коротких корней `preparedCrossShortEntityPenalty` для конфликтов звонкости начальной шумной согласной перед гласной/сонорной (`Дайсон` ≠ `Tyson`, `Dyson` ≠ `Тайсон` в обоих направлениях).
- Прямые регрессионные и стресс-тесты в `core_test.go`: конкурентное чтение `Prepared` из 16 горутин со сменой профилей под `-race`, совпадение `Score` и `ScorePrepared` при переключении флагов в обе стороны, нулевые и невалидные `WeightOptions`/`MatchOptions`, точные расстояния на границе 63/64/65 и 1 000 рун (включая истинное расстояние `2` против `OSA = 3` на `x*254+CA` / `x*254+ABC`), хвостовое отличие за пределом 48 фонетических токенов, граничные кейсы `MatchTopK`, симметрия, эмодзи, чистые и смешанные CJK-токены (`A東京` vs `A大阪`) и невалидный UTF-8.

### Исправлено

- `normalize.go`: убрано безусловное удаление `"пк"` из `legalSuffixes`; короткие 2-буквенные ОПФ (`kg`, `ag`, `co`, `bv`, `nv`, `sa`, `oy`, `ab`, `as`, `lp`, `ug`, `од`) удаляются только с конца названия и только если предыдущий токен не содержит цифр (`5 kg` сохраняет `kg`, а `Bosch GmbH & Co. KG` и `Siemens AG` очищаются по-прежнему).
- `phonetic_ru.go`: `DropAdjectiveEnding` теперь проверяет длину в рунах (`utf8.RuneCountInString(s) > 7`), а не в байтах UTF-8 (слово `"ский"` больше не срезается в пустой ключ).
- `metrics.go`: проверка и нормализация `WeightOptions` (отрицательные, `NaN`, `Inf` и нулевые поля подставляют значение по умолчанию по отдельности, результат зажат в `[0, 1]`); `OSADistance` и `DamerauLevenshtein` предварительно обрезают общие префикс и суффикс, причём `DamerauLevenshtein` всегда сохраняет истинное (неограниченное) расстояние, а `OSADistance` использует линейную память для строк ДП (`O(min(na, nb))` для строк ДП, `O(len(a)+len(b))` с декодированием рун).
- `phonetic_cross.go`: ограничение матрицы в `phoneticTokenSetSim` (`maxPhoneticTokens = 48`) с учётом длины всех исходных токенов (отличие в 49-м слове больше не даёт ложного `1.0`), сохранение и рунное сравнение сторонних не-ASCII букв как в отдельных, так и в смешанных токенах (`A東京` ≠ `A大阪`).
- `score.go`: `ScorePrepared` даёт тождественный `Score` результат при переключении опций в обе стороны (включая отключение `GuardNumbers`); при точном совпадении в `Breakdown` поля `Phonetic` и `CrossScript` заполняются только для включённых каналов.
- `tools/release_check.py` и `.github/workflows/ci.yml`: ошибка `git ls-files` теперь валит проверку, добавлены проверки `.env*` и паттернов секретов по всем отслеживаемым текстовым файлам, в CI заданы `permissions: contents: read` и SHA-пиннинг actions.
- `README.md`, `benchmarks/compare_models.py`, `benchmarks/render_charts.py`, `cmd/rufuzzy-bench/main.go`, `examples/notebooks/01_rufuzzy_vs_rapidfuzz.ipynb`, `CONTRIBUTING.md`, `ROADMAP.md`: исправлена доля одноимённых сущностей Wikidata (`1.5%`, 26 из 1 748), в SVG подписаны колонки `WD RU→EN` и `GOLDEN FPR`, в `RESULTS.md` отдельно указаны даты замеров качества и масштабирования, в тетрадке уточнена подпись `Gold FPR@.8` и ссылка на тег `v0.1.1`, выровнен подбор лучшего F1 до округления в Go и Python, уточнены инструкции и критерии приёмки `v0.2.0`–`v0.6.0`.

### Изменения фонетических ключей и пограничных пар (`PhoneticRulesVersion`: 1 → 2)

| Вход | Поведение в v0.1.0 (`rules=1`) | Поведение в v0.1.1 (`rules=2`) | Причина |
|---|---|---|---|
| `5 kg` vs `5` | `1.000` (`kg` удалялся как ОПФ) | `0.451` (`kg` сохранён) | `kg` после числа — единица измерения, а не ОПФ |
| `ПК Альфа` vs `Альфа` | `1.000` (`пк` удалялся как ОПФ) | `0.697` (`пк` сохранён) | `пк` неоднозначно с «персональный компьютер» |
| `Дайсон` vs `Tyson` | `1.000` (обход `GuardShortEntities`) | `0.750` (ниже порога `0.80`) | Конфликт звонкости начальной согласной на коротком корне |
| `RuMetaphoneWithOptions("ский", DropAdjectiveEnding: true)` | `""` (`len` считал 8 байт) | `"СКИ"` (4 руны ≤ 7) | Длина проверяется строго в рунах |

На контрольном `Wikidata test` (`1 748` Q-ID): `RU→EN R@1 = 83.9%`, `R@5 = 91.6%` (`+4.0 п.п.` над `AnyAscii + RapidFuzz ratio` `87.6%`, предприятия выросли с `78.2%` до `78.6%`, `FPR@0.80 = 4.0%`); на `tests/golden/` `R@1` вырос с `96.2%` до `96.5%`, `MRR@10` с `0.980` до `0.983`, `R@5 = 100.0%`, `FPR@0.80 = 0.0%`.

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

[Unreleased]: https://github.com/DimaKorshikov/rufuzzy/compare/v0.2.0...HEAD
[0.2.0]: https://github.com/DimaKorshikov/rufuzzy/compare/v0.1.1...v0.2.0
[0.1.1]: https://github.com/DimaKorshikov/rufuzzy/compare/v0.1.0...v0.1.1
[0.1.0]: https://github.com/DimaKorshikov/rufuzzy/releases/tag/v0.1.0
