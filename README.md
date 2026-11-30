<div align="center">

<a href="https://rulemma.ru/">
  <img src="assets/cover.jpg" alt="rufuzzy — движок русской и кросс-языковой фонетики и нечёткого поиска" width="900" />
</a>

<h1>rufuzzy</h1>

<p>Движок русской и кросс-языковой (EN↔RU) фонетики и нечёткого поиска сущностей<br />
Go (stdlib, 0 зависимостей) · C-ABI, Python, CLI и WebAssembly в дорожной карте</p>

<p>
  <a href="https://github.com/DimaKorshikov/rufuzzy/actions/workflows/ci.yml"><img src="https://img.shields.io/github/actions/workflow/status/DimaKorshikov/rufuzzy/ci.yml?style=flat-square&label=CI" alt="CI" /></a>
  <a href="https://rulemma.ru/"><img src="https://img.shields.io/badge/website-rulemma.ru-C46542?style=flat-square" alt="Website rulemma.ru" /></a>
  <a href="https://github.com/DimaKorshikov/rufuzzy/releases/tag/v0.1.1"><img src="https://img.shields.io/badge/release-v0.1.1-4E7B99?style=flat-square" alt="Release v0.1.1" /></a>
  <a href="https://go.dev/"><img src="https://img.shields.io/badge/Go-1.23%2B-4E7B99?style=flat-square" alt="Go 1.23+" /></a>
  <a href="LICENSE"><img src="https://img.shields.io/badge/License-MIT-2E3538?style=flat-square" alt="License MIT" /></a>
</p>

<p>
  <a href="https://rulemma.ru/">Сайт</a> ·
  <a href="#сравнение-качества-поиска">Бенчмарк</a> ·
  <a href="#быстрый-старт-go">Быстрый старт</a> ·
  <a href="#архитектура-поиска">Архитектура</a> ·
  <a href="#примеры-и-jupyter-тетрадки">Примеры и тетрадки</a> ·
  <a href="ROADMAP.md">Дорожная карта</a> ·
  <a href="CHANGELOG.md">Changelog</a>
</p>

<p><sub>v0.1.1 · 91.6% RU→EN Recall@5 на Wikidata (против 87.6% у AnyAscii + RapidFuzz) · 4.0% FPR на трудных парах (в 7× ниже) · 0 зависимостей</sub></p>

</div>

---

## Зачем появилась эта библиотека

Обычные строковые метрики (`RapidFuzz`, Левенштейн, триграммы) сравнивают символы, а не звучание. Когда в справочнике записано «Grundfos» или «Xiaomi», а пользователь вводит «грюндфос» или «ксяоми», совпадение по символам равно нулю. Транслитерация вместе с RapidFuzz частично помогает, но нередко ошибочно склеивает разные модели (`iPhone 14` и `iPhone 15`, `iPhone SE` и `iPhone`), похожие короткие слова (`Омск` и `Томск`, `Bosch` и `Boss`) и создаёт лишние совпадения на юридических формах компаний.

| Задача | RapidFuzz (и AnyAscii) | rufuzzy 0.1.1 |
|---|---|---|
| Бренды EN↔RU | 0.7% без транслита; 87.6% с AnyAscii | 91.6% RU→EN R@5 на Wikidata без закрытых словарей |
| Русская фонетика | Штрафует безударные гласные и оглушение | `пачипник ↔ подшипник`, `збербанк ↔ сбербанк` (0.978) |
| Организации и ОПФ | Лишний шум от ООО, АО, ГК, GmbH, Ltd | `ООО «ТехноМир» ↔ Техномир ГК` (1.000), `5 kg ≠ 5` |
| Смешанные омоглифы | Кириллическая `с`/`а` ломает латинский бренд | Ремонт омоглифов с защитой индексов ГОСТ (`IIа`, `Iб`) |
| Многословные компании | Однословный город выбивает название из Top-5 | 1-к-1 сопоставление токенов: 78.6% на предприятиях |
| Модели и размеры | 35–67% ложных склеек (`iPhone 14 == 15`) | `iPhone 14 ≠ 15` (0.469), `iPhone SE ≠ iPhone` (0.552) |
| Короткие корни | Склеивает `Омск ↔ Томск` и `Дайсон ↔ Tyson` | Защита в обоих алфавитах: `Омск ≠ Томск`, `Дайсон ≠ Tyson` |

В версии `0.1.1` доступен Go-пакет с линейным поиском `MatchTopK` и отдельными профилями для организаций (`DefaultMatchOptions`) и товаров (`ProductMatchOptions`). Инвертированный индекс на байтовых аренах и потоковый CLI запланированы на v0.2.0, C-ABI, Python `ctypes` wheels и WebAssembly — на v0.3.0. Если ваш конвейер уже использует морфологию [rulemma](https://github.com/DimaKorshikov/rulemma), передавайте в `rufuzzy` остаток, который не сопоставился точными леммами.

---

<a id="сравнение-качества-поиска"></a>

## Сравнение качества поиска

Сравнение `rufuzzy 0.1.1` (Go stdlib) с 12 вариантами конкурентов проведено воспроизводимым скриптом [benchmarks/compare_models.py](benchmarks/compare_models.py). Каждый инструмент запускался в отдельном изолированном подпроцессе (`--worker`) на Linux x86_64 (32 потока, Go 1.23, Python 3.12.3) на трёх открытых наборах:

- [tests/golden/golden_pairs.tsv](tests/golden/golden_pairs.tsv) — 325 пар по 5 срезам (50 опечаток RU, 50 фонетика RU, 120 EN↔RU брендов, 40 организаций с юрсуффиксами, 65 трудных отрицательных пар);
- **Wikidata Aliases (CC0)** — 3 591 сущность, строгое разбиение `dev` (1 843 Q-ID для настройки общих правил) / `test` (1 748 Q-ID, 0 пересечений Q-ID, контрольный прогон), 681 русский алиас и 400 трудных отрицательных пар (зафиксированный CC0-архив публикуется в GitHub Release Assets для точного совпадения SHA-256);
- **Yandex Geo Reviews 2023 (MIT)** — 200 000 строк справочника (143 417 названий и 56 583 сочетания названия с местом) для замеров масштабирования Top-5 на 10k, 50k и 200k.

<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="assets/benchmark-dark.svg" />
    <source media="(prefers-color-scheme: light)" srcset="assets/benchmark-light.svg" />
    <img src="assets/benchmark-light.svg" alt="Сравнение методов поиска по названиям: Golden R@5, Wikidata CC0 RU→EN, Golden FPR и 200k организаций" width="960" />
  </picture>
</p>

| Метод | RU→EN, Wikidata R@5 | Бренды, golden R@5 | FPR на 400 трудных парах Wikidata |
|---|---:|---:|---:|
| rufuzzy 0.1.1 | 91.6% | 100.0% | 4.0% |
| AnyAscii + RapidFuzz ratio | 87.6% | 99.2% | 27.8% |
| RapidFuzz ratio | 1.5% | 0.0% | 24.5% |
| RapidFuzz WRatio | 0.7% | 0.0% | 28.0% |

На регрессионном наборе из 260 положительных и 65 отрицательных пар общий Recall@5 составил 100.0% у rufuzzy (MRR@10 0.983, ROC-AUC 0.999) против 99.6% у AnyAscii + RapidFuzz ratio и 53.8% у RapidFuzz WRatio. Доля ложных совпадений при пороге 0.80 составила 0.0% у rufuzzy против 35.4% и 40.0% у конкурентов.

<details>
<summary>Примеры оценок: положительные пары против трудных ловушек (порог 0.80)</summary>

<br />

| Пара | Тип проверки | Оценка rufuzzy | Порог 0.80 |
|---|---|---:|---|
| сяоми ↔ Xiaomi | EN↔RU бренд | 1.000 | совпадение |
| грюндфос ↔ Grundfos | EN↔RU умлаут и оглушение | 1.000 | совпадение |
| ООО «ТехноМир» ↔ Техномир ГК | Очистка юрсуффиксов | 1.000 | совпадение |
| збербанк ↔ сбербанк | Русская фонетика | 0.978 | совпадение |
| омск vs томск | Короткий топоним | 0.556 | разные сущности |
| iPhone SE vs iPhone | Модификатор модели | 0.552 | разные сущности |
| Bosch vs Boss | Короткий бренд | 0.504 | разные сущности |
| iPhone 14 vs iPhone 15 | Номер модели | 0.469 | разные сущности |
| 205/55 R16 vs 205/65 R16 | Размер шины | 0.467 | разные сущности |
| чехол для Samsung vs смартфон Samsung | Аксессуар vs основной товар | 0.319 | разные сущности |

Полный запускаемый пример: [examples/04_contrastive_pairs_and_thresholds/main.go](examples/04_contrastive_pairs_and_thresholds/main.go).

</details>

### Открытые оговорки по методике замера

1. **Состав выборки Wikidata.** В контрольном срезе 1 176 из 1 748 запросов относятся к городам. rufuzzy опережает AnyAscii + RapidFuzz ratio на всех шести срезах сущностей: на 85 брендах — 92.9% против 85.9%, на 151 торговой марке — 89.4% против 85.4%, на 206 предприятиях — 78.6% против 75.2%, на 103 записях бизнеса — 76.7% против 63.1%, на 27 автопроизводителях — 66.7% против 59.3% и на 1 176 городах — 95.9% против 92.9%. Справочник содержит 1 735 уникальных английских названий; проверяется попадание названия в пятёрку, поэтому у 26 одноимённых сущностей (1.5%, 13 коллизионных названий) идентификатор Q-ID может различаться.
2. **Настройка порога объединения записей.** 400 отрицательных пар Wikidata специально отобраны по высокому строковому сходству внутри одного алфавита. Из них 16 пар (4.0%) прошли порог 0.80 у rufuzzy (против 27.8% у AnyAscii + RapidFuzz ratio). Чтобы автоматически объединять записи, порог стоит настроить на размеченных парах своего каталога. Авторский набор `tests/golden/` служит регрессионным тестом правил.
3. **Масштабирование измеряется отдельно.** На 200 тыс. организаций медианная задержка одиночного запроса RapidFuzz WRatio составила 592.13 мс, а пакетного вызова `cdist` на 32 потоках — в среднем 50.08 мс на запрос (пик RSS 313.9 МБ). Вариант с триграммами в таблице реализован на Python. Замеры собственного индекса `rufuzzy` и сравнение с нативным PostgreSQL `pg_trgm` появятся в v0.2.0.

Полные таблицы по всем 12 конфигурациям, размеры выборок и SHA-256 входных файлов собраны в [benchmarks/RESULTS.md](benchmarks/RESULTS.md) и [benchmarks/results.json](benchmarks/results.json).

---

<a id="быстрый-старт-go"></a>

## Быстрый старт (Go)

Модуль не имеет внешних зависимостей; конкурентное чтение `Prepared` и `MatchTopK` проверено под `go test -race ./...`.

```bash
go get github.com/DimaKorshikov/rufuzzy@v0.1.1
```

```go
package main

import (
    "fmt"

    "github.com/DimaKorshikov/rufuzzy"
)

func main() {
    opts := rufuzzy.DefaultMatchOptions()

    // 1. Русская фонетика и кросс-языковые EN<->RU бренды
    fmt.Println(rufuzzy.RuMetaphone("подшипник") == rufuzzy.RuMetaphone("пачипник"))
    fmt.Println(rufuzzy.CrossScriptKeys("Xiaomi")) // [SIAMI KSIAMI ZIAMI]
    fmt.Printf("ксяоми <-> Xiaomi: %.3f\n",
        rufuzzy.Score("ксяоми", "Xiaomi", opts).Score)
    fmt.Printf("грюндфос <-> Grundfos: %.3f\n",
        rufuzzy.Score("грюндфос", "Grundfos", opts).Score)

    // 2. Юрсуффиксы и защита моделей / коротких корней
    fmt.Printf("ООО «ТехноМир» <-> Техномир ГК: %.3f\n",
        rufuzzy.Score("ООО «ТехноМир»", "Техномир ГК", opts).Score)
    fmt.Printf("iPhone 14 vs iPhone 15: %.3f\n",
        rufuzzy.Score("iPhone 14", "iPhone 15", opts).Score)
    fmt.Printf("омск vs томск: %.3f\n",
        rufuzzy.Score("омск", "томск", opts).Score)

    // 3. Поиск Top-K по справочнику с разбивкой ScoreBreakdown
    catalog := []string{
        "Xiaomi", "Grundfos", "Kärcher", "Bosch", "Boss", "Miele", "Milka",
    }
    hits := rufuzzy.MatchTopK("ксяоми", catalog, 3, opts)
    fmt.Printf("Top-1: %s (score=%.3f, cross=%.3f)\n",
        hits[0].Text, hits[0].Score, hits[0].Breakdown.CrossScript)
}
```

Для повторяющихся запросов по одному справочнику предварительно вызывайте `rufuzzy.Prepare` и сравнивайте заготовки через `rufuzzy.ScorePrepared`.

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

- **4 локальных примера на Go (`examples/01..04`):** [фонетика RU и EN↔RU](examples/01_phonetic_ru_and_cross_script/main.go), [строковые метрики и веса](examples/02_string_metrics_and_weights/main.go), [нормализация юрсуффиксов и омоглифов](examples/03_entity_normalization_and_legal_suffixes/main.go) и [контрастные пары против трудных отрицательных примеров](examples/04_contrastive_pairs_and_thresholds/main.go).
- **Интерактивная Jupyter/Colab-тетрадка ([examples/notebooks/](examples/notebooks/README.md)):** [01 · Сравнение rufuzzy и RapidFuzz](examples/notebooks/01_rufuzzy_vs_rapidfuzz.ipynb) ([открыть в Google Colab](https://colab.research.google.com/github/DimaKorshikov/rufuzzy/blob/main/examples/notebooks/01_rufuzzy_vs_rapidfuzz.ipynb)).

---

## Когда лучше взять RapidFuzz, pg_trgm, fuse.js или Elasticsearch

- Берите **RapidFuzz**, если нужно быстро сравнить две одноязычные строки или небольшой список без русской фонетики и кросс-языковых брендов.
- Берите **PostgreSQL `pg_trgm`**, если справочник уже хранится в Postgres, нужен SQL-поиск по подстрокам внутри одного алфавита и не требуется EN↔RU фонетика.
- Берите **fuse.js / fuzzysort / MiniSearch**, если нужен простой клиентский автокомплит (`Cmd+K`) по одноязычному списку без русской фонетики и юрсуффиксов.
- Берите **Elasticsearch / OpenSearch** или векторные эмбеддинги, если нужен распределённый полнотекстовый кластер на миллионы документов или семантический поиск синонимов («диван ↔ софа»).
- Берите **rufuzzy**, если сопоставляете русские и латинские бренды, организации и названия моделей, хотите отличать `iPhone 14` от `15` и `Омск` от `Томска` и укладываться в чистый Go без внешних зависимостей.

<details>
<summary>Структура репозитория</summary>

```text
rufuzzy/
├── version.go         # Version 0.1.1, ABI 1, IndexSchema 1, PhoneticRules 2
├── normalize.go       # NormalizeEntity, омоглифы, диакритика, юрсуффиксы, числа
├── phonetic_ru.go     # Улучшенный RuMetaphone (оглушение, редукция, аффрикаты)
├── phonetic_cross.go  # Проектор CrossScriptKeys (EN<->RU) и 1-к-1 матчинг токенов
├── metrics.go         # Myers u64 Levenshtein, Damerau, WeightedDamerau, JW, 3-gram
├── score.go           # Prepare, Score, MatchTopK, защита моделей и коротких корней
├── cmd/rufuzzy-bench/ # Изолированный Go-раннер для benchmarks/compare_models.py
├── examples/          # 4 проверяемых Go-примера и Jupyter/Colab-тетрадка
├── benchmarks/        # fetch_open_datasets.py, compare_models.py, render_charts.py
├── assets/            # Акварельная обложка cover.jpg и Light/Dark SVG-графики
├── tests/             # tests/golden/golden_pairs.tsv (325 пар) и Python-тесты
└── tools/             # release_check.py (версии, синхронность README, SVG, гигиена)
```

</details>

<details>
<summary>Воспроизведение тестов, бенчмарков и графиков</summary>

```bash
# Проверка версий, Go (-race), эталонного набора, примеров и тетрадок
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
