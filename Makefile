.PHONY: vet test test-go test-examples build-cli release-check fetch-bench-data bench charts

GO ?= $(shell which go 2>/dev/null || echo $(HOME)/.local/bin/go)
BENCH_PY ?= .venv-bench/bin/python

vet:
	$(GO) vet ./...

test-go: vet
	$(GO) test -count=1 -v -race ./...

test-examples:
	python3 -m unittest discover -s tests -p 'test_*.py' -v

build-cli:
	$(GO) build -o bin/rufuzzy ./cmd/rufuzzy

test: test-go test-examples

release-check: test
	python3 tools/release_check.py

fetch-bench-data:
	$(BENCH_PY) benchmarks/fetch_open_datasets.py --all

bench:
	$(BENCH_PY) benchmarks/compare_models.py --scale

charts:
	python3 benchmarks/render_charts.py
