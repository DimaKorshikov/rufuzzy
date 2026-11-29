# Jupyter-тетрадки `rufuzzy` (Google Colab и локальный Jupyter)

Интерактивные тетрадки для наглядного разбора русской фонетики, кросс-языкового EN↔RU матчинга брендов, защиты числовых моделей и честного сравнения с `RapidFuzz`.

### Список тетрадок

| Тетрадка | Что разбирает | Colab |
|---|---|---|
| [01 · Gate 1: rufuzzy против RapidFuzz](01_rufuzzy_gate1_vs_rapidfuzz.ipynb) | Разбор 5 срезов `tests/golden/golden_pairs.tsv`, сравнение с `RapidFuzz WRatio / Damerau / JaroWinkler`, анализ `FPR@0.80` на моделях и коротких парах и разбор сохранённых результатов `rufuzzy` | [Открыть](https://colab.research.google.com/github/DimaKorshikov/rufuzzy/blob/main/examples/notebooks/01_rufuzzy_gate1_vs_rapidfuzz.ipynb) |

> По мере выхода `v0.2.0` (индекс Top-K на байтовых аренах) и `v0.3.0` (Python `ctypes` wheels и HTTP API на `rulemma.ru/v1`) сюда добавятся тетрадки по индексированию 200k организаций, связке `rulemma + rufuzzy` и облачному пакетному API без локальной сборки.

### Локальный запуск

```bash
jupyter notebook examples/notebooks/
```
