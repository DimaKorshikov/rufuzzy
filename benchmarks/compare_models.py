"""Reproducible comparative benchmark for rufuzzy vs existing fuzzy-matching tools.

Implements Gate 0 (competitor baseline) and is ready for Gate 1+ (rufuzzy v0.1/v0.2+)
without changing methodology or test sets.

Each competitor runs in an isolated subprocess (`--worker`) for accurate Base & Peak RSS.

Quality and scaling configurations are listed in QUALITY_WORKERS and SCALE_WORKERS.

Benchmarks:
  A. Quality on tests/golden/golden_pairs.tsv (5 slices + hard negatives FPR & AUC)
  B. Quality on independent Wikidata Aliases CC0 test split (zero Q-ID leakage)
  C. Top-5 retrieval scaling on Yandex Geo Reviews MIT catalog (10k / 50k / 200k orgs)

Usage:
  .venv-bench/bin/python benchmarks/fetch_open_datasets.py --all
  .venv-bench/bin/python benchmarks/compare_models.py --scale
"""
from __future__ import annotations

import argparse
import hashlib
import heapq
import json
import math
import os
import platform
import re
import statistics
import subprocess
import sys
import time
from datetime import date
from pathlib import Path
from typing import Callable

ROOT = Path(__file__).resolve().parents[1]
BENCH_DIR = ROOT / "benchmarks"
DATA_DIR = BENCH_DIR / "data"
GOLDEN_PATH = ROOT / "tests" / "golden" / "golden_pairs.tsv"

WORD_RE = re.compile(r"[a-zа-яё0-9]+", re.I)
CYR_ONLY_RE = re.compile(r"[^а-яё]+")

# Classic Russian Metaphone (P. Kankovsky, "Programmer" #8, 2002) — Cyrillic-only baseline.
_RU_VOWEL_MAP = str.maketrans(
    {
        "о": "а",
        "ы": "а",
        "я": "а",
        "е": "и",
        "ё": "и",
        "э": "и",
        "ю": "у",
        "ъ": "",
        "ь": "",
    }
)
_RU_DEVOICE_MAP = {"б": "п", "з": "с", "д": "т", "в": "ф", "г": "к"}
_RU_SONOR_OR_VOWEL = set("аиуоеёэыюяйлмнр")


def classic_ru_metaphone(text: str) -> str:
    """Reference implementation of classic Kankovsky (2002) Russian Metaphone."""
    s = CYR_ONLY_RE.sub("", text.lower())
    if not s:
        return ""
    # Compress consecutive duplicates
    dedup: list[str] = []
    for ch in s:
        if not dedup or dedup[-1] != ch:
            dedup.append(ch)
    s = "".join(dedup)
    # Classic diphthongs & affricates
    for src, dst in (("йо", "и"), ("ио", "и"), ("йе", "и"), ("ие", "и"), ("тс", "ц"), ("дс", "ц")):
        s = s.replace(src, dst)
    # Vowel reduction & soft/hard sign removal
    s = s.translate(_RU_VOWEL_MAP).replace("й", "")
    # Devoicing at end or before non-sonorant consonant
    chars = list(s)
    n = len(chars)
    for i, ch in enumerate(chars):
        if ch in _RU_DEVOICE_MAP:
            if i == n - 1 or chars[i + 1] not in _RU_SONOR_OR_VOWEL:
                chars[i] = _RU_DEVOICE_MAP[ch]
    # Re-compress duplicates after transformations
    out: list[str] = []
    for ch in chars:
        if not out or out[-1] != ch:
            out.append(ch)
    return "".join(out)


def pg_trigrams(text: str) -> set[str]:
    """PostgreSQL pg_trgm-equivalent padded 3-grams over alphanumeric tokens."""
    grams: set[str] = set()
    for tok in WORD_RE.findall(text.lower()):
        padded = f"  {tok} "
        for i in range(len(padded) - 2):
            grams.add(padded[i : i + 3])
    return grams


def trigram_jaccard(a: str, b: str) -> float:
    ga = pg_trigrams(a)
    gb = pg_trigrams(b)
    if not ga or not gb:
        return 0.0
    inter = len(ga & gb)
    if inter == 0:
        return 0.0
    return inter / (len(ga) + len(gb) - inter)


def _proc_status_mb(field: str) -> float | None:
    status = Path("/proc/self/status")
    if status.exists():
        for line in status.read_text(encoding="utf-8", errors="ignore").splitlines():
            if line.startswith(field):
                parts = line.split()
                if len(parts) >= 2 and parts[1].isdigit():
                    return round(int(parts[1]) / 1024.0, 1)
    return None


def peak_rss_mb() -> float:
    hwm = _proc_status_mb("VmHWM:")
    if hwm is not None:
        return hwm
    import resource

    rss = resource.getrusage(resource.RUSAGE_SELF).ru_maxrss
    if platform.system() == "Darwin":
        return round(rss / (1024 * 1024), 1)
    return round(rss / 1024.0, 1)


def current_rss_mb() -> float:
    rss = _proc_status_mb("VmRSS:")
    if rss is not None:
        return rss
    return peak_rss_mb()


def percentile(values: list[float], p: float) -> float:
    if not values:
        return 0.0
    s = sorted(values)
    idx = (len(s) - 1) * (p / 100.0)
    lo = math.floor(idx)
    hi = math.ceil(idx)
    if lo == hi:
        return s[lo]
    return s[lo] + (s[hi] - s[lo]) * (idx - lo)


def compute_roc_auc(y_true: list[int], y_score: list[float]) -> float:
    """Exact ROC-AUC via Mann-Whitney U statistic (stdlib only, handles ties)."""
    paired = sorted(zip(y_score, y_true), key=lambda x: x[0])
    n_pos = sum(y_true)
    n_neg = len(y_true) - n_pos
    if n_pos == 0 or n_neg == 0:
        return 0.0
    rank_sum = 0.0
    i = 0
    n = len(paired)
    while i < n:
        j = i + 1
        while j < n and paired[j][0] == paired[i][0]:
            j += 1
        avg_rank = (i + 1 + j) / 2.0
        for k in range(i, j):
            if paired[k][1] == 1:
                rank_sum += avg_rank
        i = j
    u = rank_sum - n_pos * (n_pos + 1) / 2.0
    return round(u / (n_pos * n_neg), 4)


def compute_best_f1(y_true: list[int], y_score: list[float]) -> dict:
    best = {"f1": 0.0, "threshold": 0.5, "precision": 0.0, "recall": 0.0, "fpr": 100.0}
    n_pos = sum(y_true)
    n_neg = len(y_true) - n_pos
    best_fraction = -1.0
    for step in range(5, 100, 2):
        thr = step / 100.0
        tp = fp = 0
        for y, sc in zip(y_true, y_score):
            if sc >= thr:
                if y == 1:
                    tp += 1
                else:
                    fp += 1
        prec = tp / max(1, tp + fp)
        rec = tp / max(1, n_pos)
        f1 = 2 * prec * rec / max(1e-9, prec + rec)
        if f1 > best_fraction:
            best_fraction = f1
            best = {
                "f1": round(100.0 * f1, 1),
                "threshold": round(thr, 2),
                "precision": round(100.0 * prec, 1),
                "recall": round(100.0 * rec, 1),
                "fpr": round(100.0 * fp / max(1, n_neg), 1),
            }
    return best


def load_golden_pairs() -> list[dict]:
    rows: list[dict] = []
    header_skipped = False
    for line in GOLDEN_PATH.read_text(encoding="utf-8").splitlines():
        line = line.strip()
        if not line or line.startswith("#"):
            continue
        if not header_skipped and line.startswith("label\t"):
            header_skipped = True
            continue
        parts = line.split("\t")
        if len(parts) >= 5:
            rows.append(
                {
                    "label": int(parts[0]),
                    "slice": parts[1],
                    "query": parts[2].strip(),
                    "target": parts[3].strip(),
                    "note": parts[4].strip(),
                }
            )
    return rows


def load_wikidata_test() -> tuple[list[dict], list[dict]]:
    test_path = DATA_DIR / "wikidata_test_pairs.tsv"
    hn_path = DATA_DIR / "wikidata_test_hard_negatives.tsv"
    if not test_path.exists():
        return [], []
    pairs: list[dict] = []
    for line in test_path.read_text(encoding="utf-8").splitlines()[1:]:
        parts = line.split("\t")
        if len(parts) >= 5:
            pairs.append(
                {
                    "qid": parts[0],
                    "slice": parts[1],
                    "kind": parts[2],
                    "query": parts[3],
                    "target": parts[4],
                }
            )
    hns: list[dict] = []
    if hn_path.exists():
        for line in hn_path.read_text(encoding="utf-8").splitlines()[1:]:
            parts = line.split("\t")
            if len(parts) >= 4:
                hns.append({"qid_a": parts[0], "qid_b": parts[1], "query": parts[2], "target": parts[3]})
    return pairs, hns


def load_geo_catalog(limit: int) -> list[str]:
    path = DATA_DIR / "yandex_geo_orgs_200k.txt"
    if not path.exists():
        return []
    lines = [ln.strip() for ln in path.read_text(encoding="utf-8").splitlines() if ln.strip()]
    return lines[:limit]


def build_scale_queries(catalog: list[str], n: int = 100, total_pool: int = 100) -> list[tuple[int, str, str]]:
    """Build a fixed deterministic pool of realistic Russian & mixed queries and take its first n items.

    Every method on a given catalog size receives the exact same query list (or its strict prefix
    for slow O(N) Python wrappers), returning (expected_idx, expected_text, query).
    """
    pool_size = max(n, total_pool)
    out: list[tuple[int, str, str]] = []
    step = max(1, len(catalog) // max(1, pool_size))
    for i in range(pool_size):
        exp_idx = (i * step + 17) % len(catalog)
        base = catalog[exp_idx]
        mode = i % 5
        if mode == 0 and len(base) > 5:
            # Drop one character (typo)
            pos = len(base) // 2
            q = base[:pos] + base[pos + 1 :]
        elif mode == 1 and len(base) > 5:
            # Swap two adjacent characters (Damerau)
            pos = len(base) // 2
            q = base[: pos - 1] + base[pos] + base[pos - 1] + base[pos + 1 :]
        elif mode == 2:
            # Add legal suffix + quotes
            q = f"ООО «{base}»"
        elif mode == 3:
            # Phonetic vowel shift o->a / e->i
            q = base.replace("о", "а", 1).replace("е", "и", 1)
        else:
            q = base
        out.append((exp_idx, base, q))
    return out[:n]


class MatcherAdapter:
    """Unified interface for all competitors in isolated worker subprocesses."""

    key: str
    name: str
    kind: str
    license: str
    is_indexed: bool = False

    def pair_score(self, a: str, b: str) -> float:
        raise NotImplementedError

    def build_index(self, corpus: list[str]) -> None:
        self._corpus = corpus

    def search_top_k(self, query: str, k: int = 5) -> list[tuple[int, float]]:
        raise NotImplementedError


def make_adapter(worker_key: str) -> MatcherAdapter:
    if worker_key.startswith("rapidfuzz_"):
        from rapidfuzz import distance, fuzz, process

        scorer_map = {
            "rapidfuzz_wratio": (
                "RapidFuzz WRatio",
                "C++ / Python linear O(N)",
                lambda a, b: fuzz.WRatio(a, b) / 100.0,
                fuzz.WRatio,
                100.0,
            ),
            "rapidfuzz_ratio": (
                "RapidFuzz ratio",
                "C++ / Python linear O(N)",
                lambda a, b: fuzz.ratio(a, b) / 100.0,
                fuzz.ratio,
                100.0,
            ),
            "rapidfuzz_damerau": (
                "RapidFuzz DamerauLevenshtein",
                "C++ / Python linear O(N)",
                lambda a, b: distance.DamerauLevenshtein.normalized_similarity(a, b),
                distance.DamerauLevenshtein.normalized_similarity,
                1.0,
            ),
            "rapidfuzz_jw": (
                "RapidFuzz JaroWinkler",
                "C++ / Python linear O(N)",
                lambda a, b: distance.JaroWinkler.normalized_similarity(a, b),
                distance.JaroWinkler.normalized_similarity,
                1.0,
            ),
            "rapidfuzz_token_set": (
                "RapidFuzz token_set_ratio",
                "C++ / Python linear O(N)",
                lambda a, b: fuzz.token_set_ratio(a, b) / 100.0,
                fuzz.token_set_ratio,
                100.0,
            ),
        }
        scorer_key = worker_key
        if worker_key == "rapidfuzz_anyascii_ratio":
            from anyascii import anyascii

            def normalize(s: str) -> str:
                return anyascii(s.lower()).lower()

            scorer_key = "rapidfuzz_ratio"
        else:
            normalize = str.lower
        label, adapter_kind, pair_fn, rf_scorer, scale_div = scorer_map[scorer_key]
        if scorer_key != worker_key:
            label = "AnyAscii + RapidFuzz ratio"

        class RapidFuzzAdapter(MatcherAdapter):
            key = worker_key
            name = label
            kind = adapter_kind
            license = "MIT + ISC" if scorer_key != worker_key else "MIT"
            is_indexed = False

            def pair_score(self, a: str, b: str) -> float:
                return float(pair_fn(normalize(a), normalize(b)))

            def build_index(self, corpus: list[str]) -> None:
                self._corpus_low = [normalize(c) for c in corpus]

            def search_top_k(self, query: str, k: int = 5) -> list[tuple[int, float]]:
                hits = process.extract(
                    normalize(query),
                    self._corpus_low,
                    scorer=rf_scorer,
                    processor=None,
                    limit=k,
                )
                return [(idx, sc / scale_div) for _, sc, idx in hits]

        return RapidFuzzAdapter()

    if worker_key == "thefuzz_wratio":
        from thefuzz import fuzz as tf_fuzz
        from thefuzz import process as tf_process

        class TheFuzzAdapter(MatcherAdapter):
            key = "thefuzz_wratio"
            name = "thefuzz WRatio (v0.22)"
            kind = "Python wrapper (thefuzz.process) O(N)"
            license = "MIT"
            is_indexed = False

            def pair_score(self, a: str, b: str) -> float:
                return tf_fuzz.WRatio(a.lower(), b.lower()) / 100.0

            def build_index(self, corpus: list[str]) -> None:
                self._corpus_low = [c.lower() for c in corpus]
                self._choices = {i: s for i, s in enumerate(self._corpus_low)}

            def search_top_k(self, query: str, k: int = 5) -> list[tuple[int, float]]:
                hits = tf_process.extract(
                    query.lower(),
                    self._choices,
                    scorer=tf_fuzz.WRatio,
                    processor=lambda x: x,
                    limit=k,
                )
                return [(idx, sc / 100.0) for _, sc, idx in hits]

        return TheFuzzAdapter()

    if worker_key == "difflib_seq":
        from difflib import SequenceMatcher

        class DifflibAdapter(MatcherAdapter):
            key = "difflib_seq"
            name = "difflib SequenceMatcher (stdlib)"
            kind = "Чистый Python linear O(N)"
            license = "PSF (stdlib)"
            is_indexed = False

            def pair_score(self, a: str, b: str) -> float:
                return SequenceMatcher(None, a.lower(), b.lower()).ratio()

            def build_index(self, corpus: list[str]) -> None:
                self._corpus_low = [c.lower() for c in corpus]

            def search_top_k(self, query: str, k: int = 5) -> list[tuple[int, float]]:
                sm = SequenceMatcher(None, query.lower(), "")
                scored: list[tuple[float, int]] = []
                for idx, doc in enumerate(self._corpus_low):
                    sm.set_seq2(doc)
                    scored.append((sm.ratio(), idx))
                top = heapq.nlargest(k, scored, key=lambda x: x[0])
                return [(idx, sc) for sc, idx in top]

        return DifflibAdapter()

    if worker_key == "jellyfish_jw":
        import jellyfish

        class JellyfishAdapter(MatcherAdapter):
            key = "jellyfish_jw"
            name = "jellyfish JaroWinkler"
            kind = "Rust / Python linear O(N)"
            license = "BSD-2"
            is_indexed = False

            def pair_score(self, a: str, b: str) -> float:
                return float(jellyfish.jaro_winkler_similarity(a.lower(), b.lower()))

            def build_index(self, corpus: list[str]) -> None:
                self._corpus_low = [c.lower() for c in corpus]

            def search_top_k(self, query: str, k: int = 5) -> list[tuple[int, float]]:
                ql = query.lower()
                jw = jellyfish.jaro_winkler_similarity
                top = heapq.nlargest(k, ((jw(ql, doc), idx) for idx, doc in enumerate(self._corpus_low)))
                return [(idx, sc) for sc, idx in top]

        return JellyfishAdapter()

    if worker_key == "ru_metaphone_2002":
        from rapidfuzz.distance import Levenshtein

        class ClassicRuMetaphoneAdapter(MatcherAdapter):
            key = "ru_metaphone_2002"
            name = "RuMetaphone (Каньковский 2002)"
            kind = "Фонетический ключ (только кириллица)"
            license = "Public algorithm"
            is_indexed = True

            def pair_score(self, a: str, b: str) -> float:
                ka = classic_ru_metaphone(a)
                kb = classic_ru_metaphone(b)
                if not ka or not kb:
                    return 0.0
                if ka == kb:
                    return 1.0
                return float(Levenshtein.normalized_similarity(ka, kb))

            def build_index(self, corpus: list[str]) -> None:
                self._keys = [classic_ru_metaphone(c) for c in corpus]
                self._exact: dict[str, list[int]] = {}
                self._bg: dict[str, list[int]] = {}
                for idx, key in enumerate(self._keys):
                    if not key:
                        continue
                    self._exact.setdefault(key, []).append(idx)
                    padded = f"_{key}_"
                    for i in range(len(padded) - 1):
                        self._bg.setdefault(padded[i : i + 2], []).append(idx)

            def search_top_k(self, query: str, k: int = 5) -> list[tuple[int, float]]:
                qk = classic_ru_metaphone(query)
                if not qk:
                    return []
                exact_ids = self._exact.get(qk, [])
                if len(exact_ids) >= k:
                    return [(idx, 1.0) for idx in exact_ids[:k]]
                counts: dict[int, int] = {}
                padded = f"_{qk}_"
                for i in range(len(padded) - 1):
                    postings = self._bg.get(padded[i : i + 2])
                    if postings and len(postings) <= 4000:
                        for idx in postings:
                            counts[idx] = counts.get(idx, 0) + 1
                for idx in exact_ids:
                    counts[idx] = counts.get(idx, 0) + 100
                cand_ids = heapq.nlargest(150, counts.keys(), key=counts.__getitem__)
                scored = [
                    (1.0 if self._keys[idx] == qk else Levenshtein.normalized_similarity(qk, self._keys[idx]), idx)
                    for idx in cand_ids
                ]
                top = heapq.nlargest(k, scored, key=lambda x: x[0])
                return [(idx, float(sc)) for sc, idx in top]

        return ClassicRuMetaphoneAdapter()

    if worker_key == "pg_trgm_py":

        class PgTrgmAdapter(MatcherAdapter):
            key = "pg_trgm_py"
            name = "3-граммы (pg_trgm-style)"
            kind = "Инвертированный 3-грамм индекс (Python)"
            license = "Algorithm baseline"
            is_indexed = True

            def pair_score(self, a: str, b: str) -> float:
                return trigram_jaccard(a, b)

            def build_index(self, corpus: list[str]) -> None:
                self._lens: list[int] = []
                self._inv: dict[str, list[int]] = {}
                for idx, doc in enumerate(corpus):
                    gs = pg_trigrams(doc)
                    self._lens.append(len(gs))
                    for g in gs:
                        self._inv.setdefault(g, []).append(idx)
                self._max_df = max(2500, int(len(corpus) * 0.15))

            def search_top_k(self, query: str, k: int = 5) -> list[tuple[int, float]]:
                qg = pg_trigrams(query)
                if not qg:
                    return []
                qlen = len(qg)
                inter: dict[int, int] = {}
                for g in qg:
                    postings = self._inv.get(g)
                    if not postings or len(postings) > self._max_df:
                        continue
                    for idx in postings:
                        inter[idx] = inter.get(idx, 0) + 1
                if not inter:
                    return []
                scored = [
                    (cnt / (qlen + self._lens[idx] - cnt), idx)
                    for idx, cnt in inter.items()
                ]
                top = heapq.nlargest(k, scored, key=lambda x: x[0])
                return [(idx, float(sc)) for sc, idx in top]

        return PgTrgmAdapter()

    if worker_key == "sklearn_tfidf_3gram":
        import numpy as np
        from sklearn.feature_extraction.text import TfidfVectorizer

        class SklearnTfidfAdapter(MatcherAdapter):
            key = "sklearn_tfidf_3gram"
            name = "scikit-learn TF-IDF (char 3-gram)"
            kind = "Разреженный TF-IDF индекс (C/SciPy)"
            license = "BSD-3"
            is_indexed = True

            def __init__(self) -> None:
                self._vec: TfidfVectorizer | None = None
                self._mat = None

            def pair_score(self, a: str, b: str) -> float:
                ga = pg_trigrams(a)
                gb = pg_trigrams(b)
                if not ga or not gb:
                    return 0.0
                # Cosine over unweighted char 3-grams when evaluated pairwise without corpus IDF
                if self._vec is not None:
                    va = self._vec.transform([a.lower()])
                    vb = self._vec.transform([b.lower()])
                    val = float((va @ vb.T).toarray()[0, 0])
                    if val > 0.0:
                        return val
                inter = len(ga & gb)
                return inter / math.sqrt(len(ga) * len(gb))

            def build_index(self, corpus: list[str]) -> None:
                self._vec = TfidfVectorizer(
                    analyzer="char_wb",
                    ngram_range=(3, 3),
                    lowercase=True,
                    sublinear_tf=True,
                    dtype=np.float32,
                )
                self._mat = self._vec.fit_transform(corpus)

            def search_top_k(self, query: str, k: int = 5) -> list[tuple[int, float]]:
                assert self._vec is not None and self._mat is not None
                qv = self._vec.transform([query.lower()])
                scores = (self._mat @ qv.T).toarray().ravel()
                if scores.size == 0:
                    return []
                kk = min(k, scores.size)
                top_idx = np.argpartition(scores, -kk)[-kk:]
                top_idx = top_idx[np.argsort(scores[top_idx])[::-1]]
                return [(int(i), float(scores[i])) for i in top_idx if scores[i] > 0.0]

        return SklearnTfidfAdapter()

    raise ValueError(f"Unknown worker: {worker_key}")


def eval_retrieval(
    adapter: MatcherAdapter,
    corpus: list[str],
    queries: list[dict],
    slice_field: str = "slice",
    k_max: int = 10,
) -> dict:
    """Evaluate Recall@1, Recall@5, Recall@10 and MRR over a corpus."""
    target_to_ids: dict[str, set[int]] = {}
    for idx, doc in enumerate(corpus):
        target_to_ids.setdefault(doc.lower(), set()).add(idx)

    t0 = time.perf_counter()
    adapter.build_index(corpus)
    build_ms = (time.perf_counter() - t0) * 1000.0

    by_slice: dict[str, dict] = {}
    for row in queries:
        sl = row[slice_field]
        st = by_slice.setdefault(sl, {"n": 0, "r1": 0, "r5": 0, "r10": 0, "mrr": 0.0})
        st["n"] += 1
        gold_ids = target_to_ids.get(row["target"].lower(), set())
        hits = adapter.search_top_k(row["query"], k=k_max)
        rank = 0
        for pos, (doc_id, score) in enumerate(hits, start=1):
            if score > 0.0 and doc_id in gold_ids:
                rank = pos
                break
        if rank == 1:
            st["r1"] += 1
        if 1 <= rank <= 5:
            st["r5"] += 1
        if 1 <= rank <= 10:
            st["r10"] += 1
        if rank > 0:
            st["mrr"] += 1.0 / rank

    out_slices: dict[str, dict] = {}
    tot_n = tot_r1 = tot_r5 = tot_r10 = 0
    tot_mrr = 0.0
    for sl, st in sorted(by_slice.items()):
        n = max(1, st["n"])
        out_slices[sl] = {
            "n": st["n"],
            "recall_at_1": round(100.0 * st["r1"] / n, 1),
            "recall_at_5": round(100.0 * st["r5"] / n, 1),
            "recall_at_10": round(100.0 * st["r10"] / n, 1),
            "mrr": round(st["mrr"] / n, 3),
        }
        tot_n += st["n"]
        tot_r1 += st["r1"]
        tot_r5 += st["r5"]
        tot_r10 += st["r10"]
        tot_mrr += st["mrr"]

    return {
        "corpus_size": len(corpus),
        "build_ms": round(build_ms, 2),
        "slices": out_slices,
        "overall": {
            "n": tot_n,
            "recall_at_1": round(100.0 * tot_r1 / max(1, tot_n), 1),
            "recall_at_5": round(100.0 * tot_r5 / max(1, tot_n), 1),
            "recall_at_10": round(100.0 * tot_r10 / max(1, tot_n), 1),
            "mrr": round(tot_mrr / max(1, tot_n), 3),
        },
    }


def eval_pairwise(adapter: MatcherAdapter, pos_rows: list[dict], neg_rows: list[dict]) -> dict:
    y_true: list[int] = []
    y_score: list[float] = []
    neg_short_fp = neg_short_n = 0
    neg_num_fp = neg_num_n = 0

    for row in pos_rows:
        y_true.append(1)
        y_score.append(adapter.pair_score(row["query"], row["target"]))

    neg_scores: list[float] = []
    for row in neg_rows:
        sc = adapter.pair_score(row["query"], row["target"])
        y_true.append(0)
        y_score.append(sc)
        neg_scores.append(sc)
        note = row.get("note", "")
        if note.startswith("short_") or note.startswith("brand_"):
            neg_short_n += 1
            if sc >= 0.80:
                neg_short_fp += 1
        elif note.startswith(("numeric_", "org_", "role_")):
            neg_num_n += 1
            if sc >= 0.80:
                neg_num_fp += 1

    fpr_80 = round(100.0 * sum(1 for s in neg_scores if s >= 0.80) / max(1, len(neg_scores)), 1)
    fpr_70 = round(100.0 * sum(1 for s in neg_scores if s >= 0.70) / max(1, len(neg_scores)), 1)
    res = {
        "pos_n": len(pos_rows),
        "neg_n": len(neg_rows),
        "roc_auc": compute_roc_auc(y_true, y_score),
        "fpr_at_080": fpr_80,
        "fpr_at_070": fpr_70,
        "best": compute_best_f1(y_true, y_score),
    }
    if neg_short_n:
        res["fpr_080_short_confusable"] = round(100.0 * neg_short_fp / neg_short_n, 1)
    if neg_num_n:
        res["fpr_080_numeric_and_role"] = round(100.0 * neg_num_fp / neg_num_n, 1)
    return res


def run_rufuzzy_go_worker() -> dict:
    """Compile and run native Go cmd/rufuzzy-bench in an isolated subprocess."""
    import shutil
    import tempfile

    go_bin = shutil.which("go") or str(Path.home() / ".local" / "bin" / "go")
    if not Path(go_bin).exists():
        raise RuntimeError("go binary not found for rufuzzy_v01 worker")

    with tempfile.TemporaryDirectory(prefix="rufuzzy-bench-") as tmpdir:
        bin_path = Path(tmpdir) / "rufuzzy-bench"
        subprocess.run(
            [go_bin, "build", "-o", str(bin_path), "./cmd/rufuzzy-bench"],
            cwd=str(ROOT),
            check=True,
            capture_output=True,
            text=True,
        )
        proc = subprocess.run(
            [str(bin_path), "-wikidata-split=test"],
            cwd=str(ROOT),
            check=True,
            capture_output=True,
            text=True,
        )
        data = json.loads(proc.stdout.strip().splitlines()[-1])
        return data


def run_quality_worker(worker_key: str) -> dict:
    if worker_key == "rufuzzy_v01":
        return run_rufuzzy_go_worker()
    adapter = make_adapter(worker_key)
    golden = load_golden_pairs()
    pos_golden = [r for r in golden if r["label"] == 1]
    neg_golden = [r for r in golden if r["label"] == 0]

    # Build golden corpus: all positive targets + all hard-negative queries/targets as realistic distractors
    seen_doc: set[str] = set()
    golden_corpus: list[str] = []
    for r in golden:
        for txt in (r["target"], r["query"] if r["label"] == 0 else ""):
            if txt and txt.lower() not in seen_doc:
                seen_doc.add(txt.lower())
                golden_corpus.append(txt)

    golden_ret = eval_retrieval(adapter, golden_corpus, pos_golden, k_max=10)
    golden_pair = eval_pairwise(adapter, pos_golden, neg_golden)

    result: dict = {
        "key": adapter.key,
        "model": adapter.name,
        "type": adapter.kind,
        "license": adapter.license,
        "indexed": adapter.is_indexed,
        "golden_retrieval": golden_ret,
        "golden_pairwise": golden_pair,
        "peak_rss_mb": peak_rss_mb(),
    }

    # Independent Wikidata Aliases (CC0) test split
    wd_pairs, wd_hns = load_wikidata_test()
    if wd_pairs:
        wd_cross = [r for r in wd_pairs if r["slice"] == "cross_en_ru"]
        wd_alias = [r for r in wd_pairs if r["slice"] == "ru_alias"]
        # Cap slow pure-Python O(N) workers on large Wikidata corpus to keep runtime reasonable
        max_wd = 250 if worker_key in ("difflib_seq", "thefuzz_wratio") else len(wd_cross)
        wd_cross_eval = wd_cross[:max_wd]
        wd_alias_eval = wd_alias[:max_wd]

        en_corpus = sorted({r["target"] for r in wd_cross})
        ru_corpus = sorted({r["target"] for r in wd_alias} | {r["query"] for r in wd_cross})

        wd_cross_ret = eval_retrieval(adapter, en_corpus, wd_cross_eval, slice_field="kind", k_max=10)
        wd_alias_ret = eval_retrieval(adapter, ru_corpus, wd_alias_eval, k_max=10) if wd_alias_eval else None
        # Pairwise discrimination on Wikidata (cross + ru_alias vs mined hard negatives)
        wd_pair = eval_pairwise(adapter, wd_cross_eval[:400], wd_hns[:400]) if wd_hns else None

        result["wikidata_test"] = {
            "cross_en_ru": wd_cross_ret["overall"] | {"corpus_size": len(en_corpus)},
            "ru_alias": (wd_alias_ret["overall"] | {"corpus_size": len(ru_corpus)}) if wd_alias_ret else None,
            "pairwise": wd_pair,
            "cross_by_kind": wd_cross_ret["slices"],
            "sampled_subset": max_wd < len(wd_cross),
        }
        result["peak_rss_mb"] = peak_rss_mb()

    return result


def run_rufuzzy_go_scale(worker_key: str, catalog_size: int, n_queries: int) -> dict:
    """Measure native Go rufuzzy Index build/save and clean-process LoadIndex search."""
    import shutil
    import tempfile

    go_bin = shutil.which("go") or str(Path.home() / ".local" / "bin" / "go")
    if not Path(go_bin).exists():
        raise RuntimeError("go binary not found for rufuzzy scale worker")

    catalog = load_geo_catalog(catalog_size)
    if not catalog:
        raise RuntimeError("Yandex Geo Reviews catalog missing")
    q_rows = build_scale_queries(catalog, n_queries)

    with tempfile.TemporaryDirectory(prefix="rufuzzy-scale-") as tmpdir:
        tmp = Path(tmpdir)
        bin_path = tmp / "rufuzzy-bench"
        idx_path = tmp / f"geo_{catalog_size}.rfz"
        q_path = tmp / "queries.tsv"
        q_path.write_text(
            "\n".join(f"{exp_id}\t{exp_txt}\t{q}" for exp_id, exp_txt, q in q_rows) + "\n",
            encoding="utf-8",
        )
        subprocess.run(
            [go_bin, "build", "-o", str(bin_path), "./cmd/rufuzzy-bench"],
            cwd=str(ROOT),
            check=True,
            capture_output=True,
            text=True,
        )
        build_proc = subprocess.run(
            [
                str(bin_path),
                "-mode=scale-build",
                f"-catalog={DATA_DIR / 'yandex_geo_orgs_200k.txt'}",
                f"-catalog-size={catalog_size}",
                f"-index-out={idx_path}",
            ],
            cwd=str(ROOT),
            check=True,
            capture_output=True,
            text=True,
        )
        build_info = json.loads(build_proc.stdout.strip().splitlines()[-1])

        load_mode = "scale-batch" if worker_key == "rufuzzy_v02_batch" else "scale-load"
        run_proc = subprocess.run(
            [
                str(bin_path),
                f"-mode={load_mode}",
                f"-index-in={idx_path}",
                f"-queries-in={q_path}",
            ],
            cwd=str(ROOT),
            check=True,
            capture_output=True,
            text=True,
        )
        run_info = json.loads(run_proc.stdout.strip().splitlines()[-1])
        run_info["build_ms"] = build_info["build_ms"]
        run_info["save_ms"] = build_info["save_ms"]
        run_info["file_mb"] = build_info["file_mb"]
        run_info["total_postings"] = build_info["total_postings"]
        run_info["build_peak_rss_mb"] = build_info["build_peak_rss_mb"]
        return run_info


def run_rufuzzy_python_scale_child(worker_key: str, idx_path: str, queries_path: str) -> dict:
    """Clean Python subprocess: load .rfz via ctypes and measure latency/QPS/RSS without catalog copy."""
    sys.path.insert(0, str(ROOT / "python"))
    from rufuzzy import RuFuzzyIndex, version_info

    ru_ver = str(version_info()["library_version"])

    q_rows: list[tuple[int, str, str]] = []
    for line in Path(queries_path).read_text(encoding="utf-8").splitlines():
        if not line:
            continue
        parts = line.split("\t", 2)
        if len(parts) == 3:
            q_rows.append((int(parts[0]), parts[1].lower(), parts[2]))

    t_load0 = time.perf_counter()
    idx = RuFuzzyIndex.load(idx_path)
    load_ms = (time.perf_counter() - t_load0) * 1000.0
    catalog_size = len(idx)
    base_rss = current_rss_mb()

    try:
        if worker_key == "rufuzzy_py_batch":
            queries = [q for _, _, q in q_rows]
            # Warm-up
            _ = idx.search_batch(queries[:2], top_k=5, workers=0)
            t0 = time.perf_counter()
            batch_hits = idx.search_batch(queries, top_k=5, workers=0)
            dt_s = time.perf_counter() - t0
            mean_ms = (dt_s * 1000.0) / max(1, len(queries))
            non_empty = 0
            hits5 = 0
            for (exp_id, exp_low, _), hits in zip(q_rows, batch_hits):
                if hits:
                    non_empty += 1
                    if any(h.index == exp_id or h.text.lower() == exp_low for h in hits):
                        hits5 += 1
            peak_rss = max(peak_rss_mb(), base_rss)
            return {
                "key": "rufuzzy_py_batch",
                "model": f"rufuzzy {ru_ver} Python batch (all cores)",
                "catalog_size": catalog_size,
                "n_queries": len(q_rows),
                "load_ms": round(load_ms, 1),
                "base_rss_mb": base_rss,
                "peak_rss_mb": peak_rss,
                "p50_ms": None,
                "p99_ms": None,
                "mean_ms": round(mean_ms, 2),
                "qps": round(len(q_rows) / max(1e-9, dt_s), 1),
                "non_empty_pct": round(100.0 * non_empty / max(1, len(q_rows)), 1),
                "top5_hit_pct": round(100.0 * hits5 / max(1, len(q_rows)), 1),
            }

        # Single-thread ctypes per-query search
        _ = idx.search(q_rows[0][2], top_k=5)
        lat_ms: list[float] = []
        non_empty = 0
        hits5 = 0
        t_all0 = time.perf_counter()
        for exp_id, exp_low, q in q_rows:
            tq0 = time.perf_counter()
            hits = idx.search(q, top_k=5)
            lat_ms.append((time.perf_counter() - tq0) * 1000.0)
            if hits:
                non_empty += 1
                if any(h.index == exp_id or h.text.lower() == exp_low for h in hits):
                    hits5 += 1
        dt_s = time.perf_counter() - t_all0
        peak_rss = max(peak_rss_mb(), base_rss)
        return {
            "key": "rufuzzy_py_ctypes",
            "model": f"rufuzzy {ru_ver} Python ctypes (1 поток)",
            "catalog_size": catalog_size,
            "n_queries": len(q_rows),
            "load_ms": round(load_ms, 1),
            "base_rss_mb": base_rss,
            "peak_rss_mb": peak_rss,
            "p50_ms": round(percentile(lat_ms, 50), 2),
            "p99_ms": round(percentile(lat_ms, 99), 2),
            "mean_ms": round(statistics.mean(lat_ms), 2),
            "qps": round(len(q_rows) / max(1e-9, dt_s), 1),
            "non_empty_pct": round(100.0 * non_empty / max(1, len(q_rows)), 1),
            "top5_hit_pct": round(100.0 * hits5 / max(1, len(q_rows)), 1),
        }
    finally:
        idx.close()


def run_rufuzzy_python_scale(worker_key: str, catalog_size: int, n_queries: int) -> dict:
    """Build .rfz in Go and measure clean-process Python ctypes LoadIndex + search."""
    import shutil
    import tempfile

    go_bin = shutil.which("go") or str(Path.home() / ".local" / "bin" / "go")
    if not Path(go_bin).exists():
        raise RuntimeError("go binary not found for rufuzzy python scale worker")

    sys_name = platform.system()
    lib_name = "rufuzzy.dll" if sys_name == "Windows" else ("librufuzzy.dylib" if sys_name == "Darwin" else "librufuzzy.so")
    lib_path = ROOT / "python" / "rufuzzy" / lib_name
    go_sources = list(ROOT.glob("*.go")) + list((ROOT / "capi").glob("*.go"))
    newest_src = max((p.stat().st_mtime for p in go_sources), default=0.0)
    if not lib_path.is_file() or lib_path.stat().st_mtime < newest_src:
        subprocess.run(
            [go_bin, "build", "-trimpath", "-buildmode=c-shared", "-ldflags=-s -w", "-o", str(lib_path), "./capi"],
            cwd=str(ROOT),
            check=True,
            capture_output=True,
            text=True,
        )
        hdr = lib_path.with_suffix(".h")
        if hdr.exists():
            hdr.unlink()

    catalog = load_geo_catalog(catalog_size)
    if not catalog:
        raise RuntimeError("Yandex Geo Reviews catalog missing")
    q_rows = build_scale_queries(catalog, n_queries)

    with tempfile.TemporaryDirectory(prefix="rufuzzy-pyscale-") as tmpdir:
        tmp = Path(tmpdir)
        bin_path = tmp / "rufuzzy-bench"
        idx_path = tmp / f"geo_{catalog_size}.rfz"
        q_path = tmp / "queries.tsv"
        q_path.write_text(
            "\n".join(f"{exp_id}\t{exp_txt}\t{q}" for exp_id, exp_txt, q in q_rows) + "\n",
            encoding="utf-8",
        )
        subprocess.run(
            [go_bin, "build", "-o", str(bin_path), "./cmd/rufuzzy-bench"],
            cwd=str(ROOT),
            check=True,
            capture_output=True,
            text=True,
        )
        build_proc = subprocess.run(
            [
                str(bin_path),
                "-mode=scale-build",
                f"-catalog={DATA_DIR / 'yandex_geo_orgs_200k.txt'}",
                f"-catalog-size={catalog_size}",
                f"-index-out={idx_path}",
            ],
            cwd=str(ROOT),
            check=True,
            capture_output=True,
            text=True,
        )
        build_info = json.loads(build_proc.stdout.strip().splitlines()[-1])

        run_info = spawn_worker(
            [
                "--worker",
                worker_key,
                "--mode",
                "py-scale-load",
                "--index-in",
                str(idx_path),
                "--queries-in",
                str(q_path),
            ]
        )
        run_info["build_ms"] = build_info["build_ms"]
        run_info["save_ms"] = build_info["save_ms"]
        run_info["file_mb"] = build_info["file_mb"]
        run_info["total_postings"] = build_info["total_postings"]
        run_info["build_peak_rss_mb"] = build_info["build_peak_rss_mb"]
        return run_info


def run_scale_worker(worker_key: str, catalog_size: int, n_queries: int) -> dict:
    if worker_key in ("rufuzzy_v01", "rufuzzy_v02_batch"):
        return run_rufuzzy_go_scale(worker_key, catalog_size, n_queries)
    if worker_key in ("rufuzzy_py_ctypes", "rufuzzy_py_batch"):
        return run_rufuzzy_python_scale(worker_key, catalog_size, n_queries)

    catalog = load_geo_catalog(catalog_size)
    if not catalog:
        raise RuntimeError("Yandex Geo Reviews catalog missing; run benchmarks/fetch_open_datasets.py --geo-reviews")

    # Special case: RapidFuzz multi-core cdist batch mode
    if worker_key == "rapidfuzz_cdist_mc":
        from rapidfuzz import fuzz, process

        t0 = time.perf_counter()
        corpus_low = [c.lower() for c in catalog]
        build_ms = (time.perf_counter() - t0) * 1000.0
        base_rss = current_rss_mb()
        q_rows = build_scale_queries(catalog, n_queries)
        queries = [q.lower() for _, _, q in q_rows]

        # Warm-up
        _ = process.cdist(queries[:2], corpus_low, scorer=fuzz.WRatio, workers=-1)
        t0 = time.perf_counter()
        mat = process.cdist(queries, corpus_low, scorer=fuzz.WRatio, workers=-1)
        import numpy as np

        top5_idx = np.argpartition(mat, -5, axis=1)[:, -5:]
        dt_s = time.perf_counter() - t0
        mean_ms = (dt_s * 1000.0) / len(queries)
        hits5 = 0
        for row_i, (exp_id, exp_txt, _) in enumerate(q_rows):
            exp_low = exp_txt.lower()
            if any(int(c_id) == exp_id or corpus_low[int(c_id)] == exp_low for c_id in top5_idx[row_i]):
                hits5 += 1
        peak_rss = max(peak_rss_mb(), base_rss)
        return {
            "key": "rapidfuzz_cdist_mc",
            "model": "RapidFuzz WRatio cdist (all cores)",
            "catalog_size": len(catalog),
            "n_queries": len(queries),
            "build_ms": round(build_ms, 1),
            "base_rss_mb": base_rss,
            "peak_rss_mb": peak_rss,
            "p50_ms": None,
            "p99_ms": None,
            "mean_ms": round(mean_ms, 2),
            "qps": round(len(queries) / max(1e-9, dt_s), 1),
            "non_empty_pct": 100.0,
            "top5_hit_pct": round(100.0 * hits5 / max(1, len(q_rows)), 1),
        }

    adapter = make_adapter(worker_key)
    t0 = time.perf_counter()
    adapter.build_index(catalog)
    build_ms = (time.perf_counter() - t0) * 1000.0
    base_rss = current_rss_mb()

    # Cap slow O(N) pure-Python/wrapper workers using a strict prefix of the SAME fixed query pool.
    eff_n = n_queries
    if worker_key == "difflib_seq":
        eff_n = 10 if catalog_size <= 10_000 else (5 if catalog_size <= 50_000 else 2)
    elif worker_key == "thefuzz_wratio":
        eff_n = 15 if catalog_size <= 10_000 else (5 if catalog_size <= 50_000 else 3)
    elif worker_key == "jellyfish_jw" and catalog_size >= 50_000:
        eff_n = 20 if catalog_size == 50_000 else 10
    elif worker_key.startswith("rapidfuzz_") and catalog_size >= 200_000:
        eff_n = 40

    q_rows = build_scale_queries(catalog, eff_n, total_pool=n_queries)
    # Warm-up 1 query
    _ = adapter.search_top_k(q_rows[0][2], k=5)

    lat_ms: list[float] = []
    non_empty = 0
    hits5 = 0
    t_total_0 = time.perf_counter()
    for exp_id, exp_txt, q in q_rows:
        tq0 = time.perf_counter()
        hits = adapter.search_top_k(q, k=5)
        lat_ms.append((time.perf_counter() - tq0) * 1000.0)
        if hits:
            non_empty += 1
            exp_low = exp_txt.lower()
            if any(doc_id == exp_id or (0 <= doc_id < len(catalog) and catalog[doc_id].lower() == exp_low) for doc_id, _ in hits):
                hits5 += 1
    dt_s = time.perf_counter() - t_total_0
    peak_rss = max(peak_rss_mb(), base_rss)

    return {
        "key": adapter.key,
        "model": adapter.name,
        "catalog_size": len(catalog),
        "n_queries": len(q_rows),
        "build_ms": round(build_ms, 1),
        "base_rss_mb": base_rss,
        "peak_rss_mb": peak_rss,
        "p50_ms": round(percentile(lat_ms, 50), 2),
        "p99_ms": round(percentile(lat_ms, 99), 2),
        "mean_ms": round(statistics.mean(lat_ms), 2),
        "qps": round(len(q_rows) / max(1e-9, dt_s), 1),
        "non_empty_pct": round(100.0 * non_empty / max(1, len(q_rows)), 1),
        "top5_hit_pct": round(100.0 * hits5 / max(1, len(q_rows)), 1),
    }


def spawn_worker(args_list: list[str]) -> dict:
    cmd = [sys.executable, str(Path(__file__).resolve()), *args_list]
    proc = subprocess.run(cmd, cwd=str(ROOT), capture_output=True, text=True, check=False)
    if proc.returncode != 0:
        raise RuntimeError(f"Worker {' '.join(args_list)} failed:\nSTDOUT:\n{proc.stdout}\nSTDERR:\n{proc.stderr}")
    # Last JSON line on stdout
    for line in reversed(proc.stdout.splitlines()):
        line = line.strip()
        if line.startswith("{"):
            return json.loads(line)
    raise RuntimeError(f"No JSON output from worker {' '.join(args_list)}:\n{proc.stdout}")


def get_pkg_versions() -> dict[str, str]:
    import importlib.metadata as md

    out = {"python": platform.python_version()}
    for pkg in ("rapidfuzz", "thefuzz", "jellyfish", "scikit-learn", "anyascii", "pyarrow"):
        try:
            out[pkg] = md.version(pkg)
        except md.PackageNotFoundError:
            pass
    return out


def render_results_md(payload: dict) -> str:
    env = payload["env"]
    meta = payload.get("datasets", {})
    pw = payload["quality"][0]["golden_pairwise"]
    golden_n = pw["pos_n"] + pw["neg_n"]
    ru_entry = next((m for m in payload["quality"] if m["key"] == "rufuzzy_v01"), None)
    ru_ver = ru_entry["model"].split()[1] if ru_entry and len(ru_entry.get("model", "").split()) >= 2 else ""
    ru_ver_tag = f"v{ru_ver}" if ru_ver else "базовый ориентир"
    s200_ru = next((r for r in payload.get("scaling", {}).get("200000", []) if r["key"] == "rufuzzy_v01"), None)
    scale_ver = (
        s200_ru["model"].split()[1]
        if s200_ru and s200_ru.get("model", "").startswith("rufuzzy ") and len(s200_ru["model"].split()) >= 2
        else ru_ver
    )
    q_date = payload.get("quality_date") or payload["date"]
    s_date = payload.get("scaling_date") or payload["date"]
    date_line = f"Дата замера: **{q_date}**"
    if payload.get("scaling") and (s_date != q_date or (ru_ver and scale_ver and scale_ver != ru_ver)):
        scale_ver_note = f" (`v{scale_ver}`)" if ru_ver and scale_ver and scale_ver != ru_ver else ""
        date_line = f"Дата замера качества (`{ru_ver_tag}`): **{q_date}** · Масштабирование{scale_ver_note} (перенесено с чистого прогона): **{s_date}**"
    lines: list[str] = [
        f"# Результаты сравнения `rufuzzy` с конкурентами ({ru_ver_tag})",
        "",
        f"{date_line} · Стадия: **{payload['stage']}** · "
        f"ОС: `{env['platform']}` · CPU потоков: `{env['cpu_count']}` · Python `{env['versions'].get('python')}`.",
        "",
        "Версии конкурентов: "
        + ", ".join(
            f"`{k} {v}`"
            for k, v in env["versions"].items()
            if k != "python"
        )
        + ".",
        "",
        "Каждый конкурент запускался в **отдельном изолированном подпроцессе (`--worker`)** для честного замера "
        "`Base RSS` и `Peak RSS`. Все строковые метрики оценивались в нижнем регистре. В `thefuzz 0.22+` "
        "попарный расчёт делегируется в `rapidfuzz`, но сохраняется Python-цикл `thefuzz.process.extract`; "
        "для чистого Python дополнительно измерен `difflib.SequenceMatcher` (stdlib).",
        "",
    ]
    has_sku_slice = any(
        "sku_and_units" in (m.get("golden_retrieval", {}).get("slices") or {})
        for m in payload["quality"]
    )
    n_slices = 6 if has_sku_slice else 5
    lines += [
        "---",
        "",
        f"## 1. Качество на открытом контрольном наборе `tests/golden/golden_pairs.tsv` ({golden_n} пар, {n_slices} срезов)",
        "",
        "Поиск `Top-K` выполнялся по единому справочнику всех эталонных сущностей вместе с трудными отрицательными парами "
        "(`Омск`/`Томск`, `Bosch`/`Boss`, `iPhone 14`/`15`, `RTX 4060`/`4070`, `Bort BWS-900`/`950` и др.).",
        "",
    ]
    if has_sku_slice:
        lines += [
            "| Инструмент | Опечатки RU (R@5) | Фонетика RU (R@5) | EN↔RU бренды (R@5) | Юрсуффиксы / Орг. (R@5) | Артикулы и ед. (R@5) | Общий R@1 / R@5 | MRR@10 | AUC | FPR@0.80 (общ. / коротк. / модели) |",
            "|---|---:|---:|---:|---:|---:|---:|---:|---:|---:|",
        ]
    else:
        lines += [
            "| Инструмент | Опечатки RU (R@5) | Фонетика RU (R@5) | EN↔RU бренды (R@5) | Юрсуффиксы / Орг. (R@5) | Общий R@1 / R@5 | MRR@10 | AUC | FPR@0.80 (общ. / коротк. / модели) |",
            "|---|---:|---:|---:|---:|---:|---:|---:|---:|",
        ]
    for m in payload["quality"]:
        sl = m["golden_retrieval"]["slices"]
        ov = m["golden_retrieval"]["overall"]
        pw = m["golden_pairwise"]
        sku_cell = f"{sl['sku_and_units']['recall_at_5']:.1f}% | " if has_sku_slice and "sku_and_units" in sl else ("— | " if has_sku_slice else "")
        lines.append(
            f"| **{m['model']}** | {sl['exact_typo_ru']['recall_at_5']:.1f}% | "
            f"{sl['phonetic_ru']['recall_at_5']:.1f}% | "
            f"{sl['cross_script']['recall_at_5']:.1f}% | "
            f"{sl['multi_word_orgs']['recall_at_5']:.1f}% | "
            f"{sku_cell}"
            f"{ov['recall_at_1']:.1f}% / **{ov['recall_at_5']:.1f}%** | "
            f"{ov['mrr']:.3f} | {pw['roc_auc']:.3f} | "
            f"{pw['fpr_at_080']:.1f}% ({pw.get('fpr_080_short_confusable', 0):.0f}% / {pw.get('fpr_080_numeric_and_role', 0):.0f}%) |"
        )

    # Wikidata table if present
    if any("wikidata_test" in m for m in payload["quality"]):
        wd_meta = meta.get("wikidata", {})
        lines += [
            "",
            "---",
            "",
            "## 2. Независимый открытый эталон: Wikidata Aliases (`CC0`, `test`-сплит без утечки `Q-ID`)",
            "",
            f"Сущностей всего: `{wd_meta.get('entities_total', '-')}` (`dev`: `{wd_meta.get('dev_qids', '-')}` Q-ID, "
            f"`test`: `{wd_meta.get('test_qids', '-')}` Q-ID — 0 пересечений). "
            f"Срезы `test`: `{wd_meta.get('test_cross_en_ru', '-')}` пар `EN↔RU`, "
            f"`{wd_meta.get('test_ru_alias', '-')}` русских алиасов, "
            f"`{wd_meta.get('test_hard_negatives', '-')}` трудных отрицательных пар (разные `Q-ID` с близким написанием).",
            "",
            "| Инструмент | RU→EN R@1 | RU→EN R@5 | RU→EN MRR@10 | RU-алиасы R@1 / R@5 | Ложные пары FPR@0.80 | ROC-AUC |",
            "|---|---:|---:|---:|---:|---:|---:|",
        ]
        for m in payload["quality"]:
            wd = m.get("wikidata_test")
            if not wd:
                continue
            cr = wd["cross_en_ru"]
            al = wd.get("ru_alias") or {}
            pw = wd.get("pairwise") or {}
            note = "†" if wd.get("sampled_subset") else ""
            lines.append(
                f"| **{m['model']}**{note} | {cr['recall_at_1']:.1f}% | **{cr['recall_at_5']:.1f}%** | "
                f"{cr['mrr']:.3f} | {al.get('recall_at_1', 0):.1f}% / {al.get('recall_at_5', 0):.1f}% | "
                f"{pw.get('fpr_at_080', 0):.1f}% | {pw.get('roc_auc', 0):.3f} |"
            )
        lines.append("")
        lines += [
            "| Метод | Бренды | Торговые марки | Автопроизводители | Предприятия | Бизнес | Города |",
            "|---|---:|---:|---:|---:|---:|---:|",
        ]
        for m in payload["quality"]:
            wd = m.get("wikidata_test", {})
            kinds = wd.get("cross_by_kind", {})
            if kinds and not wd.get("sampled_subset"):
                cells = [f"{kinds[k]['recall_at_5']:.1f}% ({kinds[k]['n']})" if k in kinds else "—"
                         for k in ("brand", "trademark", "automaker", "enterprise", "business", "big_city")]
                lines.append("| " + " | ".join([m["model"], *cells]) + " |")
        lines += ["", "В скобках число запросов каждого типа. Справочник кандидатов общий для всех типов. "
                  "Recall@5 считается по тексту названия, MRR ограничен первыми десятью результатами. "
                  "Отрицательные пары отобраны по высокому RapidFuzz ratio внутри одного алфавита. "
                  "FPR на этих парах характеризует трудные случаи.", ""]
        lines.append("<sub>†Для медленных Python O(N)-обёрток (`difflib`, `thefuzz.process`) оценка на Wikidata выполнена на детерминированной подвыборке первых 250 пар `test`-сплита.</sub>")

    # Index vs brute-force parity block (v0.2.0+)
    if ru_entry and ru_entry.get("index_vs_brute"):
        par = ru_entry["index_vs_brute"]
        lines += [
            "",
            "---",
            "",
            "## 2.1. Сравнение байтового индекса `Index.Search` с полным перебором `MatchTopK`",
            "",
            "| Срез | Запросов | Полный перебор R@5 | Индекс R@5 | Разница R@5 | Индекс R@1 |",
            "|---|---:|---:|---:|---:|---:|",
        ]
        if "golden" in par:
            g = par["golden"]
            g_pos_n = ru_entry.get("golden_retrieval", {}).get("overall", {}).get("n", 321)
            lines.append(
                f"| Golden (`tests/golden/`) | {g_pos_n} | {g['brute_r5']:.1f}% | **{g['index_r5']:.1f}%** | "
                f"{g['delta_pp']:+.1f} п.п. | {g['index_r1']:.1f}% |"
            )
        if "wikidata_ru_to_en" in par:
            w = par["wikidata_ru_to_en"]
            lines.append(
                f"| Wikidata `RU→EN` (test) | {w['n']} | {w['brute_r5']:.1f}% | **{w['index_r5']:.1f}%** | "
                f"{w['delta_pp']:+.1f} п.п. | {w['index_r1']:.1f}% |"
            )
        if "wikidata_en_to_ru" in par:
            w = par["wikidata_en_to_ru"]
            lines.append(
                f"| Wikidata `EN→RU` (test) | {w['n']} | — | **{w['index_r5']:.1f}%** | — | {w['index_r1']:.1f}% |"
            )
        if "wikidata_ru_to_ru" in par:
            w = par["wikidata_ru_to_ru"]
            lines.append(
                f"| Wikidata `RU→RU` алиасы | {w['n']} | {w['brute_r5']:.1f}% | **{w['index_r5']:.1f}%** | "
                f"{w['delta_pp']:+.1f} п.п. | — |"
            )

    # Scaling tables
    if payload.get("scaling"):
        geo_meta = meta.get("yandex_geo_reviews", {})
        scale_reuse_note = (
            [
                f"> Примечание: полная сравнительная таблица масштабирования 10k/50k/200k перенесена с чистого изолированного прогона `rufuzzy v{scale_ver}` "
                f"(дата `{s_date}`, SHA-256 справочника идентичен); для `v{ru_ver}` полная кросс-библиотечная матрица масштабирования не пересчитывалась (при наличии отдельного контрольного прогона он фиксируется в `CHANGELOG.md`).",
                "",
            ]
            if ru_ver and scale_ver and scale_ver != ru_ver
            else []
        )
        lines += [
            "",
            "---",
            "",
            "## 3. Масштабирование поиска Top-5: `Yandex Geo Reviews 2023` (`MIT`, 10k / 50k / 200k организаций)",
            "",
            *scale_reuse_note,
            f"Источник справочника: `{geo_meta.get('source', 'Yandex Geo Reviews MIT')}` "
            f"(уникальных названий организаций: `{geo_meta.get('unique_name_ru', '-')}`, справочник до `200 000` записей). "
            "Все инструменты получают единый фиксированный пул из 100 реалистичных запросов (опечатка, перестановка, юрсуффикс `ООО «…»`, фонетический сдвиг, точный ввод); "
            "для сверхмедленных Python-обёрток берётся строгий префикс этого же пула. В том же прогоне проверяется попадание целевой организации в Top-5 (`Top-5 hit`). "
            "Для `rufuzzy` RSS и задержка поиска измеряются в чистом изолированном процессе после загрузки готового бинарного индекса `.rfz` с диска (`LoadIndex`); "
            "время сборки (`Индексация`), сохранения (`save_ms`) и пик сборки (`build_peak_rss_mb`) зафиксированы в JSON и пояснении ниже.",
            "",
        ]
        for size_str, rows in payload["scaling"].items():
            lines += [
                f"### Справочник `{int(size_str):,}` сущностей (поиск Top-5)".replace(",", " "),
                "",
                "| Инструмент | Запр. | Индексация | Загрузка | p50 (1 запр.) | p99 (1 запр.) | Скорость | Top-5 hit | База RSS | Пик RSS |",
                "|---|---:|---:|---:|---:|---:|---:|---:|---:|---:|",
            ]
            for r in rows:
                nq = r.get("n_queries", 100)
                p50 = "—" if r.get("p50_ms") is None else f"{r['p50_ms']:.2f} мс"
                p99 = "—" if r.get("p99_ms") is None else f"{r['p99_ms']:.2f} мс"
                ld = "—" if r.get("load_ms") is None else f"{r['load_ms']:.0f} мс"
                hit = "—" if r.get("top5_hit_pct") is None else f"{r['top5_hit_pct']:.0f}%"
                lines.append(
                    f"| **{r['model']}** | {nq} | {r['build_ms']:.0f} мс | {ld} | {p50} | "
                    f"{p99} | **{r['qps']:.1f} запр/с** | {hit} | "
                    f"{r['base_rss_mb']:.1f} МБ | {r['peak_rss_mb']:.1f} МБ |"
                )
            lines.append("")

    # Optional PostgreSQL pg_trgm section
    if payload.get("pg_trgm"):
        pg = payload["pg_trgm"]
        digest_note = f" (образ `{pg['image_digest']}`)" if pg.get("image_digest") else ""
        pg_date = pg.get("date")
        pg_ver_tag = pg.get("rufuzzy_version")
        pg_is_current = bool(pg_date and pg_date == s_date and (not ru_ver or pg_ver_tag == ru_ver))
        if pg_is_current:
            pg_hdr_suffix = ""
            pg_intro = (
                f"Замер выполнен `{pg_date}` в одной серии с `rufuzzy v{ru_ver}` на тех же `200 000` организациях "
                f"и тех же `{pg.get('n_queries', 100)}` запросах в локальном контейнере PostgreSQL{digest_note}."
            )
        else:
            pg_hdr_suffix = ", архивный ориентир"
            pg_meta_parts = [f"от `{pg_date}`" if pg_date else "", f"`rufuzzy v{pg_ver_tag}`" if pg_ver_tag else ""]
            pg_meta = " (" + ", ".join(p for p in pg_meta_parts if p) + ")" if any(pg_meta_parts) else ""
            pg_intro = (
                f"Ориентир из архивного прогона{pg_meta} в локальном контейнере PostgreSQL{digest_note} "
                f"на том же справочнике из `200 000` организаций и тех же `{pg.get('n_queries', 100)}` запросах "
                f"(совпадает `catalog_sha256`; в серии `{s_date}` контейнер повторно не запускался)."
            )
        lines += [
            "---",
            "",
            f"## 4. Сравнение с настоящим PostgreSQL `pg_trgm` ({pg.get('pg_version', 'PostgreSQL')}, 200 000 записей{pg_hdr_suffix})",
            "",
            pg_intro,
            "",
            "| Индекс PostgreSQL | Запр. | Построение | Размер индекса | p50 (1 запр.) | p99 (1 запр.) | Скорость | Top-5 hit |",
            "|---|---:|---:|---:|---:|---:|---:|---:|",
        ]
        for row in pg.get("modes", []):
            nq = row.get("n_queries", pg.get("n_queries", 100))
            lines.append(
                f"| **{row['name']}** | {nq} | {row['build_ms']:.0f} мс | {row['index_mb']:.1f} МБ | "
                f"{row['p50_ms']:.2f} мс | {row['p99_ms']:.2f} мс | {row['qps']:.1f} запр/с | {row['top5_hit_pct']:.0f}% |"
            )
        lines += [
            "",
            "SQL-запросы и фрагменты `EXPLAIN (ANALYZE, BUFFERS)` сохранены в `benchmarks/results.json` (`pg_trgm`). "
            "Как и триграммная модель на Python, `pg_trgm` сравнивает символы одного алфавита и не сопоставляет кириллицу с латиницей (`RU→EN`).",
            "",
        ]

    # Optional native Go competitors section
    if payload.get("go_competitors"):
        go_c = payload["go_competitors"]
        go_ver = go_c.get("rufuzzy_version") or ru_ver
        go_ver_note = f" (замер `rufuzzy v{go_ver}`)" if go_ver and ru_ver and go_ver != ru_ver else ""
        ru_q_row = next((m for m in payload.get("quality", []) if m.get("key") == "rufuzzy_v01"), None)
        ru_cross_label: str | None = None
        if ru_q_row:
            wd_brute = (ru_q_row.get("wikidata_test") or {}).get("cross_en_ru", {}).get("recall_at_5")
            wd_idx = ((ru_q_row.get("index_vs_brute") or {}).get("wikidata_ru_to_en") or {}).get("index_r5")
            if wd_idx is not None and wd_brute is not None:
                ru_cross_label = f"Да ({wd_idx:.1f}% Index / {wd_brute:.1f}% полный)"
        lines += [
            "---",
            "",
            f"## 5. Сравнение с нативными Go-библиотеками{go_ver_note}",
            "",
            "Замер выполнен в изолированном подмодуле `benchmarks/go_competitors/` (корневой `go.mod` `rufuzzy` сохраняет `0` зависимостей). "
            "Скорость (`запр/с`) вычисляется из общего времени серии запросов.",
            "",
            "| Go-библиотека | Тип | Время пары | Запр. | p50 (200k) | Скорость | Top-5 hit (200k) | EN↔RU фонетика |",
            "|---|---|---:|---:|---:|---:|---:|---|",
        ]
        for row in go_c.get("rows", []):
            nq = row.get("n_queries", 100)
            p50 = "—" if row.get("p50_200k_ms") is None else f"{row['p50_200k_ms']:.2f} мс"
            qps = "—" if row.get("qps") is None else f"{row['qps']:.1f} запр/с"
            hit = "—" if row.get("top5_hit_pct") is None else f"{row['top5_hit_pct']:.0f}%"
            cross_txt = ru_cross_label if (ru_cross_label and str(row.get("name", "")).startswith("rufuzzy ")) else row["cross_script"]
            lines.append(
                f"| **{row['name']}** | {row['kind']} | {row['pair_ns']:.0f} нс | {nq} | {p50} | {qps} | {hit} | {cross_txt} |"
            )
        lines.append("")

    # Optional WebAssembly (cmd/rufuzzy-wasm) section
    if payload.get("wasm"):
        wm = payload["wasm"]
        wm_ver = wm.get("rufuzzy_version") or ru_ver or "0.4.0"
        wm_rules = wm.get("phonetic_rules_version")
        wm_rules_part = f", `rules={wm_rules}`" if wm_rules is not None else ""
        chr_init = (
            f"`{wm['chromium_init_ms']:.1f} мс` (Chromium)"
            if wm.get("chromium_init_ms") is not None
            else "не измерено (Playwright не установлен)"
        )
        search_rt = wm.get("search_runtime", "Node.js (V8)")
        lines += [
            "---",
            "",
            f"## 6. WebAssembly (`cmd/rufuzzy-wasm`, `v{wm_ver}`, {wm.get('runtime', 'Node.js V8')})",
            "",
            f"Замер выполнен для `rufuzzy v{wm_ver}`{wm_rules_part} (`{wm.get('date', s_date)}`). "
            f"Размер бинарника `rufuzzy.wasm` (`-trimpath -ldflags=\"-s -w\"`): **`{wm['raw_mib']:.2f} МБ`** сырой / "
            f"**`{wm['gzip_mib']:.2f} МБ`** (`gzip -9`). "
            f"Холодная инициализация: `{wm['node_init_ms']:.1f} мс` (Node.js V8), {chr_init}. "
            f"Таблица построения, загрузки `.rfz` и поиска Top-5 ниже измерена в `{search_rt}`.",
            "",
            "| Справочник | Построение индекса | Размер `.rfz` | Загрузка `.rfz` из памяти | Запр. | p50 (1 запр.) | p95 (1 запр.) | Top-5 hit |",
            "|---:|---:|---:|---:|---:|---:|---:|---:|",
        ]
        for row in wm.get("catalogs", []):
            lines.append(
                f"| **{row['size']:,}** | {row['build_ms']:.0f} мс | {row['rfz_mib']:.2f} МБ | "
                f"{row['load_ms']:.0f} мс | {row['n_queries']} | **{row['p50_ms']:.2f} мс** | "
                f"{row['p95_ms']:.2f} мс | {row['top5_hit_pct']:.0f}% |".replace(",", " ")
            )
        lines.append("")

    lines += [
        "---",
        "",
        "Для пакетных режимов (`rufuzzy Index batch`, `rufuzzy Python batch`, `RapidFuzz cdist`) сохранены пропускная способность и среднее время на запрос в пакете (`mean_ms` в JSON). "
        "Для остальных методов число запросов приведено в `n_queries`. У самых медленных Python-обёрток на 200k это 2–3 запроса из начала общего пула, поэтому `p99` для них нестабилен. "
        "`Base RSS` и `Peak RSS` измерены из одного источника (`/proc/self/status`: `VmRSS` / `VmHWM`) в изолированных подпроцессах.",
        "",
        "## Воспроизведение замера",
        "",
        "```bash",
        ".venv-bench/bin/python benchmarks/fetch_open_datasets.py --all",
        ".venv-bench/bin/python benchmarks/compare_models.py --scale",
        "```",
    ]
    return "\n".join(lines) + "\n"


QUALITY_WORKERS = [
    "rufuzzy_v01",
    "rapidfuzz_anyascii_ratio",
    "rapidfuzz_wratio",
    "rapidfuzz_ratio",
    "rapidfuzz_damerau",
    "rapidfuzz_jw",
    "rapidfuzz_token_set",
    "thefuzz_wratio",
    "difflib_seq",
    "jellyfish_jw",
    "ru_metaphone_2002",
    "pg_trgm_py",
    "sklearn_tfidf_3gram",
]

SCALE_WORKERS = [
    "rufuzzy_v01",
    "rufuzzy_v02_batch",
    "rufuzzy_py_ctypes",
    "rufuzzy_py_batch",
    "rapidfuzz_anyascii_ratio",
    "rapidfuzz_wratio",
    "rapidfuzz_ratio",
    "rapidfuzz_damerau",
    "rapidfuzz_jw",
    "rapidfuzz_cdist_mc",
    "thefuzz_wratio",
    "difflib_seq",
    "jellyfish_jw",
    "ru_metaphone_2002",
    "pg_trgm_py",
    "sklearn_tfidf_3gram",
]


def main() -> int:
    ap = argparse.ArgumentParser(description="rufuzzy reproducible competitor benchmark")
    ap.add_argument("--worker", help="Internal isolated worker key")
    ap.add_argument("--mode", choices=["quality", "scale", "py-scale-load"], default="quality")
    ap.add_argument("--catalog-size", type=int, default=10_000)
    ap.add_argument("--n-queries", type=int, default=100)
    ap.add_argument("--index-in", default="", help="Internal .rfz path for py-scale-load")
    ap.add_argument("--queries-in", default="", help="Internal queries TSV path for py-scale-load")
    ap.add_argument("--scale", action="store_true", help="Also run 10k / 50k / 200k scaling benchmarks")
    ap.add_argument("--reuse-scaling", action="store_true", help="Reuse existing scaling block from results.json")
    ap.add_argument("--sizes", default="10000,50000,200000", help="Comma-separated scaling catalog sizes")
    args = ap.parse_args()

    if args.worker:
        if args.mode == "quality":
            res = run_quality_worker(args.worker)
        elif args.mode == "py-scale-load":
            res = run_rufuzzy_python_scale_child(args.worker, args.index_in, args.queries_in)
        else:
            res = run_scale_worker(args.worker, args.catalog_size, args.n_queries)
        print(json.dumps(res, ensure_ascii=False))
        return 0

    meta_path = DATA_DIR / "dataset_meta.json"
    datasets_meta = json.loads(meta_path.read_text(encoding="utf-8")) if meta_path.exists() else {}

    inputs = [GOLDEN_PATH, DATA_DIR / "wikidata_test_pairs.tsv", DATA_DIR / "wikidata_test_hard_negatives.tsv"]
    if args.scale or args.reuse_scaling:
        inputs.append(DATA_DIR / "yandex_geo_orgs_200k.txt")
    fingerprints = {p.name: hashlib.sha256(p.read_bytes()).hexdigest() for p in inputs}

    print("[bench] === Part A & B: Quality on tests/golden/ + Wikidata CC0 ===", flush=True)
    quality_rows: list[dict] = []
    for wk in QUALITY_WORKERS:
        print(f"  -> worker={wk}...", flush=True)
        res = spawn_worker(["--worker", wk, "--mode", "quality"])
        ov = res["golden_retrieval"]["overall"]
        cr = res["golden_retrieval"]["slices"]["cross_script"]
        pw = res["golden_pairwise"]
        wd_cr = (res.get("wikidata_test") or {}).get("cross_en_ru", {})
        print(
            f"     golden R@5={ov['recall_at_5']:5.1f}%  cross={cr['recall_at_5']:5.1f}%  "
            f"FPR@0.80={pw['fpr_at_080']:5.1f}%  AUC={pw['roc_auc']:.3f}  "
            f"wd_cross_R@5={wd_cr.get('recall_at_5', -1):5.1f}%",
            flush=True,
        )
        quality_rows.append(res)

    scaling_out: dict[str, list[dict]] = {}
    scaling_date: str | None = None
    existing_json = BENCH_DIR / "results.json"
    if args.reuse_scaling and existing_json.exists() and not args.scale:
        previous = json.loads(existing_json.read_text(encoding="utf-8"))
        catalog_name = "yandex_geo_orgs_200k.txt"
        if previous.get("input_sha256", {}).get(catalog_name) != fingerprints[catalog_name]:
            raise ValueError("Geo catalog differs from the scaling snapshot. Run --scale.")
        scaling_out = previous["scaling"]
        scaling_date = previous.get("scaling_date") or previous.get("date")
        for rows in scaling_out.values():
            for row in rows:
                if row["key"] == "rapidfuzz_cdist_mc":
                    row.update(p50_ms=None, p99_ms=None)
    if args.scale:
        scaling_date = date.today().isoformat()
        sizes = [int(x.strip()) for x in args.sizes.split(",") if x.strip()]
        for sz in sizes:
            print(f"\n[bench] === Part C: Top-5 scaling on {sz:,} real organizations ===", flush=True)
            rows_sz: list[dict] = []
            for wk in SCALE_WORKERS:
                print(f"  -> size={sz} worker={wk}...", flush=True)
                res = spawn_worker(
                    [
                        "--worker",
                        wk,
                        "--mode",
                        "scale",
                        "--catalog-size",
                        str(sz),
                        "--n-queries",
                        str(args.n_queries),
                    ]
                )
                print(
                    f"     build={res['build_ms']:7.1f}ms  mean={res['mean_ms']:7.2f}ms  qps={res['qps']:7.1f}  "
                    f"RSS={res['base_rss_mb']:.1f}/{res['peak_rss_mb']:.1f}MB",
                    flush=True,
                )
                rows_sz.append(res)
            scaling_out[str(sz)] = rows_sz

    ru_row = next((m for m in quality_rows if m["key"] == "rufuzzy_v01"), None)
    ru_ver = ru_row["model"].split()[1] if ru_row and len(ru_row.get("model", "").split()) >= 2 else "0.2.0"
    s200_ru = next((r for r in scaling_out.get("200000", []) if r["key"] == "rufuzzy_v01"), None)
    scale_ver = (
        s200_ru["model"].split()[1]
        if s200_ru and s200_ru.get("model", "").startswith("rufuzzy ") and len(s200_ru["model"].split()) >= 2
        else ru_ver
    )
    has_ru_scale = any(
        any(r["key"] == "rufuzzy_v01" for r in rows)
        for rows in scaling_out.values()
    )
    has_py_scale = any(
        any(r["key"] == "rufuzzy_py_ctypes" for r in rows)
        for rows in scaling_out.values()
    )
    actual_sizes = sorted(int(k) for k in scaling_out.keys() if str(k).isdigit())
    sizes_label = "/".join(f"{sz // 1000}k" if sz % 1000 == 0 else str(sz) for sz in actual_sizes) or "10k/50k/200k"
    if has_ru_scale and scale_ver != ru_ver:
        stage_str = (
            f"Качество Go-ядра и байтового индекса {ru_ver}; "
            f"масштабирование {sizes_label} перенесено с {scale_ver}"
        )
    else:
        stage_str = (
            f"Go-ядро, байтовый индекс и Python ctypes {ru_ver} (качество + масштабирование {sizes_label})"
            if has_ru_scale and has_py_scale
            else (
                f"Go-ядро и байтовый индекс {ru_ver} (качество + масштабирование {sizes_label})"
                if has_ru_scale
                else (
                    f"Качество Go-ядра {ru_ver} (масштабирование индекса запланировано в v0.2.0)"
                    if ru_row is not None
                    else "Базовый ориентир конкурентов (до rufuzzy v0.1.0)"
                )
            )
        )
    today_str = date.today().isoformat()
    payload = {
        "stage": stage_str,
        "input_sha256": fingerprints,
        "date": today_str,
        "quality_date": today_str,
        "scaling_date": scaling_date or today_str,
        "env": {
            "platform": f"{platform.system()} {platform.machine()}",
            "cpu_count": os.cpu_count() or 1,
            "versions": get_pkg_versions(),
        },
        "datasets": datasets_meta,
        "quality": quality_rows,
        "scaling": scaling_out,
    }
    if existing_json.exists():
        prev = json.loads(existing_json.read_text(encoding="utf-8"))
        geo_sha = fingerprints.get("yandex_geo_orgs_200k.txt")
        if "pg_trgm" in prev and geo_sha and prev["pg_trgm"].get("catalog_sha256") == geo_sha:
            payload["pg_trgm"] = prev["pg_trgm"]
        if (
            "go_competitors" in prev
            and geo_sha
            and prev["go_competitors"].get("catalog_sha256") == geo_sha
            and (args.reuse_scaling or prev["go_competitors"].get("rufuzzy_version") == ru_ver)
        ):
            payload["go_competitors"] = prev["go_competitors"]
        if (
            "wasm" in prev
            and geo_sha
            and prev["wasm"].get("catalog_sha256") == geo_sha
            and (args.reuse_scaling or prev["wasm"].get("rufuzzy_version") == ru_ver)
        ):
            payload["wasm"] = prev["wasm"]

    res_json = BENCH_DIR / "results.json"
    res_md = BENCH_DIR / "RESULTS.md"
    res_json.write_text(json.dumps(payload, ensure_ascii=False, indent=2) + "\n", encoding="utf-8")
    res_md.write_text(render_results_md(payload), encoding="utf-8")
    print(f"\n[bench] Saved {res_json} and {res_md}")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
