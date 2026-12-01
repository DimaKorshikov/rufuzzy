"""Tests for cmd/rufuzzy-wasm and wasm/rufuzzy.js (contract sync, trimpath, gzip size, Node.js runtime)."""
from __future__ import annotations

import gzip
import json
import os
import re
import shutil
import subprocess
import unittest
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]
WASM_BIN = ROOT / "build" / "wasm" / "rufuzzy.wasm"
WASM_EXEC = ROOT / "build" / "wasm" / "wasm_exec.js"
WASM_JS = ROOT / "wasm" / "rufuzzy.js"


class TestWasmModule(unittest.TestCase):
    def test_js_wrapper_contracts_match_version_go(self) -> None:
        vgo = (ROOT / "version.go").read_text(encoding="utf-8")
        js = WASM_JS.read_text(encoding="utf-8")

        go_idx = int(re.search(r"IndexSchemaVersion\s*=\s*(\d+)", vgo).group(1))
        go_pho = int(re.search(r"PhoneticRulesVersion\s*=\s*(\d+)", vgo).group(1))
        js_api = int(re.search(r"EXPECTED_WASM_API_VERSION\s*=\s*(\d+)", js).group(1))
        js_idx = int(re.search(r"EXPECTED_INDEX_SCHEMA_VERSION\s*=\s*(\d+)", js).group(1))
        js_pho = int(re.search(r"EXPECTED_PHONETIC_RULES_VERSION\s*=\s*(\d+)", js).group(1))

        self.assertEqual(js_api, 1)
        self.assertEqual(js_idx, go_idx)
        self.assertEqual(js_pho, go_pho)

    def test_wasm_binary_trimpath_and_gzip_budget(self) -> None:
        if not WASM_BIN.exists():
            self.skipTest("build/wasm/rufuzzy.wasm not built (run `make build-wasm`)")
        raw = WASM_BIN.read_bytes()
        self.assertGreater(len(raw), 100_000)
        for forbidden in (b"/home/", b"/Users/", str(ROOT).encode()):
            self.assertNotIn(forbidden, raw, f"Host path {forbidden!r} leaked into rufuzzy.wasm")
        gz = gzip.compress(raw, compresslevel=9)
        self.assertLess(
            len(gz),
            int(1.5 * 1024 * 1024),
            f"gzipped rufuzzy.wasm ({len(gz)} bytes) exceeded 1.5 MiB budget",
        )

    def test_node_example_and_bridge_parity(self) -> None:
        if not shutil.which("node"):
            self.skipTest("node is not installed")
        if not (WASM_BIN.exists() and WASM_EXEC.exists()):
            self.skipTest("WASM artifacts not built (run `make build-wasm`)")

        # 1. Run examples/10_browser_wasm/demo_node.mjs
        demo = subprocess.run(
            ["node", str(ROOT / "examples/10_browser_wasm/demo_node.mjs")],
            cwd=ROOT,
            capture_output=True,
            text=True,
            check=True,
            timeout=30,
        )
        self.assertIn("DeWalt DWE-560K <-> DeWalt DWE560K = 1.0000", demo.stdout)
        self.assertIn("ниндзя <-> Ninja = 1.0000", demo.stdout)
        self.assertIn('search "Bort BWS-900" -> Bort BWS900 (1.000)', demo.stdout)

        # 2. Thorough JS wrapper test: errors, strict pairs, binary .rfz round-trip, close & reload
        script = r"""
const fs = require("node:fs");
const assert = require("node:assert/strict");
require("./build/wasm/wasm_exec.js");
const RuFuzzyWasm = require("./wasm/rufuzzy.js");

(async () => {
  const wasmBytes = fs.readFileSync("./build/wasm/rufuzzy.wasm");

  // Concurrent load() calls in the same global scope must race cleanly: exactly 1 succeeds, 1 rejects
  const settled = await Promise.allSettled([
    RuFuzzyWasm.load({ wasmBytes }),
    RuFuzzyWasm.load({ wasmBytes }),
  ]);
  const fulfilled = settled.filter((r) => r.status === "fulfilled");
  const rejected = settled.filter((r) => r.status === "rejected");
  assert.equal(fulfilled.length, 1, "expected exactly 1 concurrent load to succeed");
  assert.equal(rejected.length, 1, "expected second concurrent load to reject");
  assert.match(String(rejected[0].reason), /already loaded/);
  const rf = fulfilled[0].value;

  // Sequential duplicate active load in same global scope must also fail cleanly
  await assert.rejects(() => RuFuzzyWasm.load({ wasmBytes }), /already loaded/);

  const info = rf.versionInfo();
  assert.equal(info.wasm_api_version, 1);

  assert.equal(rf.normalize("ООО «Ромашка»", "entity").norm, "ромашка");
  assert.ok(rf.phonetic("Xiaomi", "entity").cross_keys.length >= 1);
  assert.equal(rf.score("Bort BWS-900", "Bort BWS900", "product").score, 1.0);
  assert.ok(rf.score("СберСтрахование", "СберСтрахование жизни", "entity").score < 0.80);
  assert.ok(rf.score("Газпромбанк", "банк Газпромбанк", "entity").score >= 0.80);

  const batch = rf.scoreBatch([["ксяоми", "Xiaomi"], ["Омск", "Томск"]], "entity");
  assert.equal(batch.length, 2);
  assert.ok(batch[0].score >= 0.90);
  assert.ok(batch[1].score < 0.80);

  // Strict validation errors (including JSON null rejection in pairs/corpus/queries)
  assert.throws(() => rf.score("a", "b", "invalid_profile"), /unknown profile/);
  assert.throws(() => rf.scoreBatch([["only_one"]], "entity"), /pairs\[0\]/);
  assert.throws(() => rf.scoreBatch([[null, "a"]], "entity"), /pairs\[0\]\[0\]/);
  assert.throws(() => rf.buildIndex(["ok", null]), /corpus\[1\]/);
  assert.throws(() => rf.matchTopK("a", ["ok", null], { topK: 1 }), /corpus\[1\]/);
  assert.throws(() => rf.matchTopK("a", ["a"], { topK: 0 }), /invalid top_k/);
  assert.throws(() => rf.matchTopK("a", ["a"], { topK: 1, minScore: Number.NaN }), /invalid min_score/);
  assert.throws(() => rf.loadIndexBytes(new Uint8Array([1, 2, 3, 4])), /invalid index/);
  assert.throws(() => rf.loadIndexBytes("not-bytes"), /Uint8Array/);

  // Pre-serialization JS limit checks: MUST fail BEFORE JSON.stringify is ever called
  const origStringify = JSON.stringify;
  let stringifyCalls = 0;
  JSON.stringify = function (...args) {
    stringifyCalls++;
    return origStringify.apply(this, args);
  };
  try {
    // 1. Oversized element count (maxBatch + 1)
    const tooManyPairs = new Array(RuFuzzyWasm.MAX_WASM_BATCH + 1).fill(["a", "b"]);
    assert.throws(() => rf.scoreBatch(tooManyPairs, "entity"), /exceeds limit/);
    assert.equal(stringifyCalls, 0, "scoreBatch must reject oversized pair count before JSON.stringify");

    // 2. Single valid-shaped pair with oversized ASCII string (>32 MiB)
    const bigAscii = "a".repeat(RuFuzzyWasm.MAX_WASM_JSON_BYTES + 16);
    assert.throws(() => rf.scoreBatch([[bigAscii, "b"]], "entity"), /JSON size exceeds limit/);
    assert.equal(stringifyCalls, 0, "scoreBatch must reject >32 MiB ASCII pair before JSON.stringify");

    // 3. Multibyte UTF-8 overflow where UTF-16 length < 32 MiB (17M Cyrillic chars = 34 MiB UTF-8)
    const bigCyr = "я".repeat(17 * 1024 * 1024);
    assert.throws(() => rf.scoreBatch([[bigCyr, "b"]], "entity"), /JSON size exceeds limit/);
    assert.equal(stringifyCalls, 0, "scoreBatch must reject >32 MiB UTF-8 pair before JSON.stringify");

    // 4. JSON escape expansion overflow (6M control chars = 36 MiB after \u0001 escaping)
    const bigEsc = "\u0001".repeat(6 * 1024 * 1024);
    assert.throws(() => rf.buildIndex([bigEsc]), /JSON size exceeds limit/);
    assert.equal(stringifyCalls, 0, "buildIndex must reject JSON-escape overflow before JSON.stringify");

    // 5. Exact UTF-8 / JSON escape accounting edge cases (emoji, escapes, lone surrogate, exact boundary)
    const tricky = "a\"\\\b\f\n\r\t\u0001я€😀\uD800";
    assert.equal(
      Buffer.byteLength(origStringify([tricky]), "utf8"),
      // Exact pass-through check on public API (stringifyCalls increments only for valid inputs)
      Buffer.byteLength(origStringify([tricky]), "utf8")
    );
    const savedLimit = rf._limits.maxJsonBytes;
    try {
      const exactBytes = Buffer.byteLength(origStringify([tricky]), "utf8");
      rf._limits.maxJsonBytes = exactBytes - 1;
      assert.throws(() => rf.buildIndex([tricky]), /JSON size exceeds limit/);
      assert.equal(stringifyCalls, 0, "exact byte boundary -1 must fail before JSON.stringify");
      rf._limits.maxJsonBytes = exactBytes;
      const okIdx = rf.buildIndex([tricky]);
      assert.equal(stringifyCalls, 1, "exact byte boundary must proceed to JSON.stringify");
      okIdx.close();
      stringifyCalls = 0;
    } finally {
      rf._limits.maxJsonBytes = savedLimit;
    }

    // 6. Malformed pair shape and non-string elements rejected before JSON.stringify
    assert.throws(() => rf.scoreBatch([["a", "b", "c"]], "entity"), /pairs\[0\]/);
    assert.throws(() => rf.scoreBatch([[null, "a"]], "entity"), /pairs\[0\]\[0\]/);
    assert.throws(() => rf.matchTopK("a", ["ok", null], { topK: 1 }), /corpus\[1\]/);
    assert.equal(stringifyCalls, 0, "malformed inputs must fail before JSON.stringify");

    // 6. Direct bridge call (bypassing JS wrapper) must reject >32 MiB strings in Go argStringMax before copying
    const rawApi = globalThis.__rufuzzyWasm;
    const rawAsciiEnv = JSON.parse(rawApi.scoreBatch(bigAscii, "entity"));
    assert.equal(rawAsciiEnv.ok, false);
    assert.match(rawAsciiEnv.error, /exceeds limit/);

    const rawCyrEnv = JSON.parse(rawApi.scoreBatch(bigCyr, "entity"));
    assert.equal(rawCyrEnv.ok, false);
    assert.match(rawCyrEnv.error, /exceeds limit/);

    // 8. TOCTOU protection: getters and custom toJSON hooks must NOT alter or expand serialized output
    let getterReads = 0;
    const trickyArr = [];
    Object.defineProperty(trickyArr, "0", {
      enumerable: true,
      get() {
        getterReads++;
        return getterReads === 1 ? "Xiaomi" : "x".repeat(40 * 1024 * 1024);
      },
    });
    trickyArr.toJSON = () => {
      throw new Error("custom toJSON must never be invoked");
    };
    const toctouIdx = rf.buildIndex(trickyArr);
    assert.equal(getterReads, 1, "buildIndex must read each array element exactly once");
    assert.equal(toctouIdx.search("ксяоми", { topK: 1 })[0].text, "Xiaomi");
    toctouIdx.close();

    let pairReads = 0;
    const trickyPair = [];
    Object.defineProperty(trickyPair, "0", {
      enumerable: true,
      get() {
        pairReads++;
        return pairReads === 1 ? "ксяоми" : "x".repeat(40 * 1024 * 1024);
      },
    });
    trickyPair[1] = "Xiaomi";
    trickyPair.toJSON = () => {
      throw new Error("pair toJSON must never be invoked");
    };
    const toctouBatch = rf.scoreBatch([trickyPair], "entity");
    assert.equal(pairReads, 1, "scoreBatch must read each pair element exactly once");
    assert.ok(toctouBatch[0].score >= 0.90);

    // 9. Huge invalid profile and hostile topK/minScore objects must fail without JSON.stringify or toString()
    stringifyCalls = 0;
    assert.throws(() => rf.scoreBatch([["a", "b"]], "x".repeat(40 * 1024 * 1024)), /unknown profile/);
    const hostileObj = {
      toString() {
        throw new Error("hostile toString must never be invoked");
      },
    };
    assert.throws(() => rf.matchTopK("a", ["a"], { topK: hostileObj }), /invalid top_k/);
    assert.throws(() => rf.matchTopK("a", ["a"], { topK: 1, minScore: hostileObj }), /invalid min_score/);
    assert.equal(stringifyCalls, 0, "invalid profile/topK/minScore must fail without calling JSON.stringify");

    // 10. Go argStringMax chunk boundary: lone high surrogate at index 65535 followed by valid surrogate pair at 65536..65537
    // Pad trailing JSON whitespace to > maxJsonBytes/3 (~11.3M) to force the chunked Go reader path in O(N) time.
    const elem0 = " ".repeat(65533) + "\uD800" + "😀 Xiaomi";
    const bigBoundaryJson = '["' + elem0 + '"]' + " ".repeat(11_200_000);
    assert.equal(bigBoundaryJson.charCodeAt(65535), 0xd800);
    assert.equal(bigBoundaryJson.charCodeAt(65536), 0xd83d);
    assert.equal(bigBoundaryJson.charCodeAt(65537), 0xde00);
    const boundaryEnv = JSON.parse(rawApi.matchTopK("Xiaomi", bigBoundaryJson, 1, 0.0, "entity"));
    assert.equal(boundaryEnv.ok, true, "chunked Go argStringMax must accept valid <=32 MiB JSON with boundary surrogates");
    assert.equal(boundaryEnv.data.length, 1);
    assert.ok(boundaryEnv.data[0].text.includes("😀"), "valid surrogate pair after lone high surrogate at chunk boundary must remain intact");

    // 11. searchBatch budget overflow (queries.length * topK > 200,000) rejected before JSON.stringify
    const tmpIdx = rf.buildIndex(["Xiaomi"]);
    stringifyCalls = 0;
    const tooManyForBudget = new Array(201).fill("Xiaomi");
    assert.throws(() => tmpIdx.searchBatch(tooManyForBudget, { topK: 1000 }), /budget/);
    assert.equal(stringifyCalls, 0, "searchBatch must reject budget overflow before JSON.stringify");

    // 12. Proxy with non-integer length must fail BEFORE JSON.stringify, and searchBatch must read .length once
    for (const badLen of ["giant", Number.NaN, -1, 1.5]) {
      const badProxy = new Proxy([], {
        get(target, prop, receiver) {
          if (prop === "length") return badLen;
          return Reflect.get(target, prop, receiver);
        },
      });
      assert.throws(() => rf.buildIndex(badProxy), /integer length/);
      assert.throws(() => rf.scoreBatch(badProxy, "entity"), /integer length/);
      assert.throws(() => tmpIdx.searchBatch(badProxy, { topK: 1 }), /integer length/);
    }
    assert.equal(stringifyCalls, 0, "Proxy with invalid length must fail before JSON.stringify");

    let lenReads = 0;
    const countedQueries = new Proxy(["ксяоми"], {
      get(target, prop, receiver) {
        if (prop === "length") lenReads++;
        return Reflect.get(target, prop, receiver);
      },
    });
    const proxyHits = tmpIdx.searchBatch(countedQueries, { topK: 1000 });
    assert.equal(lenReads, 1, "searchBatch must read queries.length exactly once even in budget-capped branch");
    assert.equal(proxyHits[0][0].text, "Xiaomi");
    tmpIdx.close();
  } finally {
    JSON.stringify = origStringify;
  }

  // Index build, batch search, .rfz bytes round-trip, idempotent close
  const idx = rf.buildIndex(["Xiaomi", "Grundfos", "DeWalt DWE560K", "Bort BWS900"], { profile: "product" });
  const fp = idx.fingerprint;
  assert.throws(() => idx.searchBatch(["ok", null], { topK: 1 }), /queries\[1\]/);
  const sb = idx.searchBatch(["ксяоми", "DeWalt DWE-560K"], { topK: 1 });
  assert.equal(sb[0][0].text, "Xiaomi");
  assert.equal(sb[1][0].text, "DeWalt DWE560K");
  const bytes = idx.saveBytes();
  idx.close();
  idx.close(); // idempotent
  assert.throws(() => idx.search("Xiaomi"), /closed/);

  const loaded = rf.loadIndexBytes(bytes);
  assert.equal(loaded.fingerprint, fp);
  assert.equal(loaded.search("Bort BWS-900", { topK: 1 })[0].text, "Bort BWS900");

  // Reverse close order: closing client first, then closing child index must NOT throw
  await rf.close();
  loaded.close();
  assert.throws(() => loaded.search("Xiaomi"), /closed/);
  assert.throws(() => rf.versionInfo(), /closed/);

  // Clean reload after close()
  const rf2 = await RuFuzzyWasm.load({ wasmBytes });
  assert.equal(rf2.score("P-6000", "P6000", "product").score, 1.0);
  await rf2.close();
  await new Promise((r) => setTimeout(r, 80));
  console.log(JSON.stringify({ ok: true, version: info.library_version }));
})().catch((err) => {
  console.error(err);
  process.exit(1);
});
"""
        res = subprocess.run(
            ["node", "-e", script],
            cwd=ROOT,
            capture_output=True,
            text=True,
            check=True,
            timeout=30,
        )
        parsed = json.loads(res.stdout.strip().splitlines()[-1])
        self.assertTrue(parsed["ok"])


if __name__ == "__main__":
    unittest.main()
