# Jupyter-тетрадки `rufuzzy` (Google Colab и локальный Jupyter)

> Часть открытой экосистемы [rulemma.ru](https://rulemma.ru/) · [Документация `rufuzzy`](../../README.md) · [Инструменты в браузере](https://rulemma.ru/tools/)

Интерактивные тетрадки для наглядного разбора русской фонетики, кросс-языкового EN↔RU сопоставления брендов, защиты числовых моделей и честного сравнения с `RapidFuzz`.

### Список тетрадок

| Тетрадка | Что разбирает | Colab |
|---|---|---|
| [01 · Сравнение rufuzzy и RapidFuzz](01_rufuzzy_vs_rapidfuzz.ipynb) | Разбор 6 срезов `tests/golden/golden_pairs.tsv`, сравнение с `RapidFuzz` (с транслитерацией и без), анализ ложных совпадений на моделях и коротких парах и запуск Go-примера | [Открыть](https://colab.research.google.com/github/DimaKorshikov/rufuzzy/blob/main/examples/notebooks/01_rufuzzy_vs_rapidfuzz.ipynb) |
| [02 · Байтовый индекс на 200 тыс. строк и CLI](02_index_200k_and_cli.ipynb) | Замеры задержки, памяти и точности Top-5 на 200 000 организациях, сравнение индекса с полным перебором и `PostgreSQL pg_trgm`, сохранение `.rfz` и потоковый CLI | [Открыть](https://colab.research.google.com/github/DimaKorshikov/rufuzzy/blob/main/examples/notebooks/02_index_200k_and_cli.ipynb) |
| [03 · Связка морфологии (`rulemma`) и `rufuzzy` в Python](03_rulemma_and_rufuzzy.ipynb) | Двухслойный разбор запросов: точная морфология → байтовый индекс `RuFuzzyIndex` (`ctypes`), 3-буквенные артикулы (`BWS-900`, `DWE-560K`) и защита от ложных склеек | [Открыть](https://colab.research.google.com/github/DimaKorshikov/rufuzzy/blob/main/examples/notebooks/03_rulemma_and_rufuzzy.ipynb) |

> В `v0.5.2` доступны готовый Python-пакет из PyPI (`pip install rufuzzy`, `ctypes` поверх `C-ABI v1`, 0 внешних зависимостей) и браузерный WebAssembly (`cmd/rufuzzy-wasm`, `wasm/rufuzzy.js`, `1.12 МБ gzip`) — см. [`../08_python_ctypes_bindings/demo.py`](../08_python_ctypes_bindings/demo.py) и [`../10_browser_wasm/`](../10_browser_wasm/).

### Локальный запуск

```bash
jupyter notebook examples/notebooks/
```
