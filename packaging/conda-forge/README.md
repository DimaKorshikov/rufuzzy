# Рецепт `conda-forge` для `rufuzzy`

> Часть открытой экосистемы [rulemma.ru](https://rulemma.ru/) · [Основная документация](../../README.md) · [Репозиторий на GitHub](https://github.com/DimaKorshikov/rufuzzy)

Эта папка содержит готовый рецепт формата `rattler-build` (`recipe.yaml`, `schema_version: 1`) для публикации пакета `rufuzzy` в канал [`conda-forge`](https://conda-forge.org/) (`conda install -c conda-forge rufuzzy`, `mamba install -c conda-forge rufuzzy` или `pixi add rufuzzy`).

## Как подать PR в `conda-forge/staged-recipes`

1. После выхода релиза `vX.Y.Z` на PyPI получите SHA-256 архива `rufuzzy-X.Y.Z.tar.gz`:

```bash
curl -sL "https://pypi.org/pypi/rufuzzy/0.5.1/json" \
  | python3 -c "import json,sys; d=json.load(sys.stdin); print([u['digests']['sha256'] for u in d['urls'] if u['packagetype']=='sdist'][0])"
```

2. Подставьте полученный `sha256` и актуальную `version` в `recipe.yaml`.
3. Сделайте форк [`conda-forge/staged-recipes`](https://github.com/conda-forge/staged-recipes), скопируйте `recipe.yaml` в `recipes/rufuzzy/recipe.yaml` и откройте Pull Request.
4. После зелёных сборок CI (`linux-64`, `linux-aarch64`, `osx-arm64`, `osx-64`, `win-64`) и ревью мейнтейнеров `conda-forge` создаст отдельный репозиторий `conda-forge/rufuzzy-feedstock`, который дальше будет обновляться автоматически ботом `regro-cf-autotick-bot` при каждом новом релизе на PyPI.

## Особенности сборки

- Нативный разделяемый модуль (`librufuzzy.so` / `librufuzzy.dylib` / `rufuzzy.dll`) компилируется из исходников Go (`./capi`) с `CGO_ENABLED=1` компилятором `go-cgo` без внешних зависимостей (в `go.mod` задействована только стандартная библиотека Go).
- На Windows (`win-64`) `setup.py` автоматически статически линкует `libgcc` (`-extldflags "-static-libgcc"`), чтобы `rufuzzy.dll` не требовала runtime-DLL MinGW в `PATH`.
- При кросс-компиляции (`osx-arm64` на `osx-64`, `linux-aarch64` на `linux-64`) `setup.py` учитывает переменные окружения `GOOS`/`GOARCH` и проверяет заголовок и архитектуру собранного бинарника.
