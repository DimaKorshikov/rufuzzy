.PHONY: vet test test-go test-examples build-cli build-capi build-wasm release-check fetch-bench-data bench bench-go charts

GO ?= $(shell which go 2>/dev/null || echo $(HOME)/.local/bin/go)
BENCH_PY ?= .venv-bench/bin/python
UNAME_S := $(shell uname -s 2>/dev/null || echo Linux)
ifeq ($(OS),Windows_NT)
  CAPI_LIB := python/rufuzzy/rufuzzy.dll
else ifeq ($(UNAME_S),Darwin)
  CAPI_LIB := python/rufuzzy/librufuzzy.dylib
else
  CAPI_LIB := python/rufuzzy/librufuzzy.so
endif

vet:
	$(GO) vet ./...

test-go: vet
	$(GO) test -count=1 -v -race ./...

build-capi:
	mkdir -p python/rufuzzy
	$(GO) build -trimpath -buildvcs=false -buildmode=c-shared -ldflags="-s -w" -o $(CAPI_LIB) ./capi
	rm -f $(basename $(CAPI_LIB)).h

build-wasm:
	mkdir -p build/wasm
	rm -f build/wasm/rufuzzy.wasm.gz
	GOOS=js GOARCH=wasm $(GO) build -trimpath -buildvcs=false -ldflags="-s -w" -o build/wasm/rufuzzy.wasm ./cmd/rufuzzy-wasm
	@GOROOT="$$($(GO) env GOROOT)"; \
	if [ -f "$$GOROOT/lib/wasm/wasm_exec.js" ]; then \
		cp "$$GOROOT/lib/wasm/wasm_exec.js" build/wasm/wasm_exec.js; \
	else \
		cp "$$GOROOT/misc/wasm/wasm_exec.js" build/wasm/wasm_exec.js; \
	fi
	cp wasm/rufuzzy.js build/wasm/rufuzzy.js
	cp examples/10_browser_wasm/index.html build/wasm/index.html

test-examples: build-capi build-wasm
	python3 -m unittest discover -s tests -p 'test_*.py' -v

build-cli:
	$(GO) build -trimpath -buildvcs=false -o bin/rufuzzy ./cmd/rufuzzy

test: test-go test-examples

release-check: test
	python3 tools/release_check.py

fetch-bench-data:
	$(BENCH_PY) benchmarks/fetch_open_datasets.py --all

bench:
	$(BENCH_PY) benchmarks/compare_models.py --scale

bench-go:
	@set -e; \
	tmp_go=$$(mktemp); \
	trap 'rm -f "$$tmp_go"' EXIT; \
	(cd benchmarks/go_competitors && $(GO) run . > "$$tmp_go"); \
	python3 -c 'import json, pathlib, sys; sys.path.insert(0, "benchmarks"); from compare_models import render_results_md; p = pathlib.Path("benchmarks/results.json"); d = json.loads(p.read_text(encoding="utf-8")); d["go_competitors"] = json.loads(pathlib.Path(sys.argv[1]).read_text(encoding="utf-8")); p.write_text(json.dumps(d, ensure_ascii=False, indent=2) + "\n", encoding="utf-8"); pathlib.Path("benchmarks/RESULTS.md").write_text(render_results_md(d), encoding="utf-8")' "$$tmp_go"

charts:
	python3 benchmarks/render_charts.py
