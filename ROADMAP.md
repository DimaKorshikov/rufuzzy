# Дорожная карта `rufuzzy`

> **Статус:** опубликованы `v0.1.0`–`v0.5.2` (PyPI `pip install rufuzzy` для Linux/macOS/Windows, GitHub Release `v0.5.2` с 6 артефактами + `SHA256SUMS.txt`, ядро правил **`PhoneticRulesVersion = 8`**, свежие бенчмарки и SVG-инфографики `v0.5.2`, `0/129` `FPR@0.80` на `tests/golden/`, рецепт `conda-forge` с актуальным `sdist` SHA-256; при обновлении с `v0.4.3–v0.5.1` индексы `.rfz` требуют пересборки), следующий этап — подача PR в `conda-forge/staged-recipes` и `v0.6.0` (`MinHash/LSH`, фильтр групп в `.rfz`, `npm`/WASM)
> **Контур:** открытый open-source проект (MIT), сателлит экосистемы [rulemma](https://github.com/DimaKorshikov/rulemma)
> **Стек:** Go `stdlib` (0 зависимостей) + байтовый индекс, CLI, `Registry`, `C-ABI v1`, Python `ctypes` (`v0.3.0` ✅) + WebAssembly (`v0.4.0` ✅) + `v0.4.1`–`v0.4.3` (`BuildIndexContext`/`LoadDir`/rules v5–v7 ✅) + PyPI/`conda-forge` и `rules v8` (`v0.5.0`–`v0.5.2` ✅) → `v0.6.0` (`MinHash/LSH`, `group_id`, `npm`/WASM)

---

## 1. Миссия и границы ответственности

`rufuzzy` решает задачу **быстрого фонетического и нечёткого сопоставления сущностей на русском и смешанном RU/EN языке** (бренды, организации, модели, топонимы, справочники тегов и каталогов) — там, где точная морфологическая нормализация (`rulemma`) уже отработала, но остался «хвост» из транслита, фонетических искажений, опечаток в именах собственных и разного порядка слов.

**Принцип «не делать монстра»:**
- Внутри `rufuzzy`:
  - фонетические кодеры: Русский Metaphone (развитая схема П. Каньковского) + кросс-языковая EN↔RU фонетическая проекция;
  - строковые метрики: Levenshtein (Myers до 64 рун), Damerau-Levenshtein и взвешенное расстояние OSA, Jaro-Winkler, символьный Jaccard/Dice, Token-Sort и Token-Set;
  - быстрый 2-ступенчатый поиск Top-K по справочникам 10k–500k записей (`v0.2.0` ✅: триграммный + фонетический инвертированный индекс поверх байтовых арен без GC, `Save`/`LoadIndex` с проверкой SHA-256 и потоковый CLI);
  - опциональный нормализатор сущностей (регистр, `ё→е`, унификация кавычек/дефисов, снятие юрсуффиксов `ООО`/`АО`/`ИП`/`Ltd`/`GmbH`/`Inc` для матчинга компаний).
- Строго вне `rufuzzy`:
  - морфология, падежи, согласование и лемматизация (`rulemma`);
  - контекстное исправление опечаток и раскладки в связном тексте (`ruspell`);
  - склонение ФИО (`rufio`);
  - нейросети, плотные векторные эмбеддинги, ANN-индексы, внешние СУБД;
  - закрытые коммерческие справочники брендов и каталожные таблицы (при наличии подключаются пользователем извне как обычные входные данные).

---

## 2. Логика версионирования

Проект придерживается единого стандарта экосистемы `rulemma` на базе [Semantic Versioning 2.0.0](https://semver.org/lang/ru/) и [Keep a Changelog 1.1.0](https://keepachangelog.com/ru/1.1.0/). Версионируются **четыре независимых контракта** (зафиксированы в `version.go`):

| Контракт | Константа | Правила инкремента |
|---|---|---|
| **Версия библиотеки** | `Version` (`MAJOR.MINOR.PATCH`) | До `v1.0.0`: `0.X.0` — крупный этап (новый индекс/алгоритм/платформа), `0.X.Y` — багфиксы, настройка весов без слома API, оптимизации. С `v1.0.0`: `MAJOR` — только breaking API, `MINOR` — совместимые фичи, `PATCH` — фиксы |
| **C-ABI контракт** | `ABIVersion = 1` *(активна с v0.3.0)* | Строго append-only. Новые экспортируемые функции `rufuzzy_*` добавляются рядом со старыми; сигнатуры и структуры не меняются. При загрузке `.so/.dylib/.dll` обёртки проверяют `rufuzzy_abi_version()` и capability-флаги |
| **Схема сериализации индекса** | `IndexSchemaVersion = 1` *(активна с v0.2.0)* | Бинарный формат `.rfz` (`RFZIDX`, с контрольной суммой SHA-256, таблицей 11 секций, версией правил и профилем нормализации) проверяет `IndexSchemaVersion` и все смещения до выделения памяти и выдаёт понятную ошибку несовместимости |
| **Версия фонетических ключей** | `PhoneticRulesVersion = 8` | Инкрементируется при любом изменении правил `RuMetaphone`, снятия юрформ, склейки артикулов или `CrossScriptKeys`, которое меняет канонический ключ на стабильных словах — чтобы потребители, хранящие фонетические ключи в БД/индексах, точно знали, когда нужен перерасчёт |

**Единая синхронизация релизов:**
- Все версионные файлы (`version.go`, `pyproject.toml`, `python/rufuzzy/__init__.py`, `CHANGELOG.md`, `README.md`) проверяются единым скриптом `make release-check`.
- Каждый релиз публикуется аннотированным git-тегом `vX.Y.Z` только после зелёного прогона `go vet`, `go test -race ./...`, золотых тестов фонетики/матчинга и бенчмарк-проверки.
- Изменения фонетических правил или скоринга, влияющие на выдачу пограничных пар, всегда документируются в отдельной секции `CHANGELOG.md` с точными цифрами «было → стало».

---

## 3. Критерии приёмки и ориентиры сравнения

Развитие `rufuzzy` идёт строго от измеримого выигрыша над существующими методами сравнения (`RapidFuzz`, `AnyAscii + RapidFuzz`, базовый `RuMetaphone`, триграммы `pg_trgm`):

1. **Исходные ориентиры конкурентов (✅ ВЫПОЛНЕНО 2026-11-29, [benchmarks/RESULTS.md](benchmarks/RESULTS.md)):**
   - Зафиксированы открытые воспроизводимые эталоны:
     - **Контрольный набор [`tests/golden/golden_pairs.tsv`](tests/golden/golden_pairs.tsv)** (`325` пар по 5 срезам: `50` опечаток RU, `50` фонетика RU, `120` кросс-языковых брендов EN↔RU, `40` организаций с юрсуффиксами, `65` трудных отрицательных пар — `Омск ↔ Томск`, `Bosch ↔ Boss`, `Miele ↔ Milka`, `iPhone 14 ↔ iPhone 15`, `RTX 4060 ↔ RTX 4070`, `205/55 ↔ 205/65`, аксессуар vs основной товар);
     - **Wikidata Aliases (`CC0`, `benchmarks/fetch_open_datasets.py`)** — `3 591` сущность (`brand`, `trademark`, `automaker`, `enterprise`, `business`, `big_city`), строгое разбиение `dev` (`1 843` Q-ID) / `test` (`1 748` Q-ID, **0 пересечений Q-ID**, `1 735` уникальных EN-названий, `26` одноимённых сущностей = `1.5%`), `1 748` тестовых пар `RU→EN`, `681` RU-алиас и `400` трудных отрицательных пар;
     - **Yandex Geo Reviews 2023 (`MIT`)** — `200 000` строк справочника (`143 417` уникальных `name_ru` + `56 583` сочетания `Название (Город)`) для замера масштабирования `10k / 50k / 200k`.
   - **Фактические показатели конкурентов (изолированные процессы `--worker`, Python 3.12, Linux x86_64):**
     - **Кросс-языковой `RU→EN Recall@5`:** **`0.0%`** на `tests/golden/` и **`0.0%–2.8%`** на `Wikidata CC0` у 11 конфигураций без транслитерации (`RapidFuzz WRatio`: `0.7%`, `RapidFuzz DamerauLevenshtein`: `2.2%`, `RuMetaphone 2002`: `0.0%`, `3-граммы (Python)`: `1.1%`, `sklearn TF-IDF`: `1.0%`), и **`87.6%`** у сильного ориентира **`AnyAscii + RapidFuzz ratio`**.
     - **Ложные срабатывания (`FPR@0.80`) на трудных отрицательных парах:** на `tests/golden/` — `AnyAscii + RapidFuzz ratio` `35.4%`, `RapidFuzz WRatio` / `thefuzz` `40.0%` (`67%` на ловушках моделей/чисел), `JaroWinkler` / `jellyfish` `63.1%`; на `Wikidata test` (400 пар) — `AnyAscii + RapidFuzz ratio` `27.8%`, `RapidFuzz WRatio` `28.0%`.
     - **Задержка поиска Top-5 на `200 000` организаций (`Yandex Geo Reviews`):** `AnyAscii + RapidFuzz ratio` `p50 = 62.3 мс` (`15.5/с`, `79.6 МБ`), `RapidFuzz WRatio` `p50 = 592.1 мс` (`1.6/с`), `RapidFuzz WRatio cdist (32 cores)` среднее `50.1 мс` (`20/с`, пик `313.9 МБ` RAM), `sklearn TF-IDF` `16.0 мс` (`222.2 МБ` RAM), `3-граммы (Python)` `10.2 мс` (`103.4 МБ` RAM).
2. **Критерий качества и скорости `rufuzzy` (`v0.1.0` / `v0.1.1` и байтовый индекс `v0.2.0` ✅ ВЫПОЛНЕНО):**
   - **Фактический замер качества `v0.2.0` (`Wikidata CC0 test`, `1 748` Q-ID + `tests/golden/golden_pairs.tsv` 325 пар):**
     - **Кросс-языковой `RU→EN Recall@5`:** **`100.0%`** на `tests/golden/` (`R@1 = 96.5%`, `MRR@10 = 0.983`) и **`91.6%`** (`R@1 = 83.9%`, `MRR@10 = 0.873`) на независимом **`Wikidata CC0 test`** против **`87.6%`** у `AnyAscii + RapidFuzz ratio` (`+4.0 п.п.`) и `≤ 2.8%` без транслитерации.
     - **Ложные срабатывания (`FPR@0.80`):** **`0.0%`** на `tests/golden/` (`ROC-AUC = 0.999`) и **`4.0%`** (`ROC-AUC = 0.917`) на `Wikidata test` (против `27.8%` у `AnyAscii + RapidFuzz ratio`).
     - **Преимущество на всех 6 срезах `Wikidata test`:** бренды `92.9%` vs `85.9%`, торговые марки `89.4%` vs `85.4%`, предприятия `78.6%` vs `75.2%`, бизнес `76.7%` vs `63.1%`, автопроизводители `66.7%` vs `59.3%`, города `95.9%` vs `92.9%`.
   - **Фактический замер индекса `v0.2.0` на `200 000` организациях (`Yandex Geo Reviews MIT`, 100 фиксированных запросов):**
     - **Скорость и память (`LoadIndex` `.rfz` `48.0 МБ` за `96 мс`):** **`p50 = 1.16 мс`** (цель `< 1.5 мс`), `p99 = 8.65 мс`, **`565.5 запр/с`** в 1 потоке (`959.2 запр/с` в `SearchBatch` на 32 ядрах), `Top-5 hit = 98%`, **`Base RSS = 50.5 МБ` / `Peak RSS = 72.4 МБ`** (цель `< 80 МБ`), против `8.98 мс` / `140.69 мс` у `PostgreSQL 17.10 pg_trgm (GIN %)` и `10.57–592.66 мс` у `RapidFuzz`.
     - **Полнота индекса против полного перебора `MatchTopK`:** `Wikidata RU→EN` `90.7%` против `91.6%` (`-0.9 п.п.`, цель `<= 1 п.п.`, `R@1 = 84.6%`), `EN→RU` `90.3%`, `RU→RU` `65.3%` против `63.9%` (`+1.5 п.п.`), `golden` `98.8%` против `100.0%` (`-1.2 п.п.`).

---

## 4. Этапы развития (`v0.1.0` → `v1.0.0`)

### Этап 0 — Инициализация и исследование ✅ (2026-11-29)
- Создан репозиторий, лицензия MIT, `go.mod`, контракт версий `version.go`, `CHANGELOG.md`, `ROADMAP.md`.
- Завершено стартовое исследование рынка, конкурентов, русской фонетики и выбора языка: [docs/research/2026-11-29-landscape-and-architecture.md](docs/research/2026-11-29-landscape-and-architecture.md).

### Этап 1 — `v0.1.0` / `v0.1.1`: Базовое Go-ядро, русская фонетика и контрольный бенчмарк ✅ (опубликован `v0.1.0` 2026-11-29, патч `v0.1.1` 2026-11-30)
- ✅ **Нормализация сущностей (`normalize.go`):** профили `EntityNormalizeOptions()` и `ProductNormalizeOptions()`, ремонт омоглифов с защитой ГОСТ-индексов (`IIа`/`Iб`), диакритика/умлауты, очистка корпоративных ОПФ (с защитой товарных единиц `5 kg ≠ 5`, `ПК Альфа ≠ Альфа` и модификаторов `iPhone SE`), доменов и извлечение числовых/модельных токенов.
- ✅ **Фонетика (`phonetic_ru.go`, `phonetic_cross.go`):**
  - `RuMetaphone` / `RuMetaphoneWithOptions` — пословный Русский Metaphone (проверка длины суффиксов строго в рунах);
  - `CrossScriptKey` / `CrossScriptKeys` / `CrossScriptKeysWithOptions` / `CrossScriptSimilarity` — мультиключевой проектор `EN↔RU` без хардкода брендов, 1-к-1 сопоставление многословных токенов и корректная работа со сторонними не-ASCII письменностями.
- ✅ **Строковые метрики и гибридный скорер (`metrics.go`, `score.go`):**
  - Myers `uint64` `Levenshtein`, `OSADistance` (линейная память для строк ДП после обрезки общих префиксов и суффиксов), истинный `DamerauLevenshtein`, проверенный `WeightedDamerau`, `JaroWinkler`, `TrigramJaccard`, `TokenSortRatio`, `TokenSetRatio`;
  - `Prepare`, `Score`, `ScorePrepared` (одинаковый результат со свежим `Score` при переключении профилей в обе стороны, конкурентное чтение проверено под `-race`), `MatchTopK`, `ProductMatchOptions`, защита числовых моделей, связанных пар «число + каноническая единица» (`5 kg == 5 кг`, `5 kg 10 g ≠ 10 kg 5 g`) и коротких корней в обоих алфавитах (`Омск ≠ Томск`, `Дайсон ≠ Tyson`).
- ✅ **Тесты, примеры, Colab-тетрадка, витрина и CI:** `tests/golden/golden_pairs.tsv` (`325` пар), `examples/01..04`, `examples/notebooks/01_rufuzzy_vs_rapidfuzz.ipynb`, акварельная обложка `assets/cover.jpg`, Light/Dark SVG, вычитка русской прозы через `aliceai-llm`, `tools/release_check.py` (с проверкой секретов и `.env*`) и GitHub Actions CI с `permissions: contents: read` и SHA-пиннингом.

### Этап 2 — `v0.2.0`: Индексный поиск Top-K, байтовые арены, `Save`/`Load` и CLI ✅ (2026-11-30)
- ✅ **Шаг 2.1 — Прототип отбора кандидатов и сопоставимый замер масштабирования:**
  - Единый фиксированный пул из 100 запросов (строгий префикс для сверхмедленных Python-обёрток), проверка `Top-5 hit` в том же прогоне, единый источник `Base/Peak RSS` (`/proc/self/status`) и раздельные даты замеров в `results.json` / `RESULTS.md`.
  - Проверен паритет `Index.Search` против полного перебора `MatchTopK`: на `Wikidata RU→EN` (`1 748` запросов) `90.7%` против `91.6%` (`-0.9 п.п.`, цель `<= 1 п.п.` выполнена, `R@1 = 84.6%`), на `EN→RU` `90.3%`, на `RU→RU` `65.3%` против `63.9%` (`+1.5 п.п.`), на `golden` `98.8%` против `100.0%` (`-1.2 п.п.`).
- ✅ **Шаг 2.2 — Плоский инвертированный индекс на байтовых аренах (`arena.go`, `index.go`):**
  - 20-байтовые `docMeta` + плоские `rawArena`/`normArena` и 4 плоских `postingTable` (`[]uint32`, 0 указателей для GC), отсечение частых ключей (`MaxPostingDF = 2048`), ограничение числа просмотренных записей (редкие списки первыми) и `CandidateCap = 48` с детерминированным разрешением ничьих.
  - Фактические замеры на `200 000` организациях (чистый `LoadIndex` с диска): **`p50 = 1.16 мс`** (цель `< 1.5 мс`), `p99 = 8.65 мс`, `565.5 запр/с` в 1 потоке (`959.2 запр/с` в `SearchBatch`), `Top-5 hit = 98%`, **`Base RSS = 50.5 МБ` / `Peak RSS = 72.4 МБ`** (цель `< 80 МБ`).
- ✅ **Шаг 2.3 — Бинарная сериализация (`Save` / `LoadIndex` / `LoadIndexMemory`, `IndexSchemaVersion = 1`):**
  - Самопроверяемый формат `RFZIDX` (`48.0 МБ` на 200k), заголовок с магией, `IndexSchemaVersion`, `PhoneticRulesVersion`, опциями, таблицей 11 секций и SHA-256; полная проверка границ и смещений **до выделения памяти**; атомарная запись (`Save`, `111 мс`); двухпроходный потоковый `LoadIndex` (`96 мс`, защита от подмены файла на лету); тесты идентичности выдачи и сценариев порчи/несовместимых версий.
- ✅ **Шаг 2.4 — Потоковый CLI (`cmd/rufuzzy`) и сравнение с Go / PostgreSQL:**
  - Подкоманды `version`, `phonetic`, `distance`, `score`, `index`, `match` (потоковый TSV/строгий RFC 4180 CSV/stdin в пуле воркеров с сохранением порядка строк, ограниченным окном активных заданий `O(workers)`, отменой чтения при ошибке записи и защитой входных файлов через `os.SameFile`), 3 новых примера `examples/05..07` и вторая тетрадка `examples/notebooks/02_index_200k_and_cli.ipynb`.
  - Сравнение с настоящим `PostgreSQL 17.10 pg_trgm` (`GIN %` `p50 = 8.98 мс`, `p99 = 140.69 мс`, `53.4 запр/с`, `13.6 МБ`; `GiST KNN` `p50 = 54.46 мс`, `13.1 запр/с`, `23.6 МБ`, с сохранением SQL, дайджеста образа и `EXPLAIN (ANALYZE, BUFFERS)`) и нативными Go-библиотеками (`benchmarks/go_competitors/`: `agnivade/levenshtein` `183.64 мс` / `4.2 запр/с`, `lithammer/fuzzysearch` `940.87 мс` / `44% hit`, `sahilm/fuzzy` `479.61 мс` / `44% hit`).

### Этап 3 — `v0.3.0`: Многоиндексный `Registry`, стабильный `C-ABI v1`, Python `ctypes` и правила v3 ✅ (2026-12-01)
- ✅ **Многоиндексный Go-контур (`registry.go`, `index.go`, `index_io.go`, `version.go`):**
  - Потокобезопасный `Registry` с атомарным обновлением на лету (`Register`, `BuildAndRegister`, `LoadAndRegister`, `Get`, `Delete`, `List`, `Stats`, `Search`, `SearchBatch`, `Close`), строгой валидацией имён справочников и защитными лимитами (`MaxIndexes`, `MaxTotalArenaBytes`, `MaxQueryRunes`, `MaxBatchSize`, `MaxTopK`).
  - `(*Index).Fingerprint()` (64-hex SHA-256 канонического `.rfz`), `SearchContext` / `SearchBatchContext` с отменой по `context.Context` и `GetVersionInfo()`.
- ✅ **Правила v3 (`PhoneticRulesVersion = 3`, `score.go`, `index.go`):**
  - Эквивалентность компактных буквенно-цифровых артикулов (`P-6000 == P 6000 == P6000`, `BM-2300W == BM2300W`, `МБ-23 == МБ23`, `WH-1000X == WH 1000X`) с сохранением защит номеров моделей (`P-6000 ≠ P-7000`) и единиц измерения (`блок 220 ≠ блок 220в`, `фен 2000w ≠ фен 2000`).
  - Уточнён штраф предлога «для»: аксессуарные и безглавные фразы (`чехол для Samsung vs Samsung`, `для iPhone 15 vs iPhone 15`) по-прежнему отсекаются, а фразы с общим главным словом (`подарки для женщин ↔ подарки женщинам`) больше не получают ложный штраф.
- ✅ **Стабильный `C-ABI v1` (`capi/capi.go`, 18 экспортируемых символов `rufuzzy_*`):**
  - Самодостаточные UTF-8 JSON-конверты с защитой от паник (`withRecover`) без глобальных гонок на `last_error`, явное освобождение строк `rufuzzy_free_str()` (безопасно для Windows CRT), потокобезопасный реестр `int64`-хендлов и capability-маска.
- ✅ **Официальный Python-пакет (`python/rufuzzy/`, 0 внешних pip-зависимостей, `pyproject.toml`, `setup.py`, `MANIFEST.in`):**
  - Локальные потокобезопасные классы `RuFuzzy` и `RuFuzzyIndex` поверх `librufuzzy` (`ctypes`), типизированные структуры результатов, проверка версий `check_version()`, защита `fork-after-load` по `_LOADED_PID` → `RuFuzzyForkError` и сборка чистого wheel (`1.1 МБ`).
  - **Фактические замеры Python на `200 000` организациях (`Yandex Geo Reviews MIT`, чистый подпроцесс после `LoadIndex`):** `rufuzzy 0.3.0 Python ctypes (1 поток)` — **`p50 = 1.51 мс`**, `485.0 запр/с`, `Top-5 hit = 98%`, `Base/Peak RSS = 77.6 / 102.5 МБ`; `rufuzzy 0.3.0 Python batch (all cores)` — **`2 822.1 запр/с`**, `Peak RSS = 119.2 МБ` (против `23.0 запр/с` и `322.7 МБ` у `RapidFuzz WRatio cdist`).
  - Проверяемые примеры `examples/08_python_ctypes_bindings/demo.py` и `examples/09_registry_hot_reload/main.go`, полный набор тестов `tests/test_python_bindings.py` и сборка/smoke-тест wheel в чистом `venv` в GitHub Actions CI.

### Этап 3.5 — `v0.4.0`: Выверенный контрольный корпус, правила v4 и WebAssembly (`cmd/rufuzzy-wasm`) ✅ (2026-12-01)
- ✅ **Построчная вычитка и расширение контрольного корпуса (`tests/golden/golden_pairs.tsv`, `325 → 401` пара, 6 срезов):**
  - Проведена построчная ревизия всех 325 исходных пар (устранены незакрытые вложенные кавычки, дубли после `ё→е`, смешение юрформ/брендов и шаткие отрицательные пары); добавлены 20 пар `EN → RU`, 5 пар со смешанными омоглифами, срез `sku_and_units` (`30` пар компактных артикулов и единиц) и 15 новых трудных отрицательных пар (`Recall@5 = 100.0%` по всем 5 положительным срезам, `ROC-AUC = 1.000`, `FPR@0.80 = 0.0%` против `41.2%` у `AnyAscii + RapidFuzz`).
  - Создан локальный многоотраслевой регрессионный корпус для контроля регрессий и калибровки на реальных данных (построчно вычитанный, не коммитится в публичный git).
- ✅ **Правила v4 (`PhoneticRulesVersion = 4`, `score.go`, `metrics.go`, `phonetic_cross.go`):**
  - Поддержка 3-буквенных префиксов артикулов перед числами от 2 цифр (`Bort BWS-900`, `DeWalt DWE-560K`, `Makita DHP-453`, `NVIDIA RTX 3060`, `Аквафор DWM-102S`) со стоп-листом обычных слов и единиц; диграф `дз → C` и ветка `nj → N | NC` (`ниндзя ↔ Ninja = 1.000`), альтернатива `ea → I | IA`, пара `а ↔ э` (`аппл ↔ эппл = 0.788`), защита дочерних организаций с ролевым словом (`СберСтрахование ≠ СберСтрахование жизни`).
  - Рост на `Wikidata CC0 test`: `MatchTopK` `91.8%` (`+0.2 п.п.`), `Index` `91.0%` (`+0.3 п.п.`), `EN→RU` `90.6%` (`+0.3 п.п.`), `FPR@0.80 = 4.0%`.
- ✅ **WebAssembly (`cmd/rufuzzy-wasm`, `wasm/rufuzzy.js`, `examples/10_browser_wasm/`, `tests/test_wasm.py`, `benchmarks/bench_wasm.py`):**
  - Реальный размер `rufuzzy.wasm` (`-trimpath -ldflags="-s -w"`): **`3.56 МБ`** сырой / **`0.99 МБ` `gzip -9`** (цель `< 1.5 МБ` выполнена с запасом), 0 путей хоста; холодный старт `27.9 мс` (Node.js V8) / `48.9 мс` (Chromium).
  - Прямая загрузка/сохранение бинарного `.rfz` через `Uint8Array`: в `Node.js v22 (V8)` по 100 фиксированных запросов для каждого размера — на `10 000` организаций `p50 = 3.84 мс` (`.rfz` `2.85 МБ`, загрузка `37 мс`), на `50 000` — `p50 = 6.18 мс` (`.rfz` `12.85 МБ`, загрузка `400 мс`, `Top-5 hit = 100%`).
- ✅ **Третья тетрадка:** `examples/notebooks/03_rulemma_and_rufuzzy.ipynb` — локальная связка морфологии (`rulemma`) и `rufuzzy` (`ctypes`) в Python.

### Этап 3.6 — `v0.4.1`: Суффиксы моделей (`rules v5`), `BuildIndexContext` и `Registry.LoadDir` ✅ (2026-12-03)
- ✅ **Правила v5 (`PhoneticRulesVersion = 5`, `score.go`):** склейка отбитых пробелом/дефисом однобуквенных суффиксов моделей (`ASUS RT-AX 53 U ↔ ASUS RT-AX53U = 1.000`, `DeWalt DWE 560 K ↔ DeWalt DWE560K = 1.000`, `Фильтр Аквафор DWM 102 S ↔ Фильтр Аквафор DWM102S = 1.000`) с защитой единиц измерения (`Bosch GSB 18 V`), предлогов (`МБ 23 к дому`), соседних кодов (`F 16 S 24 → f16 s24`) и разных моделей (`RT-AX 53 U ≠ RT-AX 55 U`, `DWE 560 K ≠ DWE 560 B`).
- ✅ **Контекстная сборка и загрузка каталога (`index.go`, `registry.go`):** `BuildIndexContext(ctx, corpus, opts)`, `(*Registry).BuildAndRegisterContext` и `(*Registry).LoadDir(dir)` (детерминированная загрузка `*.rfz` с поддержкой симлинков на обычные файлы и валидацией имён).
- ✅ **Эталон и замеры:** `tests/golden/golden_pairs.tsv` расширен до `409` пар (6 срезов, `100.0%` R@5, `0.0%` FPR@0.80 против `43.4%` у `AnyAscii + RapidFuzz`), `Wikidata test` `91.8%` / `91.0%` (`FPR 4.0%`), `rufuzzy.wasm` `3.74 МБ` raw / `1.03 МБ` `gzip -9` (`50k p50 = 3.12 мс`).

### Этап 3.7 — `v0.4.2`: Защита кросс-языковых и товарных ложных совпадений (`rules v6`) ✅ (2026-12-03)
- ✅ **Правила v6 (`PhoneticRulesVersion = 6`, `normalize.go`, `phonetic_cross.go`, `score.go`, `index.go`):** устранены ложные совпадения `ChatGPT ≠ ОДКБ` (`0.579`), `Smartavia ≠ Мордовия` (`0.693`), `KP.RU ≠ КПРФ` (`0.400`), `Samsung Galaxy ≠ Планшеты Samsung Galaxy A` (`0.603`), `NOAA ≠ ЯНАО` (`0.637`), `Axios ≠ ЯСИА` (`0.533`), `Kyodo ≠ Катар` (`0.640`), `Metro ≠ Метео` (`0.640`); расширены канонические категории ед./мн. ч. и EN-эквиваленты (`Samsung monitor ↔ Samsung монитор = 1.000`, `Tricolor TV ↔ Триколор ТВ = 1.000`), добавлены `.su`, 2-рунные домены, домены после цифр (`detector404.ru`), `dz → C` (`dzen.ru ↔ Дзен`), `M↔N` (`Bam ↔ Бан`) и единая обработка `j → C/Z/H/I`.
- ✅ **Эталон и замеры:** `tests/golden/golden_pairs.tsv` расширен до `421` пары (`100.0%` R@5, `0.0%` FPR@0.80 против `40.2%` у `AnyAscii + RapidFuzz`); на `Wikidata test` сохранено `91.8%` R@5 в полном переборе при росте R@1 (`84.2% → 84.6%`, `MRR 0.874 → 0.877`) и вырос Recall@5 индекса (`91.0% → 91.4%`, `EN→RU 90.6% → 90.9%`, `FPR 4.0%`), добавлен тест разрыва ранжирования на контрастных паронимах (`TestPhoneticRulesV6`).

### Этап 3.8 — `v0.4.3`: Защита товарных серий/линеек, падежи с `для ↔ на`, медиа-роли и усиленная EN↔RU фонетика (`rules v7`) ✅ (2026-12-04)
- ✅ **Правила v7 (`PhoneticRulesVersion = 7`, `normalize.go`, `phonetic_cross.go`, `score.go`, `index.go`):** отключён ложный буст `RuMetaphone` на смешанных RU+EN строках, добавлены защита однобуквенных серий (`realme P ≠ Realme B = 0.563`, `Samsung Galaxy A ≠ S = 0.581`), конфликт остатков при длинном общем префиксе (`Чехол для смартфона POCO ≠ Nike = 0.554`, `DEMIAND Duos ≠ Sanders = 0.511`, `Xiaomi Dual Zone ≠ Smart = 0.509`, `SHOCK G-Shock ≠ Souvenirclock = 0.461`), падежи категорий с `для ↔ на` (`Чехол для смартфона POCO ↔ Чехол на смартфон POCO = 0.844`), кириллические модификаторы моделей (`чехол на поко х7 про ↔ Чехол на POCO X7 Pro = 1.000`, `сиа про ↔ Sea Pro = 1.000`, с защитой предлога «про»), медиа-роли `канал/бот/чат` и `channel/bot/chat` (`Telegram-канал ≠ Telegram = 0.533`, `Telegram-канал Baza ≠ Telegram-канал = 0.602`, `Телеграм-канал ≠ Telegram-канал RT = 0.722`, `Telegram Channel ≠ Telegram Channel RT = 0.671`), симметричные скобочные уточнители (`Государственное Собрание ≠ (Ил Тумэн) = 0.594`, `… (СРНЦ) ≠ … (СРНЦ) (London) = 0.744`, `… (СРНЦ) ≠ … (СРНЦ) (Юг) = 0.732`, `… (Москва) ≠ … (Омск) = 0.706`, `(Малиновка) ≠ (Калиновка) = 0.732`), гладкое сжатие `>= 2` лишних токенов (`The Washington Post ≠ Вашингтон = 0.747`), консонантная защита длинных доменов (`progoroduhta.ru ≠ прокуратура = 0.684`), побуквенное прочтение латинских аббревиатур с проверкой звонкости (`RGB/DJI/HDMI/BBK/TCL = 1.000`, `BBC ↔ Би-би-си = 1.000`, `BBC ≠ Би-пи-си = 0.720`, `USB DC ≠ USB Тиси = 0.720`), консонантные коды (`WRX/DCD/CMX/ATX/CMS/CBD/GPS/LCD/NFC`), `-ds ↔ -дс/-дз`, EN/FR-кластеры (`dg/ng/kn/wh/wr/eu/sch/cer/тч`, `-is`, `one`), взаимная проекция `Х5 ↔ X5 = 1.000` и уточнённые правила `h`/`ау`/`aw` (`ваулина ≠ VALEHINO = 0.738`, `Huawei ↔ Хуавей = 1.000`, `Kawasaki ↔ Кавасаки = 1.000`).
- ✅ **Эталон и замеры:** `tests/golden/golden_pairs.tsv` расширен до `455` пар (`100.0%` R@5, `0.0%` FPR@0.80 против `42.2%` у `AnyAscii + RapidFuzz`); на `Wikidata test` `MatchTopK` вырос до `91.8%` R@5 (`R@1 = 85.2%`, `MRR = 0.881`, `ROC-AUC = 0.915`, `FPR 4.0%`, бренды `94.1%`, автопроизводители `70.4%`, предприятия `79.1%`), индекс вырос до `91.7%` R@5 (`R@1 = 85.5%`, разрыв с полным перебором `−0.1 п.п.`, `EN→RU = 91.2%`), `rufuzzy.wasm` — `3.94 МБ` raw / `1.09 МБ` `gzip -9` (`1 МБ = 1024 × 1024 байт`).

### Этап 4 — `v0.5.0`: Публикация в PyPI (`pip install rufuzzy`), GitHub Release assets и рецепт `conda-forge` ✅ (2026-12-05)

Цель — установка одной командой `pip install rufuzzy` без компилятора Go на Linux, macOS и Windows (по единому шаблону дистрибуции `rulemma v0.5.0`) и готовый рецепт для `conda-forge`:

1. ✅ **Подготовка пакета и переносимости (`setup.py`, `pyproject.toml`, `MANIFEST.in`, `tests/test_packaging.py`):**
   - Чистый `sdist` (`rufuzzy-0.5.0.tar.gz`, `157 КБ`, без `*_test.go`, предсобранных бинарников и приватных папок) с проверкой `twine check --strict` и `dynamic = ["readme"]` (автоматическое переписывание относительных ссылок, изображений и составных `srcset` в абсолютные URL тега `v0.5.0` для страницы PyPI).
   - `setup.py` собирает `librufuzzy.so` / `librufuzzy.dylib` / `rufuzzy.dll` строго в `build_lib/rufuzzy`, статически линкует `libgcc` на Windows (`-extldflags "-static-libgcc"`), проверяет заголовки и типы образов (`ELF ET_DYN`, `Mach-O MH_DYLIB`, `PE IMAGE_FILE_DLL`) и CPU-архитектуры, адаптирует неявные теги macOS `universal2` и кросс-компиляции `GOOS`/`GOARCH` (`conda-forge`) и упаковывает `LICENSE` (PEP 639 + `rufuzzy/LICENSE`).
2. ✅ **Публикация в PyPI (`pip install rufuzzy`) и GitHub Release `v0.5.0` (`.github/workflows/release-pypi.yml`, прогон `47503255991` — 16/16 `success`, CI `47503251262` / `47503255993` — `success`):**
   - Все 24 `uses:` закреплены 40-значными SHA; 5 платформенных колёс `py3-none-<plat>` собраны строго из `sdist` (`manylinux_2_28_x86_64` `1.11 МБ` и `aarch64` `1.02 МБ` с `auditwheel repair --only-plat` и проверкой SHA-256 Go `1.23.12`; `macosx_11_0_arm64` `0.99 МБ` и `macosx_11_0_x86_64` `1.06 МБ` с проверкой `lipo`/`otool -L`/`vtool -show-build`; `win_amd64` `1.10 МБ` с проверкой `objdump -p` без внешних DLL MinGW).
   - Единая запечатанная цепочка одного комплекта: чистая проверка 6 сред без Go (`Python 3.9` на `ubuntu-24.04`, `Python 3.13` на `ubuntu-latest`, `aarch64`, `macOS arm64/x86_64`, `Windows` в кириллическом пути без MinGW) → `seal-manifest` (`SHA256SUMS.txt`) → `publish-testpypi` (OIDC + сверка 6 SHA-256) → `publish-pypi` (OIDC + сверка 6 SHA-256, [pypi.org/project/rufuzzy/0.5.0/](https://pypi.org/project/rufuzzy/0.5.0/)) → `github-release` (7 ассетов: 6 пакетов + `SHA256SUMS.txt`, [releases/tag/v0.5.0](https://github.com/DimaKorshikov/rufuzzy/releases/tag/v0.5.0)).
   - Проверена живая установка `pip install rufuzzy==0.5.0` из продового PyPI без Go и наличие обратных ссылок `https://rulemma.ru/` на странице PyPI, в `README.md`, `doc.go`, `examples/` и `packaging/conda-forge/`.
3. **Публикация в `conda-forge` (`packaging/conda-forge/recipe.yaml` обновлён под `v0.5.2` с реальным `sdist` SHA-256, ожидает внешний PR в `conda-forge/staged-recipes`):**
   - Рецепт `rattler-build` (`schema_version: 1`) с `version: "0.5.2"`, `source.sha256 = 8c6cd3428de0ad60cd0add6ca70f59a209aa6a40453222b736dafab1af81d2fb`, `${{ compiler('c') }}`, `${{ stdlib('c') }}`, `${{ compiler('m2w64_c') }}` на Windows, `${{ compiler('go-cgo') }}`, `about.homepage` / `about.documentation` = `https://rulemma.ru/`, `license: MIT`, `extra.recipe-maintainers: [DimaKorshikov]` и smoke-тестом `RuFuzzy` / `RuFuzzyIndex` (`expected_rules=8`). После мерджа PR в `conda-forge/staged-recipes` обновления пойдут через `regro-cf-autotick-bot`.

### Этап 4.1 — `v0.5.1`: Полный перепрогон бенчмарков, свежие SVG-инфографики и жёсткий гейт версий ✅ (2026-12-05)
- ✅ **Свежие замеры `0.5.1` и перегенерированные SVG (`benchmarks/results.json`, `benchmarks/RESULTS.md`, `assets/*-{light,dark}.svg`, `README.md`):**
  - Полностью перепрогнаны качество (`Wikidata CC0 test` `1 748` Q-ID + `tests/golden/` `455` пар), масштабирование `10k / 50k / 200k` (`Yandex Geo Reviews 2023 MIT`, 16 методов), нативные Go-конкуренты (добавлена цель `make bench-go`) и WebAssembly (`rufuzzy.wasm` `3.94 МБ` raw / `1.09 МБ` `gzip -9`).
  - Качество `0.5.1` (`PhoneticRulesVersion = 7`): `Wikidata RU→EN R@5 = 91.7%` в индексе (`91.8%` в `MatchTopK`, `FPR@0.80 = 4.0%`), `golden = 99.1%` в индексе (`100.0%` в `MatchTopK`, `0` ложных совпадений из `109` отрицательных пар). На `200k` организаций (последовательные процессы на общем хосте с переменной нагрузкой): Go `p50 = 1.47 мс` (`479.7 запр/с`, пик `80.5 МБ`, пакет `1 404.3 запр/с`), Python `ctypes` `p50 = 5.76 мс` (`123.2 запр/с`, пик `107.2 МБ`, пакет `1 074.3 запр/с`); архивный ориентир `PostgreSQL 17.10 pg_trgm` явно помечен «архив» (а `bench_pg_trgm.py` теперь записывает `date` и `rufuzzy_version` для свежих запусков).
  - Перегенерированы все 4 Light/Dark SVG (`v0.5.1` в заголовках, `<title>`, `aria-label` и плашках; в `pipeline-*.svg` — `PyPI (pip), рецепт conda`; визуально проверены в Playwright).
- ✅ **Жёсткий автоматический контроль свежести в `tools/release_check.py` + `tests/test_packaging.py`:**
  - `validate_release_freshness` проверяет полную матрицу `QUALITY_WORKERS` (`13`) и `SCALE_WORKERS` (`16 × 3` размера), все `4` строки Go-конкурентов, оба режима `pg_trgm`, конечные положительные `wasm.node_init_ms`/`chromium_init_ms`, `<title>` и отсутствие старых версий во всех 4 SVG, каждый `<img src>` и `<source srcset>` (с поддержкой `data:` URI), все 11 строк таблицы `200k`, обе сводные строки и подзаголовок `README.md`, все упоминания размера WASM gzip и `BuildIndex` в оговорке №3.
- ✅ **Публикация `v0.5.1` (коммит `609979e`, CI `47510313499` / `47510313352` — `success`, Release `47510313283` — 16/16 `success` с первого прогона):**
  - Опубликовано на [pypi.org/project/rufuzzy/0.5.1/](https://pypi.org/project/rufuzzy/0.5.1/) (`sdist` + 5 платформенных колёс) и в [GitHub Release v0.5.1](https://github.com/DimaKorshikov/rufuzzy/releases/tag/v0.5.1) (7 ассетов: 6 пакетов + `SHA256SUMS.txt`). Все 4 живых SVG на `raw.githubusercontent.com/.../v0.5.1/assets/*.svg` подтверждены с `v0.5.1`.

### Этап 4.2 — `v0.5.2`: Системная защита от ложных совпадений (`rules v8`), композиция `NFD→NFC` и свежие бенчмарки ✅ (2026-12-06)
- ✅ **Правила `v8` (`PhoneticRulesVersion = 8`, `normalize.go`, `phonetic_cross.go`, `score.go`, `index.go`; пересборка `.rfz` при обновлении с `v0.4.3–v0.5.1`):**
  - Закрыты все `35/35` воспроизводимых ложных срабатываний (`>= 0.80`) из обратной связи по обезличенным коммерческим запросам e-commerce и новостным организациям плюс конфликт одноалфавитных аббревиатур (`МЧС ≠ МВД = 0.667`, `МЧС России ≠ МВД России = 0.544`), с сохранением всех `13/13` истинных совпадений (`0.849–1.000`).
  - Товарный профиль `ProductMatchOptions`: различение противоположной и асимметричной аудитории (`куртка мужская зима ≠ женская = 0.572`, `adidas кроссовки ≠ adidas kids кроссовки = 0.597`, при сохранении слитных написаний `кидс бокс ↔ кидсбокс = 0.863` и опечаток в падежных формах), 2-буквенные согласные коды серий (`газонокосилка husqvarna ≠ … lc = 0.648`), подавление `TokenSet` при лишнем значимом латинском токене линейки (`honor magic 8 pro ≠ honor 8 pro = 0.686`), расширение головных категорий (`весы ≠ часы = 0.509`) и их согласованность в `residualTokenCompat`.
  - Нормализация и фонетика `EN↔RU`: очистка составных ОПФ свободных экономических зон `FZ-LLC`, `FZ-CO` / `FZ CO`, `FZCO`, `FZE` до снятия одиночного `co` (`Telegram FZ-LLC ↔ Telegram = 1.000`, `Yamaha FZ` сохранён); таблица `nfdComposeMap` (79 пар `NFD→NFC` для всех фонетически значимых диакритик + `и\u0306 → й` / `е\u0308 → ё`, одиночное ударение `U+0301` не разрывает слово — `Кристиа́н Дио́р ↔ Christian Dior = 0.958`, `C\u030Capek ↔ Чапек = 1.000`); французское немое `-er` ограничено контекстом после `i/y/g/ch` (`crossover ≠ кроссовки = 0.462`), `-quire → KF` (`Esquire ≠ Искра = 0.729`); начальная звонкость `f↔в` / `w↔ф` (`FEELZ ≠ Велес = 0.667`), звонкость смычных (`CBOS ≠ КПСС`, `ECHL ≠ ИГИЛ = 0.673`), крайний разрыв длин (`ICEYE ≠ Из.ru = 0.637`), немое `-e` против `-ия` (`Mere ≠ мэрия = 0.748`) и плавное монотонное сжатие для кросс-скриптовых подмножеств (с лимитом `maxResidualTokens = 32` и фильтром `oao/zao/ooo/pao/fgup/jsc/...`), слитно-раздельных конфликтов (`Gemi Trafık ≠ СитиТрафик = 0.739`), многословных остаточных конфликтов (с ранней отсечкой `score > 0.68`) и 6–8-рунных консонантных скелетов.
- ✅ **Эталон, свежие замеры `v0.5.2`, SVG и усиление `release_check.py`:**
  - `tests/golden/golden_pairs.tsv` расширен до **`477` пар** (`348` полож. + `129` отриц.): `MatchTopK R@5 = 100.0%` (`Index.Search = 99.1%`), **`FPR@0.80 = 0.0%` (`0/129`, целое `fp_at_080` в JSON)**, `ROC-AUC = 0.999`. `Wikidata test`: `RU→EN R@5 = 91.6%` в индексе (`91.7% → 91.6%`) / `91.5%` в переборе, `EN→RU = 91.1%` (`R@1 = 85.8%`), `RU→RU = 64.8%`, `FPR@0.80 = 4.0%`, точность на лучшем пороге выросла `93.9% → 97.2%` (`FPR` `5.5% → 2.3%`). `200k` организаций: Go `p50 = 1.58 мс` (`434.3 запр/с`, пик `80.9 МБ`), Python `p50 = 2.48 мс` (пакет `1 494.1 запр/с`); `rufuzzy.wasm`: `4.04 МБ` raw / `1.12 МБ` `gzip -9` (`1 171 679` Б).
  - В `tools/release_check.py` добавлена проверка целого `fp_at_080`, сверка `neg_n` со строками TSV и обязательный контроль `expected_rules` в `ci.yml`, `release-pypi.yml` и `packaging/conda-forge/recipe.yaml`.
- ✅ **Публикация `v0.5.2` (коммит `75a1279`, CI `47629975850` / `47629975846` — `success`, Release `47629975802` — 16/16 `success` с первого прогона):**
  - Опубликовано на [pypi.org/project/rufuzzy/0.5.2/](https://pypi.org/project/rufuzzy/0.5.2/) (`sdist` `172 900` Б + 5 платформенных колёс) и в [GitHub Release v0.5.2](https://github.com/DimaKorshikov/rufuzzy/releases/tag/v0.5.2) (7 ассетов: 6 пакетов + `SHA256SUMS.txt`). Все 4 живых SVG на `raw.githubusercontent.com/.../v0.5.2/assets/*.svg` подтверждены с `v0.5.2`.

### Этап 5 — `v0.6.0` → `v0.7.0`: Мультиязычные тонкие биндинги поверх WASM и C-ABI, поиск почти-дублей текстов (`MinHash/LSH`) и проверка в собственном сервисе `rulemma.ru`
Ядро Go + `C-ABI v1` + `WASM` остаётся единственным источником правды; тонкие обёртки переиспользуют предсобранные бинарники GitHub Releases (`.so`/`.dylib`/`.dll` и `.wasm`), а каждый канал запускается по спросу и измеренному преимуществу:
- **Изолированный примитив дедупликации длинных текстов и опциональный фильтр групп в индексе (`v0.6.0`, pure Go stdlib, 0 зависимостей):**
  - `ShingleJaccard(a, b, k)` (точные словные `k`-шинглы поверх `Normalize`) и `MinHashIndex` / `FindNearDuplicates` (`k`-шинглы + `MinHash` + `LSH` banding + точная проверка Jaccard по кандидатам) для быстрого поиска почти-дублей длинных текстов (абзацев, новостей, описаний карточек, сниппетов) — отдельным слоем, не смешиваясь со скорингом коротких сущностей (`Score`/`Index`) и форматом `.rfz`.
  - Опциональная мета-фильтрация кандидатов по числовому тегу/группе (`group_id` / `section_id`) внутри единого индекса `.rfz` (переход к `IndexSchemaVersion = 2` с обратной совместимостью чтения `v1`), чтобы каталоги с тысячами категорий могли фильтровать выдачу без размножения сотен отдельных `.rfz` в `Registry`.
- **Волна 1 (`v0.6.0`):**
  1. **TypeScript / JavaScript (`npm install rufuzzy`, предлагаемое имя)** на базе WASM с полными `.d.ts` типами (браузер и Node.js первыми, Bun/Deno/Edge после проверки загрузки WASM).
     - Первым потребителем станет браузерная витрина `fuzzy-match` на `rulemma.ru` внутри Web Worker (проверка Astro/Vite, выдачи, холодного старта и повторного открытия из кеша в Chromium, Firefox и Safari; отраслевые алиасы остаются на сервере).
     - **Опция Pyodide / JupyterLite (`v0.6.x`, после выпуска WASM и `npm`-пакета):** вместо несовместимого с Go нативного `wasm32-emscripten` (PEP 783) подготовить чистый Python-адаптер (`sys.platform == "emscripten"` → вызов `rufuzzy.wasm` через `import js`) с явным контрактом артефакта под `micropip`, доставкой согласованной пары JS/WASM, асинхронной инициализацией и приёмкой в чистой браузерной тетрадке (тот же Top-K, что в Go).
  2. **PHP 8.x (`Packagist / Composer`):** тонкая обёртка через `PHP FFI` к `librufuzzy.so`.
- **Волна 2 (`v0.7.0`, по результатам замеров WASM и спросу):** серверный **Node.js / Bun / Deno native FFI** (`koffi` / `bun:ffi` / `Deno.dlopen`), **C# / .NET 8–10 (`NuGet`, `P/Invoke` `[LibraryImport]` + Native AOT)** и **Java / Kotlin (`Maven Central`, Panama FFM `java.lang.foreign` Java 22+/25 LTS)** с тестами владения памятью, освобождения хендлов и полной RSS процесса.
- **Волна 3 (строго по запросу потребителя):** `Rust` (`crates.io`: `rufuzzy-sys`), `C/C++` (`librufuzzy.h` — база для **PostgreSQL / ClickHouse UDF**), плагин для **Elasticsearch / OpenSearch**.

### Этап 6 — `v1.0.0`: Заморозка контракта после боевой обкатки
- Проверка на реальных каталогах (десятки и сотни тысяч брендов/организаций), сбор фидбэка из PyPI/`conda-forge`/`npm`/Composer и `/tools/fuzzy-match/`, фиксация финальных порогов скоринга и поддерживаемых версий Go API, C-ABI, формата индекса и правил фонетики.

---

## 5. Карта конкурентов во всех языках (обязательная матрица сравнений)

Перед публикацией **каждого нового языкового биндинга** (`Go`, `Python`, `npm`, `Composer`, `NuGet`, `Maven`, `crates.io`) прогоняется воспроизводимый сравнительный бенчмарк против прямых конкурентов целевой экосистемы на единых открытых эталонах (`tests/golden/golden_pairs.tsv`, `Wikidata CC0`, `Yandex Geo Reviews MIT`):

| Среда и этап | Конкуренты для прогона | Что проверить |
|---|---|---|
| Python, качество и ctypes ✅ v0.3 | RapidFuzz (включая ratio с AnyAscii), thefuzz, difflib, jellyfish, scikit-learn TF-IDF, русский Metaphone и триграммный индекс | Качество по типу сущности, FPR и полнота при одном пороге, одиночный вызов (`1.51 мс`) и пакет (`2 822 запр/с` на 200k). [AnyAscii](https://github.com/anyascii/anyascii) |
| Go, до выпуска индекса v0.2 | agnivade/levenshtein, lithammer/fuzzysearch, sahilm/fuzzy, hbollon/go-edlib, schollz/closestmatch, adrg/strutil, Bleve | Стоимость пары в ns/op и allocs/op. Для поисковых библиотек отдельно Top-5, память и сборка индекса. [fuzzysearch](https://github.com/lithammer/fuzzysearch) |
| JS/TS, npm v0.6, первая волна | Fuse.js, fuzzysort, MiniSearch, FlexSearch, uFuzzy, fastest-levenshtein, fast-fuzzy, talisman, natural | Одинаковый каталог в браузере и Node.js, размер загрузки, первый ответ в Worker и задержка после прогрева. [Fuse.js](https://www.fusejs.io/) |
| PHP, Composer v0.6 | Встроенные levenshtein, similar_text, metaphone, TNTSearch, реализации fuzzywuzzy и фонетические кодеры | Проверить кириллицу и байтовое расстояние. Старое ограничение длины levenshtein снято в PHP 8.0. Измерить `PHP FFI` поверх `librufuzzy`. [PHP](https://www.php.net/manual/en/function.levenshtein.php) · [TNTSearch](https://github.com/teamtnt/tntsearch) |
| C#/.NET, NuGet v0.7 | FuzzySharp, Raffinert.FuzzySharp, Fastenshtein, Quickenshtein, SimMetrics.Net, Lucene.Net | Сопоставить пакетный вызов через P/Invoke с управляемым кодом и полную память процесса. [FuzzySharp](https://github.com/Raffinert/FuzzySharp) |
| Java/Kotlin, Maven v0.7 | Apache Commons Text, Commons Codec, me.xdrop:fuzzywuzzy, intuit/fuzzy-matcher, Lucene FuzzyQuery | Пара и поиск по индексу, прогрев JVM и расходы на границе FFM. [Commons Text](https://commons.apache.org/proper/commons-text/) |
| Rust, по спросу | rapidfuzz, strsim, nucleo-matcher, fuzzy-matcher, rphonetic, fst, Tantivy | Сравнить качество, время вызова через FFI, стоимость нативного индекса. [strsim](https://docs.rs/strsim/) |
| C/C++, после C-ABI | rapidfuzz-cpp для поиска и Edlib для расстояния | Зафиксировать представление Unicode. Отдельно показать расходы на преобразование и на C-ABI. [RapidFuzz C++](https://github.com/rapidfuzz/rapidfuzz-cpp) · [Edlib](https://github.com/Martinsos/edlib) |
| SQL и поисковые серверы | PostgreSQL pg_trgm (GiST/GIN) и fuzzystrmatch, ClickHouse ngramDistanceUTF8/editDistanceUTF8, Elasticsearch/OpenSearch с fuzzy и фонетическим анализатором | Записать схему и план запроса, настройки анализатора, размеры индексов и сетевую задержку. В fuzzystrmatch поддержка UTF-8 зависит от функции. [PostgreSQL](https://www.postgresql.org/docs/current/fuzzystrmatch.html) |

## 6. Цикл разработки и публикации

1. Для нового правила разобрать обратную связь, добавить пару с ожидаемым совпадением и близкий контрпример. Все эталонные тестовые наборы проходить построчной вычиткой (исключая шум и ошибочные метки до калибровки). Калибровать веса и порог на dev, а итоговую проверку держать на независимом выверенном срезе. Для следующей итерации добавить обратное направление EN→RU, срезы по отраслям и одноимённые сущности с разными ID. Для порога публиковать одновременно полноту и FPR, для поиска — Recall@1/5/10 и MRR@10.
2. Перед изменением правил фиксировать версии библиотек и контрольные суммы корпуса. Сверять README, таблицы и SVG с одним JSON. Перед фиксацией публичных результатов сохранить версионированный срез разрешённых открытых тестов, чтобы читатель мог повторить конкретный замер при изменении выдачи Wikidata. При изменении сохранённых ключей указать примеры до и после в CHANGELOG и необходимость переиндексации.
3. Каждый новый сценарий показать на запускаемом примере. Для индекса добавить тетрадку с построением, сохранением и загрузкой, для Python — установку wheel из чистого `sdist` в изолированное окружение. В CI выполнять локальные ячейки и тестировать вывод.
4. После подтверждённой публикации записать тег, коммит, успешный запуск CI и обновить дорожную карту. К релизному брифу приложить проверяемый пример, сравнение с сильным конкурентом, ограничение измерения и ссылки на публичные артефакты.
