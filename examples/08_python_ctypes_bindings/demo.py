"""Пример использования Python-пакета rufuzzy (C-ABI v1 через ctypes, 0 зависимостей).

Показывает локальную работу с библиотекой rufuzzy из Python:
  1. Проверка версий, ABI и правил фонетики (`check_version`);
  2. Попарная оценка с профилями `product` и `entity` (бренды EN↔RU, артикулы, предлог «для»);
  3. Сборка, сохранение, загрузка `.rfz` с SHA-256 и многопоточный пакетный поиск `search_batch`.

Запуск из корня репозитория (после `make build-capi`):
    PYTHONPATH=python python3 examples/08_python_ctypes_bindings/demo.py
"""
from __future__ import annotations

import sys
import tempfile
from pathlib import Path

ROOT = Path(__file__).resolve().parents[2]
if str(ROOT / "python") not in sys.path:
    sys.path.insert(0, str(ROOT / "python"))

from rufuzzy import RuFuzzy, RuFuzzyIndex, check_version


def main() -> int:
    info = check_version(min_version="0.5.6", expected_abi=1, expected_rules=11)
    print(
        f"[OK] rufuzzy {info['library_version']} (abi={info['abi_version']}, "
        f"index_schema={info['index_schema_version']}, phonetic_rules={info['phonetic_rules_version']})"
    )

    # 1. Локальная оценка пар (бренды EN↔RU, компактные артикулы и предлог «для»)
    rf = RuFuzzy(profile="product")
    pairs = [
        ("ксяоми", "Xiaomi", 0.95, 1.01),
        ("P-6000", "P6000", 0.99, 1.01),
        ("BM-2300W", "BM2300W", 0.99, 1.01),
        ("подарки для женщин", "подарки женщинам", 0.68, 1.01),
        ("P-6000", "P-7000", 0.0, 0.50),
        ("чехол для Samsung", "Samsung", 0.0, 0.55),
    ]
    print("\n--- Попарная оценка (profile='product') ---")
    for a, b, lo, hi in pairs:
        res = rf.score(a, b)
        ok = lo <= res.score <= hi
        mark = "[OK]" if ok else "[DIFF]"
        print(f"  {mark} {a!r} vs {b!r} -> score={res.score:.3f} (cross={res.breakdown.cross_script:.3f})")

    # Для организаций и ОПФ используется профиль 'entity'
    org_res = rf.score("ООО «ТехноМир»", "Техномир ГК", profile="entity")
    org_mark = "[OK]" if org_res.score >= 0.99 else "[DIFF]"
    print(f"  {org_mark} 'ООО «ТехноМир»' vs 'Техномир ГК' (profile='entity') -> score={org_res.score:.3f}")

    # 2. Локальный байтовый индекс .rfz + многопоточный поиск search_batch
    catalog = [
        "Xiaomi",
        "Grundfos",
        "Kärcher",
        "Nike P-6000",
        "Блендер BM-2300W",
        "iPhone 14",
        "iPhone 15",
    ]
    with tempfile.TemporaryDirectory(prefix="rufuzzy-py-demo-") as tmpdir:
        rfz_path = Path(tmpdir) / "catalog.rfz"
        with RuFuzzyIndex.build(catalog, profile="product") as idx:
            saved_fp = idx.save(rfz_path)
            with RuFuzzyIndex.load(rfz_path) as loaded:
                fp_ok = saved_fp == loaded.fingerprint
                print(
                    f"\n--- Байтовый индекс .rfz (docs={len(loaded)}, "
                    f"sha256={loaded.fingerprint[:12]}..., match={fp_ok}) ---"
                )
                if not fp_ok:
                    print("[DIFF] Отпечаток SHA-256 не совпал после загрузки")
                    return 1
                queries = ["ксяоми", "Nike P6000", "Блендер BM2300W", "грюндфос"]
                batch = loaded.search_batch(queries, top_k=2, workers=2)
                for q, hits in zip(queries, batch):
                    top = hits[0] if hits else None
                    mark = "[OK]" if top and top.score >= 0.80 else "[DIFF]"
                    label = f"{top.text!r} ({top.score:.3f})" if top else "нет"
                    print(f"  {mark} {q!r} -> {label}")

    return 0


if __name__ == "__main__":
    raise SystemExit(main())
