# Дорожная карта `rufuzzy`

> **Статус:** `v0.1.0` (Go-ядро и Gate 1 качества готовы к публикации тега, 2026-11-29)
> **Контур:** открытый open-source проект (MIT), сателлит экосистемы [rulemma](https://github.com/DimaKorshikov/rulemma)
> **Стек:** Go `stdlib` (0 зависимостей) → C-ABI (`ctypes` Python wheels) + CLI + WASM

---

## 1. Миссия и границы ответственности

`rufuzzy` решает задачу **быстрого фонетического и нечёткого сопоставления сущностей на русском и смешанном RU/EN языке** (бренды, организации, модели, топонимы, справочники тегов и каталогов) — там, где точная морфологическая нормализация (`rulemma`) уже отработала, но остался «хвост» из транслита, фонетических искажений, опечаток в именах собственных и разного порядка слов.

**Принцип «не делать монстра»:**
- Внутри `rufuzzy`:
  - фонетические кодеры: Русский Metaphone (развитая схема П. Каньковского) + кросс-языковая EN↔RU фонетическая проекция;
  - строковые метрики: Levenshtein (Myers до 64 рун), Damerau-Levenshtein и взвешенное расстояние OSA, Jaro-Winkler, символьный Jaccard/Dice, Token-Sort и Token-Set;
  - быстрый 2-ступенчатый поиск Top-K по справочникам 10k–500k записей, запланированный на v0.2 (триграммный + фонетический инвертированный индекс поверх байтовых арен без GC);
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
| **C-ABI контракт** | `ABIVersion = 1` | Строго append-only. Новые экспортируемые функции `rufuzzy_*` добавляются рядом со старыми; сигнатуры и структуры не меняются. При загрузке `.so/.dylib/.dll` Python-обёртка проверяет совпадение `rufuzzy_abi_version()` |
| **Схема сериализации индекса** | `IndexSchemaVersion = 1` | Бинарный дамп предсобранного индекса (и `manifest.json` с SHA-256 и `engine_min_version`) проверяет `IndexSchemaVersion` при загрузке и выдаёт понятную ошибку несовместимости |
| **Версия фонетических ключей** | `PhoneticRulesVersion = 1` | Инкрементируется при любом изменении правил `RuMetaphone` или `CrossScriptKeys`, которое меняет канонический ключ на стабильных словах — чтобы потребители, хранящие фонетические ключи в БД/индексах, точно знали, когда нужен перерасчёт |

**Единая синхронизация релизов:**
- Все версионные файлы (`version.go`, `pyproject.toml`, `python/rufuzzy/__init__.py`, `CHANGELOG.md`, `README.md`) проверяются единым скриптом `make release-check`.
- Каждый релиз публикуется аннотированным git-тегом `vX.Y.Z` только после зелёного прогона `go vet`, `go test -race ./...`, золотых тестов фонетики/матчинга и бенчмарк-проверки.
- Изменения фонетических правил или скоринга, влияющие на выдачу пограничных пар, всегда документируются в отдельной секции `CHANGELOG.md` с точными цифрами «было → стало».

---

## 3. Честные Gate-критерии (когда свой движок оправдан)

Развитие `rufuzzy` идёт строго от измеримого выигрыша над существующими baseline-решениями (`RapidFuzz` linear `process.extract`, базовый `RuMetaphone`, триграммы `pg_trgm`):

1. **Gate 0 — Baseline конкурентов (✅ ВЫПОЛНЕНО 2026-11-29, [benchmarks/RESULTS.md](benchmarks/RESULTS.md)):**
   - Зафиксированы открытые воспроизводимые эталоны:
     - **Собственный открытый золотой набор [`tests/golden/golden_pairs.tsv`](tests/golden/golden_pairs.tsv)** (`325` пар по 5 срезам: `50` опечаток RU, `50` фонетика RU, `120` кросс-языковых брендов EN↔RU, `40` организаций с юрсуффиксами, `65` трудных отрицательных пар — `Омск ↔ Томск`, `Bosch ↔ Boss`, `Miele ↔ Milka`, `iPhone 14 ↔ iPhone 15`, `RTX 4060 ↔ RTX 4070`, `205/55 ↔ 205/65`, аксессуар vs основной товар);
     - **Wikidata Aliases (`CC0`, `benchmarks/fetch_open_datasets.py`)** — `3 591` чистых кросс-языковых сущностей (`brand`, `trademark`, `automaker`, `enterprise`, `business`, `big_city`), строгое разбиение `dev` (`1 843` Q-ID) / `test` (`1 748` Q-ID, **0 пересечений Q-ID**), `1 748` тестовых EN↔RU пар, `681` RU-алиас и `400` автоматически собранных hard negatives;
     - **Yandex Geo Reviews 2023 (`MIT`)** — `200 000` строк справочника (`143 417` уникальных `name_ru` + `56 583` сочетания `Название (Город)`) для замера масштабирования `10k / 50k / 200k`.
   - **Фактический baseline 11 конкурентов (изолированные процессы `--worker`, Python 3.12, Linux x86_64):**
     - **Кросс-языковой EN↔RU `Recall@5`:** **`0.0%`** на `tests/golden/` и **`0.0%–2.8%`** на `Wikidata CC0` у 11 конфигураций без транслитерации (`RapidFuzz WRatio`: `0.7%`, `RapidFuzz DamerauLevenshtein`: `2.2%`, `RuMetaphone 2002`: `0.0%`, `3-граммы pg_trgm`: `1.1%`, `sklearn TF-IDF`: `1.0%`).
     - **Ложные срабатывания (`FPR@0.80`) на `hard_negative`:** `RapidFuzz WRatio` / `thefuzz` — **`40.0%`** (`67%` на ловушках моделей/чисел!), `RapidFuzz JaroWinkler` / `jellyfish` — **`63.1%`** (`78%` на моделях, `93.5%` на Wikidata hard negatives!), `RapidFuzz DamerauLevenshtein` — **`29.2%`**.
     - **Задержка поиска Top-5 на `200 000` организаций (`Yandex Geo Reviews`):** `RapidFuzz WRatio` `p50 = 592.1 мс` (`p99 = 1 372 мс`, `1.6 запр/с`), `RapidFuzz Damerau` `474.6 мс` (`2.0/с`), `RapidFuzz WRatio cdist (all 32 cores)` `50.1 мс` (`20/с`, пик `313.9 МБ` RAM!), `thefuzz` `1 705 мс`, `difflib` `2 106 мс`, `jellyfish` `333.9 мс`, `sklearn TF-IDF` `16.0 мс` (`222.2 МБ` RAM, 5.9 с build), `3-граммы (Python)` `10.2 мс` (`103.4 МБ` RAM).
2. **Gate 1 — Оправданность `rufuzzy` (качество `v0.1.0` ✅ ВЫПОЛНЕНО 2026-11-29; индекс `200k` → `v0.2.0`):**
   - **Фактический замер качества `v0.1.0` (контрольный `Wikidata CC0 test`, `1 748` Q-ID, 0 пересечений с `dev` + `tests/golden/golden_pairs.tsv` 325 пар):**
     - **Кросс-языковой `EN↔RU Recall@5`:** **`100.0%`** на `tests/golden/` (против `0.0%` у 11 конфигураций без транслитерации и `99.2%` у `AnyAscii + RapidFuzz ratio`) и **`91.9%`** (`Recall@1 = 83.9%`, `MRR@10 = 0.874`) на контрольном независимом **`Wikidata CC0 test`** (против `87.6%` у `AnyAscii + RapidFuzz ratio`, `0.7%` у `RapidFuzz WRatio`, `2.2%` у `RapidFuzz Damerau`, `0.0%` у `RuMetaphone 2002`).
     - **Ложные срабатывания (`FPR@0.80` на hard negatives):** **`0.0%`** на `tests/golden/` (`ROC-AUC = 0.999`, против `35.4%` у `AnyAscii + RapidFuzz ratio`, `40.0%` у `RapidFuzz WRatio` и `63.1%` у `JaroWinkler`) и **`4.0%`** (`ROC-AUC = 0.917`) на `Wikidata test hard negatives` (против `27.8%`, `28.0%` и `93.5%`).
   - **Контроль с транслитерацией по типам сущностей:** на том же срезе `RU→EN` `rufuzzy v0.1.0` опережает `AnyAscii + RapidFuzz ratio` на всех шести категориях — бренды `92.9%` vs `85.9%`, торговые марки `89.4%` vs `85.4%`, предприятия `78.2%` vs `75.2%`, бизнес `76.7%` vs `63.1%`, автопроизводители `66.7%` vs `59.3%`, города `96.5%` vs `92.9%`. Публиковать срезы по типу сущности и обе конфигурации `RapidFuzz`.
   - **Оставшийся критерий Gate 1 (`v0.2.0`):** скорость индексного поиска Top-5 по `50 000–200 000` сущностям (`< 0.5–1.5 мс` p50 на запрос в одном потоке и `> 5 000–20 000` запр/с в батче, при памяти индекса `< 50–80 МБ` на 100k–200k сущностей).

---

## 4. Этапы развития (`v0.1.0` → `v1.0.0`)

### Этап 0 — Инициализация и ресёрч ✅ (2026-11-29)
- Создан репозиторий, лицензия MIT, `go.mod`, контракт версий `version.go`, `CHANGELOG.md`, `ROADMAP.md`.
- Завершено стартовое исследование рынка, конкурентов, русской фонетики и выбора языка: [docs/research/2026-11-29-landscape-and-architecture.md](docs/research/2026-11-29-landscape-and-architecture.md).

### Этап 1 — `v0.1.0`: Базовое Go-ядро, русская фонетика и Gate 1 бенчмарк ✅ (готово к публикации 2026-11-29)
- ✅ **Нормализация сущностей (`normalize.go`):** регистр, `ё→е`, диакритика/умлауты, ремонт омоглифов с защитой ГОСТ-индексов (`IIа`/`Iб`), очистка юрсуффиксов (`ООО`, `ОАО`, `ЗАО`, `ПАО`, `АО`, `ИП`, `ГК`, `ТД`, `Ltd`, `LLC`, `Inc`, `GmbH`, `AG`, `Co`, ...), доменов и извлечение числовых/модельных токенов (с сохранением модельных модификаторов вроде `iPhone SE`).
- ✅ **Фонетика (`phonetic_ru.go`, `phonetic_cross.go`):**
  - `RuMetaphone` / `RuMetaphoneWithOptions` — улучшенный пословный Русский Metaphone (оглушение, безударная редукция, стяжение дублей, аффрикаты `тс/дс→ц`, `сч/зч→щ`, `дш/тш→ч`);
  - `CrossScriptKey` / `CrossScriptKeys` / `CrossScriptSimilarity` — мультиключевой EN↔RU фонетический проектор без хардкода брендов и 1-к-1 сопоставление многословных токенов с весом длины.
- ✅ **Строковые метрики и гибридный скорер (`metrics.go`, `score.go`):**
  - битовый Myers `uint64` `Levenshtein`, `OSADistance`, истинный `DamerauLevenshtein`, симметричный `WeightedDamerau` (фонетика + удвоения + ЙЦУКЕН/QWERTY), `JaroWinkler`, `TrigramJaccard`, `TokenSortRatio`, `TokenSetRatio`;
  - `Prepare`, `Score`, `ScorePrepared`, `MatchTopK` с объяснимым `ScoreBreakdown` и защитой числовых моделей и коротких корней.
- ✅ **Контрольные тесты, примеры, Colab-тетрадка и замеры качества (`tests/`, `examples/`, `benchmarks/`):**
  - `TestGoldenPairsQualityGate` (`325` пар), `examples/01..04` + `examples/notebooks/01_rufuzzy_vs_rapidfuzz.ipynb` + `tests/test_examples.py` в CI.
  - Пройдена **контрольная проверка качества** на независимом `Wikidata CC0 test`: `91.9%` `RU→EN R@5` против `87.6%` у `AnyAscii + RapidFuzz ratio` и `≤ 2.8%` у 11 конфигураций без транслитерации, `FPR@0.80 = 0.0%` (golden) / `4.0%` (Wikidata), преимущество по всем 6 типам сущностей.

### Этап 2 — `v0.2.0`: Индексный поиск Top-K, байтовые арены и гибридный скоринг
- **Инвертированный триграммный + фонетический индекс (`index.go`, `arena.go`):**
  - Плоские байтовые арены (`[]byte` + `uint32` офсеты и компактные постинг-листы без GC-указателей, по архитектуре `rulemma v0.4`).
  - Отсечение сверхчастых n-грамм и адаптивный `candidate_cap` (стабильная задержка p99).
  - Гибридный реранкер: комбинированный score `(edit_sim, phonetic_sim, trigram_sim, token_set)` с объяснимой разбивкой компонентов (`MatchResult.Breakdown`) и детерминированным разрешением ничьих.
- **Сериализация индекса (`Save` / `Load`, `IndexSchemaVersion=1`):** загрузка предсобранного индекса справочника за миллисекунды.
- **Проверка индекса:** сравнить полноту отбора кандидатов с исчерпывающим `MatchTopK` на одних запросах. Измерить p50/p99 одиночных запросов, запросы/с в пакете, RSS процесса, размер арены, время построения и `LoadMemory` отдельно. Сопоставить с нативным Go и PostgreSQL `pg_trgm` на тех же справочниках. Проверить сохранение порядка после Save/Load, несовместимые версии схемы и правил.
- **Потоковый CLI (`cmd/rufuzzy`):** команды `phonetic`, `distance`, `match` (поиск Top-K по TSV/CSV справочнику в горутинах).

### Этап 3 — `v0.3.0`: C-ABI, Python-биндинги (`ctypes`) и браузерный WASM
- **Стабильный C-ABI (`capi/`, `ABIVersion=1`):** создание/освобождение хендла индекса, пакетный `rufuzzy_batch_match`, фонетические ключи, строковые метрики.
- **Python-пакет (`python/rufuzzy/`):** 0 внешних pip-зависимостей, работа с batch-списками без оверхеда на каждую строку, готовые примеры связки `rulemma + rufuzzy`.
- **WebAssembly (`cmd/rufuzzy-wasm`):** компактный `.wasm` (< 1.5 МБ gzip) для клиентского нечёткого поиска и сравнения прайсов в браузере (онлайн-демо на `rulemma.ru/tools/`).

### Этап 4 — `v0.5.0`: Настройка и публикация в PyPI (`pip`) и `conda-forge` (`conda` / `mamba` / `pixi`)

Цель — установка одной командой `pip install rufuzzy` и `conda install -c conda-forge rufuzzy` без компилятора Go на Linux, macOS и Windows (по единому шаблону дистрибуции `rulemma v0.5.0`):

1. **Подготовка пакета и переносимости:**
   - `MANIFEST.in` + проверка `sdist` (`python -m build --sdist` и сборка из `.tar.gz` в чистом окружении): включить Go-исходники (`*.go`, `capi/`, `go.mod`), `LICENSE` и документацию.
   - `setup.py`: собирать `librufuzzy.so` / `librufuzzy.dylib` / `rufuzzy.dll` напрямую в `self.build_lib / "rufuzzy"` (не засоряя дерево исходников) с флагами `-ldflags="-s -w"` (стрип символов, −25–30% размера бинарника).
   - **Windows-совместимость (`win_amd64`):** сборка `rufuzzy.dll` через CGO + MinGW-w64 в GitHub Actions, освобождение строк строго через `rufuzzy_free_str()` (без `ctypes.CDLL(None)`), `os.add_dll_directory` и UTF-8 пути; в Python-обёртке — проверка `_LOADED_PID` для `os.fork()`-безопасности.
   - `pyproject.toml` и витрина PyPI: `license = "MIT"`, `build-system.requires = ["setuptools>=77"]`, `Operating System :: Microsoft :: Windows`, проверка описания через `twine check` (абсолютные `raw.githubusercontent.com/...` URL для `assets/cover.jpg` и SVG либо отдельный PyPI-README, т.к. относительные ссылки на PyPI не рендерятся).
2. **Публикация в PyPI (`pip install rufuzzy`):**
   - **Однократная настройка владельца:** аккаунты с 2FA и **Pending Publishers (OIDC Trusted Publishing)** на `test.pypi.org` (`testpypi`) и `pypi.org` (`pypi`) для `DimaKorshikov/rufuzzy` + `.github/workflows/release-pypi.yml`, а также окружения `pypi` и `testpypi` в GitHub Settings → Environments (ручные API-токены не используются).
   - **GitHub Actions (`.github/workflows/release-pypi.yml`):** благодаря `ctypes` и тегу **`py3-none-<plat>`** один wheel на платформу покрывает все Python `3.9–3.14` → **5 wheels + 1 sdist**:
     - Linux `manylinux_2_28_x86_64` и `manylinux_2_28_aarch64` (сборка в `manylinux`-контейнере + `auditwheel repair`, т.к. сырой `linux_x86_64` PyPI отклоняет);
     - macOS `macosx_11_0_arm64` (Apple Silicon) и `macosx_10_15_x86_64` (Intel);
     - Windows `win_amd64`;
     - исходный `sdist` (`rufuzzy-X.Y.Z.tar.gz`).
   - **Приёмка до продового PyPI:** каждый wheel устанавливается и проверяется smoke-тестом на чистом раннере **без Go** из `/tmp`; сначала пробный прогон на **TestPyPI** (`pip install -i https://test.pypi.org/simple/ rufuzzy`), затем автопубликация по тегу `vX.Y.Z` через `pypa/gh-action-pypi-publish` + прикрепление wheels к GitHub Release.
3. **Публикация в `conda-forge` (`conda install -c conda-forge rufuzzy`):**
   - **Предпосылка:** опубликованный тег `v0.5.0` на GitHub (или `sdist` на PyPI) и проверенная сборка на Linux/macOS/Windows; отдельный аккаунт на `anaconda.org` не требуется — всё ведётся через GitHub.
   - **Рецепт (`recipe.yaml` v1 + `build.sh` / `bld.bat`):** компиляторы `${{ compiler('c') }}`, `${{ stdlib('c') }}` и **`${{ compiler('go-cgo') }}`** (не `go-nocgo`, т.к. нужен `-buildmode=c-shared`), `host`/`run: python >=3.9` (не `noarch`, т.к. пакет содержит нативную библиотеку), лицензия `MIT`, `extra.recipe-maintainers: [DimaKorshikov]`, smoke-тест импорта и `CrossScriptKeys`/`MatchTopK`. Нулевые внешние зависимости Go и Python ускоряют ревью `conda-forge`.
   - **Подача и автосопровождение:** форк `conda-forge/staged-recipes` → PR с `recipes/rufuzzy/` → зелёный CI `conda-forge` (`linux-64`, `linux-aarch64`, `osx-64`, `osx-arm64`, `win-64`) → создание `conda-forge/rufuzzy-feedstock`. После этого бот `regro-cf-autotick-bot` автоматически открывает PR на каждый новый релиз на GitHub/PyPI.
   - **Пост-релиз:** добавить бейджи PyPI и `conda-forge` + команды `pip install rufuzzy` / `conda install -c conda-forge rufuzzy` в `README.md` и релизный бриф для `rulemma.ru`.

### Этап 5 — `v0.6.0` → `v0.7.0`: Мультиязычные тонкие биндинги поверх WASM и C-ABI + dogfooding на `rulemma.ru`
Ядро Go + `C-ABI v1` + `WASM` остаётся единственным источником правды («без зоопарка»); тонкие обёртки переиспользуют готовые бинарники GitHub Releases (`.so`/`.dylib`/`.dll` и `.wasm`), а перед публикацией каждого биндинга прогоняется воспроизводимый бенчмарк против прямых конкурентов целевой экосистемы (см. Раздел 5 ниже):
- **Волна 1 (`v0.6.0`):**
  1. **TypeScript / JavaScript (`npm install rufuzzy`, предлагаемое имя)** на базе WASM с полными `.d.ts` типами (приёмка по средам: браузер и Node.js первыми, Bun, Deno и Edge после проверки загрузки WASM в каждом рантайме).
     - Первым пользователем npm-пакета станет браузерная витрина fuzzy-match на rulemma.ru. При появлении демо подключить пакет внутри Web Worker. Проверить выдачу на тех же примерах, загрузку в Astro/Vite, первый ответ и повторное открытие из кеша в Chromium, Firefox и Safari. После этого удалить дублирующую загрузку WASM конкретного инструмента. Отраслевые алиасы остаются на сервере.
     - **Опция Pyodide / JupyterLite (`v0.6.x`, после выпуска WASM и `npm`-пакета):** вместо несовместимого с Go нативного `wasm32-emscripten` (PEP 783) добавить лёгкий Python-адаптер (`sys.platform == "emscripten"` → вызов готового `rufuzzy.wasm` через JS-мост Pyodide `import js`), чтобы пакет устанавливался через `micropip` и работал в браузерных тетрадках без сервера.
  2. **PHP 8.x (`Packagist / Composer`):** `PHP FFI` к `librufuzzy.so` + лёгкий HTTP SDK к `rulemma.ru/v1/*` для shared-хостинга без `FFI` (Битрикс, Laravel, Symfony, WooCommerce).
- **Волна 2 (`v0.7.0`):** серверный **Node.js / Bun / Deno native FFI** (`koffi` / `bun:ffi` / `Deno.dlopen`), **C# / .NET 8–10 (`NuGet`, `P/Invoke` `[LibraryImport]` + Native AOT)** и **Java / Kotlin (`Maven Central`, Panama FFM `java.lang.foreign` Java 22+/25 LTS)** с off-heap байтовыми аренами Go без нагрузки на JVM GC.
- **Волна 3 (по запросу):** `Rust` (`crates.io`: `rufuzzy-sys`), `C/C++` (`librufuzzy.h` — запланирован вместе с C-ABI, в т.ч. под **PostgreSQL / ClickHouse UDF**), плагин для **Elasticsearch / OpenSearch**; прочие языки (1С, Ruby, Swift, Dart/Flutter) закрываются через единый HTTP API / Docker.

### Этап 6 — `v1.0.0`: Заморозка контракта после боевой обкатки
- Проверка на реальных каталогах (десятки и сотни тысяч брендов/организаций), сбор фидбэка из PyPI/`conda-forge`/`npm`/Composer и `/tools/fuzzy-match/`, фиксация финальных порогов скоринга и фиксация поддерживаемых версий Go API, C-ABI, формата индекса и правил фонетики.

---

## 5. Карта конкурентов во всех языках (обязательная матрица сравнений)

Перед стартом `v0.1.0` (Gate 0 ✅) и перед публикацией **каждого нового языкового биндинга** (`npm`, `Composer`, `NuGet`, `Maven`, `crates.io`) прогоняется воспроизводимый сравнительный бенчмарк против прямых конкурентов целевой экосистемы на единых открытых эталонах (`tests/golden/golden_pairs.tsv`, `Wikidata CC0`, `Yandex Geo Reviews MIT`):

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
