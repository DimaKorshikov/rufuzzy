<div align="center">

<a href="https://rulemma.ru/">
  <img src="assets/cover.jpg" alt="rufuzzy — движок русской и кросс-языковой фонетики и нечёткого поиска" width="900" />
</a>

<h1>rufuzzy</h1>

<p>Движок русской и кросс-языковой (EN↔RU) фонетики и индексного нечёткого поиска сущностей<br />
Часть открытой экосистемы <a href="https://rulemma.ru/">rulemma.ru</a> · Go (stdlib, 0 зависимостей) · байтовый индекс .rfz и реестр Registry · C-ABI v1 · Python (ctypes) · CLI · WebAssembly</p>

<p>
  <a href="https://github.com/DimaKorshikov/rufuzzy/actions/workflows/ci.yml"><img src="https://img.shields.io/github/actions/workflow/status/DimaKorshikov/rufuzzy/ci.yml?style=flat-square&label=CI" alt="CI" /></a>
  <a href="https://rulemma.ru/"><img src="https://img.shields.io/badge/website-rulemma.ru-C46542?style=flat-square" alt="Website rulemma.ru" /></a>
  <a href="https://pypi.org/project/rufuzzy/"><img src="https://img.shields.io/pypi/v/rufuzzy?style=flat-square&color=4F7D63" alt="PyPI" /></a>
  <a href="https://github.com/DimaKorshikov/rufuzzy/releases/tag/v0.5.7"><img src="https://img.shields.io/badge/release-v0.5.7-4E7B99?style=flat-square" alt="Release v0.5.7" /></a>
  <a href="https://go.dev/"><img src="https://img.shields.io/badge/Go-1.23%2B-4E7B99?style=flat-square" alt="Go 1.23+" /></a>
  <a href="https://www.python.org/"><img src="https://img.shields.io/badge/Python-3.9%2B-4F7D63?style=flat-square" alt="Python 3.9+" /></a>
  <a href="examples/10_browser_wasm/"><img src="https://img.shields.io/badge/WASM-1.16%20MB%20gzip-4E7B99?style=flat-square" alt="WebAssembly 1.16 MB gzip" /></a>
  <a href="LICENSE"><img src="https://img.shields.io/badge/License-MIT-2E3538?style=flat-square" alt="License MIT" /></a>
</p>

<p>
  <a href="https://rulemma.ru/">Сайт rulemma.ru</a> ·
  <a href="https://rulemma.ru/tools/">Инструменты в браузере (WASM)</a> ·
  <a href="#сравнение-качества-поиска">Бенчмарк</a> ·
  <a href="#быстрый-старт">Быстрый старт (Go, Python, CLI, WASM)</a> ·
  <a href="#архитектура-поиска">Архитектура</a> ·
  <a href="#примеры-и-jupyter-тетрадки">Примеры и тетрадки</a> ·
  <a href="ROADMAP.md">Дорожная карта</a> ·
  <a href="CHANGELOG.md">Changelog</a>
</p>

<p><sub>v0.5.7 · pip install rufuzzy (Linux/macOS/Windows, 0 зависимостей) · 91.6% RU→EN R@5 в индексе (91.8% в полном переборе) на Wikidata · 0 ложных совпадений из 174 отрицательных пар · 200k: 8.96 мс Go / 14.48 мс Python · WASM 1.16 МБ gzip</sub></p>

</div>

---

## Зачем появилась эта библиотека

Обычные строковые метрики (`RapidFuzz`, расстояние Левенштейна, триграммы) сравнивают символы, а не звучание слов. Когда в справочнике записано «Grundfos» или «Xiaomi», а пользователь вводит «грюндфос» или «ксяоми», совпадение по символам равно нулю. Транслитерация в сочетании с RapidFuzz частично решает проблему, но часто ошибочно объединяет разные модели (`iPhone 14` и `iPhone 15`, `Bort BWS-900` и `Bort BWS-950`), похожие короткие слова (`Омск` и `Томск`, `Bosch` и `Boss`) и даёт лишние совпадения на юридических формах компаний.

| Задача | RapidFuzz (и AnyAscii) | rufuzzy 0.5.7 (ядро правил v12) |
|---|---|---|
| Бренды EN↔RU | 0.7% без транслита; 87.6% с AnyAscii | 91.8% полный перебор / 91.6% индекс (Wikidata R@5, бренды 94.1%), побуквенные акронимы (`RGB ↔ эрджиби`, `HDMI ↔ эйчдиэмай`) |
| Русская фонетика | Штрафует безударные гласные и оглушение | `потшипник ↔ подшипник`, `збербанк ↔ сбербанк` (0.978), `ниндзя ↔ Ninja` (1.000), `Х5 group ↔ X5 Group` (1.000) |
| Организации и СМИ | Лишний шум от ОПФ, склеивает каналы и госорганы | `ООО «ТехноМир» ↔ Техномир` (1.000), `ДВФУ` (0.947), `АТОР` (0.944), `ГУФССП ≠ УФСБ` (0.633), `Госдепартамент ≠ Госдепартамент США` (0.711) |
| Компактные артикулы | Дефис и пробел ломают совпадение кода | `P-6000 == P6000`, `Bort BWS-900 == Bort BWS900`, `Electrolux ECH/AS-2000 == Electrolux ECH/AS2000` (1.000) |
| Смешанные омоглифы | Кириллическая `с`/`а` ломает латинский бренд | Ремонт омоглифов (`Bоsch ↔ Bosch`) с защитой индексов ГОСТ (`IIа`, `Iб`), композиция NFD→NFC (`Čapek`) |
| Многословные компании | Однословный город выбивает название из Top-5 | 1-к-1 сопоставление токенов: 79.1% на предприятиях, защита `The Washington Post ≠ Вашингтон` (0.703), `ДМ Групп ≠ DSM Group` (0.718) |
| Модели, серии и товары | 40–66% ложных склеек (`realme P == realme B`, `Чехол для смартфона POCO == Чехол для смартфона Nike`) | Профиль `product`: `газонокосилка husqvarna ≠ газонокосилка husqvarna lc` (0.648), `honor magic 8 pro ≠ honor 8 pro` (0.686), `куртка мужская зима ≠ куртка женская зима` (0.572), `умные весы xiaomi ≠ умные часы xiaomi` (0.509) |
| Короткие корни | Склеивает `Омск ↔ Томск` и `Дайсон ↔ Tyson` | Защита в обоих алфавитах: `Омск ≠ Томск`, `Интеррос ≠ INTERFAX.RU` (0.749), `КГЭУ ≠ Kaiyi` (0.637), `crossover ≠ кроссовки` (0.462) |
| Поиск по 200 тыс. записей | 164.59–4252.5 мс (пакет 13.1 запр/с, пик 323.2 МБ) | Go: 8.96 мс, пик 80.1 МБ (пакет 242 запр/с) · Python: 14.48 мс (пакет 228 запр/с) |
| Браузер и Node.js (WASM) | Нет единого офлайн-индекса с русской фонетикой | `rufuzzy.wasm` 1.16 МБ gzip (старт 339.5 мс в Node.js V8 / 629.6 мс в Chromium · 10k за 25.47 мс / 50k за 27.49 мс) |

В версии `0.5.7` доступны:
- **Готовые сборки Python в PyPI (`pip install rufuzzy`, 0 зависимостей) и рецепт `conda-forge` (`packaging/conda-forge/`):** предсобранные колёса (`py3-none-<plat>`) для Linux (`manylinux_2_28_x86_64`, `manylinux_2_28_aarch64`), macOS `11+` (Apple Silicon и Intel) и Windows (`win_amd64`, со статической линковкой `libgcc` без внешних DLL MinGW) устанавливаются без компилятора Go; также публикуется исходный архив `sdist`;
- **Go-ядро и многоиндексный `Registry`:** полный перебор (`MatchTopK`), байтовый индекс (`BuildIndex`, `BuildIndexContext`, `Search`, `SearchContext`, `SearchBatchContext`), бинарный формат `.rfz` (`Save`, `WriteTo`, `LoadIndex`, `LoadIndexMemory`, SHA-256 `Fingerprint()`) и потокобезопасный реестр `Registry` (`LoadDir`, `BuildAndRegisterContext`, горячее обновление и лимиты ресурсов);
- **Стабильный `C-ABI v1` (`capi/`) и Python-клиент (`python/rufuzzy/`):** локальный потокобезопасный клиент `RuFuzzy` / `RuFuzzyIndex` поверх `ctypes` с проверкой версий и защитой `os.fork()`;
- **Браузерный и Node.js WebAssembly (`cmd/rufuzzy-wasm`, `wasm/rufuzzy.js`):** компактный бинарник `1.16 МБ gzip` (0 путей хоста, 0 внешних JS-зависимостей) с прямой загрузкой и сохранением бинарного `.rfz` через `Uint8Array`;
- **Режимы для организаций и товаров, плюс потоковый CLI (`cmd/rufuzzy`):** `DefaultMatchOptions` для компаний и `ProductMatchOptions` для товарных каталогов (`IndexSchemaVersion = 1`, `PhoneticRulesVersion = 12` — при обновлении с прежних выпусков сохранённые `.rfz`-индексы с `rules <= 11` нужно пересобрать, `LoadIndex` проверяет версию правил автоматически).

Если ваша обработка уже использует морфологию [rulemma](https://github.com/DimaKorshikov/rulemma), передавайте в `rufuzzy` остаток, который не сопоставился точными леммами — см. тетрадку [03 · Связка rulemma и rufuzzy](examples/notebooks/03_rulemma_and_rufuzzy.ipynb).

---

<a id="сравнение-качества-поиска"></a>

## Сравнение качества поиска

Мы сравнили движок `rufuzzy 0.5.7` с 12 решениями на Python, 3 Go-библиотеками и архивным ориентиром `PostgreSQL 17.10 pg_trgm` на том же справочнике. Все замеры качества, масштабирования (`10k / 50k / 200k`), Go-конкурентов и WebAssembly выполнены `2026-12-12` на текущей версии `0.5.7` скриптами [benchmarks/compare_models.py](benchmarks/compare_models.py), [benchmarks/bench_wasm.py](benchmarks/bench_wasm.py) и [benchmarks/go_competitors/](benchmarks/go_competitors/) (ориентир `PostgreSQL pg_trgm` сохранён из прежнего Docker-прогона [benchmarks/bench_pg_trgm.py](benchmarks/bench_pg_trgm.py) при совпадающем SHA-256 справочника). Каждый инструмент запускался последовательно в отдельном изолированном подпроцессе (`--worker`) на Linux x86_64 (32 потока, Go 1.23, Python 3.12.3, Node.js v22) на трёх открытых наборах:

- [tests/golden/golden_pairs.tsv](tests/golden/golden_pairs.tsv) — 535 пар по 6 срезам после построчной вычитки (57 пар с точным и опечаточным написанием, включая 10 контрольных совпадений; 49 пар русской фонетики; 167 пар EN↔RU, побуквенных акронимов и смешанных омоглифов; 50 организаций с юрсуффиксами, скобочными аббревиатурами и доменами; 38 артикулов, единиц измерения и модификаторов; 174 трудные отрицательные пары);
- **Wikidata Aliases (CC0)** — 3 591 сущность, строгое разбиение `dev` (1 843 Q-ID для настройки общих правил) / `test` (1 748 Q-ID, 0 пересечений Q-ID, контрольный прогон), 681 русский алиас и 400 трудных отрицательных пар (зафиксированный CC0-архив публикуется в GitHub Release Assets для точного совпадения SHA-256);
- **Yandex Geo Reviews 2023 (MIT)** — 200 000 строк справочника (143 417 уникальных названий и 56 583 сочетания с указанием города) для замеров масштабирования Top-5 на 10k, 50k и 200k на едином фиксированном пуле из 100 запросов с проверкой попадания нужного варианта в Top-5 (`Top-5 hit`).

<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="assets/benchmark-dark.svg" />
    <source media="(prefers-color-scheme: light)" srcset="assets/benchmark-light.svg" />
    <img src="assets/benchmark-light.svg" alt="Сравнение методов поиска по названиям: Golden R@5, Wikidata CC0 RU→EN, Golden FPR и 200k организаций" width="960" />
  </picture>
</p>

| Метод | RU→EN, Wikidata R@5 | Бренды, golden R@5 | FPR на 400 трудных парах Wikidata |
|---|---:|---:|---:|
| rufuzzy 0.5.7 (Index) | 91.6% | 98.2% | 4.0% |
| rufuzzy 0.5.7 (MatchTopK) | 91.8% | 100.0% | 4.0% |
| AnyAscii + RapidFuzz ratio | 87.6% | 93.4% | 27.8% |
| RapidFuzz ratio | 1.5% | 4.8% | 24.5% |
| RapidFuzz WRatio | 0.7% | 4.2% | 28.0% |

На контрольном наборе из 361 положительной и 174 отрицательных пар в полном переборе `MatchTopK` общий Recall@5 составил 100.0% по всем пяти положительным срезам (R@1 97.2%, MRR@10 0.986, ROC-AUC 0.998), в байтовом индексе `Index.Search` — 99.2%, против 97.0% у AnyAscii + RapidFuzz ratio и 54.8% у RapidFuzz WRatio. При пороге 0.80 rufuzzy не допустил ложных совпадений (0.0%), тогда как конкуренты ошиблись в 48.3% случаев.

### Скорость и память на 200 000 организаций (Yandex Geo Reviews MIT)

| Инструмент | Запр. | Индексация / загрузка | p50 (1 запр.) | p99 (1 запр.) | Скорость | Top-5 hit | База / пик RSS |
|---|---:|---:|---:|---:|---:|---:|---:|
| rufuzzy 0.5.7 Index (Go, 1 поток) | 100 | 27 636 / 1 326 мс | 8.96 мс | 91.37 мс | 51.8 запр/с | 98% | 50.8 / 80.1 МБ |
| rufuzzy 0.5.7 Index batch (Go, 32 ядра) | 100 | 28 282 / 1 110 мс | — | — | 242.5 запр/с | 98% | 51.0 / 95.5 МБ |
| rufuzzy 0.5.7 Python ctypes (1 поток) | 100 | 21 560 / 1 095 мс | 14.48 мс | 109.53 мс | 50.5 запр/с | 98% | 75.7 / 106.2 МБ |
| rufuzzy 0.5.7 Python batch (32 ядра) | 100 | 42 258 / 1 382 мс | — | — | 228.1 запр/с | 98% | 76.0 / 120.4 МБ |
| PostgreSQL 17.10 pg_trgm (GIN %, архив) | 100 | 1 663 мс / БД | 8.98 мс | 140.69 мс | 53.4 запр/с | 97% | 13.6 МБ индекс |
| PostgreSQL 17.10 pg_trgm (GiST KNN, архив) | 100 | 4 779 мс / БД | 54.46 мс | 193.03 мс | 13.1 запр/с | 98% | 23.6 МБ индекс |
| AnyAscii + RapidFuzz ratio | 40 | 4 218 мс / — | 164.59 мс | 503.61 мс | 5.0 запр/с | 98% | 69.2 / 81.7 МБ |
| RapidFuzz WRatio (1 поток) | 40 | 220 мс / — | 4 252.49 мс | 8 116.90 мс | 0.2 запр/с | 90% | 73.8 / 87.3 МБ |
| RapidFuzz WRatio cdist (32 ядра) | 100 | 58 мс / — | — | — | 13.1 запр/с | 91% | 73.8 / 323.2 МБ |
| agnivade/levenshtein v1.2.2 (Go, O(N)) | 30 | — | 299.67 мс | — | 2.4 запр/с | 100% | — |
| RuMetaphone (2002, Python) | 100 | 10 816 мс / — | 1.48 мс | 12.97 мс | 410.4 запр/с | 61% | 115.1 / 116.1 МБ |

Для WebAssembly (`rufuzzy.wasm` v0.5.7: 4.22 МБ без сжатия / 1.16 МБ `gzip -9`) первый запуск занимает 339.5 мс в Node.js v22 (V8) и 629.6 мс в браузере Chromium. В Node.js v22 (V8) на 100 фиксированных запросах медиана поиска Top-5 на 10 000 организаций составляет p50 = 25.47 мс (`.rfz` 2.86 МБ, загрузка из памяти 269 мс, Top-5 hit = 100%), а на 50 000 организаций — p50 = 27.49 мс (`.rfz` 12.88 МБ, загрузка 1539 мс, Top-5 hit = 100%).

По сравнению с полным перебором `MatchTopK` байтовый индекс `Index.Search` на контрольном `Wikidata test` (1 748 запросов RU→EN) удерживает 91.6% Recall@5 против 91.8% (−0.2 п.п., при росте R@1 до 84.8%), на EN→RU — 91.1% (R@1 85.9%), на русских алиасах RU→RU — 64.8% против 63.1% (+1.6 п.п.), а на 361 положительной паре `tests/golden/` — 99.2% против 100.0% (−0.8 п.п.).

<details>
<summary>Примеры оценок: положительные пары и артикулы против трудных ловушек (порог 0.80)</summary>

<br />

| Пара | Тип проверки | Оценка rufuzzy | Порог 0.80 |
|---|---|---:|---|
| сяоми ↔ Xiaomi | EN↔RU бренд | 1.000 | совпадение |
| грюндфос ↔ Grundfos | EN↔RU вариант гласной и оглушение | 1.000 | совпадение |
| ниндзя ↔ Ninja | EN↔RU диграф `дз`/`nj` | 1.000 | совпадение |
| ООО «ТехноМир» ↔ Техномир | Очистка юрсуффиксов (`entity`) | 1.000 | совпадение |
| P-6000 ↔ P6000 / Bort BWS-900 ↔ Bort BWS900 | Компактные 1–3-буквенные артикулы (`product`) | 1.000 | совпадение |
| збербанк ↔ сбербанк | Русская фонетика | 0.978 | совпадение |
| СберСтрахование vs СберСтрахование жизни | Дочерняя организация с ролевым словом | 0.750 | разные сущности |
| омск vs томск | Короткий топоним | 0.556 | разные сущности |
| iPhone SE vs iPhone | Модификатор модели | 0.543 | разные сущности |
| Bosch vs Boss | Короткий бренд | 0.504 | разные сущности |
| iPhone 14 vs iPhone 15 | Номер модели | 0.467 | разные сущности |
| чехол для Samsung vs Samsung | Аксессуар vs основной товар | 0.420 | разные сущности |
| Bort BWS-900 vs Bort BWS-950 | Разный номер артикула | 0.471 | разные сущности |

Полный запускаемый пример: [examples/04_contrastive_pairs_and_thresholds/main.go](examples/04_contrastive_pairs_and_thresholds/main.go) и [examples/08_python_ctypes_bindings/demo.py](examples/08_python_ctypes_bindings/demo.py).

</details>

### Открытые оговорки по методике замера

1. **Состав выборки Wikidata.** В контрольном срезе 1 176 из 1 748 запросов относятся к городам. rufuzzy опережает AnyAscii + RapidFuzz ratio на всех шести срезах сущностей: на 85 брендах — 94.1% против 85.9%, на 151 торговой марке — 88.1% против 85.4%, на 206 предприятиях — 79.1% против 75.2%, на 103 записях бизнеса — 75.7% против 63.1%, на 27 автопроизводителях — 70.4% против 59.3% и на 1 176 городах — 96.2% против 92.9%. Справочник содержит 1 735 уникальных английских названий; проверяется попадание нужного варианта в пятёрку, поэтому у 26 одноимённых сущностей (1.5%, 13 коллизионных записей) идентификатор Q-ID может различаться.
2. **Настройка порога объединения записей.** 400 отрицательных пар Wikidata специально отобраны по высокому строковому сходству внутри одного алфавита. Из них 16 пар (4.0%) прошли порог 0.80 у rufuzzy (против 27.8% у AnyAscii + RapidFuzz ratio). Для автоматического объединения записей порог стоит настроить на размеченных примерах своего каталога. Открытый набор `tests/golden/` (535 пар после построчной вычитки) служит регрессионным тестом правил; его 174 отрицательные пары включают как разные сущности (`Интеррос ↔ INTERFAX.RU`, `ДМ Групп ↔ DSM Group`, `ГУФССП ↔ УФСБ`), так и недостаточно определённые названия без оснований для автоматического объединения (например, `Верховный суд РФ ↔ Верховный суд`, `Госдепартамент ↔ Госдепартамент США`).
3. **Условия замера памяти и масштабирования.** Для `rufuzzy` (и в Go, и в Python `ctypes`) задержка и RSS измерены в чистом процессе после загрузки сохранённого бинарного индекса `.rfz` (`48.1 МБ`, `LoadIndex` за 1 326 мс в Go с двойной проверкой SHA-256 и границ секций; сборка индекса из текста `BuildIndex` занимает ~27.6 с в Go и временно использует больше памяти на сортировку постингов — см. `build_peak_rss_mb` в JSON). Серия замеров `2026-12-12` (Go, Python и WebAssembly) выполнена последовательными изолированными подпроцессами на общем сервере под высокой фоновой нагрузкой CPU (при низкой загрузке машины абсолютные задержки в несколько раз ниже, при этом в одной серии сохраняется сопоставимый выигрыш `rufuzzy` над `AnyAscii + RapidFuzz`, `RapidFuzz WRatio` и линейными Go-библиотеками). Строки `PostgreSQL 17.10 pg_trgm` (помечены «архив») сохранены из более раннего прогона в локальном Docker-контейнере на том же каталоге из 200 000 записей (совпадает SHA-256 входного файла) и приведены как ориентир — в серии `2026-12-12` контейнер повторно не запускался. Все размеры файлов и памяти в таблицах указаны в двоичных мегабайтах (`1 МБ = 1024 × 1024 байт`, в JSON — поля `*_mib` / `*_mb`). Все инструменты на 200 тыс. организаций получают единый фиксированный пул запросов; для медленных методов с линейным перебором берётся его детерминированный префикс (100 строк у `rufuzzy`, `RapidFuzz cdist`, `PostgreSQL`, `RuMetaphone`, 3-грамм и `TF-IDF`; 40 у одиночных `RapidFuzz` и `AnyAscii`; 30 у `agnivade/levenshtein`; 10 у `jellyfish`; 3 у `thefuzz`; 2 у `difflib` — точное число показано в столбце «Запр.» и поле `n_queries`). Скорость (`запр/с`) в таблицах вычислена из общего времени серии (для PostgreSQL — по сумме серверных времён отдельных запросов внутри БД), а `Base RSS` и `Peak RSS` снимаются из одного источника (`/proc/self/status`).

Полные таблицы по всем конфигурациям, `10k / 50k / 200k`, Go-библиотекам, `PostgreSQL 17 pg_trgm`, WebAssembly и SHA-256 входных файлов собраны в [benchmarks/RESULTS.md](benchmarks/RESULTS.md) и [benchmarks/results.json](benchmarks/results.json).

---

<a id="быстрый-старт"></a>

## Быстрый старт (Go, Python, CLI и WebAssembly)

Модуль Go не имеет внешних зависимостей; конкурентное чтение `Prepared`, `MatchTopK`, `Index` и `Registry` проверено под `go test -count=1 -race ./...`.

```bash
go get github.com/DimaKorshikov/rufuzzy@v0.5.7
```

```go
package main

import (
    "fmt"

    "github.com/DimaKorshikov/rufuzzy"
)

func main() {
    // 1. Построение индекса на байтовых аренах (0 указателей для GC)
    catalog := []string{
        "Xiaomi", "Grundfos", "Kärcher", "Nike P-6000",
        "DeWalt DWE560K", "Bort BWS900", "iPhone 14", "iPhone 15",
    }
    idx := rufuzzy.BuildIndex(catalog, rufuzzy.ProductIndexOptions())

    // 2. Поиск Top-K с разбором оценки и SHA-256 отпечатком
    hits := idx.Search("ксяоми", 3)
    fmt.Printf("Top-1: %s (score=%.3f, cross=%.3f, fp=%s)\n",
        hits[0].Text, hits[0].Score, hits[0].Breakdown.CrossScript, idx.Fingerprint()[:12])

    // 3. Сохранение и потоковая загрузка с проверкой SHA-256
    _ = idx.Save("catalog.rfz")
    loaded, _ := rufuzzy.LoadIndex("catalog.rfz")
    fmt.Println("Загружено сущностей:", loaded.Len())

    // 4. Точечная оценка пары: 1–3-буквенные артикулы, модели и единицы
    fmt.Printf("DeWalt DWE-560K vs DeWalt DWE560K: %.3f\n",
        rufuzzy.Score("DeWalt DWE-560K", "DeWalt DWE560K", rufuzzy.ProductMatchOptions()).Score)
    fmt.Printf("iPhone 14 vs iPhone 15: %.3f\n",
        rufuzzy.Score("iPhone 14", "iPhone 15", rufuzzy.ProductMatchOptions()).Score)
}
```

<details>
<summary>Python: установка из PyPI (pip install rufuzzy), C-ABI v1 и ctypes (0 зависимостей)</summary>

Пакет `rufuzzy` использует только стандартную библиотеку Python (`ctypes`) и обращается напрямую к встроенному бинарному модулю `librufuzzy` (`C-ABI v1`, 0 внешних зависимостей). Готовые колёса собраны для Linux (`x86_64`, `aarch64`), macOS (`11+`, Apple Silicon и Intel) и Windows (`win_amd64`) — компилятор Go для установки не нужен.

```bash
# Установка готового колеса из PyPI (Python 3.9+, компилятор Go не требуется)
pip install rufuzzy

# Или локальная сборка из исходников репозитория (требуется Go 1.23+)
pip install .
```

Рецепт для публикации в `conda-forge` (`conda install -c conda-forge rufuzzy`) находится в [packaging/conda-forge/](packaging/conda-forge/).

```python
from rufuzzy import RuFuzzy, RuFuzzyIndex, check_version

check_version(min_version="0.5.7", expected_abi=1, expected_rules=12)

# Попарная оценка и фонетика (профиль 'product' сохраняет единицы и склеивает 1–3-буквенные артикулы)
rf = RuFuzzy(profile="product")
print(rf.score("ксяоми", "Xiaomi").score)             # 1.000
print(rf.score("Bort BWS-900", "Bort BWS900").score)  # 1.000
print(rf.score("Bort BWS-900", "Bort BWS-950").score) # 0.471

# Построение/сохранение байтового индекса .rfz и многопоточный поиск search_batch
with RuFuzzyIndex.build(["Xiaomi", "Grundfos", "Bort BWS900"], profile="product") as idx:
    idx.save("catalog.rfz")
    batch = idx.search_batch(["ксяоми", "Bort BWS-900"], top_k=3)
```

> В многопроцессном коде на Linux используйте `multiprocessing` в режиме `spawn` либо загружайте `rufuzzy` после `fork()`: при попытке вызова после `fork()` в дочернем процессе библиотека сразу поднимет `RuFuzzyForkError`.

</details>

<details>
<summary>WebAssembly: браузер и Node.js (1.16 МБ gzip, 0 JS-зависимостей, бинарный .rfz)</summary>

Модуль `cmd/rufuzzy-wasm` компилируется стандартным компилятором Go (`-trimpath -ldflags="-s -w"`, 0 путей хоста) и подключается через тонкую обёртку `wasm/rufuzzy.js`.

```bash
# Сборка автономного каталога build/wasm/ (rufuzzy.wasm, wasm_exec.js, rufuzzy.js, index.html)
make build-wasm

# Запуск примера в Node.js (v20+, либо v18 с globalThis.crypto)
node examples/10_browser_wasm/demo_node.mjs

# Безопасный локальный запуск в браузере (только 127.0.0.1 и только каталог build/wasm)
python3 -m http.server 8080 --bind 127.0.0.1 --directory build/wasm
```

```js
// В браузере (при раздаче build/wasm) после подключения <script src="./wasm_exec.js"> и <script src="./rufuzzy.js">
const rf = await window.RuFuzzyWasm.load({ wasmUrl: "./rufuzzy.wasm" });
console.log(rf.score("ниндзя", "Ninja", "entity").score);            // 1.0
console.log(rf.score("Bort BWS-900", "Bort BWS900", "product").score); // 1.0

// Можно построить индекс в браузере или загрузить готовый бинарный .rfz (Uint8Array)
const idx = rf.buildIndex(["Xiaomi", "Grundfos", "Bort BWS900"], { profile: "product" });
const rfzBytes = idx.saveBytes();
idx.close();

const loaded = rf.loadIndexBytes(rfzBytes);
console.log(loaded.search("ксяоми", { topK: 3 }));
loaded.close();
await rf.close();
```

Полный запускаемый пример с HTML-демо и Node.js-скриптом: [examples/10_browser_wasm/](examples/10_browser_wasm/).

</details>

<details>
<summary>Многоиндексный Registry в Go: горячее обновление .rfz и отмена по контексту</summary>

```go
reg := rufuzzy.NewRegistry(rufuzzy.DefaultRegistryOptions())
defer reg.Close()

// Первичная регистрация и атомарная замена справочника из .rfz без простоя запросов
meta, err := reg.LoadAndRegister("brands", "/var/lib/rufuzzy/brands.rfz")
if err != nil {
    panic(err)
}

ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
defer cancel()

// Пакетный поиск с контролем лимитов (MaxBatchSize, MaxQueryRunes, MaxTopK) и таймаута
batch, err := reg.SearchBatch(ctx, "brands", []string{"ксяоми", "грюндфос"}, 5, 0, nil)
fmt.Println(meta.Fingerprint[:12], len(batch))
```

Полный запускаемый пример с горячим обновлением и статистикой памяти: [examples/09_registry_hot_reload/main.go](examples/09_registry_hot_reload/main.go).

</details>

<details>
<summary>Потоковый CLI (сборка индекса .rfz и поиск по TSV/CSV/stdin)</summary>

```bash
# Сборка CLI (0 внешних зависимостей)
go install github.com/DimaKorshikov/rufuzzy/cmd/rufuzzy@v0.5.7
# или локально из репозитория: make build-cli

# Быстрые команды для проверки ключей и пар
rufuzzy version
rufuzzy phonetic "ООО «ТехноМир»"
rufuzzy score --json "ксяоми" "Xiaomi"

# Индексация справочника в бинарный файл .rfz и потоковый поиск с сохранением порядка строк
rufuzzy index --in catalog.tsv --out catalog.rfz --col 2 --header
rufuzzy match --index catalog.rfz --in queries.tsv --col 2 --header --top 5 --workers 8 > matches.tsv
```

</details>

---

<a id="архитектура-поиска"></a>

## Как устроен поиск

<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="assets/pipeline-dark.svg" />
    <source media="(prefers-color-scheme: light)" srcset="assets/pipeline-light.svg" />
    <img src="assets/pipeline-light.svg" alt="Двухступенчатая схема rufuzzy: нормализация, отбор кандидатов по триграммам и фонетике и точное ранжирование" width="960" />
  </picture>
</p>

Подробный разбор альтернатив (Go, Rust, C++, Python) и фонетических алгоритмов: [docs/research/2026-11-29-landscape-and-architecture.md](docs/research/2026-11-29-landscape-and-architecture.md).

---

<a id="примеры-и-jupyter-тетрадки"></a>

## Примеры и Jupyter-тетрадки

В папке [examples/](examples/README.md) собраны два набора проверяемых примеров (автоматически выполняются в CI через `tests/test_examples.py` и `tests/test_wasm.py`):

- **10 локальных примеров (`examples/01..10`):** [фонетика RU и EN↔RU](examples/01_phonetic_ru_and_cross_script/main.go), [строковые метрики и веса](examples/02_string_metrics_and_weights/main.go), [нормализация юрсуффиксов и омоглифов](examples/03_entity_normalization_and_legal_suffixes/main.go), [контрастные пары](examples/04_contrastive_pairs_and_thresholds/main.go), [байтовый индекс Top-K и SearchBatch](examples/05_index_top_k_and_breakdown/main.go), [сохранение и загрузка `.rfz` с SHA-256](examples/06_index_save_load/main.go), [потоковый CLI по TSV](examples/07_cli_tsv_matching/pipeline.sh), [Python `ctypes` и `.rfz`](examples/08_python_ctypes_bindings/demo.py), [многоиндексный Go `Registry` с горячим обновлением](examples/09_registry_hot_reload/main.go) и [браузерный и Node.js WebAssembly](examples/10_browser_wasm/).
- **3 интерактивные Jupyter/Colab-тетрадки ([examples/notebooks/](examples/notebooks/README.md)):**
  - [01 · Сравнение rufuzzy и RapidFuzz](examples/notebooks/01_rufuzzy_vs_rapidfuzz.ipynb) ([открыть в Google Colab](https://colab.research.google.com/github/DimaKorshikov/rufuzzy/blob/main/examples/notebooks/01_rufuzzy_vs_rapidfuzz.ipynb));
  - [02 · Байтовый индекс на 200 тыс. строк и потоковый CLI](examples/notebooks/02_index_200k_and_cli.ipynb) ([открыть в Google Colab](https://colab.research.google.com/github/DimaKorshikov/rufuzzy/blob/main/examples/notebooks/02_index_200k_and_cli.ipynb));
  - [03 · Связка морфологии (`rulemma`) и `rufuzzy` в Python](examples/notebooks/03_rulemma_and_rufuzzy.ipynb) ([открыть в Google Colab](https://colab.research.google.com/github/DimaKorshikov/rufuzzy/blob/main/examples/notebooks/03_rulemma_and_rufuzzy.ipynb)).

---

## Когда лучше взять RapidFuzz, pg_trgm, fuse.js или Elasticsearch

- Берите **RapidFuzz**, если нужно быстро сравнить две одноязычные строки или небольшой список без русской фонетики и кросс-языковых брендов.
- Берите **PostgreSQL `pg_trgm`**, если справочник уже хранится в Postgres, нужен SQL-поиск по подстрокам внутри одного алфавита и не требуется EN↔RU фонетика.
- Берите **fuse.js / fuzzysort / MiniSearch**, если нужен простой клиентский автокомплит (`Cmd+K`) по одноязычному списку без русской фонетики и юрсуффиксов.
- Берите **Elasticsearch / OpenSearch** или векторные эмбеддинги, если нужен распределённый полнотекстовый кластер на миллионы документов или поиск смысловых синонимов («диван ↔ софа»).
- Берите **rufuzzy**, если сопоставляете русские и латинские бренды, организации, артикулы и названия моделей, хотите отличать `iPhone 14` от `15` и `Омск` от `Томска` и запускаться в Go, Python (`ctypes`), CLI или браузере через WebAssembly без внешних зависимостей.

<details>
<summary>Структура репозитория</summary>

```text
rufuzzy/
├── version.go         # Version 0.5.7, ABI 1, IndexSchema 1, PhoneticRules 12, GetVersionInfo
├── normalize.go       # NormalizeEntity, омоглифы, диакритика, юрсуффиксы, домены, числа
├── phonetic_ru.go     # Улучшенный RuMetaphone (оглушение, редукция, аффрикаты)
├── phonetic_cross.go  # Проектор CrossScriptKeys (EN<->RU) и 1-к-1 матчинг токенов
├── metrics.go         # Myers u64 Levenshtein, Damerau, WeightedDamerau, JW, 3-gram
├── score.go           # Prepare, Score, MatchTopK, 1–3-буквенные артикулы и суффиксы, защита моделей
├── arena.go           # Плоские байтовые арены и uint32 постинги (0 указателей GC)
├── index.go           # BuildIndex, BuildIndexContext, Search, SearchContext, SearchBatchContext, Fingerprint
├── index_io.go        # Атомарный Save, потоковый LoadIndex и LoadIndexMemory (SHA-256)
├── registry.go        # Потокобезопасный Registry, LoadDir, BuildAndRegisterContext, лимиты памяти
├── capi/              # Стабильный C-ABI v1 (18 символов rufuzzy_*, JSON-конверты, free_str)
├── python/rufuzzy/    # Python-пакет (pip install rufuzzy, 0 deps): RuFuzzy и RuFuzzyIndex (ctypes)
├── packaging/         # Рецепт conda-forge (rattler-build recipe.yaml) и инструкция публикации
├── cmd/rufuzzy/       # Потоковый CLI (version, phonetic, distance, score, index, match)
├── cmd/rufuzzy-wasm/  # Браузерный и Node.js WebAssembly (1.16 МБ gzip, -trimpath)
├── wasm/              # Тонкая JS-обёртка rufuzzy.js (0 зависимостей, браузер + Node.js)
├── cmd/rufuzzy-bench/ # Изолированный Go-раннер для benchmarks/compare_models.py
├── docs/              # Исследование рынка, алгоритмов и архитектуры
├── examples/          # 10 проверяемых примеров (Go/Python/CLI/WASM) и 3 Colab-тетрадки
├── benchmarks/        # compare_models.py, bench_pg_trgm.py, bench_wasm.py, go_competitors/, render_charts.py
├── assets/            # Акварельная обложка cover.jpg и Light/Dark SVG-графики
├── tests/             # tests/golden/golden_pairs.tsv (535 пар, 6 срезов) и автотесты Python/WASM
└── tools/             # release_check.py (версии, синхронность README, SVG, WASM, гигиена)
```

</details>

<details>
<summary>Воспроизведение тестов, бенчмарков и графиков</summary>

```bash
# Проверка версий, Go (-race), C-ABI, Python, WASM, эталонного набора, примеров и тетрадок
make release-check

# Воспроизведение сравнения с конкурентами (Wikidata CC0 + Geo Reviews MIT + Go + WASM)
python3 -m venv .venv-bench
.venv-bench/bin/pip install -r benchmarks/requirements.txt
make fetch-bench-data
make bench
make bench-go
make build-wasm && python3 benchmarks/bench_wasm.py
# Опционально (требуется локальный Docker): .venv-bench/bin/python benchmarks/bench_pg_trgm.py
make charts
```

</details>

---

## Авторы и лицензия

Авторы: **Коршиков Дмитрий и Gemini**. Часть открытой экосистемы [rulemma.ru](https://rulemma.ru/).

Код распространяется под лицензией MIT — см. [LICENSE](LICENSE). Открытые эталоны для воспроизводимых бенчмарков загружаются отдельно (`benchmarks/fetch_open_datasets.py`) либо распаковываются из CC0-архива релиза с соблюдением лицензий источников (`Wikidata CC0-1.0`, `Yandex Geo Reviews 2023 MIT`).
