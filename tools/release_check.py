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
import math
import os
import re
import subprocess
import sys
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]


def _ru_plural(n: int, one: str, few: str, many: str) -> str:
    n_abs = abs(n)
    mod10, mod100 = n_abs % 10, n_abs % 100
    if mod10 == 1 and mod100 != 11:
        return one
    if 2 <= mod10 <= 4 and not (12 <= mod100 <= 14):
        return few
    return many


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
        cf_txt = conda_recipe.read_text(encoding="utf-8")
        m_cf = re.search(r'(?m)^\s*version:\s*"([^"]+)"', cf_txt)
        cf_ver = m_cf.group(1) if m_cf else ""
        if cf_ver != go_ver:
            errors.append(f"Version mismatch: version.go={go_ver!r} != packaging/conda-forge/recipe.yaml={cf_ver!r}")
        cf_rules = [int(m_r.group(1)) for m_r in re.finditer(r"expected_rules\s*=\s*(\d+)", cf_txt)]
        if not cf_rules:
            errors.append(f"packaging/conda-forge/recipe.yaml: missing expected_rules={go_pho} contract assertion")
        elif any(v != go_pho for v in cf_rules):
            errors.append(f"Contract mismatch: recipe.yaml expected_rules={cf_rules} != {go_pho}")

    for wf_rel in (".github/workflows/ci.yml", ".github/workflows/release-pypi.yml"):
        wf_path = ROOT / wf_rel
        if wf_path.is_file():
            wf_txt = wf_path.read_text(encoding="utf-8")
            rules_hits = [int(m.group(1)) for m in re.finditer(r"expected_rules\s*=\s*(\d+)", wf_txt)]
            if not rules_hits:
                errors.append(f"{wf_rel}: missing expected_rules={go_pho} contract assertion")
            elif any(v != go_pho for v in rules_hits):
                errors.append(f"{wf_rel}: stale expected_rules={rules_hits} (want {go_pho})")

    readme = (ROOT / "README.md").read_text(encoding="utf-8")
    if go_ver not in readme:
        errors.append(f"README.md does not mention current version {go_ver!r}")

    return go_ver, go_abi, go_idx, go_pho


def check_benchmarks_sync(version: str, errors: list[str]) -> None:
    # The renderers import no optional benchmark libraries until a worker is run.
    sys.path.insert(0, str(ROOT / "benchmarks"))
    from compare_models import QUALITY_WORKERS, SCALE_WORKERS, render_results_md
    from render_charts import THEMES, render_benchmark, render_pipeline

    data = json.loads((ROOT / "benchmarks/results.json").read_text(encoding="utf-8"))
    golden = ROOT / "tests/golden/golden_pairs.tsv"
    if data["input_sha256"][golden.name] != hashlib.sha256(golden.read_bytes()).hexdigest():
        errors.append("Golden pairs changed since the published quality benchmark")
    tsv_neg_n = sum(
        1 for ln in golden.read_text(encoding="utf-8").splitlines()
        if ln and not ln.startswith("#") and ln.split("\t", 1)[0] == "0"
    )
    ru_gp = next((m.get("golden_pairwise") for m in data["quality"] if m.get("key") == "rufuzzy_v01"), None) or {}
    if ru_gp.get("neg_n") != tsv_neg_n:
        errors.append(f"results.json golden_pairwise.neg_n={ru_gp.get('neg_n')!r} != TSV negative rows ({tsv_neg_n})")
    expected = {"benchmarks/RESULTS.md": render_results_md(data)}
    for theme, palette in THEMES.items():
        expected[f"assets/benchmark-{theme}.svg"] = render_benchmark(theme, palette, data)
        expected[f"assets/pipeline-{theme}.svg"] = render_pipeline(theme, palette, data)
    for rel, rendered in expected.items():
        if (ROOT / rel).read_text(encoding="utf-8") != rendered:
            errors.append(f"{rel} differs from its renderer")

    models = {m["key"]: m for m in data["quality"]}
    readme_text = (ROOT / "README.md").read_text(encoding="utf-8")
    readme = readme_text.splitlines()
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

    # Hard release freshness gate: non-dev releases MUST have benchmarks, SVGs, and README
    # measured and rendered for the EXACT current version (never carrying over stale versions).
    if version and not version.endswith("-dev"):
        svgs = {
            f"assets/{kind}-{theme}.svg": (ROOT / f"assets/{kind}-{theme}.svg").read_text(encoding="utf-8")
            for theme in THEMES
            for kind in ("benchmark", "pipeline")
        }
        validate_release_freshness(
            version,
            data,
            svgs,
            readme_text,
            errors,
            required_quality_keys=tuple(QUALITY_WORKERS),
            required_scale_keys=tuple(SCALE_WORKERS),
        )


def _is_positive_finite(val: object) -> bool:
    return isinstance(val, (int, float)) and not isinstance(val, bool) and math.isfinite(val) and val > 0


def _fmt_spaced_float(val: float, decimals: int = 1) -> str:
    s = f"{val:,.{decimals}f}"
    return s.replace(",", " ")


def _split_srcset_candidates(srcset_value: str) -> list[str]:
    """Split an HTML srcset attribute into individual URLs (preserving commas in data: URIs)."""
    candidates: list[str] = []
    cur: list[str] = []
    i = 0
    n = len(srcset_value)
    while i < n:
        ch = srcset_value[i]
        if ch == ",":
            token = "".join(cur).strip()
            if token.lower().startswith("data:") and not re.search(r"\s+\S+$", token):
                cur.append(ch)
            else:
                if token:
                    candidates.append(token.split()[0])
                cur = []
        else:
            cur.append(ch)
        i += 1
    tail = "".join(cur).strip()
    if tail:
        candidates.append(tail.split()[0])
    return candidates


def _check_readme_asset_urls(version: str, readme_text: str, errors: list[str]) -> None:
    """Validate every <img src> and <source srcset> candidate and repo tag URL in README.md."""
    repo_tag_re = re.compile(
        r"https://(?:raw\.githubusercontent\.com/DimaKorshikov/rufuzzy|github\.com/DimaKorshikov/rufuzzy/(?:blob|tree))/([^/\s\"')>]+)"
    )
    for m in repo_tag_re.finditer(readme_text):
        ref = m.group(1)
        if re.fullmatch(r"v\d+\.\d+\.\d+", ref) and ref != f"v{version}":
            errors.append(f"README.md: stale GitHub asset/repo URL ref {ref!r} (expected 'v{version}')")

    expected_assets = {
        "cover.jpg",
        "benchmark-light.svg",
        "benchmark-dark.svg",
        "pipeline-light.svg",
        "pipeline-dark.svg",
    }
    seen_assets: set[str] = set()
    img_src_re = re.compile(r'<img\b[^>]*\bsrc="([^"]+)"', re.IGNORECASE)
    srcset_re = re.compile(r'<source\b[^>]*\bsrcset="([^"]+)"', re.IGNORECASE)

    urls: list[tuple[str, str]] = [("img src", m.group(1).strip()) for m in img_src_re.finditer(readme_text)]
    for m in srcset_re.finditer(readme_text):
        for cand in _split_srcset_candidates(m.group(1)):
            urls.append(("source srcset", cand))

    for kind, url in urls:
        m_abs = re.match(
            r"^https://raw\.githubusercontent\.com/DimaKorshikov/rufuzzy/([^/]+)/assets/([^/?#]+)$",
            url,
        )
        if m_abs:
            ref, fname = m_abs.group(1), m_abs.group(2)
            if ref != f"v{version}":
                errors.append(
                    f"README.md: {kind} references stale asset URL {url!r} (expected tag 'v{version}')"
                )
            seen_assets.add(fname)
            continue
        if url.startswith("assets/"):
            seen_assets.add(url.removeprefix("assets/"))
            continue
        if "/assets/" in url and "DimaKorshikov/rufuzzy" in url:
            errors.append(f"README.md: {kind} uses unexpected asset URL format {url!r}")

    missing_assets = sorted(expected_assets - seen_assets)
    if missing_assets:
        errors.append(f"README.md: missing expected asset reference(s) {missing_assets}")


def validate_release_freshness(
    version: str,
    data: dict,
    svgs: dict[str, str],
    readme_text: str,
    errors: list[str],
    *,
    required_quality_keys: tuple[str, ...] | None = None,
    required_scale_keys: tuple[str, ...] | None = None,
) -> None:
    """Enforce that benchmarks, SVGs, and README reflect the exact target release version."""
    if required_quality_keys is None or required_scale_keys is None:
        bench_dir = str(ROOT / "benchmarks")
        if bench_dir not in sys.path:
            sys.path.insert(0, bench_dir)
        from compare_models import QUALITY_WORKERS, SCALE_WORKERS

        if required_quality_keys is None:
            required_quality_keys = tuple(QUALITY_WORKERS)
        if required_scale_keys is None:
            required_scale_keys = tuple(SCALE_WORKERS)

    expected_prefix = f"rufuzzy {version} "
    stage = str(data.get("stage", ""))
    if "перенесено с" in stage.lower():
        errors.append(
            f"benchmarks/results.json: stage indicates reused scaling ({stage!r}); "
            f"re-run full benchmarks for {version}"
        )
    stage_versions = sorted(set(re.findall(r"\b(\d+\.\d+\.\d+)\b", stage)))
    if version not in stage_versions or any(v != version for v in stage_versions):
        errors.append(
            f"benchmarks/results.json: stage {stage!r} must reference only version {version!r} (found {stage_versions})"
        )

    models = {m["key"]: m for m in (data.get("quality") or [])}
    for req_qk in required_quality_keys:
        if req_qk not in models:
            errors.append(f"benchmarks/results.json: quality missing required worker {req_qk!r}")
    ru_quality = models.get("rufuzzy_v01") or {}
    q_model = str(ru_quality.get("model", ""))
    if not q_model.startswith(expected_prefix):
        errors.append(
            f"benchmarks/results.json: quality model {q_model!r} is stale (expected prefix {expected_prefix!r})"
        )

    scaling = data.get("scaling") or {}
    required_sizes = ("10000", "50000", "200000")
    for sz in required_sizes:
        rows = scaling.get(sz)
        if not rows:
            errors.append(f"benchmarks/results.json: missing required scaling size {sz!r}")
            continue
        by_key = {str(r.get("key", "")): r for r in rows}
        for req_k in required_scale_keys:
            if req_k not in by_key:
                errors.append(f"benchmarks/results.json: scaling[{sz}] missing required worker {req_k!r}")
    for size_key, rows in sorted(scaling.items()):
        for row_item in rows:
            if str(row_item.get("key", "")).startswith("rufuzzy"):
                s_model = str(row_item.get("model", ""))
                if not s_model.startswith(expected_prefix):
                    errors.append(
                        f"benchmarks/results.json: scaling[{size_key}] model {s_model!r} is stale "
                        f"(expected prefix {expected_prefix!r})"
                    )

    go_comp = data.get("go_competitors") or {}
    go_rows = go_comp.get("rows") or []
    required_go_prefixes = ("rufuzzy ", "agnivade/levenshtein", "lithammer/fuzzysearch", "sahilm/fuzzy")
    if not go_comp or not go_rows:
        errors.append("benchmarks/results.json: missing or empty go_competitors.rows")
    else:
        if go_comp.get("rufuzzy_version") != version:
            errors.append(
                f"benchmarks/results.json: go_competitors.rufuzzy_version={go_comp.get('rufuzzy_version')!r} != {version!r}"
            )
        seen_go: set[str] = set()
        for row_item in go_rows:
            name = str(row_item.get("name", ""))
            for pref in required_go_prefixes:
                if name.startswith(pref):
                    seen_go.add(pref)
            if name.startswith("rufuzzy "):
                if not name.startswith(expected_prefix):
                    errors.append(f"benchmarks/results.json: go_competitors row {name!r} is stale (expected {version!r})")
                cross_val = str(row_item.get("cross_script", ""))
                pcts = re.findall(r"(\d+\.\d+)%", cross_val)
                if pcts and ru_quality.get("wikidata_test") and ru_quality.get("index_vs_brute"):
                    exp_idx = f"{ru_quality['index_vs_brute']['wikidata_ru_to_en']['index_r5']:.1f}"
                    exp_brute = f"{ru_quality['wikidata_test']['cross_en_ru']['recall_at_5']:.1f}"
                    if pcts != [exp_idx, exp_brute]:
                        errors.append(
                            f"benchmarks/results.json: go_competitors cross_script {cross_val!r} != quality ({exp_idx}% / {exp_brute}%)"
                        )
        for pref in required_go_prefixes:
            if pref not in seen_go:
                errors.append(f"benchmarks/results.json: go_competitors.rows missing entry matching {pref!r}")

    wasm_blk = data.get("wasm") or {}
    wasm_cats = {int(c["size"]): c for c in (wasm_blk.get("catalogs") or []) if "size" in c}
    if not wasm_blk:
        errors.append("benchmarks/results.json: missing wasm block")
    else:
        if wasm_blk.get("rufuzzy_version") != version:
            errors.append(
                f"benchmarks/results.json: wasm.rufuzzy_version={wasm_blk.get('rufuzzy_version')!r} != {version!r}"
            )
        if not _is_positive_finite(wasm_blk.get("node_init_ms")):
            errors.append(
                f"benchmarks/results.json: wasm.node_init_ms must be a finite number > 0 (got {wasm_blk.get('node_init_ms')!r})"
            )
        if not _is_positive_finite(wasm_blk.get("chromium_init_ms")):
            errors.append(
                f"benchmarks/results.json: wasm.chromium_init_ms must be a finite number > 0 "
                f"(got {wasm_blk.get('chromium_init_ms')!r}; run bench_wasm.py with Playwright)"
            )
        for req_wsz in (10000, 50000):
            if req_wsz not in wasm_cats:
                errors.append(f"benchmarks/results.json: wasm.catalogs missing required size {req_wsz}")

    pg_blk = data.get("pg_trgm") or {}
    pg_modes = {m["key"]: m for m in (pg_blk.get("modes") or []) if "key" in m}
    if not pg_blk or not pg_modes:
        errors.append("benchmarks/results.json: missing pg_trgm reference block")
    else:
        for req_pg in ("pg_trgm_gin", "pg_trgm_gist"):
            if req_pg not in pg_modes:
                errors.append(f"benchmarks/results.json: pg_trgm.modes missing required mode {req_pg!r}")

    svg_ver_re = re.compile(r"\b(?:rufuzzy\s+|v)(\d+\.\d+\.\d+)\b", re.IGNORECASE)
    title_re = re.compile(r"<title>([^<]+)</title>", re.IGNORECASE)
    for rel, svg_text in sorted(svgs.items()):
        if f"v{version}" not in svg_text and f"rufuzzy {version}" not in svg_text:
            errors.append(f"{rel}: does not display current release version {version!r}")
        m_title = title_re.search(svg_text)
        if not m_title or (f"v{version}" not in m_title.group(1) and f"rufuzzy {version}" not in m_title.group(1)):
            errors.append(f"{rel}: <title> does not contain current release version {version!r}")
        stale_in_svg = sorted({m.group(1) for m in svg_ver_re.finditer(svg_text) if m.group(1) != version})
        if stale_in_svg:
            errors.append(f"{rel}: contains stale rufuzzy version label(s) {stale_in_svg} (expected {version!r})")

    _check_readme_asset_urls(version, readme_text, errors)

    readme_version_patterns = [
        ("rufuzzy X.Y.Z", re.compile(r"(?i)\brufuzzy\s+(\d+\.\d+\.\d+)\b")),
        ("stale benchmark note", re.compile(r"(?i)(?:замер\s+v?|перенесены\s+с[^)\n]{0,40})(\d+\.\d+\.\d+)")),
        ("GitHub release tag/badge", re.compile(r"(?:releases/tag/v|badge/release-v)(\d+\.\d+\.\d+)")),
        ("Go install/get tag", re.compile(r"github\.com/DimaKorshikov/rufuzzy(?:/[^\s`\"')]+)?@v(\d+\.\d+\.\d+)")),
        ("Python min_version", re.compile(r'min_version="(\d+\.\d+\.\d+)"')),
        ("README version header/prose", re.compile(r"(?i)(?:<sub>v|в\s+версии\s+`?v?|Version\s+)(\d+\.\d+\.\d+)")),
        ("WASM version", re.compile(r"(?i)rufuzzy\.wasm`?\s+(?:в\s+)?v(\d+\.\d+\.\d+)\b")),
    ]
    for label, pat in readme_version_patterns:
        stale = sorted({m.group(1) for m in pat.finditer(readme_text) if m.group(1) != version})
        if stale:
            errors.append(f"README.md: stale {label} version(s) {stale} (expected {version!r})")

    # Verify ALL 11 rows of the README 200k table stay synced with benchmarks/results.json
    rows_200k = {r["key"]: r for r in (scaling.get("200000") or [])}
    ru_scaling_checks = [
        ("rufuzzy_v01", f"rufuzzy {version} Index (Go, 1 поток)", True),
        ("rufuzzy_v02_batch", f"rufuzzy {version} Index batch (Go, 32 ядра)", False),
        ("rufuzzy_py_ctypes", f"rufuzzy {version} Python ctypes (1 поток)", True),
        ("rufuzzy_py_batch", f"rufuzzy {version} Python batch (32 ядра)", False),
    ]
    for key, label, has_p50 in ru_scaling_checks:
        r = rows_200k.get(key)
        if not r:
            continue
        build_s = fmt_int(round(r["build_ms"]))
        load_s = fmt_int(round(r["load_ms"]))
        p50_s = f"{r['p50_ms']:.2f} мс" if has_p50 else "—"
        p99_s = f"{r['p99_ms']:.2f} мс" if has_p50 else "—"
        qps_s = f"{_fmt_spaced_float(r['qps'], 1)} запр/с"
        hit_s = f"{r['top5_hit_pct']:.0f}%"
        rss_s = f"{r['base_rss_mb']:.1f} / {r['peak_rss_mb']:.1f} МБ"
        expected_row = (
            f"| {label} | {r['n_queries']} | {build_s} / {load_s} мс | "
            f"{p50_s} | {p99_s} | {qps_s} | {hit_s} | {rss_s} |"
        )
        if expected_row not in readme_text:
            errors.append(f"README.md: missing or stale 200k row {expected_row}")

    comp_scaling_checks = [
        ("rapidfuzz_anyascii_ratio", "AnyAscii + RapidFuzz ratio", True),
        ("rapidfuzz_wratio", "RapidFuzz WRatio (1 поток)", True),
        ("rapidfuzz_cdist_mc", "RapidFuzz WRatio cdist (32 ядра)", False),
        ("ru_metaphone_2002", "RuMetaphone (2002, Python)", True),
    ]
    for key, label, has_p50 in comp_scaling_checks:
        r = rows_200k.get(key)
        if not r:
            continue
        build_s = fmt_int(round(r["build_ms"]))
        p50_s = f"{_fmt_spaced_float(r['p50_ms'], 2)} мс" if has_p50 else "—"
        p99_s = f"{_fmt_spaced_float(r['p99_ms'], 2)} мс" if has_p50 else "—"
        qps_s = f"{_fmt_spaced_float(r['qps'], 1)} запр/с"
        hit_s = f"{r['top5_hit_pct']:.0f}%"
        rss_s = f"{r['base_rss_mb']:.1f} / {r['peak_rss_mb']:.1f} МБ"
        expected_row = (
            f"| {label} | {r['n_queries']} | {build_s} мс / — | "
            f"{p50_s} | {p99_s} | {qps_s} | {hit_s} | {rss_s} |"
        )
        if expected_row not in readme_text:
            errors.append(f"README.md: missing or stale 200k competitor row {expected_row}")

    if pg_modes:
        pg_ver = pg_blk.get("pg_version", "PostgreSQL 17.10")
        s_date = data.get("scaling_date") or data.get("date")
        pg_is_current = bool(
            pg_blk.get("date")
            and pg_blk.get("date") == s_date
            and pg_blk.get("rufuzzy_version") == version
        )
        suffix = "" if pg_is_current else ", архив"
        for pg_key, mode_lbl in (("pg_trgm_gin", "GIN %"), ("pg_trgm_gist", "GiST KNN")):
            pm = pg_modes.get(pg_key)
            if not pm:
                continue
            expected_pg = (
                f"| {pg_ver} pg_trgm ({mode_lbl}{suffix}) | {pm.get('n_queries', pg_blk.get('n_queries', 100))} | "
                f"{fmt_int(round(pm['build_ms']))} мс / БД | {pm['p50_ms']:.2f} мс | {pm['p99_ms']:.2f} мс | "
                f"{_fmt_spaced_float(pm['qps'], 1)} запр/с | {pm['top5_hit_pct']:.0f}% | {pm['index_mb']:.1f} МБ индекс |"
            )
            if expected_pg not in readme_text:
                errors.append(f"README.md: missing or stale 200k PostgreSQL row {expected_pg}")

    go_lev = next((r for r in go_rows if str(r.get("name", "")).startswith("agnivade/levenshtein")), None)
    if go_lev:
        expected_lev = (
            f"| {go_lev['name']} (Go, O(N)) | {go_lev['n_queries']} | — | "
            f"{go_lev['p50_200k_ms']:.2f} мс | — | {_fmt_spaced_float(go_lev['qps'], 1)} запр/с | "
            f"{go_lev['top5_hit_pct']:.0f}% | — |"
        )
        if expected_lev not in readme_text:
            errors.append(f"README.md: missing or stale 200k Go competitor row {expected_lev}")

    # Verify top header subtitle, overview table rows, WASM badges, and caveat #3 stay synced
    r_go = rows_200k.get("rufuzzy_v01")
    r_gob = rows_200k.get("rufuzzy_v02_batch")
    r_py = rows_200k.get("rufuzzy_py_ctypes")
    r_pyb = rows_200k.get("rufuzzy_py_batch")
    r_any = rows_200k.get("rapidfuzz_anyascii_ratio")
    r_wr = rows_200k.get("rapidfuzz_wratio")
    r_cd = rows_200k.get("rapidfuzz_cdist_mc")
    if r_go and r_py and wasm_blk and ru_quality.get("wikidata_test") and ru_quality.get("index_vs_brute"):
        idx_r5 = ru_quality["index_vs_brute"]["wikidata_ru_to_en"]["index_r5"]
        brute_r5 = ru_quality["wikidata_test"]["cross_en_ru"]["recall_at_5"]
        gp = ru_quality.get("golden_pairwise")
        if not isinstance(gp, dict) or not isinstance(gp.get("neg_n"), int) or isinstance(gp.get("neg_n"), bool) or gp["neg_n"] <= 0:
            errors.append("results.json: missing or invalid integer golden_pairwise.neg_n")
        elif not isinstance(gp.get("fp_at_080"), int) or isinstance(gp.get("fp_at_080"), bool) or gp["fp_at_080"] < 0:
            errors.append("results.json: missing or invalid integer golden_pairwise.fp_at_080")
        else:
            neg_n = gp["neg_n"]
            fp_n = gp["fp_at_080"]
            fp_label = _ru_plural(fp_n, "ложное совпадение", "ложных совпадения", "ложных совпадений")
            neg_label = "отрицательной пары" if (abs(neg_n) % 10 == 1 and abs(neg_n) % 100 != 11) else "отрицательных пар"
            expected_sub = (
                f"v{version} · pip install rufuzzy (Linux/macOS/Windows, 0 зависимостей) · "
                f"{idx_r5:.1f}% RU→EN R@5 в индексе ({brute_r5:.1f}% в полном переборе) на Wikidata · "
                f"{fp_n} {fp_label} из {neg_n} {neg_label} · "
                f"200k: {r_go['p50_ms']:.2f} мс Go / {r_py['p50_ms']:.2f} мс Python · "
                f"WASM {wasm_blk['gzip_mib']:.2f} МБ gzip"
            )
            if expected_sub not in readme_text:
                errors.append(f"README.md: missing or stale header subtitle metrics {expected_sub!r}")

    if all((r_go, r_gob, r_py, r_pyb, r_any, r_wr, r_cd)):
        expected_ov_200k = (
            f"| Поиск по 200 тыс. записей | {r_any['p50_ms']:.2f}–{r_wr['p50_ms']:.1f} мс "
            f"(пакет {r_cd['qps']:.1f} запр/с, пик {r_cd['peak_rss_mb']:.1f} МБ) | "
            f"Go: {r_go['p50_ms']:.2f} мс, пик {r_go['peak_rss_mb']:.1f} МБ "
            f"(пакет {fmt_int(round(r_gob['qps']))} запр/с) · "
            f"Python: {r_py['p50_ms']:.2f} мс (пакет {fmt_int(round(r_pyb['qps']))} запр/с) |"
        )
        if expected_ov_200k not in readme_text:
            errors.append(f"README.md: missing or stale overview 200k row {expected_ov_200k}")

    if r_go and r_go.get("file_mb") is not None:
        expected_rfz_note = f"индекса `.rfz` (`{r_go['file_mb']:.1f} МБ`, `LoadIndex` за {fmt_int(round(r_go['load_ms']))} мс в Go"
        if expected_rfz_note not in readme_text:
            errors.append(f"README.md: missing or stale caveat #3 .rfz note {expected_rfz_note!r}")
        expected_build_note = f"сборка индекса из текста `BuildIndex` занимает ~{r_go['build_ms'] / 1000.0:.1f} с в Go"
        if expected_build_note not in readme_text:
            errors.append(f"README.md: missing or stale caveat #3 BuildIndex note {expected_build_note!r}")

    # Verify size-bound WASM metrics and EVERY gzip size occurrence in README.md
    if wasm_blk:
        gz = wasm_blk["gzip_mib"]
        gz_str = f"{gz:.2f}"
        wasm_badge = f"WASM-{gz_str}%20MB%20gzip"
        if wasm_badge not in readme_text:
            errors.append(f"README.md: missing or stale WASM badge {wasm_badge!r}")
        for m_gz in re.finditer(r"(\d+\.\d+)(?:\s|%20)+(?:МБ|MB)(?:\s|%20)+`?gzip", readme_text, re.IGNORECASE):
            if m_gz.group(1) != gz_str:
                errors.append(
                    f"README.md: stale WASM gzip size {m_gz.group(0)!r} (expected {gz_str})"
                )
        for required_gz_ctx in (
            f'alt="WebAssembly {gz_str} MB gzip"',
            f"компактный бинарник `{gz_str} МБ gzip`",
            f"WebAssembly: браузер и Node.js ({gz_str} МБ gzip,",
            f"WebAssembly ({gz_str} МБ gzip, -trimpath)",
        ):
            if required_gz_ctx not in readme_text:
                errors.append(f"README.md: missing or stale WASM size mention {required_gz_ctx!r}")
        if (
            _is_positive_finite(wasm_blk.get("node_init_ms"))
            and _is_positive_finite(wasm_blk.get("chromium_init_ms"))
            and 10000 in wasm_cats
            and 50000 in wasm_cats
        ):
            expected_ov_wasm = (
                f"| Браузер и Node.js (WASM) | Нет единого офлайн-индекса с русской фонетикой | "
                f"`rufuzzy.wasm` {gz:.2f} МБ gzip (старт {wasm_blk['node_init_ms']:.1f} мс в Node.js V8 / "
                f"{wasm_blk['chromium_init_ms']:.1f} мс в Chromium · "
                f"10k за {wasm_cats[10000]['p50_ms']:.2f} мс / 50k за {wasm_cats[50000]['p50_ms']:.2f} мс) |"
            )
            if expected_ov_wasm not in readme_text:
                errors.append(f"README.md: missing or stale overview WASM row {expected_ov_wasm}")
        wasm_hdr = (
            f"(`rufuzzy.wasm` v{version}: {wasm_blk['raw_mib']:.2f} МБ без сжатия / "
            f"{gz:.2f} МБ `gzip -9`)"
        )
        if wasm_hdr not in readme_text:
            errors.append(f"README.md: missing or stale WASM size clause {wasm_hdr!r}")
        if _is_positive_finite(wasm_blk.get("node_init_ms")) and _is_positive_finite(wasm_blk.get("chromium_init_ms")):
            init_clause = (
                f"первый запуск занимает {wasm_blk['node_init_ms']:.1f} мс в Node.js v22 (V8) "
                f"и {wasm_blk['chromium_init_ms']:.1f} мс в браузере Chromium"
            )
            if init_clause not in readme_text:
                errors.append(f"README.md: missing or stale WASM cold-start clause {init_clause!r}")
        if 10000 in wasm_cats:
            c10 = wasm_cats[10000]
            c10_clause = (
                f"на 10 000 организаций составляет p50 = {c10['p50_ms']:.2f} мс "
                f"(`.rfz` {c10['rfz_mib']:.2f} МБ, загрузка из памяти {round(c10['load_ms'])} мс, "
                f"Top-5 hit = {c10['top5_hit_pct']:.0f}%)"
            )
            if c10_clause not in readme_text:
                errors.append(f"README.md: missing or stale WASM 10k clause {c10_clause!r}")
        if 50000 in wasm_cats:
            c50 = wasm_cats[50000]
            c50_clause = (
                f"на 50 000 организаций — p50 = {c50['p50_ms']:.2f} мс "
                f"(`.rfz` {c50['rfz_mib']:.2f} МБ, загрузка {round(c50['load_ms'])} мс, "
                f"Top-5 hit = {c50['top5_hit_pct']:.0f}%)"
            )
            if c50_clause not in readme_text:
                errors.append(f"README.md: missing or stale WASM 50k clause {c50_clause!r}")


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
    check_benchmarks_sync(version, errors)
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
