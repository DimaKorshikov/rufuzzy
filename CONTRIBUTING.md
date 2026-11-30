# Как помочь проекту rufuzzy

Мы открыты к новым сложным парам для золотых тестов, улучшению русской и кросс-языковой (EN↔RU) фонетики и независимым бенчмаркам.

## Как добавить тестовую пару в `tests/golden/golden_pairs.tsv`

1. Добавьте строку формата `label<TAB>slice<TAB>query<TAB>target<TAB>note` в [`tests/golden/golden_pairs.tsv`](tests/golden/golden_pairs.tsv):
   - `label`: `1` (одна сущность) или `0` (разные сущности, `hard_negative`);
   - `slice`: один из `exact_typo_ru`, `phonetic_ru`, `cross_script`, `multi_word_orgs`, `hard_negative`.
2. При добавлении правила фонетики добавляйте рядом и защитный контрпример (`label=0`), чтобы не раздувать ложные склейки на коротких брендах, топонимах и номерах моделей (`iPhone 14` vs `iPhone 15`).
3. Прогоните локальные тесты на новой паре:
   ```bash
   go test -v -race ./...
   ```
   *(Если меняется `tests/golden/golden_pairs.tsv`, `make release-check` намеренно остановится на проверке SHA-256 до обновления опубликованного бенчмарка командами ниже: `make bench && make charts && make release-check`.)*

## Воспроизведение бенчмарков с конкурентами

```bash
python3 -m venv .venv-bench
.venv-bench/bin/pip install -r benchmarks/requirements.txt
.venv-bench/bin/python benchmarks/fetch_open_datasets.py --all
.venv-bench/bin/python benchmarks/compare_models.py --scale
make charts
```

Контрольные суммы входных файлов сохранены в `benchmarks/results.json`. Публичная выдача Wikidata со временем меняется. Для точного повтора нужен срез с теми же SHA-256.

## Требования к коду

- Ядро на Go (`github.com/DimaKorshikov/rufuzzy`) должно оставаться на стандартной библиотеке (`stdlib`, 0 внешних зависимостей).
- Python-обёртка (`v0.3.0+`) работает только на стандартной библиотеке (`ctypes`), без сторонних runtime-зависимостей.
- Перед отправкой Pull Request убедитесь, что `make release-check` и `go test -v -race ./...` проходят без ошибок.

## Авторы

Коршиков Дмитрий и Gemini.
