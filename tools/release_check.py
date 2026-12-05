"""Pre-release consistency & open-source hygiene check for rufuzzy.

Zero external dependencies (Python stdlib only). Checks:
1. Single-source version/ABI/index-schema/phonetic-rules consistency across Go,
   optional Python metadata (v0.3.0+), README.md, and CHANGELOG.md.
2. Synchronization of benchmark numbers between benchmarks/results.json,
   benchmarks/RESULTS.md, and README.md.
3. Keep a Changelog structure (valid headings; dated release header & link for non-dev releases).
4. Repository hygiene (no tracked binaries, build artifacts, secrets, or local absolute paths).
"""
from __future__ import annotations

import hashlib
import json
import os
import re
import subprocess
import sys
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]


def fmt_int(n: int) -> str:
    return f"{n:,}".replace(",", " ")


def check_versions(errors: list[str]) -> tuple[str, int, int, int]:
    version_go = (ROOT / "version.go").read_text(encoding="utf-8")
    m_ver = re.search(r'Version\s*=\s*"([^"]+)"', version_go)
    m_abi = re.search(r"ABIVersion\s*=\s*(\d+)", version_go)
    m_idx = re.search(r"IndexSchemaVersion\s*=\s*(\d+)", version_go)
    m_pho = re.search(r"PhoneticRulesVersion\s*=\s*(\d+)", version_go)
    if not (m_ver and m_abi and m_idx and m_pho):
        errors.append("version.go: missing Version / ABIVersion / IndexSchemaVersion / PhoneticRulesVersion")
        return "", 0, 0, 0

    go_ver = m_ver.group(1)
    go_abi = int(m_abi.group(1))
    go_idx = int(m_idx.group(1))
    go_pho = int(m_pho.group(1))

    # Optional Python metadata checks (active once v0.3.0 Python bindings exist)
    pyp_path = ROOT / "pyproject.toml"
    if pyp_path.exists():
        m_pyp = re.search(r'(?m)^version\s*=\s*"([^"]+)"', pyp_path.read_text(encoding="utf-8"))
        pyp_ver = m_pyp.group(1) if m_pyp else ""
        if pyp_ver != go_ver:
            errors.append(f"Version mismatch: version.go={go_ver!r} != pyproject.toml={pyp_ver!r}")

    py_init_path = ROOT / "python" / "rufuzzy" / "__init__.py"
    if py_init_path.exists():
        py_init_txt = py_init_path.read_text(encoding="utf-8")
        m_init = re.search(r'(?m)^__version__\s*=\s*"([^"]+)"', py_init_txt)
        init_ver = m_init.group(1) if m_init else ""
        if init_ver != go_ver:
            errors.append(f"Version mismatch: version.go={go_ver!r} != python/rufuzzy/__init__.py={init_ver!r}")
        for py_const, go_val in (
            ("EXPECTED_ABI_VERSION", go_abi),
            ("EXPECTED_INDEX_SCHEMA_VERSION", go_idx),
            ("EXPECTED_PHONETIC_RULES_VERSION", go_pho),
        ):
            m_c = re.search(rf"(?m)^{py_const}\s*=\s*(\d+)", py_init_txt)
            if not m_c or int(m_c.group(1)) != go_val:
                errors.append(f"Contract mismatch: version.go={go_val} != python/rufuzzy/__init__.py {py_const}")

    wasm_js_path = ROOT / "wasm" / "rufuzzy.js"
    bridge_go_path = ROOT / "cmd" / "rufuzzy-wasm" / "bridge.go"
    if not wasm_js_path.is_file() or not bridge_go_path.is_file():
        errors.append("Missing required WebAssembly source files: wasm/rufuzzy.js or cmd/rufuzzy-wasm/bridge.go")
    else:
        wasm_js_txt = wasm_js_path.read_text(encoding="utf-8")
        bridge_go = bridge_go_path.read_text(encoding="utf-8")
        m_wapi = re.search(r"WasmAPIVersion\s*=\s*(\d+)", bridge_go)
        go_wapi = int(m_wapi.group(1)) if m_wapi else 0
        for js_const, go_val in (
            ("EXPECTED_WASM_API_VERSION", go_wapi),
            ("EXPECTED_INDEX_SCHEMA_VERSION", go_idx),
            ("EXPECTED_PHONETIC_RULES_VERSION", go_pho),
        ):
            m_c = re.search(rf"(?m)^\s*const\s+{js_const}\s*=\s*(\d+)", wasm_js_txt)
            if not m_c or int(m_c.group(1)) != go_val:
                errors.append(f"Contract mismatch: Go={go_val} != wasm/rufuzzy.js {js_const}")

    conda_recipe = ROOT / "packaging" / "conda-forge" / "recipe.yaml"
    if conda_recipe.is_file():
        m_cf = re.search(r'(?m)^\s*version:\s*"([^"]+)"', conda_recipe.read_text(encoding="utf-8"))
        cf_ver = m_cf.group(1) if m_cf else ""
        if cf_ver != go_ver:
            errors.append(f"Version mismatch: version.go={go_ver!r} != packaging/conda-forge/recipe.yaml={cf_ver!r}")

    readme = (ROOT / "README.md").read_text(encoding="utf-8")
    if go_ver not in readme:
        errors.append(f"README.md does not mention current version {go_ver!r}")

    return go_ver, go_abi, go_idx, go_pho


def check_benchmarks_sync(errors: list[str]) -> None:
    # The renderers import no optional benchmark libraries until a worker is run.
    sys.path.insert(0, str(ROOT / "benchmarks"))
    from compare_models import render_results_md
    from render_charts import THEMES, render_benchmark, render_pipeline

    data = json.loads((ROOT / "benchmarks/results.json").read_text(encoding="utf-8"))
    golden = ROOT / "tests/golden/golden_pairs.tsv"
    if data["input_sha256"][golden.name] != hashlib.sha256(golden.read_bytes()).hexdigest():
        errors.append("Golden pairs changed since the published quality benchmark")
    expected = {"benchmarks/RESULTS.md": render_results_md(data)}
    for theme, palette in THEMES.items():
        expected[f"assets/benchmark-{theme}.svg"] = render_benchmark(theme, palette, data)
        expected[f"assets/pipeline-{theme}.svg"] = render_pipeline(theme, palette, data)
    for rel, rendered in expected.items():
        if (ROOT / rel).read_text(encoding="utf-8") != rendered:
            errors.append(f"{rel} differs from its renderer")

    models = {m["key"]: m for m in data["quality"]}
    readme = (ROOT / "README.md").read_text(encoding="utf-8").splitlines()
    for key in ("rufuzzy_v01", "rapidfuzz_anyascii_ratio", "rapidfuzz_ratio", "rapidfuzz_wratio"):
        model = models[key]
        label = model["model"].removesuffix(" (Go stdlib)")
        wd = model["wikidata_test"]
        if key == "rufuzzy_v01" and model.get("index_vs_brute"):
            ivb = model["index_vs_brute"]
            idx_vals = [
                ivb["wikidata_ru_to_en"]["index_r5"],
                ivb["golden"]["index_cross_r5"],
                wd["pairwise"]["fpr_at_080"],
            ]
            idx_row = f"| {label} (Index) | " + " | ".join(f"{v:.1f}%" for v in idx_vals) + " |"
            brute_vals = [
                wd["cross_en_ru"]["recall_at_5"],
                model["golden_retrieval"]["slices"]["cross_script"]["recall_at_5"],
                wd["pairwise"]["fpr_at_080"],
            ]
            brute_row = f"| {label} (MatchTopK) | " + " | ".join(f"{v:.1f}%" for v in brute_vals) + " |"
            for row in (idx_row, brute_row):
                if row not in readme:
                    errors.append(f"README.md: missing benchmark row {row}")
            continue
        values = [wd["cross_en_ru"]["recall_at_5"], model["golden_retrieval"]["slices"]["cross_script"]["recall_at_5"],
                  wd["pairwise"]["fpr_at_080"]]
        row = "| " + label + " | " + " | ".join(f"{v:.1f}%" for v in values) + " |"
        if row not in readme:
            errors.append(f"README.md: missing benchmark row {row}")


def check_changelog(version: str, errors: list[str]) -> None:
    cl = (ROOT / "CHANGELOG.md").read_text(encoding="utf-8")
    if version.endswith("-dev"):
        if "## [Unreleased]" not in cl:
            errors.append("CHANGELOG.md missing '## [Unreleased]' section for dev version")
        return
    if not re.search(rf"(?m)^## \[{re.escape(version)}\] - \d{{4}}-\d{{2}}-\d{{2}}\s*$", cl):
        errors.append(f"CHANGELOG.md missing dated heading '## [{version}] - YYYY-MM-DD'")
    if not re.search(rf"(?m)^\[{re.escape(version)}\]:\s+https://", cl):
        errors.append(f"CHANGELOG.md missing Keep a Changelog reference link '[{version}]: https://...'")


def check_repo_hygiene(errors: list[str]) -> None:
    try:
        out_tracked = subprocess.check_output(["git", "ls-files", "-z"], cwd=ROOT)
        out_untracked = subprocess.check_output(
            ["git", "ls-files", "-z", "--others", "--exclude-standard"], cwd=ROOT
        )
        seen: set[str] = set()
        files: list[str] = []
        for raw in (out_tracked, out_untracked):
            for entry in raw.split(b"\x00"):
                if entry:
                    rel = os.fsdecode(entry)
                    if rel not in seen:
                        seen.add(rel)
                        files.append(rel)
    except Exception as exc:
        errors.append(f"git ls-files failed; repository hygiene cannot be verified: {exc}")
        return

    forbidden_prefixes = ("private/", "benchmarks/data/", "benchmarks/cache/", "bin/", "build/", "dist/")
    forbidden_names = {"AGENTS.md", "CLAUDE.md", "GEMINI.md"}
    forbidden_suffixes = (".so", ".dylib", ".dll", ".wasm", ".pyc", ".egg-info")
    path_leak_re = re.compile(r"(/home/[a-zA-Z0-9._-]+/|/Users/[a-zA-Z0-9._-]+/|C:\\Users\\)")
    secret_patterns = [
        ("private key block", re.compile(r"-----BEGIN [A-Z0-9 ]*PRIVATE KEY-----")),
        ("GitHub token", re.compile(r"\b(?:ghp_[A-Za-z0-9]{20,}|github_pat_[A-Za-z0-9_]{20,})\b")),
        ("API live key", re.compile(r"\brlm_live_[A-Za-z0-9_-]{12,}\b")),
        ("cloud key", re.compile(r"\b(?:AKIA[0-9A-Z]{16}|AIza[0-9A-Za-z_-]{35})\b")),
    ]

    for rel in files:
        p = ROOT / rel
        if (
            rel.startswith(forbidden_prefixes)
            or p.name in forbidden_names
            or p.name.startswith(".env")
            or rel.endswith(forbidden_suffixes)
        ):
            errors.append(f"Forbidden file tracked in git: {rel}")
            continue
        if rel.endswith((".gz", ".png", ".jpg", ".wasm")):
            continue
        if not p.is_file():
            continue
        try:
            text = p.read_text(encoding="utf-8")
        except UnicodeDecodeError:
            continue
        m = path_leak_re.search(text)
        if m:
            errors.append(f"Local absolute path leak in {rel}: {m.group(0)!r}")
        for label, pat in secret_patterns:
            if pat.search(text):
                errors.append(f"Potential secret ({label}) detected in tracked file: {rel}")


def main() -> int:
    errors: list[str] = []
    version, abi, idx_schema, phonetic_ver = check_versions(errors)
    check_benchmarks_sync(errors)
    check_changelog(version, errors)
    check_repo_hygiene(errors)

    if errors:
        print(f"[release-check] FAILED ({len(errors)} issue(s)):", file=sys.stderr)
        for err in errors:
            print(f"  - {err}", file=sys.stderr)
        return 1

    print(
        f"[release-check] OK: version={version}, abi={abi}, index_schema={idx_schema}, "
        f"phonetic_rules={phonetic_ver} (README/CHANGELOG/benchmarks/hygiene verified)"
    )
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
