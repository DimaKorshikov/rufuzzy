# Дорожная карта `rufuzzy`

> **Статус:** `v0.1.0` и `v0.1.1` опубликованы на GitHub (CI зелёный); выполнен этап `v0.2.0` (байтовый индекс, `Save`/`Load`, потоковый CLI, 200k `1.16 мс` / пик `72.4 МБ` RSS), следующий этап — `v0.3.0` (C-ABI / Python / WASM)
> **Контур:** открытый open-source проект (MIT), сателлит экосистемы [rulemma](https://github.com/DimaKorshikov/rulemma)
> **Стек:** Go `stdlib` (0 зависимостей) + индекс на байтовых аренах и CLI (`v0.2.0` ✅) → C-ABI / Python / WASM (`v0.3.0`)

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
| **C-ABI контракт** | `ABIVersion = 1` *(резерв до v0.3.0)* | Строго append-only. Новые экспортируемые функции `rufuzzy_*` добавляются рядом со старыми; сигнатуры и структуры не меняются. При загрузке `.so/.dylib/.dll` обёртки проверяют `rufuzzy_abi_version()` и наличие нужных символов/capability-флагов |
| **Схема сериализации индекса** | `IndexSchemaVersion = 1` *(активна с v0.2.0)* | Бинарный формат `.rfz` (`RFZIDX`, с контрольной суммой SHA-256, таблицей 11 секций, версией правил и профилем нормализации) проверяет `IndexSchemaVersion` и все смещения до выделения памяти и выдаёт понятную ошибку несовместимости |
| **Версия фонетических ключей** | `PhoneticRulesVersion = 2` | Инкрементируется при любом изменении правил `RuMetaphone`, снятия юрформ или `CrossScriptKeys`, которое меняет канонический ключ на стабильных словах — чтобы потребители, хранящие фонетические ключи в БД/индексах, точно знали, когда нужен перерасчёт |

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

### Этап 3 — `v0.3.0`: C-ABI, Python-биндинги (`ctypes`) и браузерный WASM
- **Стабильный C-ABI (`capi/`, `ABIVersion=1`):** до фиксации контракта специфицировать владение буферами, кодировку UTF-8/длины, время жизни хендла, конкурентные `match` и `free`, коды ошибок, capability-флаги для будущих append-only функций и формат пакетного результата (`rufuzzy_batch_match`).
- **Python-пакет (`python/rufuzzy/`):** 0 внешних pip-зависимостей, пакетные вызовы без оверхеда на каждую строку, явный контракт для `fork()` (`spawn` / `fork-before-load`, ошибка на `fork-after-load` по `_LOADED_PID`), примеры связки `rulemma + rufuzzy`.
- **WebAssembly (`cmd/rufuzzy-wasm`):** целевой ориентир `< 1.5 МБ gzip` (проверяется замером реальной сборки стандартного Go + загрузчик, время старта, первый запрос и память индекса в браузере; `TinyGo` — только отдельным экспериментом с проверкой идентичности выдачи).

### Этап 4 — `v0.5.0`: Настройка и публикация в PyPI (`pip`) и `conda-forge` (`conda` / `mamba` / `pixi`)

Цель — установка одной командой `pip install rufuzzy` и `conda install -c conda-forge rufuzzy` без компилятора Go на Linux, macOS и Windows (по единому шаблону дистрибуции `rulemma v0.5.0`):

1. **Подготовка пакета и переносимости:**
   - `MANIFEST.in` + проверка `sdist` (`python -m build --sdist` и сборка из `.tar.gz` в чистом окружении): включить Go-исходники (`*.go`, `capi/`, `go.mod`), `LICENSE` и документацию.
   - `setup.py`: собирать `librufuzzy.so` / `librufuzzy.dylib` / `rufuzzy.dll` напрямую в `self.build_lib / "rufuzzy"` (не засоряя дерево исходников) с флагами `-ldflags="-s -w"` (стрип символов, −25–30% размера бинарника).
   - **Windows-совместимость (`win_amd64`):** сборка `rufuzzy.dll` через CGO + MinGW-w64 в GitHub Actions, освобождение строк строго через `rufuzzy_free_str()` (без `ctypes.CDLL(None)`), `os.add_dll_directory`, UTF-8 пути и тест запуска DLL на чистой Windows без установленного MinGW; в Python-обёртке — проверка `_LOADED_PID` (обнаружение `fork-after-load` + тест `spawn`).
   - `pyproject.toml` и витрина PyPI: `license = "MIT"`, `build-system.requires = ["setuptools>=77"]`, `Operating System :: Microsoft :: Windows`, проверка описания через `twine check` (абсолютные `raw.githubusercontent.com/...` URL для `assets/cover.jpg` и SVG либо отдельный PyPI-README).
2. **Публикация в PyPI (`pip install rufuzzy`):**
   - **Однократная настройка владельца:** аккаунты с 2FA и **Pending Publishers (OIDC Trusted Publishing)** на `test.pypi.org` (`testpypi`) и `pypi.org` (`pypi`) для `DimaKorshikov/rufuzzy` + `.github/workflows/release-pypi.yml`, а также окружения `pypi` и `testpypi` в GitHub Settings → Environments (OIDC-права выдаются только отдельной задаче публикации).
   - **GitHub Actions (`.github/workflows/release-pypi.yml`):** 5 wheels `py3-none-<plat>` (`manylinux_2_28_x86_64`/`aarch64` с `auditwheel repair`, `macosx_11_0_arm64`, `macosx_10_15_x86_64`, `win_amd64`) + `sdist`.
   - **Приёмка до продового PyPI:** собирается один комплект артефактов, проверяется на крайних поддерживаемых версиях Python без Go из `/tmp` и прогоняется через **TestPyPI**, после чего ровно этот же комплект публикуется на PyPI и прикрепляется к GitHub Release.
3. **Публикация в `conda-forge` (`conda install -c conda-forge rufuzzy`):**
   - **Предпосылка:** опубликованный тег `v0.5.0` и предварительно проверенная сборка `go-cgo` на Windows в чистом окружении; сроки внешнего ревью PR в `conda-forge/staged-recipes` не блокируют выпуск собственного тега.
   - **Рецепт (`recipe.yaml` v1 + `build.sh` / `bld.bat`):** `${{ compiler('c') }}`, `${{ stdlib('c') }}`, `${{ compiler('go-cgo') }}`, `host`/`run: python >=3.9` (не `noarch`), `license: MIT`, `extra.recipe-maintainers: [DimaKorshikov]`, smoke-тест импорта и `CrossScriptKeys`/`MatchTopK`, дальнейшие обновления через `regro-cf-autotick-bot`.
   - **Пост-релиз:** добавить бейджи PyPI и `conda-forge` + команды установки в `README.md` и релизный бриф для `rulemma.ru`.

### Этап 5 — `v0.6.0` → `v0.7.0`: Мультиязычные тонкие биндинги поверх WASM и C-ABI + проверка в собственном сервисе `rulemma.ru`
Ядро Go + `C-ABI v1` + `WASM` остаётся единственным источником правды; тонкие обёртки переиспользуют предсобранные бинарники GitHub Releases (`.so`/`.dylib`/`.dll` и `.wasm`), а каждый канал запускается по спросу и измеренному преимуществу:
- **Волна 1 (`v0.6.0`):**
  1. **TypeScript / JavaScript (`npm install rufuzzy`, предлагаемое имя)** на базе WASM с полными `.d.ts` типами (браузер и Node.js первыми, Bun/Deno/Edge после проверки загрузки WASM).
     - Первым потребителем станет браузерная витрина `fuzzy-match` на `rulemma.ru` внутри Web Worker (проверка Astro/Vite, выдачи, холодного старта и повторного открытия из кеша в Chromium, Firefox и Safari; отраслевые алиасы остаются на сервере).
     - **Опция Pyodide / JupyterLite (`v0.6.x`, после выпуска WASM и `npm`-пакета):** вместо несовместимого с Go нативного `wasm32-emscripten` (PEP 783) подготовить чистый Python-адаптер (`sys.platform == "emscripten"` → вызов `rufuzzy.wasm` через `import js`) с явным контрактом артефакта под `micropip`, доставкой согласованной пары JS/WASM, асинхронной инициализацией и приёмкой в чистой браузерной тетрадке (тот же Top-K, что в Go).
  2. **PHP 8.x (`Packagist / Composer`):** `PHP FFI` к `librufuzzy.so` + отдельный явно выбираемый HTTP SDK к `rulemma.ru/v1/*` для shared-хостинга без `FFI` (с явным предупреждением, что HTTP передаёт названия во внешний сервис).
- **Волна 2 (`v0.7.0`, по результатам замеров WASM и спросу):** серверный **Node.js / Bun / Deno native FFI** (`koffi` / `bun:ffi` / `Deno.dlopen`), **C# / .NET 8–10 (`NuGet`, `P/Invoke` `[LibraryImport]` + Native AOT)** и **Java / Kotlin (`Maven Central`, Panama FFM `java.lang.foreign` Java 22+/25 LTS)** с тестами владения памятью, освобождения хендлов и полной RSS процесса.
- **Волна 3 (строго по запросу потребителя):** `Rust` (`crates.io`: `rufuzzy-sys`), `C/C++` (`librufuzzy.h` — база для **PostgreSQL / ClickHouse UDF**), плагин для **Elasticsearch / OpenSearch**; прочие языки (1С, Ruby, Swift, Dart/Flutter) — через единый HTTP API / Docker.

### Этап 6 — `v1.0.0`: Заморозка контракта после боевой обкатки
- Проверка на реальных каталогах (десятки и сотни тысяч брендов/организаций), сбор фидбэка из PyPI/`conda-forge`/`npm`/Composer и `/tools/fuzzy-match/`, фиксация финальных порогов скоринга и поддерживаемых версий Go API, C-ABI, формата индекса и правил фонетики.

---

## 5. Карта конкурентов во всех языках (обязательная матрица сравнений)

Перед публикацией **каждого нового языкового биндинга** (`Go`, `Python`, `npm`, `Composer`, `NuGet`, `Maven`, `crates.io`) прогоняется воспроизводимый сравнительный бенчмарк против прямых конкурентов целевой экосистемы на единых открытых эталонах (`tests/golden/golden_pairs.tsv`, `Wikidata CC0`, `Yandex Geo Reviews MIT`):

| Среда и этап | Конкуренты для прогона | Что проверить |
|---|---|---|
| Python, качество сейчас, ctypes в v0.3 | RapidFuzz (включая ratio с AnyAscii), thefuzz, difflib, jellyfish, scikit-learn TF-IDF, русский Metaphone и триграммный индекс | Качество по типу сущности, FPR и полнота при одном пороге, одиночный вызов и пакет. [AnyAscii](https://github.com/anyascii/anyascii) |
| Go, до выпуска индекса v0.2 | agnivade/levenshtein, lithammer/fuzzysearch, sahilm/fuzzy, hbollon/go-edlib, schollz/closestmatch, adrg/strutil, Bleve | Стоимость пары в ns/op и allocs/op. Для поисковых библиотек отдельно Top-5, память и сборка индекса. [fuzzysearch](https://github.com/lithammer/fuzzysearch) |
| JS/TS, npm v0.6, первая волна | Fuse.js, fuzzysort, MiniSearch, FlexSearch, uFuzzy, fastest-levenshtein, fast-fuzzy, talisman, natural | Одинаковый каталог в браузере и Node.js, размер загрузки, первый ответ в Worker и задержка после прогрева. [Fuse.js](https://www.fusejs.io/) |
| PHP, Composer v0.6 | Встроенные levenshtein, similar_text, metaphone, TNTSearch, реализации fuzzywuzzy и фонетические кодеры | Проверить кириллицу и байтовое расстояние. Старое ограничение длины levenshtein снято в PHP 8.0. Отдельно измерить FFI и HTTP. [PHP](https://www.php.net/manual/en/function.levenshtein.php) · [TNTSearch](https://github.com/teamtnt/tntsearch) |
| C#/.NET, NuGet v0.7 | FuzzySharp, Raffinert.FuzzySharp, Fastenshtein, Quickenshtein, SimMetrics.Net, Lucene.Net | Сопоставить пакетный вызов через P/Invoke с управляемым кодом и полную память процесса. [FuzzySharp](https://github.com/Raffinert/FuzzySharp) |
| Java/Kotlin, Maven v0.7 | Apache Commons Text, Commons Codec, me.xdrop:fuzzywuzzy, intuit/fuzzy-matcher, Lucene FuzzyQuery | Пара и поиск по индексу, прогрев JVM и расходы на границе FFM. [Commons Text](https://commons.apache.org/proper/commons-text/) |
| Rust, по спросу | rapidfuzz, strsim, nucleo-matcher, fuzzy-matcher, rphonetic, fst, Tantivy | Сравнить качество, время вызова через FFI, стоимость нативного индекса. [strsim](https://docs.rs/strsim/) |
| C/C++, после C-ABI | rapidfuzz-cpp для поиска и Edlib для расстояния | Зафиксировать представление Unicode. Отдельно показать расходы на преобразование и на C-ABI. [RapidFuzz C++](https://github.com/rapidfuzz/rapidfuzz-cpp) · [Edlib](https://github.com/Martinsos/edlib) |
| SQL и поисковые серверы | PostgreSQL pg_trgm (GiST/GIN) и fuzzystrmatch, ClickHouse ngramDistanceUTF8/editDistanceUTF8, Elasticsearch/OpenSearch с fuzzy и фонетическим анализатором | Записать схему и план запроса, настройки анализатора, размеры индексов и сетевую задержку. В fuzzystrmatch поддержка UTF-8 зависит от функции. [PostgreSQL](https://www.postgresql.org/docs/current/fuzzystrmatch.html) |
| Клиенты HTTP, по спросу | Ruby fuzzy_match, Swift Fuse, Dart fuzzywuzzy, полнотекстовый поиск 1С | Сравнить с типичным локальным поиском клиента. Сетевое время учитывать отдельно. [Ruby](https://github.com/seamusabshere/fuzzy_match) · [Swift](https://github.com/krisk/fuse-swift) · [Dart](https://pub.dev/documentation/fuzzywuzzy/latest/index.html) · [1С](https://v8.1c.ru/upload/static/instrukciya-po-ehkspluatacii-v8.pdf) |

## 6. Цикл разработки и публикации

1. Для нового правила разобрать обратную связь, добавить пару с ожидаемым совпадением и близкий контрпример. Калибровать веса и порог на dev. Для следующей итерации добавить обратное направление EN→RU, срезы по отраслям и одноимённые сущности с разными ID. Для порога публиковать одновременно полноту и FPR, для поиска — Recall@1/5/10 и MRR@10.
2. Перед изменением правил фиксировать версии библиотек и контрольные суммы корпуса. Сверять README, таблицы и SVG с одним JSON. Перед фиксацией публичных результатов сохранить версионированный срез разрешённых открытых тестов, чтобы читатель мог повторить конкретный замер при изменении выдачи Wikidata. При изменении сохранённых ключей указать примеры до и после в CHANGELOG и необходимость переиндексации.
3. Каждый новый сценарий показать на запускаемом примере. Для индекса добавить тетрадку с построением, сохранением и загрузкой, для Python — установку wheel в чистое окружение. При появлении HTTP-маршрута добавить пример без вывода ключа. В CI выполнять локальные ячейки и тестировать вывод.
4. После подтверждённой публикации записать тег, коммит, успешный запуск CI и обновить обе дорожные карты. К анонсу приложить проверяемый пример, сравнение с сильным конкурентом, ограничение измерения и ссылки на публичные артефакты.
