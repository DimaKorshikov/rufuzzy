"""Generate Light and Dark SVG charts for rufuzzy README.md from benchmarks/results.json.

Zero external dependencies (Python stdlib only). Uses the calm editorial palette
shared across the rulemma ecosystem (`kicksharings`). Writes:
  - assets/benchmark-light.svg
  - assets/benchmark-dark.svg
  - assets/pipeline-light.svg
  - assets/pipeline-dark.svg
"""
from __future__ import annotations

import html
import json
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]
ASSETS = ROOT / "assets"
RESULTS_PATH = ROOT / "benchmarks" / "results.json"

THEMES = {
    "light": {
        "bg": "#FAF7F0",
        "card": "#FFFDF9",
        "border": "#E5DEC9",
        "grid": "#EFEADD",
        "ink": "#2E3538",
        "muted": "#6E7470",
        "accent": "#C46542",
        "accent_soft": "#F6E8E0",
        "blue": "#4E7B99",
        "blue_soft": "#E9F0F5",
        "green": "#4F7D63",
        "green_soft": "#E7F0EA",
        "bar_other": "#DDD6C7",
        "bar_other_hi": "#B8B09E",
        "pill_bg": "#F2EDE1",
        "ref_line": "#8A8F8B",
        "warn": "#B84A39",
        "warn_soft": "#F9E6E3",
    },
    "dark": {
        "bg": "#14171A",
        "card": "#1B1F23",
        "border": "#2F353B",
        "grid": "#24292E",
        "ink": "#E7E3DA",
        "muted": "#969B97",
        "accent": "#DF7E58",
        "accent_soft": "#332119",
        "blue": "#74A3C2",
        "blue_soft": "#1B2A35",
        "green": "#77B390",
        "green_soft": "#192B22",
        "bar_other": "#30363C",
        "bar_other_hi": "#485058",
        "pill_bg": "#24292E",
        "ref_line": "#8E9490",
        "warn": "#E07A68",
        "warn_soft": "#381E1B",
    },
}

FONT = "-apple-system, BlinkMacSystemFont, 'Segoe UI', Roboto, Helvetica, Arial, sans-serif"
MONO = "ui-monospace, SFMono-Regular, 'SF Mono', Menlo, Consolas, monospace"


def esc(s: str) -> str:
    return html.escape(s, quote=True)


def render_benchmark(theme_name: str, t: dict[str, str], results: dict) -> str:
    q_by_key = {m["key"]: m for m in results["quality"]}
    s200_by_key = {r["key"]: r for r in results.get("scaling", {}).get("200000", [])}

    has_rufuzzy = "rufuzzy_v01" in q_by_key
    ru_entry = q_by_key.get("rufuzzy_v01")
    ru_ivb = (ru_entry or {}).get("index_vs_brute") or {}
    has_index_mode = bool(has_rufuzzy and ru_ivb and "rufuzzy_v01" in s200_by_key)

    # Row tuple: (mode_key, label, is_main, ov_r5, cr_r5, wd_r5, fpr, p50_ms, peak_rss_mb, is_indexed)
    chart_rows: list[tuple[str, str, bool, float, float, float, float, float | None, float | None, bool]] = []
    ru_ver = "0.2.0"
    scale_ver = ru_ver
    if has_rufuzzy and ru_entry is not None:
        ru_model = str(ru_entry.get("model", "rufuzzy 0.2.0 (Go)"))
        ru_ver = ru_model.split()[1] if ru_model.startswith("rufuzzy ") and len(ru_model.split()) >= 2 else "0.2.0"
        scale_ver = ru_ver
        ru_fpr = float(ru_entry["golden_pairwise"]["fpr_at_080"])
        if has_index_mode:
            s200_ru = s200_by_key["rufuzzy_v01"]
            s200_model = str(s200_ru.get("model", ""))
            if s200_model.startswith("rufuzzy ") and len(s200_model.split()) >= 2:
                scale_ver = s200_model.split()[1]
            g_ivb = ru_ivb.get("golden") or {}
            w_ivb = ru_ivb.get("wikidata_ru_to_en") or {}
            idx_g_r5 = float(g_ivb.get("index_r5", ru_entry["golden_retrieval"]["overall"]["recall_at_5"]))
            idx_cr_r5 = float(g_ivb.get("index_cross_r5", ru_entry["golden_retrieval"]["slices"]["cross_script"]["recall_at_5"]))
            idx_wd_r5 = float(w_ivb.get("index_r5", (ru_entry.get("wikidata_test") or {}).get("cross_en_ru", {}).get("recall_at_5", 0.0)))
            chart_rows.append((
                "rufuzzy_index",
                f"rufuzzy {ru_ver} (Index)",
                True,
                idx_g_r5,
                idx_cr_r5,
                idx_wd_r5,
                ru_fpr,
                float(s200_ru["p50_ms"]),
                float(s200_ru["peak_rss_mb"]),
                True,
            ))
            chart_rows.append((
                "rufuzzy_brute",
                f"rufuzzy {ru_ver} (MatchTopK)",
                False,
                float(ru_entry["golden_retrieval"]["overall"]["recall_at_5"]),
                float(ru_entry["golden_retrieval"]["slices"]["cross_script"]["recall_at_5"]),
                float((ru_entry.get("wikidata_test") or {}).get("cross_en_ru", {}).get("recall_at_5", 0.0)),
                ru_fpr,
                None,
                None,
                False,
            ))
        else:
            chart_rows.append((
                "rufuzzy_v01",
                f"rufuzzy {ru_ver} (Go)",
                True,
                float(ru_entry["golden_retrieval"]["overall"]["recall_at_5"]),
                float(ru_entry["golden_retrieval"]["slices"]["cross_script"]["recall_at_5"]),
                float((ru_entry.get("wikidata_test") or {}).get("cross_en_ru", {}).get("recall_at_5", 0.0)),
                ru_fpr,
                None,
                None,
                False,
            ))

    competitor_spec = [
        ("rapidfuzz_anyascii_ratio", "AnyAscii + RapidFuzz ratio"),
        ("rapidfuzz_wratio", "RapidFuzz WRatio"),
        ("rapidfuzz_ratio", "RapidFuzz ratio"),
        ("rapidfuzz_damerau", "RapidFuzz Damerau-Lev"),
        ("rapidfuzz_jw", "RapidFuzz Jaro-Winkler"),
        ("jellyfish_jw", "jellyfish Jaro-Winkler"),
        ("thefuzz_wratio", "thefuzz WRatio (v0.22)"),
        ("difflib_seq", "difflib (pure Python)"),
        ("ru_metaphone_2002", "RuMetaphone (2002)"),
        ("pg_trgm_py", "3-граммы (Python)"),
        ("sklearn_tfidf_3gram", "sklearn TF-IDF 3-gram"),
    ]
    for key, label in competitor_spec:
        m = q_by_key.get(key)
        if not m:
            continue
        s200 = s200_by_key.get(key)
        chart_rows.append((
            key,
            label,
            False,
            float(m["golden_retrieval"]["overall"]["recall_at_5"]),
            float(m["golden_retrieval"]["slices"]["cross_script"]["recall_at_5"]),
            float((m.get("wikidata_test") or {}).get("cross_en_ru", {}).get("recall_at_5", 0.0)),
            float(m["golden_pairwise"]["fpr_at_080"]),
            float(s200["p50_ms"]) if s200 and s200.get("p50_ms") is not None else None,
            float(s200["peak_rss_mb"]) if s200 and s200.get("peak_rss_mb") is not None else None,
            bool(m.get("indexed")),
        ))

    pw = results["quality"][0]["golden_pairwise"]
    golden_n = pw["pos_n"] + pw["neg_n"]
    row_h = 33
    W = 960
    H = 114 + len(chart_rows) * row_h + 56
    wd_n = results.get("datasets", {}).get("wikidata", {}).get("test_cross_en_ru", 0)

    scale_reused = bool(has_index_mode and scale_ver != ru_ver)
    if has_index_mode:
        idx_wd = chart_rows[0][5]
        idx_fpr = chart_rows[0][6]
        idx_p50 = chart_rows[0][7]
        title_txt = "Качество поиска по названиям и задержка на 200 тыс. строк"
        pill_txt = (
            f"v{ru_ver} · WD {idx_wd:.1f}% · Golden FPR {idx_fpr:.1f}%"
            if scale_reused
            else f"v{ru_ver} · {idx_p50:.2f} мс · WD {idx_wd:.1f}%"
        )
        pill_bg, pill_fg = t["green_soft"], t["green"]
    elif has_rufuzzy:
        ru_wd = float((q_by_key["rufuzzy_v01"].get("wikidata_test") or {}).get("cross_en_ru", {}).get("recall_at_5", 0.0))
        title_txt = "Качество поиска по названиям и задержка на 200 тыс. строк"
        pill_txt = f"rufuzzy · Wikidata RU→EN {ru_wd:.1f}%"
        pill_bg, pill_fg = t["green_soft"], t["green"]
    else:
        max_wd = max(r[5] for r in chart_rows) if chart_rows else 0.0
        title_txt = "Сравнение 10 конкурентов на RU/EN сущностях и 200k каталоге"
        pill_txt = f"EN↔RU у всех: 0.0–{max_wd:.1f}%"
        pill_bg, pill_fg = t["accent_soft"], t["accent"]

    svg_title = f"{title_txt} (rufuzzy v{ru_ver})" if has_rufuzzy else title_txt
    pill_x, pill_w = (644, 292) if has_index_mode else (688, 248)
    pill_cx = pill_x + pill_w // 2
    out: list[str] = [
        f'<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 {W} {H}" width="{W}" height="{H}" role="img" aria-label="{esc(svg_title)}">',
        f"<title>{esc(svg_title)}</title>",
        f'<rect width="{W}" height="{H}" rx="14" fill="{t["bg"]}" stroke="{t["border"]}" stroke-width="1"/>',
        f'<text x="28" y="34" font-family="{FONT}" font-size="16.8" font-weight="700" fill="{t["ink"]}">{esc(title_txt)}</text>',
        f'<text x="28" y="57" font-family="{FONT}" font-size="11.1" fill="{t["muted"]}">Изолированные процессы · Golden ({golden_n} пар) + Wikidata CC0 ({wd_n} test EN↔RU, 0 утечек Q-ID) + Yandex Geo Reviews MIT (200k)</text>',
        f'<rect x="{pill_x}" y="15" width="{pill_w}" height="26" rx="13" fill="{pill_bg}" stroke="{pill_fg}" stroke-opacity="0.35"/>',
        f'<text x="{pill_cx}" y="32" text-anchor="middle" font-family="{FONT}" font-size="11" font-weight="700" fill="{pill_fg}">{esc(pill_txt)}</text>',
    ]

    x_name = 28
    x_bar = 222
    bar_w = 172
    col_cross = 468
    col_wd = 556
    col_fpr = 650
    col_lat = 768
    col_rss = 884
    hy = 86

    n_pos_slices = len(((ru_entry or {}).get("golden_retrieval") or {}).get("slices") or {}) or 5
    slices_word = "среза" if 2 <= (n_pos_slices % 10) <= 4 and not (12 <= (n_pos_slices % 100) <= 14) else "срезов"
    lat_hdr = "200k p50*" if scale_reused else "200k p50"
    rss_hdr = "200k Пик RSS*" if scale_reused else "200k Пик RSS"
    headers = [
        (x_name, "start", "ИНСТРУМЕНТ"),
        (x_bar, "start", f"GOLDEN R@5 ({n_pos_slices} {slices_word})"),
        (col_cross, "middle", "EN↔RU"),
        (col_wd, "middle", "WD RU→EN"),
        (col_fpr, "middle", "GOLDEN FPR"),
        (col_lat, "middle", lat_hdr),
        (col_rss, "middle", rss_hdr),
    ]
    for hx, anchor, title in headers:
        out.append(
            f'<text x="{hx}" y="{hy}" text-anchor="{anchor}" font-family="{FONT}" font-size="10.1" font-weight="700" fill="{t["muted"]}">{esc(title)}</text>'
        )
    out.append(f'<line x1="24" y1="{hy+10}" x2="{W-24}" y2="{hy+10}" stroke="{t["border"]}" stroke-width="1"/>')

    start_y = hy + 18

    for idx, (key, label, is_main, ov_r5, cr_r5, wd_r5, fpr, p50_val, rss_val, is_indexed) in enumerate(chart_rows):
        y = start_y + idx * row_h
        is_brute_ru = key == "rufuzzy_brute"
        if is_main:
            out.append(f'<rect x="20" y="{y-4}" width="{W-40}" height="{row_h-2}" rx="8" fill="{t["accent_soft"]}"/>')
        elif is_brute_ru:
            out.append(f'<rect x="20" y="{y-4}" width="{W-40}" height="{row_h-2}" rx="8" fill="{t["blue_soft"]}" fill-opacity="0.65"/>')
        elif idx % 2 == 1:
            out.append(f'<rect x="20" y="{y-4}" width="{W-40}" height="{row_h-2}" rx="6" fill="{t["card"]}" fill-opacity="0.6"/>')

        name_col = t["accent"] if is_main else (t["blue"] if is_brute_ru else t["ink"])
        fw = "700" if (is_main or is_brute_ru) else "500"
        out.append(f'<text x="{x_name}" y="{y+16}" font-family="{FONT}" font-size="11.5" font-weight="{fw}" fill="{name_col}">{esc(label)}</text>')

        # Golden overall R@5 bar (0..100%)
        out.append(f'<rect x="{x_bar}" y="{y+4}" width="{bar_w}" height="17" rx="4" fill="{t["grid"]}"/>')
        bw = max(4.0, (ov_r5 / 100.0) * bar_w)
        bcol = t["accent"] if is_main else (t["blue"] if (is_indexed or is_brute_ru) else t["bar_other_hi"])
        out.append(f'<rect x="{x_bar}" y="{y+4}" width="{bw:.1f}" height="17" rx="4" fill="{bcol}"/>')
        if (is_main or is_brute_ru) and bw > 56:
            out.append(
                f'<text x="{x_bar + bw - 7:.1f}" y="{y+16}" text-anchor="end" font-family="{MONO}" font-size="10.2" font-weight="700" fill="#FFFFFF">{ov_r5:.1f}%</text>'
            )
        else:
            out.append(
                f'<text x="{x_bar + bw + 6:.1f}" y="{y+16}" font-family="{MONO}" font-size="10.2" font-weight="600" fill="{t["ink"]}">{ov_r5:.1f}%</text>'
            )

        # Cross-script EN<->RU golden pill
        cr_bg = t["green_soft"] if cr_r5 >= 75.0 else t["warn_soft"]
        cr_fg = t["green"] if cr_r5 >= 75.0 else t["warn"]
        out.append(f'<rect x="{col_cross-31}" y="{y+2}" width="62" height="21" rx="10.5" fill="{cr_bg}"/>')
        out.append(f'<text x="{col_cross}" y="{y+16}" text-anchor="middle" font-family="{MONO}" font-size="10.1" font-weight="700" fill="{cr_fg}">{cr_r5:.1f}%</text>')

        # Wikidata CC0 cross-script R@5
        wd_bg = t["green_soft"] if wd_r5 >= 70.0 else t["warn_soft"]
        wd_fg = t["green"] if wd_r5 >= 70.0 else t["warn"]
        out.append(f'<rect x="{col_wd-31}" y="{y+2}" width="62" height="21" rx="10.5" fill="{wd_bg}"/>')
        out.append(f'<text x="{col_wd}" y="{y+16}" text-anchor="middle" font-family="{MONO}" font-size="10.1" font-weight="700" fill="{wd_fg}">{wd_r5:.1f}%</text>')

        # Hard-negative FPR@0.80
        fpr_bg = t["warn_soft"] if fpr >= 25.0 else (t["pill_bg"] if fpr >= 10.0 else t["green_soft"])
        fpr_fg = t["warn"] if fpr >= 25.0 else (t["ink"] if fpr >= 10.0 else t["green"])
        out.append(f'<rect x="{col_fpr-30}" y="{y+2}" width="60" height="21" rx="10.5" fill="{fpr_bg}"/>')
        out.append(f'<text x="{col_fpr}" y="{y+16}" text-anchor="middle" font-family="{MONO}" font-size="10.1" font-weight="700" fill="{fpr_fg}">{fpr:.1f}%</text>')

        # 200k p50 latency & Peak RSS
        if p50_val is not None and rss_val is not None:
            star = "*" if (is_main and scale_reused) else ""
            lat_txt = (f"{p50_val:.0f} мс" if p50_val >= 100 else f"{p50_val:.1f} мс") + star
            lat_col = t["green"] if p50_val < 15.0 else (t["warn"] if p50_val > 80.0 else t["ink"])
            rss_txt = f"{rss_val:.0f} МБ" + star
            rss_col = t["warn"] if rss_val > 200 else t["ink"]
        else:
            lat_txt, lat_col = "—", t["muted"]
            rss_txt, rss_col = "—", t["muted"]
        out.append(f'<text x="{col_lat}" y="{y+16}" text-anchor="middle" font-family="{MONO}" font-size="10.3" font-weight="700" fill="{lat_col}">{lat_txt}</text>')
        out.append(f'<text x="{col_rss}" y="{y+16}" text-anchor="middle" font-family="{MONO}" font-size="10.1" fill="{rss_col}">{rss_txt}</text>')

    by = start_y + len(chart_rows) * row_h + 5
    out.append(f'<rect x="20" y="{by}" width="{W-40}" height="40" rx="10" fill="{t["green_soft"]}" stroke="{t["green"]}" stroke-opacity="0.35"/>')
    if has_index_mode and ru_entry is not None:
        ru_g = float(ru_entry["golden_retrieval"]["overall"]["recall_at_5"])
        ru_fpr = float(ru_entry["golden_pairwise"]["fpr_at_080"])
        ru_wd_blk = ru_entry.get("wikidata_test") or {}
        ru_wd = float(ru_wd_blk.get("cross_en_ru", {}).get("recall_at_5", 0.0))
        ru_wd_fpr = float((ru_wd_blk.get("pairwise") or {}).get("fpr_at_080", 0.0))
        ru_s200 = s200_by_key["rufuzzy_v01"]
        ru_b200 = s200_by_key.get("rufuzzy_v02_batch")
        ru_py = s200_by_key.get("rufuzzy_py_ctypes")
        ru_py_b = s200_by_key.get("rufuzzy_py_batch")
        batch_part = f" · пакет (все ядра): {ru_b200['qps']:.0f} запр/с" if ru_b200 else ""
        go_prefix = (
            f"*200k (замер v{scale_ver}, Go Index): "
            if scale_reused
            else "Go Index (200k, LoadIndex): "
        )
        out.append(
            f'<text x="34" y="{by+16}" font-family="{FONT}" font-size="10.6" font-weight="700" fill="{t["green"]}">'
            f'{go_prefix}p50 = {ru_s200["p50_ms"]:.2f} мс · {ru_s200["qps"]:.0f} запр/с · '
            f'пик {ru_s200["peak_rss_mb"]:.1f} МБ (база {ru_s200["base_rss_mb"]:.1f} МБ){batch_part}</text>'
        )
        if ru_py:
            py_batch_part = f" · пакет {ru_py_b['qps']:.0f} запр/с" if ru_py_b else ""
            py_prefix = f"Python ctypes (v{scale_ver}, 200k): " if scale_reused else "Python ctypes (200k): "
            mtk_prefix = f"MatchTopK (v{ru_ver}): " if scale_reused else "MatchTopK: "
            out.append(
                f'<text x="34" y="{by+32}" font-family="{FONT}" font-size="10.0" fill="{t["ink"]}">'
                f'{py_prefix}p50 = {ru_py["p50_ms"]:.2f} мс · {ru_py["qps"]:.0f} запр/с · '
                f'пик {ru_py["peak_rss_mb"]:.1f} МБ{py_batch_part} · '
                f'{mtk_prefix}Golden {ru_g:.1f}% · WD {ru_wd:.1f}% (FPR {ru_wd_fpr:.1f}%)</text>'
            )
        else:
            out.append(
                f'<text x="34" y="{by+32}" font-family="{FONT}" font-size="10.2" fill="{t["ink"]}">'
                f'Полный перебор MatchTopK (малые каталоги): Golden R@5 = {ru_g:.1f}% (FPR = {ru_fpr:.1f}%) · '
                f'Wikidata RU→EN = {ru_wd:.1f}% (FPR = {ru_wd_fpr:.1f}%)</text>'
            )
    elif has_rufuzzy and ru_entry is not None:
        ru_g = float(ru_entry["golden_retrieval"]["overall"]["recall_at_5"])
        ru_fpr = float(ru_entry["golden_pairwise"]["fpr_at_080"])
        ru_wd_blk = ru_entry.get("wikidata_test") or {}
        ru_wd = float(ru_wd_blk.get("cross_en_ru", {}).get("recall_at_5", 0.0))
        ru_wd_fpr = float((ru_wd_blk.get("pairwise") or {}).get("fpr_at_080", 0.0))
        out.append(
            f'<text x="34" y="{by+16}" font-family="{FONT}" font-size="11.0" font-weight="700" fill="{t["green"]}">'
            f'Go-ядро · Golden R@5 = {ru_g:.1f}% (FPR@0.80 = {ru_fpr:.1f}%) · Wikidata RU→EN = {ru_wd:.1f}% (FPR@0.80 = {ru_wd_fpr:.1f}%)</text>'
        )
        out.append(
            f'<text x="34" y="{by+32}" font-family="{FONT}" font-size="10.3" fill="{t["ink"]}">'
            f'*Этап v0.2.0 добавит инвертированный индекс на байтовых аренах (цель Top-5 на 200k: &lt; 1.5 мс, &lt; 80 МБ RAM) + потоковый CLI.</text>'
        )
    else:
        out.append(
            f'<text x="34" y="{by+16}" font-family="{FONT}" font-size="11.2" font-weight="700" fill="{t["green"]}">'
            f'Целевые ориентиры для rufuzzy v0.1–v0.2 (Go stdlib + байтовые арены):</text>'
        )
        out.append(
            f'<text x="34" y="{by+32}" font-family="{FONT}" font-size="10.4" fill="{t["ink"]}">'
            f'EN↔RU Recall@5: &gt; 75–85% · FPR@0.80: &lt; 10% (защита моделей и коротких пар) · Top-5 на 200k: &lt; 1.5 мс и &lt; 80 МБ RAM</text>'
        )

    out.append("</svg>")
    return "\n".join(out) + "\n"


def render_pipeline(theme_name: str, t: dict[str, str], results: dict | None = None) -> str:
    W, H = 960, 316
    wasm_meta = (results or {}).get("wasm", {})
    wasm_gz = wasm_meta.get("gzip_mib", 1.03)
    wasm_ver = wasm_meta.get("rufuzzy_version") or ""
    ru_q = next((m for m in (results or {}).get("quality", []) if m.get("key") == "rufuzzy_v01"), None)
    q_model = str((ru_q or {}).get("model", ""))
    ver = (
        q_model.split()[1]
        if q_model.startswith("rufuzzy ") and len(q_model.split()) >= 2
        else (wasm_ver or "0.4.3")
    )
    wasm_bullet = (
        f"• WASM ({wasm_gz:.2f} МБ gz, v{wasm_ver})"
        if wasm_ver and wasm_ver != ver
        else f"• WebAssembly ({wasm_gz:.2f} МБ gz)"
    )
    out: list[str] = [
        f'<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 {W} {H}" width="{W}" height="{H}" role="img" aria-label="Этапы поиска rufuzzy v{esc(ver)}">',
        f"<title>Двухступенчатая схема rufuzzy v{esc(ver)}: нормализация, отбор кандидатов (триграммы и фонетика EN↔RU) и точное ранжирование</title>",
        f'<rect width="{W}" height="{H}" rx="14" fill="{t["bg"]}" stroke="{t["border"]}" stroke-width="1"/>',
        f'<text x="28" y="34" font-family="{FONT}" font-size="17" font-weight="700" fill="{t["ink"]}">Как устроен индексный поиск rufuzzy v{esc(ver)}</text>',
        f'<text x="28" y="57" font-family="{FONT}" font-size="11.3" fill="{t["muted"]}">Нормализация, отбор кандидатов по байтовым аренам (0 указателей для GC) и точное ранжирование Top-K.</text>',
        f'<rect x="668" y="15" width="268" height="26" rx="13" fill="{t["blue_soft"]}" stroke="{t["blue"]}" stroke-opacity="0.35"/>',
        f'<text x="802" y="32" text-anchor="middle" font-family="{FONT}" font-size="10.8" font-weight="700" fill="{t["blue"]}">Go stdlib · C-ABI v1 · Python · WASM</text>',
    ]

    boxes = [
        (
            24,
            80,
            204,
            154,
            t["card"],
            t["border"],
            t["muted"],
            "0. НОРМАЛИЗАЦИЯ",
            "Очистка сущности",
            ["• Регистр, ё→е, омоглифы", "• Кавычки и пунктуация", "• Юрсуффиксы: ООО, АО,", "  ПАО, ИП, Ltd, GmbH", "• Числа и единицы (5 kg)"],
        ),
        (
            254,
            80,
            224,
            154,
            t["blue_soft"],
            t["blue"],
            t["blue"],
            "1. ОТБОР · АРЕНА",
            "Отбор ~48 кандидатов",
            ["• 3-грамм индекс на арене", "  (uint32 постинги, 0 GC)", "• RuMetaphone (полный/слова)", "• CrossScriptKeys + 3/4-граммы", "• Отсечение частых (DF cap)", "• Сохранение .rfz + SHA-256"],
        ),
        (
            504,
            80,
            224,
            154,
            t["accent_soft"],
            t["accent"],
            t["accent"],
            "2. РАНЖИРОВАНИЕ",
            "Точная оценка Top-K",
            ["• Взвешенное расстояние OSA", "• Фонетика + веса ЙЦУКЕН", "• Jaro-Winkler и Token-Set", "• Защита чисел, единиц и", "  коротких корней (EN↔RU)", "• Разбор оценки по частям"],
        ),
        (
            754,
            80,
            182,
            154,
            t["green_soft"],
            t["green"],
            t["green"],
            "3. КАНАЛЫ ЗАПУСКА",
            "Go, Python, CLI, WASM",
            ["• Go + Registry (hot-reload)", "• C-ABI v1 и Python ctypes", "• Потоковый CLI (TSV/CSV)", wasm_bullet, "• Save/Load .rfz (SHA-256)", "• PyPI (pip), рецепт conda"],
        ),
    ]

    for x, y, w, h, fill, stroke, kcol, kicker, title, bullets in boxes:
        out.append(f'<rect x="{x}" y="{y}" width="{w}" height="{h}" rx="12" fill="{fill}" stroke="{stroke}" stroke-opacity="0.45"/>')
        out.append(f'<text x="{x+14}" y="{y+22}" font-family="{MONO}" font-size="9.6" font-weight="700" fill="{kcol}">{esc(kicker)}</text>')
        out.append(f'<text x="{x+14}" y="{y+41}" font-family="{FONT}" font-size="13" font-weight="700" fill="{t["ink"]}">{esc(title)}</text>')
        for bi, b in enumerate(bullets):
            out.append(f'<text x="{x+14}" y="{y+64 + bi*15}" font-family="{FONT}" font-size="10.4" fill="{t["ink"]}">{b}</text>')

    for ax in (232, 482, 732):
        ay = 157
        out.append(f'<line x1="{ax}" y1="{ay}" x2="{ax+16}" y2="{ay}" stroke="{t["muted"]}" stroke-width="2"/>')
        out.append(f'<polygon points="{ax+18},{ay} {ax+11},{ay-4.5} {ax+11},{ay+4.5}" fill="{t["muted"]}"/>')

    out.append(f'<rect x="24" y="250" width="912" height="46" rx="10" fill="{t["card"]}" stroke="{t["border"]}"/>')
    out.append(
        f'<text x="38" y="269" font-family="{FONT}" font-size="11.2" font-weight="700" fill="{t["ink"]}">'
        f'Пример:  «ксяоми» / «сяоми» → фонетические варианты → кандидат «Xiaomi» → Top-1</text>'
    )
    out.append(
        f'<text x="38" y="286" font-family="{FONT}" font-size="10.6" fill="{t["muted"]}">'
        f'Контрпример:  «iPhone 14» vs «iPhone 15» или «Омск» vs «Томск» → штраф за конфликт числа/короткого корня → отсечено</text>'
    )

    out.append("</svg>")
    return "\n".join(out) + "\n"


def main() -> int:
    ASSETS.mkdir(parents=True, exist_ok=True)
    results = json.loads(RESULTS_PATH.read_text(encoding="utf-8"))

    for theme_name, palette in THEMES.items():
        (ASSETS / f"benchmark-{theme_name}.svg").write_text(
            render_benchmark(theme_name, palette, results), encoding="utf-8"
        )
        (ASSETS / f"pipeline-{theme_name}.svg").write_text(
            render_pipeline(theme_name, palette, results), encoding="utf-8"
        )
    print(f"[charts] generated Light/Dark SVG assets in {ASSETS}")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
