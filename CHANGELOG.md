# Changelog

Все заметные изменения в `rufuzzy` фиксируются в этом файле.
Формат основан на [Keep a Changelog](https://keepachangelog.com/ru/1.1.0/), а проект следует [Semantic Versioning 2.0.0](https://semver.org/lang/ru/).

## [Unreleased]

## [0.4.1] - 2026-12-03

Поддержка отбитых пробелом или дефисом однобуквенных суффиксов моделей (`PhoneticRulesVersion = 5`: `ASUS RT-AX 53 U == ASUS RT-AX53U`, `DeWalt DWE 560 K == DeWalt DWE560K`, `Фильтр Аквафор DWM 102 S == Фильтр Аквафор DWM102S`), контекстная отмена построения индекса (`BuildIndexContext`, `Registry.BuildAndRegisterContext`) и загрузка директории `.rfz`-индексов (`Registry.LoadDir`).

### Добавлено

- **Контекстное построение индекса и загрузка директории (`index.go`, `registry.go`):**
  - `BuildIndexContext(ctx, corpus, opts)` — отменяемое построение плоского байтового индекса (нулевые выделения при уже отменённом контексте, периодические проверки `ctx.Err()` в проходе нормализации и параллельных воркерах, возврат `ErrInvalidIndex` вместо паники при превышении лимита арены или таблицы постингов).
  - `(*Registry).BuildAndRegisterContext(ctx, name, corpus, opts)` — сборка вне блокировки с финальной проверкой отмены под `r.mu` до атомарной замены (при отмене существующий индекс остаётся нетронутым).
  - `(*Registry).LoadDir(dir)` — детерминированная загрузка всех нескрытых обычных `*.rfz` (включая симлинки на обычные файлы) с неблокирующим открытием `O_NONBLOCK` + проверкой `f.Stat()` и передачей того же дескриптора в `LoadIndexFile` (защита от FIFO и TOCTOU), сохранением исходного пути без `TrimSpace`, пропуском поддиректорий, проверкой `ValidateIndexName` и сохранением ранее загруженных индексов при ошибке.
- **Расширение вычитанного эталона (`tests/golden/golden_pairs.tsv`, `401 → 409` пар):**
  - Добавлены 5 положительных пар (`sku_and_units`: `ASUS RT-AX 53 U ↔ ASUS RT-AX53U`, `DeWalt DWE 560 K ↔ DeWalt DWE560K`, `Фильтр Аквафор DWM 102 S ↔ Фильтр Аквафор DWM102S`, `Atvel F 16 ↔ Atvel F16`, `TP-Link Archer C 50 ↔ TP-Link Archer C50`) и 3 трудные отрицательные пары (`ASUS RT-AX 53 U` vs `ASUS RT-AX 55 U`, `DeWalt DWE 560 K` vs `DeWalt DWE 560 B`, `Atvel F 16` vs `Atvel F 15`).

### Изменено

- **Обновление правил (`PhoneticRulesVersion`: 4 → 5, `normalize.go`, `score.go`):**
  - `compactModelCodeTokens` приклеивает отбитый пробелом или дефисом однобуквенный суффикс того же алфавита после чистого цифрового хвоста артикула — как при раздельном префиксе (`RT-AX 53 U → ax53u`, `DWE 560 K → dwe560k`, `DWM 102 S → dwm102s`, `HEM 9200 T → hem9200t`), так и после уже слитого `префикс+цифры` (`RT-AX53 U → ax53u`, `DWE560 K → dwe560k`), включая случаи перед пробельно-отделённым слитным напряжением (`DeWalt DWE 560 K 220V` / `DeWalt DWE560 K 220V → dwe560k 220v`), при этом не трогая единицы измерения (`Bosch GSB 18 V`), русские предлоги/союзы (`МБ 23 к дому`, `МБ23 к дому`) и префиксы соседних моделей (`F 16 S 24 → f16 s24`, `F 16 S-24V → f16 s24v`).
  - Индексы `.rfz`, собранные в `v0.4.0` (`PhoneticRulesVersion = 4`), необходимо пересобрать (`LoadIndex` вернёт `ErrIncompatiblePhoneticRules`).

### Изменения пограничных пар (`PhoneticRulesVersion`: 4 → 5)

| Пара | Поведение в v0.4.0 (`rules=4`) | Поведение в v0.4.1 (`rules=5`) | Причина |
|---|---|---|---|
| `ASUS RT-AX 53 U` vs `ASUS RT-AX53U` (`product`) | `0.497` (отсекалось) | `1.000` | Отбитый пробелом 1-буквенный суффикс `U` |
| `RT-AX 53 U` vs `RT-AX53U` (`product`) | `0.474` (отсекалось) | `1.000` | Склейка `ax` + `53` + `u` → `ax53u` |
| `ASUS RT-AX 53 U` vs `ASUS RT-AX 55 U` (`product`) | `0.471` (отсечено) | `0.482` (отсечено) | Защита номеров моделей сохранена |
| `DeWalt DWE 560 K` vs `DeWalt DWE 560 B` (`product`) | — | `0.496` (отсечено) | Разные буквенные суффиксы модели разделяются |
| `Atvel F 16` vs `Atvel F 15` (`product`) | `0.471` (отсечено) | `0.471` (отсечено) | Защита номеров моделей сохранена |

### Фактические замеры `v0.4.1` (`409` пар `golden`, `Wikidata CC0`, `200k` Geo Reviews и WebAssembly)

- **Качество (`Wikidata test` `1 748` Q-ID + `tests/golden/` `409` пар, 6 срезов):**
  - `MatchTopK`: `Wikidata RU→EN R@5 = 91.8%` (`R@1 = 84.2%`, `MRR = 0.874`, `FPR@0.80 = 4.0%`), `golden` = `100.0%` по всем 5 положительным срезам (`R@1 = 97.5%`, `MRR = 0.988`, `ROC-AUC = 1.000`, `FPR@0.80 = 0.0%` против `43.4%` у `AnyAscii + RapidFuzz`).
  - `Index.Search`: `Wikidata RU→EN R@5 = 91.0%` (`R@1 = 84.7%`), `EN→RU = 90.6%`, `RU→RU = 65.2%`, `golden = 99.1%` (`97.9%` `EN↔RU`).
- **Скорость на `200 000` организациях (`Yandex Geo Reviews MIT`):**
  - Go `Index` (1 поток): `p50 = 1.21 мс`, `544.3 запр/с`, `Top-5 hit = 98%`, `50.5 / 74.0 МБ` RSS; `SearchBatch` (32 ядра): `3 537.9 запр/с` (`91.2 МБ` RSS).
  - Python `ctypes` (1 поток): `p50 = 1.75 мс`, `428.9 запр/с`, `Top-5 hit = 98%`, `74.9 / 100.9 МБ` RSS; `search_batch` (32 ядра): `3 171.2 запр/с` (`116.8 МБ` RSS).
- **WebAssembly (`cmd/rufuzzy-wasm`):** `3.74 МБ` raw / **`1.03 МБ` `gzip -9`**, холодный старт `27.7 мс` (Node.js V8) / `52.9 мс` (Chromium); в `Node.js v22 (V8)` по 100 фиксированных запросов для каждого размера: на `10 000` организаций `p50 = 3.72 мс` (`.rfz` `2.85 МБ`, загрузка `36 мс`, `Top-5 hit = 100%`), на `50 000` организаций `p50 = 3.12 мс` (`.rfz` `12.85 МБ`, загрузка `144 мс`, `Top-5 hit = 100%`).

## [0.4.0] - 2026-12-01

Браузерный и Node.js WebAssembly-модуль (`cmd/rufuzzy-wasm` + тонкая JS-обёртка `wasm/rufuzzy.js`, `0.99 МБ gzip`, старт `49 мс` в Chromium), построчная ревизия и расширение открытого контрольного корпуса `tests/golden/golden_pairs.tsv` (`325 → 401` пара, 6 срезов), обновление правил для 3-буквенных артикулов и фонетики (`PhoneticRulesVersion = 4`) и третья Jupyter-тетрадка по двухслойной связке `rulemma + rufuzzy`.

### Добавлено

- **WebAssembly (`cmd/rufuzzy-wasm/`, `wasm/rufuzzy.js`, `Makefile: build-wasm`):**
  - Модуль `cmd/rufuzzy-wasm` (`bridge.go` + `bridge_test.go` проверяются под `go test -race`, `main.go` под `//go:build js && wasm`) без внешних зависимостей: `versionInfo`, `normalize`, `phonetic`, `score`, `scoreBatch`, `matchTopK`, `buildIndex`, `loadIndexBytes` / `saveIndexBytes` (прямая передача бинарного `.rfz` через `Uint8Array` без base64), `searchIndex`, `searchIndexBatch`, `indexStats`, `freeIndex`, `shutdown`.
  - Встроенные лимиты безопасности (`maxWasmHandles = 64` с предварительным резервированием слота до сборки и копирования `Uint8Array`, `maxWasmCorpus = 250 000`, `maxWasmBatch = 10 000`, `maxWasmTopK = 1000`, `maxWasmBatchTotalResults = 200 000`, `maxWasmJSONBytes = 32 MiB`, `maxWasmIndexBytes = 128 MiB` с ограниченным writer при сохранении), потоковая строгая валидация пар/корпуса/запросов через `json.Decoder` (ранняя остановка при превышении лимитов или длины пары, запрет JSON `null` и хвостового мусора) и `MinScore`, перехват паник `withWasmRecover`, сборка с `-trimpath -buildvcs=false -ldflags="-s -w"` (`3.56 МБ` сырой / **`0.99 МБ` `gzip -9`**, 0 локальных путей хоста).
  - Тонкий универсальный JS-загрузчик `wasm/rufuzzy.js` (0 зависимостей, работает в браузере, Web Worker и Node.js v18+): проверка контрактов (`WasmAPIVersion = 1`, `IndexSchemaVersion = 1`, `PhoneticRulesVersion = 4`), предварительная проверка числа элементов, формы пар, бюджета `queries × topK` и точного UTF-8/JSON-размера без аллокаций до `JSON.stringify` (плюс потоковая проверка `argStringMax` на границе JS → Go), прозрачный fallback `instantiateStreaming → instantiate` при нестандартном MIME-типе и очистка таймеров `wasm_exec.js` при `close()` для чистого перезапуска.
- **Примеры, тетрадка, бенчмарк WASM и CI:**
  - Запускаемый пример `examples/10_browser_wasm/` (браузерное демо `index.html`, Node.js-скрипт `demo_node.mjs` и `README.md`), автотесты `tests/test_wasm.py` (контракты, `-trimpath`, бюджет `< 1.5 МБ gzip`, Node.js паритет и жизненный цикл) и воспроизводимый бенчмарк `benchmarks/bench_wasm.py`.
  - Третья интерактивная Jupyter/Colab-тетрадка `examples/notebooks/03_rulemma_and_rufuzzy.ipynb` — локальная двухслойная связка морфологии (`rulemma`) и байтового индекса `rufuzzy` (`ctypes`).
  - Расширение `tools/release_check.py` (сверка констант `wasm/rufuzzy.js`) и `.github/workflows/ci.yml` (`GOOS=js GOARCH=wasm go vet`, `make build-wasm`, `tests/test_wasm.py`).
- **Обновление зависимостей бенчмарков:** в изолированном `benchmarks/go_competitors/go.mod` обновлена `github.com/agnivade/levenshtein` (`v1.2.1 → v1.2.2`; `sahilm/fuzzy` остаётся на `v0.1.1` ради совместимости с Go `1.23`, т.к. `v0.1.3` требует Go `>= 1.24.5`).

### Изменено

- **Построчная вычитка и расширение `tests/golden/golden_pairs.tsv` (`325 → 401` пара, 6 срезов):**
  - Устранены незакрытые вложенные кавычки (`ПАО НК «Роснефть»`, `ПАО ГМК «Норильский никель»`, `ООО СТД «Петрович»`), дубль после `ё→е` (`шпатлёвка`), смешение разных юрформ/брендов (`ООО «МВМ» М.Видео`, `Robert Bosch GmbH → Robert Bosch`, `ООО «ТехноМир» → Техномир`), неверная классификация опечаток в фонетическом срезе и неустойчивые отрицательные пары (`Beko/Bork`, `Zara/Zolla`, `Varta/Vitra`).
  - Добавлены 20 пар обратного направления `EN → RU`, 5 пар со смешанными омоглифами (`Bоsch`, `Сбербaнк`), новый 6-й срез `sku_and_units` (30 пар компактных 1–3-буквенных артикулов и единиц измерения) и 15 новых трудных отрицательных пар моделей, единиц и дочерних организаций.
- **Обновление правил (`PhoneticRulesVersion`: 3 → 4, `score.go`, `metrics.go`, `phonetic_cross.go`):**
  - `compactModelCodeTokens` расширена на 3-буквенные буквенные префиксы артикулов перед числами от 2 цифр (`Bort BWS-900 == Bort BWS900`, `DeWalt DWE-560K == DeWalt DWE560K`, `Makita DHP-453 == Makita DHP453`, `NVIDIA RTX 3060 == NVIDIA RTX3060`, `Omron HEM-9200T == Omron HEM9200T`, `Аквафор DWM-102S == Аквафор DWM102S`, `КПН-400 == КПН400`) со стоп-листом обычных 3-буквенных слов и единиц (`top 30`, `bar 15`, `500 mah 20`, `дом 25`, `год 2026` не склеиваются).
  - Кросс-языковая и русская фонетика: добавлен диграф `дз → C` в кириллической проекции и ветка `nj → N | NC` в латинской (`ниндзя ↔ Ninja = 1.000`, при сохранении `горенье ↔ Gorenje = 1.000`), альтернатива `ea → I | IA` (`сиа про ↔ Sea Pro`), а также фонетическая пара `а ↔ э` в `WeightedDamerau` и защите коротких слов (`аппл ↔ эппл = 0.788`).
  - Усилена защита от ложной склейки дочерних организаций с ролевым корнем (`hasRoleOrgExtraQualifier`: `СберСтрахование ↔ СберСтрахование жизни` снижено с `0.858` до `0.750` без потерь на описательных алиасах `Wikidata RU→RU`).
  - Индексы `.rfz`, собранные в `v0.3.0` (`PhoneticRulesVersion = 3`), необходимо пересобрать (`LoadIndex` вернёт явную ошибку `ErrIncompatiblePhoneticRules`).

### Изменения пограничных пар (`PhoneticRulesVersion`: 3 → 4)

| Пара | Поведение в v0.3.0 (`rules=3`) | Поведение в v0.4.0 (`rules=4`) | Причина |
|---|---|---|---|
| `Bort BWS-900` vs `Bort BWS900` (`product`) | `0.489` (отсекалось штрафом) | `1.000` | 3-буквенный префикс артикула (`>= 2` цифр) |
| `DeWalt DWE-560K` vs `DeWalt DWE560K` (`product`) | `0.501` | `1.000` | 3-буквенный артикул с суффиксом |
| `NVIDIA RTX 3060` vs `NVIDIA RTX3060` (`product`) | `0.502` | `1.000` | 3-буквенный префикс через пробел |
| `ниндзя` vs `Ninja` (`entity`) | `0.667` | `1.000` | `дз → C` и ветка `nj → NC` |
| `аппл` vs `эппл` (`entity`) | `0.520` | `0.788` | Фонетическая близость `а ↔ э` |
| `СберСтрахование` vs `СберСтрахование жизни` (`entity`) | `0.858` (ложное срабатывание) | `0.750` (отсечено при `0.80`) | Ограничение `TokenSet` при добавлении слова к роли |
| `Bort BWS-900` vs `Bort BWS-950` (`product`) | `0.476` (отсечено) | `0.471` (отсечено) | Защита номеров моделей сохранена |

### Фактические замеры `v0.4.0` (`401` пара `golden`, `Wikidata CC0`, `200k` Geo Reviews и WebAssembly)

- **Качество (`Wikidata test` `1 748` Q-ID + `tests/golden/` `401` пара, 6 срезов):**
  - `MatchTopK`: `Wikidata RU→EN R@5 = 91.8%` (`+0.2 п.п.`, `R@1 = 84.2%`, `MRR = 0.874`, `FPR@0.80 = 4.0%`), `golden` = `100.0%` по всем 5 положительным срезам (`R@1 = 97.5%`, `MRR = 0.988`, `ROC-AUC = 1.000`, `FPR@0.80 = 0.0%` против `41.2%` у `AnyAscii + RapidFuzz`).
  - `Index.Search`: `Wikidata RU→EN R@5 = 91.0%` (`+0.3 п.п.`, `R@1 = 84.7%`), `EN→RU = 90.6%`, `RU→RU = 65.2%`, `golden = 99.1%` (`97.9%` `EN↔RU`).
- **Скорость на `200 000` организациях (`Yandex Geo Reviews MIT`):**
  - Go `Index` (1 поток): `p50 = 1.13 мс`, `562.2 запр/с`, `Top-5 hit = 98%`, `50.5 / 74.2 МБ` RSS; `SearchBatch` (32 ядра): `3 594.8 запр/с` (`91.0 МБ` RSS).
  - Python `ctypes` (1 поток): `p50 = 1.50 мс`, `482.0 запр/с`, `Top-5 hit = 98%`, `75.0 / 100.4 МБ` RSS; `search_batch` (32 ядра): `3 200.7 запр/с` (`116.3 МБ` RSS).
- **WebAssembly (`cmd/rufuzzy-wasm`):** `3.56 МБ` raw / **`0.99 МБ` `gzip -9`**, холодный старт `27.9 мс` (Node.js V8) / `48.9 мс` (Chromium); в `Node.js v22 (V8)` по 100 фиксированных запросов для каждого размера: на `10 000` организаций `p50 = 3.84 мс` (`.rfz` `2.85 МБ`, загрузка `37 мс`, `Top-5 hit = 100%`), на `50 000` организаций `p50 = 6.18 мс` (`.rfz` `12.85 МБ`, загрузка `400 мс`, `Top-5 hit = 100%`).

## [0.3.0] - 2026-12-01

Многоиндексный потокобезопасный реестр `Registry` с горячим обновлением `.rfz` и отменой по контексту, стабильный `C-ABI v1` (`capi/`), локальный Python-пакет с нулём внешних зависимостей (`python/rufuzzy/` поверх `ctypes`) и обновление правил для компактных артикулов и предлога «для» (`PhoneticRulesVersion = 3`).

### Добавлено

- **Многоиндексный Go-контур (`registry.go`, `registry_test.go`, `index.go`, `index_io.go`, `version.go`):**
  - Потокобезопасный реестр именованных индексов `Registry` (`NewRegistry`, `DefaultRegistryOptions`, `Register`, `BuildAndRegister`, `LoadAndRegister`, `Get`, `Delete`, `List`, `Stats`, `Search`, `SearchBatch`, `Close`) с атомарным обновлением на лету (сборка/загрузка и расчёт хеша выполняются вне блокировки), строгой валидацией имён (`ValidateIndexName`: `[a-zA-Z0-9][a-zA-Z0-9._-]{0,63}`, без `..`) и защитными лимитами (`MaxIndexes = 256`, `MaxTotalArenaBytes = 2 GiB`, `MaxQueryRunes = 512`, `MaxBatchSize = 50 000`, `MaxTopK = 100`, конечный `MinScore`).
  - `(*Index).Fingerprint() string` — детерминированный 64-символьный SHA-256 канонического `.rfz` (совпадает до и после `Save`/`LoadIndex`, O(1) после загрузки).
  - `(*Index).SearchContext` и `(*Index).SearchBatchContext` с проверкой отмены `context.Context` между каналами отбора и на шаге точного ранжирования с гарантированной очисткой буферов `sync.Pool`.
  - `EngineVersionInfo` и `GetVersionInfo()` для машинной интроспекции версий библиотеки, `C-ABI`, схемы индекса и правил фонетики.
- **Стабильный `C-ABI v1` (`capi/capi.go`, `Makefile: build-capi`):**
  - 18 экспортируемых символов `rufuzzy_*` (`ABIVersion = 1`, capability-маска `127`): версии/возможности, `normalize`, `phonetic`, `score`, многопоточный `score_batch`, а также потокобезопасный реестр `int64`-хендлов индекса (`build`, `load`, `save`, `stats`, `search`, `search_batch`, `free`).
  - Самодостаточные UTF-8 JSON-конверты (`{"ok":true|false,...}`) с перехватом паник (`withRecover`) без гонок на глобальной ошибке и явное освобождение строк `rufuzzy_free_str()` (безопасно для Windows CRT).
- **Официальный Python-пакет (`python/rufuzzy/`, 0 pip-зависимостей, `pyproject.toml`, `setup.py`, `MANIFEST.in`):**
  - `RuFuzzy` и `RuFuzzyIndex` поверх `C-ABI v1` (`ctypes`) с типизированными структурами (`ScoreResult`, `ScoreBreakdown`, `MatchResult`, `PhoneticResult`, `IndexMeta`), проверкой версий `version_info()` / `check_version()`, потокобезопасными вызовами, защитой от `fork-after-load` по `_LOADED_PID` (`RuFuzzyForkError`) и сборкой чистого wheel (`1.1 МБ`) без засорения дерева исходников.
- **Примеры, тесты и CI:**
  - Новые запускаемые примеры `examples/08_python_ctypes_bindings/demo.py` и `examples/09_registry_hot_reload/main.go`, интеграционные тесты `tests/test_python_bindings.py` (потоки, `spawn`/`fork`, профили, `save`/`load`, порченые файлы) и расширение GitHub Actions CI (`GOARCH=386`, сборка `librufuzzy.so`, сборка и smoke-тест Python wheel в чистом `venv`).

### Изменено

- **Боевые правила нормализации и защит (`PhoneticRulesVersion`: 2 → 3, `score.go`, `index.go`):**
  - `compactModelCodeTokens` (применяется согласованно в `Prepare`, `extractNumericTokensForGuard` и `BuildIndex` после `expandAttachedQuantityTokens`): склеивает 1–2-буквенный буквенный префикс (исключая предлоги, модификаторы, ОПФ и категории) с цифровым/буквенно-цифровым хвостом того же алфавита (`P-6000 == P 6000 == P6000`, `BM-2300W == BM2300W`, `МБ-23 == МБ23`, `WH-1000X == WH 1000X`), сохраняя защиту номеров моделей (`P-6000 ≠ P-7000`) и единиц измерения (`блок 220 ≠ блок 220в`, `фен 2000w ≠ фен 2000`).
  - Уточнён штраф асимметричного предлога «для» (`preparedConflictingRole` + `sharesHeadBeforeDlya`): аксессуарные и безглавные фразы (`чехол для Samsung vs Samsung`, `для iPhone 15 vs iPhone 15`) по-прежнему получают штраф, но фразы с общим главным словом до «для» (`подарки для женщин ↔ подарки женщинам`) больше не отсекаются ложно.
  - Индексы `.rfz`, собранные в `v0.2.0` (`PhoneticRulesVersion = 2`), необходимо пересобрать (`LoadIndex` вернёт явную ошибку `ErrIncompatiblePhoneticRules`).

### Изменения пограничных пар (`PhoneticRulesVersion`: 2 → 3)

| Пара (профиль `product`) | Поведение в v0.2.0 (`rules=2`) | Поведение в v0.3.0 (`rules=3`) | Причина |
|---|---|---|---|
| `P-6000` vs `P6000` / `P 6000` | отсекалось штрафом `0.45` (`< 0.50`) | `1.000` | Компактный буквенно-цифровой артикул |
| `BM-2300W` vs `BM2300W` | отсекалось штрафом `0.45` (`< 0.50`) | `1.000` | Компактный артикул с суффиксом-буквой |
| `МБ-23` vs `МБ23` | отсекалось штрафом `0.45` (`< 0.50`) | `1.000` | Кириллический артикул |
| `подарки для женщин` vs `подарки женщинам` | штраф `0.42` (`~0.41`) | `0.699` | Общее главное слово до «для» (не аксессуар) |
| `P-6000` vs `P-7000` | `0.289` (отсечено) | `0.289` (отсечено) | Защита номеров моделей сохранена |
| `чехол для Samsung` vs `Samsung` | `0.451` (отсечено) | `0.451` (отсечено) | Защита аксессуара сохранена |

### Фактические замеры `v0.3.0` (`200 000` организаций Yandex Geo Reviews MIT + Wikidata CC0)

- **`rufuzzy 0.3.0 Index` (Go, 1 поток, `LoadIndex` `.rfz` `48.0 МБ` за `88 мс`):** `p50 = 1.09 мс`, `p99 = 8.49 мс`, `611.3 запр/с`, `Top-5 hit = 98%`, `Base RSS = 50.4 МБ` / `Peak RSS = 73.9 МБ`; пакет `SearchBatch` (32 ядра) — **`3 914.7 запр/с`**, `Peak RSS = 90.8 МБ`.
- **`rufuzzy 0.3.0 Python ctypes` (1 поток, `LoadIndex` за `89 мс`):** `p50 = 1.51 мс`, `p99 = 8.93 мс`, `485.0 запр/с`, `Top-5 hit = 98%`, `Base RSS = 77.6 МБ` / `Peak RSS = 102.5 МБ` (в 306× быстрее одиночного `RapidFuzz WRatio` `462.08 мс` и в 6× быстрее `AnyAscii + RapidFuzz ratio` `9.25 мс`).
- **`rufuzzy 0.3.0 Python batch` (32 ядра):** `0.35 мс / запрос`, **`2 822.1 запр/с`**, `Peak RSS = 119.2 МБ` (в 122× быстрее и в 2.7× экономнее по памяти, чем `RapidFuzz WRatio cdist`: `23.0 запр/с`, `Peak RSS = 322.7 МБ`).
- **Качество (`Wikidata test` + `tests/golden/`):** `MatchTopK` — `91.6%` `Wikidata RU→EN R@5` (`FPR = 4.0%`), `100.0%` `golden` (`FPR = 0.0%`); `Index.Search` — `90.7%` `RU→EN` (`R@1 = 84.6%`), `90.3%` `EN→RU`, `65.5%` `RU→RU` (`+1.6 п.п.`), `98.8%` `golden`.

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

[Unreleased]: https://github.com/DimaKorshikov/rufuzzy/compare/v0.4.1...HEAD
[0.4.1]: https://github.com/DimaKorshikov/rufuzzy/compare/v0.4.0...v0.4.1
[0.4.0]: https://github.com/DimaKorshikov/rufuzzy/compare/v0.3.0...v0.4.0
[0.3.0]: https://github.com/DimaKorshikov/rufuzzy/compare/v0.2.0...v0.3.0
[0.2.0]: https://github.com/DimaKorshikov/rufuzzy/compare/v0.1.1...v0.2.0
[0.1.1]: https://github.com/DimaKorshikov/rufuzzy/compare/v0.1.0...v0.1.1
[0.1.0]: https://github.com/DimaKorshikov/rufuzzy/releases/tag/v0.1.0
