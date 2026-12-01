import { webcrypto } from "node:crypto";
import fs from "node:fs";
import path from "node:path";
import { createRequire } from "node:module";
import { fileURLToPath } from "node:url";

if (!globalThis.crypto) {
  globalThis.crypto = webcrypto;
}

const require = createRequire(import.meta.url);
const __dirname = path.dirname(fileURLToPath(import.meta.url));
const repoRoot = path.resolve(__dirname, "../..");

const wasmExecPath = path.join(repoRoot, "build/wasm/wasm_exec.js");
const wasmBinPath = path.join(repoRoot, "build/wasm/rufuzzy.wasm");
if (!fs.existsSync(wasmExecPath) || !fs.existsSync(wasmBinPath)) {
  console.error("Build WebAssembly artifacts first: make build-wasm");
  process.exit(1);
}

require(wasmExecPath);
const RuFuzzyWasm = require(path.join(repoRoot, "wasm/rufuzzy.js"));

const rf = await RuFuzzyWasm.load({
  wasmBytes: fs.readFileSync(wasmBinPath),
});

try {
  const info = rf.versionInfo();
  console.log(
    `rufuzzy WASM v${info.library_version} (wasm_api=${info.wasm_api_version}, schema=${info.index_schema_version}, rules=${info.phonetic_rules_version})`
  );

  for (const [q, t, prof] of [
    ["ксяоми", "Xiaomi", "entity"],
    ["грюндфос", "Grundfos", "entity"],
    ["ниндзя", "Ninja", "entity"],
    ["DeWalt DWE-560K", "DeWalt DWE560K", "product"],
    ["Омск", "Томск", "entity"],
  ]) {
    const res = rf.score(q, t, prof);
    console.log(`score(${prof}) ${q} <-> ${t} = ${res.score.toFixed(4)}`);
  }

  const catalog = [
    "Xiaomi",
    "Grundfos",
    "Kärcher",
    "DeWalt DWE560K",
    "Bort BWS900",
    "ООО «Сбербанк России»",
  ];
  const idx = rf.buildIndex(catalog, { profile: "product" });
  const rfzBytes = idx.saveBytes();
  const fp = idx.fingerprint;
  idx.close();

  const loaded = rf.loadIndexBytes(rfzBytes);
  try {
    console.log(`index .rfz bytes=${rfzBytes.byteLength} fingerprint=${fp.slice(0, 16)}...`);
    for (const q of ["сяоми", "Bort BWS-900", "збербанк россии"]) {
      const hits = loaded.search(q, { topK: 2 });
      const top = hits[0] ? `${hits[0].text} (${hits[0].score.toFixed(3)})` : "none";
      console.log(`search "${q}" -> ${top}`);
    }
  } finally {
    loaded.close();
  }
} finally {
  await rf.close();
}
