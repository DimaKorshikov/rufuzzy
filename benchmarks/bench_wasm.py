"""Reproducible WebAssembly benchmark for cmd/rufuzzy-wasm (Node.js V8 + Chromium cold start).

Measures:
  - rufuzzy.wasm raw & gzip-9 binary size
  - Cold start latency in Node.js V8 and (if Playwright is available) Chromium
  - Index build, binary .rfz serialization, loadIndexBytes, and Top-5 search latency (p50/p95, Top-5 hit)
    on 10 000 and 50 000 real organizations from Yandex Geo Reviews MIT (deterministic 100-query pool per catalog size).

Updates benchmarks/results.json (`wasm` block) and re-renders benchmarks/RESULTS.md + SVG charts.
"""
from __future__ import annotations

import gzip
import hashlib
import http.server
import json
import socketserver
import subprocess
import sys
import threading
from datetime import date
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]
BENCH_DIR = ROOT / "benchmarks"
RESULTS_JSON = BENCH_DIR / "results.json"
RESULTS_MD = BENCH_DIR / "RESULTS.md"
GEO_CATALOG = BENCH_DIR / "data" / "yandex_geo_orgs_200k.txt"
WASM_BIN = ROOT / "build" / "wasm" / "rufuzzy.wasm"
WASM_EXEC = ROOT / "build" / "wasm" / "wasm_exec.js"

sys.path.insert(0, str(BENCH_DIR))
from compare_models import build_scale_queries, render_results_md  # noqa: E402
from render_charts import main as render_charts_main  # noqa: E402


def measure_chromium_init_ms() -> float | None:
    try:
        from playwright.sync_api import sync_playwright
    except Exception:
        return None

    wasm_dir = str(ROOT / "build" / "wasm")

    class QuietHandler(http.server.SimpleHTTPRequestHandler):
        def __init__(self, *args, **kwargs):
            super().__init__(*args, directory=wasm_dir, **kwargs)

        def log_message(self, *args):
            pass

    httpd = socketserver.TCPServer(("127.0.0.1", 0), QuietHandler)
    port = httpd.server_address[1]
    t = threading.Thread(target=httpd.serve_forever, daemon=True)
    t.start()
    try:
        with sync_playwright() as p:
            browser = p.chromium.launch()
            page = browser.new_page()
            page.goto(f"http://127.0.0.1:{port}/", wait_until="networkidle")
            page.wait_for_function("document.getElementById('status').textContent.includes('Готово:')", timeout=20000)
            status = page.locator("#status").inner_text()
            browser.close()
        import re
        m = re.search(r"старт\s+([\d.]+)\s*мс", status)
        return round(float(m.group(1)), 1) if m else None
    finally:
        httpd.shutdown()
        httpd.server_close()


def run_node_wasm_bench(catalog_lines: list[str], sizes: list[int], n_queries: int = 100) -> dict:
    # Prepare deterministic queries using the exact same generator as compare_models.py
    payload_in = {"catalogs": []}
    for sz in sizes:
        sub = catalog_lines[:sz]
        qs = build_scale_queries(sub, n=n_queries)
        payload_in["catalogs"].append({
            "size": sz,
            "corpus": sub,
            "queries": [{"query": q, "expected": exp} for _, exp, q in qs],
        })

    node_script = r"""
const fs = require("node:fs");
const { performance } = require("node:perf_hooks");
require("./build/wasm/wasm_exec.js");
const RuFuzzyWasm = require("./wasm/rufuzzy.js");

(async () => {
  const input = JSON.parse(fs.readFileSync(0, "utf8"));
  const wasmBytes = fs.readFileSync("./build/wasm/rufuzzy.wasm");

  const t0 = performance.now();
  const rf = await RuFuzzyWasm.load({ wasmBytes });
  const nodeInitMs = performance.now() - t0;
  const info = rf.versionInfo();

  const catalogs = [];
  for (const cat of input.catalogs) {
    const tb = performance.now();
    const idx = rf.buildIndex(cat.corpus, { profile: "entity" });
    const buildMs = performance.now() - tb;

    const ts = performance.now();
    const rawRfz = idx.saveBytes();
    const saveMs = performance.now() - ts;
    idx.close();

    const tl = performance.now();
    const idx2 = rf.loadIndexBytes(rawRfz);
    const loadMs = performance.now() - tl;

    // Warmup 5 queries
    for (let i = 0; i < Math.min(5, cat.queries.length); i++) {
      idx2.search(cat.queries[i].query, { topK: 5 });
    }

    const lat = [];
    let hitsOk = 0;
    const tAll0 = performance.now();
    for (const item of cat.queries) {
      const tq = performance.now();
      const hits = idx2.search(item.query, { topK: 5 });
      lat.push(performance.now() - tq);
      if (hits.some((h) => h.text === item.expected)) {
        hitsOk++;
      }
    }
    const totalMs = performance.now() - tAll0;
    idx2.close();

    lat.sort((a, b) => a - b);
    const p50 = lat[Math.floor(lat.length / 2)];
    const p95 = lat[Math.min(lat.length - 1, Math.floor(lat.length * 0.95))];
    catalogs.push({
      size: cat.size,
      n_queries: cat.queries.length,
      build_ms: Number(buildMs.toFixed(1)),
      rfz_bytes: rawRfz.byteLength,
      rfz_mib: Number((rawRfz.byteLength / (1024 * 1024)).toFixed(2)),
      save_ms: Number(saveMs.toFixed(1)),
      load_ms: Number(loadMs.toFixed(1)),
      p50_ms: Number(p50.toFixed(2)),
      p95_ms: Number(p95.toFixed(2)),
      qps: Number((cat.queries.length / (totalMs / 1000)).toFixed(1)),
      top5_hit_pct: Number(((100 * hitsOk) / cat.queries.length).toFixed(1)),
    });
  }

  await rf.close();
  console.log(JSON.stringify({
    rufuzzy_version: info.library_version,
    wasm_api_version: info.wasm_api_version,
    phonetic_rules_version: info.phonetic_rules_version,
    node_version: process.version,
    node_init_ms: Number(nodeInitMs.toFixed(1)),
    catalogs,
  }));
})().catch((err) => {
  console.error(err);
  process.exit(1);
});
"""
    res = subprocess.run(
        ["node", "-e", node_script],
        cwd=ROOT,
        input=json.dumps(payload_in),
        capture_output=True,
        text=True,
        check=True,
        timeout=180,
    )
    return json.loads(res.stdout.strip().splitlines()[-1])


def main() -> int:
    if not (WASM_BIN.exists() and WASM_EXEC.exists()):
        raise SystemExit("Run `make build-wasm` first")
    if not GEO_CATALOG.exists():
        raise SystemExit(f"Missing {GEO_CATALOG}; run fetch_open_datasets.py --all")

    raw_bytes = WASM_BIN.read_bytes()
    gz_bytes = gzip.compress(raw_bytes, compresslevel=9)
    catalog_lines = [line.strip() for line in GEO_CATALOG.read_text(encoding="utf-8").splitlines() if line.strip()]
    geo_sha = hashlib.sha256(GEO_CATALOG.read_bytes()).hexdigest()

    node_res = run_node_wasm_bench(catalog_lines, sizes=[10_000, 50_000], n_queries=100)
    chromium_init_ms = measure_chromium_init_ms()

    wasm_block = {
        "date": date.today().isoformat(),
        "rufuzzy_version": node_res["rufuzzy_version"],
        "wasm_api_version": node_res["wasm_api_version"],
        "phonetic_rules_version": node_res["phonetic_rules_version"],
        "runtime": f"Node.js {node_res['node_version']} (V8)" + (" + Chromium (cold start)" if chromium_init_ms is not None else ""),
        "catalog_sha256": geo_sha,
        "raw_bytes": len(raw_bytes),
        "raw_mib": round(len(raw_bytes) / (1024 * 1024), 2),
        "gzip_bytes": len(gz_bytes),
        "gzip_mib": round(len(gz_bytes) / (1024 * 1024), 2),
        "node_init_ms": node_res["node_init_ms"],
        "chromium_init_ms": chromium_init_ms,
        "search_runtime": f"Node.js {node_res['node_version']} (V8)",
        "catalogs": node_res["catalogs"],
    }

    data = json.loads(RESULTS_JSON.read_text(encoding="utf-8"))
    data["wasm"] = wasm_block
    RESULTS_JSON.write_text(json.dumps(data, ensure_ascii=False, indent=2) + "\n", encoding="utf-8")
    RESULTS_MD.write_text(render_results_md(data), encoding="utf-8")
    render_charts_main()
    print("[bench-wasm] Updated results.json, RESULTS.md and SVG charts:")
    print(json.dumps(wasm_block, ensure_ascii=False, indent=2))
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
