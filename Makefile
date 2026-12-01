.PHONY: vet test test-go test-examples build-cli build-capi build-wasm release-check fetch-bench-data bench charts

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

charts:
	python3 benchmarks/render_charts.py
