"""Fetch and prepare open-licensed benchmark datasets for rufuzzy (Gate 0+).

Downloaded files are stored strictly under benchmarks/data/ (gitignored) so the
MIT repository stays lightweight and free of third-party corpus dumps.

Datasets & Licenses:
  1. Wikidata Entities & Aliases (CC0 1.0 Public Domain):
     Cross-script EN<->RU labels and Russian aliases for brands, companies,
     manufacturers, and major cities, deterministically split into dev/test by
     stable Q-ID (zero entity leakage), plus automatically mined hard negatives.
  2. Yandex Geo Reviews 2023 (MIT, official dataset mirrored as Parquet):
     Real Russian organization names (`name_ru`) used as an open reference
     catalog for 10k / 50k / 200k Top-K search latency, throughput, and RSS
     scaling benchmarks.

Usage:
  .venv-bench/bin/python benchmarks/fetch_open_datasets.py --all
"""
from __future__ import annotations

import argparse
import hashlib
import json
import re
import time
import urllib.parse
import urllib.request
from datetime import date
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]
DATA_DIR = ROOT / "benchmarks" / "data"
CACHE_DIR = DATA_DIR / "cache"

USER_AGENT = "rufuzzy-benchmark/0.1 (https://github.com/DimaKorshikov/rufuzzy)"
WIKIDATA_SPARQL = "https://query.wikidata.org/sparql"
GEO_REVIEWS_PARQUET = (
    "https://huggingface.co/datasets/d0rj/geo-reviews-dataset-2023/"
    "resolve/main/data/train-00000-of-00001-49261e4e5a35a5a0.parquet"
)

HAS_CYR_RE = re.compile(r"[а-яёА-ЯЁ]{3,}")
HAS_LAT_RE = re.compile(r"[a-zA-Z]{3,}")
PAREN_RE = re.compile(r"\s*\([^)]*\)\s*$")
CITY_RE = re.compile(r"^([^,]{3,32}),")

WIKIDATA_CLASSES: list[tuple[str, str, int]] = [
    ("brand", "Q431289", 2500),
    ("trademark", "Q167270", 1500),
    ("automaker", "Q786820", 1500),
    ("enterprise", "Q6881511", 2500),
    ("business", "Q4830453", 2500),
    ("big_city", "Q1549591", 2500),
]


def sparql_query(query: str, timeout: int = 45) -> list[dict]:
    url = WIKIDATA_SPARQL + "?" + urllib.parse.urlencode({"format": "json", "query": query})
    req = urllib.request.Request(
        url,
        headers={
            "User-Agent": USER_AGENT,
            "Accept": "application/sparql-results+json",
        },
    )
    for attempt in range(3):
        try:
            with urllib.request.urlopen(req, timeout=timeout) as resp:
                return json.loads(resp.read().decode("utf-8"))["results"]["bindings"]
        except Exception:
            if attempt == 2:
                raise
            time.sleep(2.0 * (attempt + 1))
    return []


def clean_label(s: str) -> str:
    s = " ".join(s.strip().split())
    s = PAREN_RE.sub("", s).strip()
    return s


def qid_split(qid: str) -> str:
    h = int(hashlib.sha256(qid.encode("utf-8")).hexdigest()[:8], 16)
    return "dev" if (h % 2 == 0) else "test"


def is_clean_cross_pair(en: str, ru: str) -> bool:
    if not en or not ru:
        return False
    if len(en) < 3 or len(en) > 42 or len(ru) < 3 or len(ru) > 48:
        return False
    if not HAS_LAT_RE.search(en) or not HAS_CYR_RE.search(ru):
        return False
    # Exclude overly long multi-clause descriptions or pure-number titles
    if len(en.split()) > 4 or len(ru.split()) > 4:
        return False
    if any(ch in en for ch in ":/\\|") or any(ch in ru for ch in ":/\\|"):
        return False
    # Exclude pure Cyrillic inside EN label or pure Latin inside RU label
    if HAS_CYR_RE.search(en):
        return False
    # Filter out obvious non-transliteration multi-word translations like "List of ..."
    en_low = en.lower()
    if en_low.startswith(("list of ", "category:", "history of ")):
        return False
    return True


def fetch_wikidata() -> dict:
    DATA_DIR.mkdir(parents=True, exist_ok=True)
    entities: dict[str, dict] = {}

    for kind, qclass, limit in WIKIDATA_CLASSES:
        q = f"""
        SELECT ?item ?enLabel ?ruLabel WHERE {{
          ?item wdt:P31 wd:{qclass} .
          ?item rdfs:label ?enLabel FILTER(LANG(?enLabel) = "en") .
          ?item rdfs:label ?ruLabel FILTER(LANG(?ruLabel) = "ru") .
        }} LIMIT {limit}
        """
        print(f"[wikidata] querying {kind} ({qclass}, limit={limit})...", flush=True)
        try:
            rows = sparql_query(q)
        except Exception as exc:
            print(f"  [warn] {kind} ({qclass}) failed after retries: {exc}", flush=True)
            continue
        added = 0
        for row in rows:
            qid = row["item"]["value"].rsplit("/", 1)[-1]
            en = clean_label(row["enLabel"]["value"])
            ru = clean_label(row["ruLabel"]["value"])
            if not is_clean_cross_pair(en, ru):
                continue
            if qid not in entities:
                entities[qid] = {
                    "qid": qid,
                    "kind": kind,
                    "split": qid_split(qid),
                    "en": en,
                    "ru": ru,
                    "ru_aliases": [],
                }
                added += 1
        print(f"  -> {len(rows)} raw rows, +{added} clean cross-script entities (total={len(entities)})", flush=True)
        time.sleep(0.7)

    # Fetch Russian aliases for collected entities in batches via Wikidata API (fast & reliable)
    qids = sorted(entities.keys())
    alias_pairs = 0
    for i in range(0, len(qids), 50):
        batch = qids[i : i + 50]
        url = (
            "https://www.wikidata.org/w/api.php?"
            + urllib.parse.urlencode(
                {
                    "action": "wbgetentities",
                    "ids": "|".join(batch),
                    "props": "aliases",
                    "languages": "ru",
                    "format": "json",
                }
            )
        )
        req = urllib.request.Request(url, headers={"User-Agent": USER_AGENT})
        try:
            with urllib.request.urlopen(req, timeout=20) as resp:
                data = json.loads(resp.read().decode("utf-8")).get("entities", {})
            for qid, ent in data.items():
                ru_main = entities[qid]["ru"]
                seen_a = {ru_main.lower()}
                for item in ent.get("aliases", {}).get("ru", []):
                    val = clean_label(item.get("value", ""))
                    if (
                        val
                        and 3 <= len(val) <= 48
                        and len(val.split()) <= 4
                        and HAS_CYR_RE.search(val)
                        and val.lower() not in seen_a
                    ):
                        seen_a.add(val.lower())
                        entities[qid]["ru_aliases"].append(val)
                        alias_pairs += 1
        except Exception as exc:
            print(f"  [warn] alias batch {i} skipped: {exc}", flush=True)
        if (i // 50) % 20 == 19:
            time.sleep(0.3)

    # Write entity table and split pairs
    ent_path = DATA_DIR / "wikidata_entities.tsv"
    dev_path = DATA_DIR / "wikidata_dev_pairs.tsv"
    test_path = DATA_DIR / "wikidata_test_pairs.tsv"
    hn_path = DATA_DIR / "wikidata_test_hard_negatives.tsv"

    dev_qids: set[str] = set()
    test_qids: set[str] = set()
    dev_rows: list[tuple[str, str, str, str, str]] = []
    test_rows: list[tuple[str, str, str, str, str]] = []
    test_ents: list[dict] = []

    with ent_path.open("w", encoding="utf-8") as f_ent:
        f_ent.write("qid\tsplit\tkind\ten_label\tru_label\tru_aliases\n")
        for qid in qids:
            e = entities[qid]
            f_ent.write(
                f"{e['qid']}\t{e['split']}\t{e['kind']}\t{e['en']}\t{e['ru']}\t{'|'.join(e['ru_aliases'])}\n"
            )
            bucket = dev_rows if e["split"] == "dev" else test_rows
            if e["split"] == "dev":
                dev_qids.add(qid)
            else:
                test_qids.add(qid)
                test_ents.append(e)
            # Primary cross-script pair: RU -> EN
            bucket.append((qid, "cross_en_ru", e["kind"], e["ru"], e["en"]))
            # Russian alias pairs (capped to 2 per entity to avoid skew)
            for al in e["ru_aliases"][:2]:
                bucket.append((qid, "ru_alias", e["kind"], al, e["ru"]))

    assert dev_qids.isdisjoint(test_qids), "Q-ID leakage between dev and test!"

    for path, rows in ((dev_path, dev_rows), (test_path, test_rows)):
        with path.open("w", encoding="utf-8") as f:
            f.write("qid\tslice\tkind\tquery\ttarget\n")
            for qid, sl, kind, q_str, t_str in rows:
                f.write(f"{qid}\t{sl}\t{kind}\t{q_str}\t{t_str}\n")

    # Mine hard negatives strictly inside test split (different Q-IDs with high surface similarity)
    from rapidfuzz import fuzz

    hard_negs: list[tuple[str, str, str, str, float]] = []
    seen_hn: set[tuple[str, str]] = set()
    # Compare EN-EN and RU-RU among test entities with same first letter for speed
    by_first_en: dict[str, list[dict]] = {}
    by_first_ru: dict[str, list[dict]] = {}
    for e in test_ents:
        by_first_en.setdefault(e["en"][0].lower(), []).append(e)
        by_first_ru.setdefault(e["ru"][0].lower(), []).append(e)

    for groups, field in ((by_first_en, "en"), (by_first_ru, "ru")):
        for grp in groups.values():
            n = len(grp)
            for i in range(n):
                a = grp[i]
                sa = a[field]
                sal = sa.lower()
                for j in range(i + 1, min(n, i + 120)):
                    b = grp[j]
                    sb = b[field]
                    sbl = sb.lower()
                    if sal == sbl or abs(len(sal) - len(sbl)) > 3:
                        continue
                    sim = fuzz.ratio(sal, sbl) / 100.0
                    if 0.68 <= sim <= 0.92:
                        key = (min(sa, sb), max(sa, sb))
                        if key not in seen_hn:
                            seen_hn.add(key)
                            hard_negs.append((a["qid"], b["qid"], sa, sb, round(sim, 3)))

    hard_negs.sort(key=lambda x: (-x[4], x[2], x[3]))
    hard_negs = hard_negs[:400]
    with hn_path.open("w", encoding="utf-8") as f_hn:
        f_hn.write("qid_a\tqid_b\tquery\ttarget\tsurface_ratio\n")
        for qa, qb, sa, sb, sim in hard_negs:
            f_hn.write(f"{qa}\t{qb}\t{sa}\t{sb}\t{sim:.3f}\n")

    stats = {
        "source": "Wikidata SPARQL + API",
        "license": "CC0-1.0",
        "entities_total": len(entities),
        "dev_qids": len(dev_qids),
        "test_qids": len(test_qids),
        "dev_pairs": len(dev_rows),
        "test_pairs": len(test_rows),
        "test_cross_en_ru": sum(1 for r in test_rows if r[1] == "cross_en_ru"),
        "test_ru_alias": sum(1 for r in test_rows if r[1] == "ru_alias"),
        "ru_aliases_fetched": alias_pairs,
        "test_hard_negatives": len(hard_negs),
    }
    print("[wikidata] DONE:", json.dumps(stats, ensure_ascii=False))
    return stats


def fetch_geo_reviews(target_max: int = 200_000) -> dict:
    DATA_DIR.mkdir(parents=True, exist_ok=True)
    CACHE_DIR.mkdir(parents=True, exist_ok=True)
    parquet_path = CACHE_DIR / "geo-reviews-dataset-2023.parquet"

    if not parquet_path.exists():
        print(f"[geo-reviews] downloading {GEO_REVIEWS_PARQUET}...", flush=True)
        req = urllib.request.Request(GEO_REVIEWS_PARQUET, headers={"User-Agent": USER_AGENT})
        with urllib.request.urlopen(req, timeout=120) as resp, parquet_path.open("wb") as out:
            total = 0
            while True:
                chunk = resp.read(1024 * 1024)
                if not chunk:
                    break
                out.write(chunk)
                total += len(chunk)
        print(f"  -> downloaded {total / (1024 * 1024):.1f} MB", flush=True)

    import pyarrow.parquet as pq

    print("[geo-reviews] extracting unique organization names...", flush=True)
    table = pq.read_table(parquet_path, columns=["name_ru", "address", "rubrics"])
    names = table.column("name_ru").to_pylist()
    addrs = table.column("address").to_pylist()

    unique_names: list[str] = []
    seen: set[str] = set()
    # Also collect name + city pairs as real branch identifiers if unique_names < target_max
    branch_candidates: list[str] = []
    seen_branch: set[str] = set()

    for nm, addr in zip(names, addrs):
        if not nm:
            continue
        clean = " ".join(str(nm).replace("\t", " ").split()).strip()
        if len(clean) < 2 or len(clean) > 96:
            continue
        low = clean.lower()
        if low not in seen:
            seen.add(low)
            unique_names.append(clean)
        elif len(branch_candidates) < target_max and addr:
            m = CITY_RE.match(str(addr).strip())
            if m:
                city = m.group(1).strip()
                combo = f"{clean} ({city})"
                clow = combo.lower()
                if clow not in seen and clow not in seen_branch:
                    seen_branch.add(clow)
                    branch_candidates.append(combo)

    raw_unique_count = len(unique_names)
    catalog = list(unique_names)
    if len(catalog) < target_max:
        need = target_max - len(catalog)
        catalog.extend(branch_candidates[:need])

    out_path = DATA_DIR / "yandex_geo_orgs_200k.txt"
    out_path.write_text("\n".join(catalog) + "\n", encoding="utf-8")

    stats = {
        "source": "Yandex Geo Reviews Dataset 2023 (d0rj/geo-reviews-dataset-2023)",
        "license": "MIT",
        "rows_total": len(names),
        "unique_name_ru": raw_unique_count,
        "catalog_size": len(catalog),
        "branch_disambiguated_added": max(0, len(catalog) - raw_unique_count),
    }
    print("[geo-reviews] DONE:", json.dumps(stats, ensure_ascii=False))
    return stats


def main() -> int:
    ap = argparse.ArgumentParser(description="Fetch open benchmark datasets for rufuzzy")
    ap.add_argument("--wikidata", action="store_true")
    ap.add_argument("--geo-reviews", action="store_true")
    ap.add_argument("--all", action="store_true")
    args = ap.parse_args()

    if not (args.wikidata or args.geo_reviews or args.all):
        args.all = True

    meta_path = DATA_DIR / "dataset_meta.json"
    meta = json.loads(meta_path.read_text(encoding="utf-8")) if meta_path.exists() else {}
    meta["updated"] = date.today().isoformat()

    if args.all or args.wikidata:
        meta["wikidata"] = fetch_wikidata()
    if args.all or args.geo_reviews:
        meta["yandex_geo_reviews"] = fetch_geo_reviews()

    meta_path.write_text(json.dumps(meta, ensure_ascii=False, indent=2) + "\n", encoding="utf-8")
    print(f"[meta] written {meta_path}")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
