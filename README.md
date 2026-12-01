<div align="center">

<a href="https://rulemma.ru/">
  <img src="assets/cover.jpg" alt="rufuzzy — движок русской и кросс-языковой фонетики и нечёткого поиска" width="900" />
</a>

<h1>rufuzzy</h1>

<p>Движок русской и кросс-языковой (EN↔RU) фонетики и индексного нечёткого поиска сущностей<br />
Go (stdlib, 0 зависимостей) · байтовый индекс `.rfz` и реестр `Registry` · C-ABI v1 · Python (`ctypes`) · CLI</p>

<p>
  <a href="https://github.com/DimaKorshikov/rufuzzy/actions/workflows/ci.yml"><img src="https://img.shields.io/github/actions/workflow/status/DimaKorshikov/rufuzzy/ci.yml?style=flat-square&label=CI" alt="CI" /></a>
  <a href="https://rulemma.ru/"><img src="https://img.shields.io/badge/website-rulemma.ru-C46542?style=flat-square" alt="Website rulemma.ru" /></a>
  <a href="https://github.com/DimaKorshikov/rufuzzy/releases/tag/v0.3.0"><img src="https://img.shields.io/badge/release-v0.3.0-4E7B99?style=flat-square" alt="Release v0.3.0" /></a>
  <a href="https://go.dev/"><img src="https://img.shields.io/badge/Go-1.23%2B-4E7B99?style=flat-square" alt="Go 1.23+" /></a>
  <a href="https://www.python.org/"><img src="https://img.shields.io/badge/Python-3.9%2B-4F7D63?style=flat-square" alt="Python 3.9+" /></a>
  <a href="LICENSE"><img src="https://img.shields.io/badge/License-MIT-2E3538?style=flat-square" alt="License MIT" /></a>
</p>

<p>
  <a href="https://rulemma.ru/">Сайт</a> ·
  <a href="#сравнение-качества-поиска">Бенчмарк</a> ·
  <a href="#быстрый-старт">Быстрый старт (Go, Python, CLI)</a> ·
  <a href="#архитектура-поиска">Архитектура</a> ·
  <a href="#примеры-и-jupyter-тетрадки">Примеры и тетрадки</a> ·
  <a href="ROADMAP.md">Дорожная карта</a> ·
  <a href="CHANGELOG.md">Changelog</a>
</p>

<p><sub>v0.3.0 · 90.7% RU→EN R@5 в индексе (91.6% в полном переборе) на Wikidata · 200k в Go за 1.09 мс (3 915 запр/с в пакете) и в Python ctypes за 1.51 мс (2 822 запр/с в пакете) · 0 зависимостей</sub></p>

</div>

---

## Зачем появилась эта библиотека

Обычные строковые метрики (`RapidFuzz`, Левенштейн, триграммы) сравнивают символы, а не звучание. Когда в справочнике записано «Grundfos» или «Xiaomi», а пользователь вводит «грюндфос» или «ксяоми», совпадение по символам равно нулю. Транслитерация вместе с RapidFuzz частично помогает, но нередко ошибочно склеивает разные модели (`iPhone 14` и `iPhone 15`, `iPhone SE` и `iPhone`), похожие короткие слова (`Омск` и `Томск`, `Bosch` и `Boss`) и создаёт лишние совпадения на юридических формах компаний.

| Задача | RapidFuzz (и AnyAscii) | rufuzzy 0.3.0 |
|---|---|---|
| Бренды EN↔RU | 0.7% без транслита; 87.6% с AnyAscii | 91.6% полный перебор / 90.7% индекс (Wikidata R@5) |
| Русская фонетика | Штрафует безударные гласные и оглушение | `пачипник ↔ подшипник`, `збербанк ↔ сбербанк` (0.978) |
| Организации и ОПФ | Лишний шум от ООО, АО, ГК, GmbH, Ltd | `ООО «ТехноМир» ↔ Техномир ГК` (1.000), `5kg == 5 kg ≠ 5` |
| Компактные артикулы | Дефис и пробел ломают совпадение кода | `P-6000 == P 6000 == P6000` (1.000), но `P-6000 ≠ P-7000` (0.289) |
| Смешанные омоглифы | Кириллическая `с`/`а` ломает латинский бренд | Ремонт омоглифов с защитой индексов ГОСТ (`IIа`, `Iб`) |
| Многословные компании | Однословный город выбивает название из Top-5 | 1-к-1 сопоставление токенов: 78.6% на предприятиях |
| Модели и аксессуары | 35–67% ложных склеек (`iPhone 14 == 15`) | `iPhone 14 ≠ 15` (0.469), `чехол для Samsung ≠ Samsung` (0.451) |
| Короткие корни | Склеивает `Омск ↔ Томск` и `Дайсон ↔ Tyson` | Защита в обоих алфавитах: `Омск ≠ Томск`, `Дайсон ≠ Tyson` |
| Поиск по 200 тыс. записей | 9.25–462.1 мс (пакет 23 запр/с, пик 322.7 МБ) | Go: 1.09 мс, пик 73.9 МБ (пакет: 3 915 запр/с, 90.8 МБ) · Python: 1.51 мс (пакет: 2 822 запр/с) |

В версии `0.3.0` доступны:
- **Go-ядро и многоиндексный `Registry`:** полный перебор (`MatchTopK`), байтовый индекс (`BuildIndex`, `Search`, `SearchContext`, `SearchBatchContext`), бинарный формат `.rfz` (`Save`, `LoadIndex`, `LoadIndexMemory`, детерминированный SHA-256 `Fingerprint()`) и потокобезопасный реестр `Registry` с обновлением индексов на лету и лимитами ресурсов;
- **Стабильный `C-ABI v1` (`capi/`) и Python-пакет (`python/rufuzzy/`, 0 pip-зависимостей):** локальный потокобезопасный клиент `RuFuzzy` / `RuFuzzyIndex` поверх `ctypes` с проверкой версий и защитой `os.fork()`;
- **Профили нормализации и потоковый CLI (`cmd/rufuzzy`):** отдельные профили для организаций (`DefaultMatchOptions`) и товарных каталогов (`ProductMatchOptions`, `PhoneticRulesVersion = 3`).

Браузерный WebAssembly (`cmd/rufuzzy-wasm`) запланирован на v0.4.0, а публикация готовых сборок в PyPI и `conda-forge` — на v0.5.0. Если ваша обработка уже использует морфологию [rulemma](https://github.com/DimaKorshikov/rulemma), передавайте в `rufuzzy` остаток, который не сопоставился точными леммами.

---

<a id="сравнение-качества-поиска"></a>

## Сравнение качества поиска

Сравнение `rufuzzy 0.3.0` (Go и Python `ctypes`) с 12 вариантами решений на Python, настоящим `PostgreSQL 17.10 pg_trgm` и 3 Go-библиотеками проведено воспроизводимыми скриптами [benchmarks/compare_models.py](benchmarks/compare_models.py), [benchmarks/bench_pg_trgm.py](benchmarks/bench_pg_trgm.py) и [benchmarks/go_competitors/](benchmarks/go_competitors/). Каждый инструмент запускался в отдельном изолированном подпроцессе (`--worker`) на Linux x86_64 (32 потока, Go 1.23, Python 3.12.3) на трёх открытых наборах:

- [tests/golden/golden_pairs.tsv](tests/golden/golden_pairs.tsv) — 325 пар по 5 срезам (50 опечаток RU, 50 фонетика RU, 120 EN↔RU брендов, 40 организаций с юрсуффиксами, 65 трудных отрицательных пар);
- **Wikidata Aliases (CC0)** — 3 591 сущность, строгое разбиение `dev` (1 843 Q-ID для настройки общих правил) / `test` (1 748 Q-ID, 0 пересечений Q-ID, контрольный прогон), 681 русский алиас и 400 трудных отрицательных пар (зафиксированный CC0-архив публикуется в GitHub Release Assets для точного совпадения SHA-256);
- **Yandex Geo Reviews 2023 (MIT)** — 200 000 строк справочника (143 417 названий и 56 583 сочетания названия с местом) для замеров масштабирования Top-5 на 10k, 50k и 200k на едином фиксированном пуле из 100 запросов с проверкой попадания нужного названия в Top-5 (`Top-5 hit`).

<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="assets/benchmark-dark.svg" />
    <source media="(prefers-color-scheme: light)" srcset="assets/benchmark-light.svg" />
    <img src="assets/benchmark-light.svg" alt="Сравнение методов поиска по названиям: Golden R@5, Wikidata CC0 RU→EN, Golden FPR и 200k организаций" width="960" />
  </picture>
</p>

| Метод | RU→EN, Wikidata R@5 | Бренды, golden R@5 | FPR на 400 трудных парах Wikidata |
|---|---:|---:|---:|
| rufuzzy 0.3.0 (Index) | 90.7% | 97.5% | 4.0% |
| rufuzzy 0.3.0 (MatchTopK) | 91.6% | 100.0% | 4.0% |
| AnyAscii + RapidFuzz ratio | 87.6% | 99.2% | 27.8% |
| RapidFuzz ratio | 1.5% | 0.0% | 24.5% |
| RapidFuzz WRatio | 0.7% | 0.0% | 28.0% |

На контрольном наборе из 260 положительных и 65 отрицательных пар в полном переборе `MatchTopK` общий Recall@5 составил 100.0% (MRR@10 0.983, ROC-AUC 0.999), в байтовом индексе `Index.Search` — 98.8%, против 99.6% у AnyAscii + RapidFuzz ratio и 53.8% у RapidFuzz WRatio. Доля ложных совпадений при пороге 0.80 составила 0.0% у rufuzzy против 35.4% и 40.0% у конкурентов.

### Скорость и память на 200 000 организаций (Yandex Geo Reviews MIT)

| Инструмент | Запр. | Индексация / загрузка | p50 (1 запр.) | p99 (1 запр.) | Скорость | Top-5 hit | База / пик RSS |
|---|---:|---:|---:|---:|---:|---:|---:|
| rufuzzy 0.3.0 Index (Go, 1 поток) | 100 | 2 818 / 88 мс | 1.09 мс | 8.49 мс | 611.3 запр/с | 98% | 50.4 / 73.9 МБ |
| rufuzzy 0.3.0 Index batch (Go, 32 ядра) | 100 | 2 811 / 97 мс | — | — | 3 914.7 запр/с | 98% | 50.3 / 90.8 МБ |
| rufuzzy 0.3.0 Python ctypes (1 поток) | 100 | 2 846 / 89 мс | 1.51 мс | 8.93 мс | 485.0 запр/с | 98% | 77.6 / 102.5 МБ |
| rufuzzy 0.3.0 Python batch (32 ядра) | 100 | 2 802 / 93 мс | — | — | 2 822.1 запр/с | 98% | 77.5 / 119.2 МБ |
| PostgreSQL 17.10 pg_trgm (GIN %) | 100 | 1 663 мс / БД | 8.98 мс | 140.69 мс | 53.4 запр/с | 97% | 13.6 МБ индекс |
| PostgreSQL 17.10 pg_trgm (GiST KNN) | 100 | 4 779 мс / БД | 54.46 мс | 193.03 мс | 13.1 запр/с | 98% | 23.6 МБ индекс |
| AnyAscii + RapidFuzz ratio | 40 | 428 мс / — | 9.25 мс | 13.75 мс | 104.2 запр/с | 98% | 68.6 / 81.1 МБ |
| RapidFuzz WRatio (1 поток) | 40 | 28 мс / — | 462.08 мс | 1 536.31 мс | 1.8 запр/с | 90% | 73.2 / 86.6 МБ |
| RapidFuzz WRatio cdist (32 ядра) | 100 | 30 мс / — | — | — | 23.0 запр/с | 91% | 73.3 / 322.7 МБ |
| agnivade/levenshtein (Go, O(N)) | 30 | — | 123.54 мс | 510.29 мс | 6.1 запр/с | 100% | — |
| RuMetaphone (2002, Python) | 100 | 1 624 мс / — | 0.41 мс | 1.89 мс | 1 907.4 запр/с | 61% | 114.5 / 114.8 МБ |

В сравнении с полным перебором `MatchTopK` байтовый индекс `Index.Search` на контрольном `Wikidata test` (`1 748` запросов `RU→EN`) удерживает 90.7% Recall@5 против 91.6% (−0.9 п.п., при росте R@1 до 84.6%), на `EN→RU` — 90.3%, на русских алиасах `RU→RU` — 65.5% против 63.9% (+1.6 п.п.), а на 260 парах `tests/golden/` — 98.8% против 100.0% (−1.2 п.п.).

<details>
<summary>Примеры оценок: положительные пары и артикулы против трудных ловушек (порог 0.80)</summary>

<br />

| Пара | Тип проверки | Оценка rufuzzy | Порог 0.80 |
|---|---|---:|---|
| сяоми ↔ Xiaomi | EN↔RU бренд | 1.000 | совпадение |
| грюндфос ↔ Grundfos | EN↔RU умлаут и оглушение | 1.000 | совпадение |
| ООО «ТехноМир» ↔ Техномир ГК | Очистка юрсуффиксов (`entity`) | 1.000 | совпадение |
| P-6000 ↔ P6000 / BM-2300W ↔ BM2300W | Компактный артикул (`product`) | 1.000 | совпадение |
| збербанк ↔ сбербанк | Русская фонетика | 0.978 | совпадение |
| омск vs томск | Короткий топоним | 0.556 | разные сущности |
| iPhone SE vs iPhone | Модификатор модели | 0.552 | разные сущности |
| Bosch vs Boss | Короткий бренд | 0.504 | разные сущности |
| iPhone 14 vs iPhone 15 | Номер модели | 0.469 | разные сущности |
| чехол для Samsung vs Samsung | Аксессуар vs основной товар | 0.451 | разные сущности |
| P-6000 vs P-7000 | Разный номер артикула | 0.289 | разные сущности |

Полный запускаемый пример: [examples/04_contrastive_pairs_and_thresholds/main.go](examples/04_contrastive_pairs_and_thresholds/main.go) и [examples/08_python_ctypes_bindings/demo.py](examples/08_python_ctypes_bindings/demo.py).

</details>

### Открытые оговорки по методике замера

1. **Состав выборки Wikidata.** В контрольном срезе 1 176 из 1 748 запросов относятся к городам. rufuzzy опережает AnyAscii + RapidFuzz ratio на всех шести срезах сущностей: на 85 брендах — 92.9% против 85.9%, на 151 торговой марке — 89.4% против 85.4%, на 206 предприятиях — 78.6% против 75.2%, на 103 записях бизнеса — 76.7% против 63.1%, на 27 автопроизводителях — 66.7% против 59.3% и на 1 176 городах — 95.9% против 92.9%. Справочник содержит 1 735 уникальных английских названий; проверяется попадание названия в пятёрку, поэтому у 26 одноимённых сущностей (1.5%, 13 коллизионных названий) идентификатор Q-ID может различаться.
2. **Настройка порога объединения записей.** 400 отрицательных пар Wikidata специально отобраны по высокому строковому сходству внутри одного алфавита. Из них 16 пар (4.0%) прошли порог 0.80 у rufuzzy (против 27.8% у AnyAscii + RapidFuzz ratio). Чтобы автоматически объединять записи, порог стоит настроить на размеченных парах своего каталога. Авторский набор `tests/golden/` служит регрессионным тестом правил.
3. **Условия замера памяти и масштабирования.** Для `rufuzzy` (и в Go, и в Python `ctypes`) задержка и RSS измерены в чистом процессе после загрузки сохранённого бинарного индекса `.rfz` (`48.0 МБ`, `LoadIndex` за 88–89 мс с двойной проверкой SHA-256 и границ секций; сборка индекса из текста `BuildIndex` занимает ~2.8 с и временно использует больше памяти на сортировку постингов — см. `build_peak_rss_mb` в JSON). Все инструменты на 200 тыс. организаций получают один и тот же фиксированный пул запросов; для медленных методов с линейным перебором берётся его детерминированный префикс (100 запросов у `rufuzzy`, `RapidFuzz cdist`, `PostgreSQL`, `RuMetaphone`, 3-грамм и `TF-IDF`; 40 у одиночных `RapidFuzz` и `AnyAscii`; 30 у `agnivade/levenshtein`; 10 у `jellyfish`; 3 у `thefuzz`; 2 у `difflib` — точное число показано в столбце «Запр.» и поле `n_queries`). Скорость (`запр/с`) в таблицах вычислена из общего времени серии запросов (для PostgreSQL — по сумме серверных времён отдельных запросов внутри БД), а `Base RSS` и `Peak RSS` снимаются из одного источника (`/proc/self/status`).

Полные таблицы по всем конфигурациям, `10k / 50k / 200k`, Go-библиотекам, `PostgreSQL 17 pg_trgm` и SHA-256 входных файлов собраны в [benchmarks/RESULTS.md](benchmarks/RESULTS.md) и [benchmarks/results.json](benchmarks/results.json).

---

<a id="быстрый-старт"></a>

## Быстрый старт (Go, Python и CLI)

Модуль Go не имеет внешних зависимостей; конкурентное чтение `Prepared`, `MatchTopK`, `Index` и `Registry` проверено под `go test -count=1 -race ./...`.

```bash
go get github.com/DimaKorshikov/rufuzzy@v0.3.0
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
        "Блендер BM-2300W", "iPhone 14", "iPhone 15",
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

    // 4. Точечная оценка пары: артикулы, модели и единицы
    fmt.Printf("BM-2300W vs BM2300W: %.3f\n",
        rufuzzy.Score("BM-2300W", "BM2300W", rufuzzy.ProductMatchOptions()).Score)
    fmt.Printf("iPhone 14 vs iPhone 15: %.3f\n",
        rufuzzy.Score("iPhone 14", "iPhone 15", rufuzzy.ProductMatchOptions()).Score)
}
```

<details>
<summary>Python: локальный нативный пакет через C-ABI v1 и ctypes (0 pip-зависимостей)</summary>

Пакет `python/rufuzzy/` использует только стандартную библиотеку Python (`ctypes`) и подключается напрямую к собранной разделяемой библиотеке `librufuzzy` (`C-ABI v1`, 0 внешних зависимостей).

```bash
# Локальная сборка и установка пакета из репозитория (публикация в PyPI запланирована на v0.5.0)
pip install .
```

```python
from rufuzzy import RuFuzzy, RuFuzzyIndex, check_version

check_version(min_version="0.3.0", expected_abi=1, expected_rules=3)

# Попарная оценка и фонетика (профиль 'product' сохраняет единицы и склеивает артикулы)
rf = RuFuzzy(profile="product")
print(rf.score("ксяоми", "Xiaomi").score)   # 1.000
print(rf.score("P-6000", "P6000").score)    # 1.000
print(rf.score("P-6000", "P-7000").score)   # 0.289

# Построение/сохранение байтового индекса .rfz и многопоточный поиск search_batch
with RuFuzzyIndex.build(["Xiaomi", "Grundfos", "Nike P-6000"], profile="product") as idx:
    idx.save("catalog.rfz")
    batch = idx.search_batch(["ксяоми", "Nike P6000"], top_k=3)
```

> В многопроцессном коде на Linux используйте `multiprocessing` в режиме `spawn` либо загружайте `rufuzzy` после `fork()`: при попытке вызова после `fork()` в дочернем процессе библиотека сразу поднимет `RuFuzzyForkError`.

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
go install github.com/DimaKorshikov/rufuzzy/cmd/rufuzzy@v0.3.0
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

В папке [examples/](examples/README.md) собраны два набора проверяемых примеров (автоматически выполняются в CI через `tests/test_examples.py`):

- **9 локальных примеров (`examples/01..09`):** [фонетика RU и EN↔RU](examples/01_phonetic_ru_and_cross_script/main.go), [строковые метрики и веса](examples/02_string_metrics_and_weights/main.go), [нормализация юрсуффиксов и омоглифов](examples/03_entity_normalization_and_legal_suffixes/main.go), [контрастные пары](examples/04_contrastive_pairs_and_thresholds/main.go), [байтовый индекс Top-K и SearchBatch](examples/05_index_top_k_and_breakdown/main.go), [сохранение и загрузка `.rfz` с SHA-256](examples/06_index_save_load/main.go), [потоковый CLI по TSV](examples/07_cli_tsv_matching/pipeline.sh), [Python `ctypes` и `.rfz`](examples/08_python_ctypes_bindings/demo.py) и [многоиндексный Go `Registry` с горячим обновлением](examples/09_registry_hot_reload/main.go).
- **2 интерактивные Jupyter/Colab-тетрадки ([examples/notebooks/](examples/notebooks/README.md)):**
  - [01 · Сравнение rufuzzy и RapidFuzz](examples/notebooks/01_rufuzzy_vs_rapidfuzz.ipynb) ([открыть в Google Colab](https://colab.research.google.com/github/DimaKorshikov/rufuzzy/blob/main/examples/notebooks/01_rufuzzy_vs_rapidfuzz.ipynb));
  - [02 · Байтовый индекс на 200 тыс. строк и потоковый CLI](examples/notebooks/02_index_200k_and_cli.ipynb) ([открыть в Google Colab](https://colab.research.google.com/github/DimaKorshikov/rufuzzy/blob/main/examples/notebooks/02_index_200k_and_cli.ipynb)).

---

## Когда лучше взять RapidFuzz, pg_trgm, fuse.js или Elasticsearch

- Берите **RapidFuzz**, если нужно быстро сравнить две одноязычные строки или небольшой список без русской фонетики и кросс-языковых брендов.
- Берите **PostgreSQL `pg_trgm`**, если справочник уже хранится в Postgres, нужен SQL-поиск по подстрокам внутри одного алфавита и не требуется EN↔RU фонетика.
- Берите **fuse.js / fuzzysort / MiniSearch**, если нужен простой клиентский автокомплит (`Cmd+K`) по одноязычному списку без русской фонетики и юрсуффиксов.
- Берите **Elasticsearch / OpenSearch** или векторные эмбеддинги, если нужен распределённый полнотекстовый кластер на миллионы документов или поиск смысловых синонимов («диван ↔ софа»).
- Берите **rufuzzy**, если сопоставляете русские и латинские бренды, организации, артикулы и названия моделей, хотите отличать `iPhone 14` от `15` и `Омск` от `Томска` и запускаться в Go, Python (`ctypes`) либо CLI без внешних зависимостей.

<details>
<summary>Структура репозитория</summary>

```text
rufuzzy/
├── version.go         # Version 0.3.0, ABI 1, IndexSchema 1, PhoneticRules 3, GetVersionInfo
├── normalize.go       # NormalizeEntity, омоглифы, диакритика, юрсуффиксы, числа
├── phonetic_ru.go     # Улучшенный RuMetaphone (оглушение, редукция, аффрикаты)
├── phonetic_cross.go  # Проектор CrossScriptKeys (EN<->RU) и 1-к-1 матчинг токенов
├── metrics.go         # Myers u64 Levenshtein, Damerau, WeightedDamerau, JW, 3-gram
├── score.go           # Prepare, Score, MatchTopK, артикулы, защита моделей, единиц и корней
├── arena.go           # Плоские байтовые арены и uint32 постинги (0 указателей GC)
├── index.go           # BuildIndex, Search, SearchContext, SearchBatchContext, Fingerprint
├── index_io.go        # Атомарный Save, потоковый LoadIndex и LoadIndexMemory (SHA-256)
├── registry.go        # Потокобезопасный Registry, горячее обновление .rfz и лимиты памяти
├── capi/              # Стабильный C-ABI v1 (18 символов rufuzzy_*, JSON-конверты, free_str)
├── python/rufuzzy/    # Python-пакет (0 pip-зависимостей): RuFuzzy и RuFuzzyIndex (ctypes)
├── cmd/rufuzzy/       # Потоковый CLI (version, phonetic, distance, score, index, match)
├── cmd/rufuzzy-bench/ # Изолированный Go-раннер для benchmarks/compare_models.py
├── docs/              # Исследование рынка, алгоритмов и архитектуры
├── examples/          # 9 проверяемых примеров (Go/Python/CLI) и 2 Colab-тетрадки
├── benchmarks/        # compare_models.py, bench_pg_trgm.py, go_competitors/, render_charts.py
├── assets/            # Акварельная обложка cover.jpg и Light/Dark SVG-графики
├── tests/             # tests/golden/golden_pairs.tsv (325 пар) и Python/C-ABI автотесты
└── tools/             # release_check.py (версии, синхронность README, SVG, гигиена)
```

</details>

<details>
<summary>Воспроизведение тестов, бенчмарков и графиков</summary>

```bash
# Проверка версий, Go (-race), C-ABI, Python-тестов, эталонного набора, примеров и тетрадок
make release-check

# Воспроизведение сравнения с конкурентами (Wikidata CC0 + Geo Reviews MIT)
python3 -m venv .venv-bench
.venv-bench/bin/pip install -r benchmarks/requirements.txt
make fetch-bench-data
make bench
make charts
```

</details>

---

## Авторы и лицензия

Авторы: **Коршиков Дмитрий и Gemini**. Часть открытой экосистемы [rulemma.ru](https://rulemma.ru/).

Код распространяется под лицензией MIT — см. [LICENSE](LICENSE). Открытые эталоны для воспроизводимых бенчмарков загружаются отдельно (`benchmarks/fetch_open_datasets.py`) либо распаковываются из CC0-архива релиза с соблюдением лицензий источников (`Wikidata CC0-1.0`, `Yandex Geo Reviews 2023 MIT`).
