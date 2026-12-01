# Jupyter-тетрадки `rufuzzy` (Google Colab и локальный Jupyter)

Интерактивные тетрадки для наглядного разбора русской фонетики, кросс-языкового EN↔RU матчинга брендов, защиты числовых моделей и честного сравнения с `RapidFuzz`.

### Список тетрадок

| Тетрадка | Что разбирает | Colab |
|---|---|---|
| [01 · Сравнение rufuzzy и RapidFuzz](01_rufuzzy_vs_rapidfuzz.ipynb) | Разбор 5 срезов `tests/golden/golden_pairs.tsv`, сравнение с `RapidFuzz` (с транслитерацией и без), анализ ложных совпадений на моделях и коротких парах и запуск Go-примера | [Открыть](https://colab.research.google.com/github/DimaKorshikov/rufuzzy/blob/main/examples/notebooks/01_rufuzzy_vs_rapidfuzz.ipynb) |
| [02 · Байтовый индекс на 200 тыс. строк и CLI](02_index_200k_and_cli.ipynb) | Замеры задержки, памяти и точности Top-5 на 200 000 организациях, сравнение индекса с полным перебором и `PostgreSQL pg_trgm`, сохранение `.rfz` и потоковый CLI | [Открыть](https://colab.research.google.com/github/DimaKorshikov/rufuzzy/blob/main/examples/notebooks/02_index_200k_and_cli.ipynb) |

> В `v0.3.0` уже доступен локальный Python-пакет (`ctypes` поверх `C-ABI v1`, 0 внешних зависимостей) — см. запускаемый пример [`../08_python_ctypes_bindings/demo.py`](../08_python_ctypes_bindings/demo.py). В `v0.4.0` добавятся браузерный WebAssembly и тетрадка по связке `rulemma + rufuzzy` в Python.

### Локальный запуск

```bash
jupyter notebook examples/notebooks/
```
