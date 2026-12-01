# Пример 10 — Браузерный и Node.js WebAssembly (`cmd/rufuzzy-wasm`)

Сборка автономного каталога `build/wasm/` (`rufuzzy.wasm`, совместимый `wasm_exec.js`, обёртка `rufuzzy.js` и `index.html`):

```bash
make build-wasm
```

## Запуск в Node.js (v20+, либо v18 с `globalThis.crypto`)

```bash
node examples/10_browser_wasm/demo_node.mjs
```

## Безопасный локальный запуск в браузере

Раздавайте только изолированный каталог `build/wasm` на локальном интерфейсе `127.0.0.1` (без доступа к корню репозитория и `.git`):

```bash
python3 -m http.server 8080 --bind 127.0.0.1 --directory build/wasm
```

Откройте `http://127.0.0.1:8080/` — поиск работает полностью в браузере, без сервера и внешних зависимостей, с поддержкой профилей `entity`/`product` и загрузкой бинарных индексов `.rfz`.
