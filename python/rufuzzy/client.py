"""High-level data models and local native (ctypes C-ABI v1) Python client for rufuzzy."""
from __future__ import annotations

import math
import os
import re
import threading
from dataclasses import dataclass
from typing import Any, Iterable, Sequence

from . import (
    EXPECTED_ABI_VERSION,
    EXPECTED_INDEX_SCHEMA_VERSION,
    EXPECTED_PHONETIC_RULES_VERSION,
    __version__,
)
from ._native import (
    RuFuzzyError,
    RuFuzzyForkError,
    RuFuzzyVersionError,
    check_fork_safety,
    encode_c_json,
    encode_c_str,
    load_native,
    loaded_library_path,
    take_json_envelope,
)

__all__ = [
    "RuFuzzyError",
    "RuFuzzyVersionError",
    "RuFuzzyForkError",
    "ScoreBreakdown",
    "ScoreResult",
    "MatchResult",
    "PhoneticResult",
    "IndexMeta",
    "RuFuzzy",
    "RuFuzzyIndex",
    "version_info",
    "check_version",
]

_VER_NUM_RE = re.compile(r"\d+")


@dataclass(frozen=True)
class ScoreBreakdown:
    edit: float
    jaro_winkler: float
    trigram: float
    token_sort: float
    token_set: float
    phonetic: float
    cross_script: float
    numeric_penalty: float
    short_penalty: float
    cross_script_pair: bool

    @classmethod
    def from_dict(cls, d: dict[str, Any]) -> ScoreBreakdown:
        return cls(
            edit=float(d.get("edit", 0.0)),
            jaro_winkler=float(d.get("jaro_winkler", 0.0)),
            trigram=float(d.get("trigram", 0.0)),
            token_sort=float(d.get("token_sort", 0.0)),
            token_set=float(d.get("token_set", 0.0)),
            phonetic=float(d.get("phonetic", 0.0)),
            cross_script=float(d.get("cross_script", 0.0)),
            numeric_penalty=float(d.get("numeric_penalty", 0.0)),
            short_penalty=float(d.get("short_penalty", 0.0)),
            cross_script_pair=bool(d.get("cross_script_pair", False)),
        )


@dataclass(frozen=True)
class ScoreResult:
    score: float
    breakdown: ScoreBreakdown

    @classmethod
    def from_dict(cls, d: dict[str, Any]) -> ScoreResult:
        return cls(
            score=float(d.get("score", 0.0)),
            breakdown=ScoreBreakdown.from_dict(d.get("breakdown") or {}),
        )


@dataclass(frozen=True)
class MatchResult:
    index: int
    text: str
    score: float
    breakdown: ScoreBreakdown

    @classmethod
    def from_dict(cls, d: dict[str, Any]) -> MatchResult:
        return cls(
            index=int(d.get("index", -1)),
            text=str(d.get("text", "")),
            score=float(d.get("score", 0.0)),
            breakdown=ScoreBreakdown.from_dict(d.get("breakdown") or {}),
        )


@dataclass(frozen=True)
class PhoneticResult:
    norm: str
    ru_meta: str
    cross_keys: tuple[str, ...]

    @classmethod
    def from_dict(cls, d: dict[str, Any]) -> PhoneticResult:
        keys = d.get("cross_keys") or []
        return cls(
            norm=str(d.get("norm", "")),
            ru_meta=str(d.get("ru_meta", "")),
            cross_keys=tuple(str(k) for k in keys),
        )


@dataclass(frozen=True)
class IndexMeta:
    name: str
    fingerprint: str
    docs: int
    arena_bytes: int
    posting_bytes: int
    total_postings: int
    index_schema_version: int
    phonetic_rules_version: int
    loaded_at: str = ""

    @classmethod
    def from_dict(cls, d: dict[str, Any]) -> IndexMeta:
        return cls(
            name=str(d.get("name", "")),
            fingerprint=str(d.get("fingerprint", "")),
            docs=int(d.get("docs", 0)),
            arena_bytes=int(d.get("arena_bytes", 0)),
            posting_bytes=int(d.get("posting_bytes", 0)),
            total_postings=int(d.get("total_postings", 0)),
            index_schema_version=int(d.get("index_schema_version", 0)),
            phonetic_rules_version=int(d.get("phonetic_rules_version", 0)),
            loaded_at=str(d.get("loaded_at", "")),
        )


def _parse_semver(raw: str) -> tuple[int, int, int]:
    nums = [int(x) for x in _VER_NUM_RE.findall(str(raw or ""))]
    nums.extend([0, 0, 0])
    return nums[0], nums[1], nums[2]


def _validate_min_score(min_score: float | None) -> float | None:
    if min_score is None:
        return None
    val = float(min_score)
    if math.isnan(val) or math.isinf(val) or val < 0.0 or val > 1.0:
        raise ValueError(f"min_score must be finite in [0, 1], got {min_score!r}")
    return val


def version_info(lib_path: str | os.PathLike[str] | None = None) -> dict[str, Any]:
    """Return full version, ABI, schema, phonetic rules, and capability metadata."""
    lib = load_native(lib_path)
    info = take_json_envelope(lib, lib.rufuzzy_version_info_json())
    path = loaded_library_path()
    return {
        "backend": "native",
        "package_version": __version__,
        "library_version": str(info["version"]),
        "abi_version": int(info["abi_version"]),
        "index_schema_version": int(info["index_schema_version"]),
        "phonetic_rules_version": int(info["phonetic_rules_version"]),
        "capabilities": int(info["capabilities"]),
        "library_path": str(path) if path is not None else "",
    }


def check_version(
    *,
    min_version: str | None = None,
    expected_abi: int = EXPECTED_ABI_VERSION,
    expected_schema: int | None = EXPECTED_INDEX_SCHEMA_VERSION,
    expected_rules: int | None = None,
    lib_path: str | os.PathLike[str] | None = None,
) -> dict[str, Any]:
    """Verify native rufuzzy backend compatibility and return version_info()."""
    info = version_info(lib_path=lib_path)
    if info["abi_version"] != expected_abi:
        raise RuFuzzyVersionError(
            f"Incompatible rufuzzy C-ABI: got {info['abi_version']}, expected {expected_abi}"
        )
    if expected_schema is not None and info["index_schema_version"] != expected_schema:
        raise RuFuzzyVersionError(
            f"Incompatible rufuzzy index schema: got {info['index_schema_version']}, expected {expected_schema}"
        )
    if expected_rules is not None and info["phonetic_rules_version"] != expected_rules:
        raise RuFuzzyVersionError(
            f"Incompatible rufuzzy phonetic rules: got {info['phonetic_rules_version']}, expected {expected_rules}"
        )
    if min_version and _parse_semver(info["library_version"]) < _parse_semver(min_version):
        raise RuFuzzyVersionError(
            f"rufuzzy version {info['library_version']!r} is older than required {min_version!r}"
        )
    return info


class RuFuzzyIndex:
    """In-process native byte-arena inverted index handle (thread-safe, context-managed)."""

    def __init__(self, lib: Any, handle: int, meta: IndexMeta) -> None:
        self._lib = lib
        self._handle = int(handle)
        self._meta = meta
        self._lock = threading.Lock()
        self._closed = False
        self._owner_pid = os.getpid()

    @classmethod
    def build(
        cls,
        corpus: Sequence[str],
        *,
        profile: str = "entity",
        candidate_cap: int = 48,
        max_posting_df: int = 2048,
        min_score: float = 0.0,
        lib_path: str | os.PathLike[str] | None = None,
    ) -> RuFuzzyIndex:
        ms = _validate_min_score(min_score)
        lib = load_native(lib_path)
        payload = encode_c_json(
            {
                "corpus": [str(x) for x in corpus],
                "profile": profile,
                "candidate_cap": int(candidate_cap),
                "max_posting_df": int(max_posting_df),
                "min_score": 0.0 if ms is None else ms,
            }
        )
        res = take_json_envelope(lib, lib.rufuzzy_index_build_json(payload))
        return cls(lib, int(res["handle"]), IndexMeta.from_dict(res.get("meta") or {}))

    @classmethod
    def load(
        cls,
        path: str | os.PathLike[str],
        *,
        lib_path: str | os.PathLike[str] | None = None,
    ) -> RuFuzzyIndex:
        lib = load_native(lib_path)
        res = take_json_envelope(lib, lib.rufuzzy_index_load_json(encode_c_str(os.fspath(path))))
        return cls(lib, int(res["handle"]), IndexMeta.from_dict(res.get("meta") or {}))

    def _active_handle(self) -> int:
        check_fork_safety()
        if self._closed or self._handle <= 0:
            raise RuFuzzyError("RuFuzzyIndex is already closed")
        return self._handle

    @property
    def fingerprint(self) -> str:
        return self._meta.fingerprint

    @property
    def meta(self) -> IndexMeta:
        return self._meta

    def __len__(self) -> int:
        return self._meta.docs

    def save(self, path: str | os.PathLike[str]) -> str:
        h = self._active_handle()
        res = take_json_envelope(self._lib, self._lib.rufuzzy_index_save_json(h, encode_c_str(os.fspath(path))))
        return str(res.get("fingerprint", self._meta.fingerprint))

    def stats(self) -> dict[str, Any]:
        h = self._active_handle()
        res = take_json_envelope(self._lib, self._lib.rufuzzy_index_stats_json(h))
        return {
            "len": int(res["len"]),
            "fingerprint": str(res["fingerprint"]),
            **(res.get("stats") or {}),
        }

    def search(
        self,
        query: str,
        *,
        top_k: int = 5,
        min_score: float | None = None,
        profile: str = "",
    ) -> list[MatchResult]:
        h = self._active_handle()
        req: dict[str, Any] = {"query": str(query), "top_k": int(top_k), "profile": profile}
        ms = _validate_min_score(min_score)
        if ms is not None:
            req["min_score"] = ms
        res = take_json_envelope(self._lib, self._lib.rufuzzy_index_search_json(h, encode_c_json(req)))
        return [MatchResult.from_dict(item) for item in (res.get("hits") or [])]

    def search_batch(
        self,
        queries: Sequence[str],
        *,
        top_k: int = 5,
        min_score: float | None = None,
        workers: int = 0,
        profile: str = "",
    ) -> list[list[MatchResult]]:
        h = self._active_handle()
        req: dict[str, Any] = {
            "queries": [str(q) for q in queries],
            "top_k": int(top_k),
            "workers": int(workers),
            "profile": profile,
        }
        ms = _validate_min_score(min_score)
        if ms is not None:
            req["min_score"] = ms
        res = take_json_envelope(self._lib, self._lib.rufuzzy_index_search_batch_json(h, encode_c_json(req)))
        return [
            [MatchResult.from_dict(item) for item in (row or [])]
            for row in (res.get("results") or [])
        ]

    def close(self) -> None:
        # Check PID BEFORE touching self._lock so a forked child never deadlocks on an inherited lock.
        if os.getpid() != self._owner_pid:
            self._closed = True
            self._handle = 0
            return
        with self._lock:
            if self._closed or self._handle <= 0:
                return
            self._closed = True
            h = self._handle
            self._handle = 0
        try:
            self._lib.rufuzzy_index_free(h)
        except Exception:
            pass

    def __enter__(self) -> RuFuzzyIndex:
        return self

    def __exit__(self, exc_type: Any, exc: Any, tb: Any) -> None:
        self.close()

    def __del__(self) -> None:
        try:
            self.close()
        except Exception:
            pass


class RuFuzzy:
    """Local in-process rufuzzy engine over C-ABI v1 (thread-safe, zero pip dependencies)."""

    def __init__(
        self,
        *,
        profile: str = "entity",
        lib_path: str | os.PathLike[str] | None = None,
    ) -> None:
        norm_profile = str(profile or "entity").strip().lower()
        if norm_profile not in ("entity", "product"):
            raise ValueError(f"Unsupported profile {profile!r}; expected 'entity' or 'product'")
        self._profile = norm_profile
        self._lib_path = lib_path
        self._lib = load_native(lib_path)

    @property
    def backend(self) -> str:
        return "native"

    @property
    def profile(self) -> str:
        return self._profile

    def _resolve_profile(self, profile: str | None) -> str:
        return self._profile if profile is None else str(profile)

    def version_info(self) -> dict[str, Any]:
        return version_info(lib_path=self._lib_path)

    def check_version(
        self,
        *,
        min_version: str | None = None,
        expected_abi: int = EXPECTED_ABI_VERSION,
        expected_schema: int | None = EXPECTED_INDEX_SCHEMA_VERSION,
        expected_rules: int | None = None,
    ) -> dict[str, Any]:
        return check_version(
            min_version=min_version,
            expected_abi=expected_abi,
            expected_schema=expected_schema,
            expected_rules=expected_rules,
            lib_path=self._lib_path,
        )

    def normalize(self, text: str, *, profile: str | None = None) -> str:
        check_fork_safety()
        res = take_json_envelope(
            self._lib,
            self._lib.rufuzzy_normalize_json(encode_c_str(str(text)), encode_c_str(self._resolve_profile(profile))),
        )
        return str(res["norm"])

    def phonetic(self, text: str, *, profile: str | None = None) -> PhoneticResult:
        check_fork_safety()
        res = take_json_envelope(
            self._lib,
            self._lib.rufuzzy_phonetic_json(encode_c_str(str(text)), encode_c_str(self._resolve_profile(profile))),
        )
        return PhoneticResult.from_dict(res)

    def ru_metaphone(self, text: str, *, profile: str | None = None) -> str:
        return self.phonetic(text, profile=profile).ru_meta

    def cross_keys(self, text: str, *, profile: str | None = None) -> list[str]:
        return list(self.phonetic(text, profile=profile).cross_keys)

    def score(self, query: str, target: str, *, profile: str | None = None) -> ScoreResult:
        check_fork_safety()
        res = take_json_envelope(
            self._lib,
            self._lib.rufuzzy_score_json(
                encode_c_str(str(query)),
                encode_c_str(str(target)),
                encode_c_str(self._resolve_profile(profile)),
            ),
        )
        return ScoreResult.from_dict(res)

    def score_batch(
        self,
        pairs: Iterable[tuple[str, str]],
        *,
        profile: str | None = None,
        workers: int = 0,
    ) -> list[ScoreResult]:
        check_fork_safety()
        pair_list = [[str(a), str(b)] for a, b in pairs]
        payload = encode_c_json(
            {"pairs": pair_list, "profile": self._resolve_profile(profile), "workers": int(workers)}
        )
        res = take_json_envelope(self._lib, self._lib.rufuzzy_score_batch_json(payload))
        return [ScoreResult.from_dict(item) for item in (res.get("results") or [])]

    def build_index(
        self,
        corpus: Sequence[str],
        *,
        profile: str | None = None,
        candidate_cap: int = 48,
        max_posting_df: int = 2048,
        min_score: float = 0.0,
    ) -> RuFuzzyIndex:
        return RuFuzzyIndex.build(
            corpus,
            profile=self._resolve_profile(profile),
            candidate_cap=candidate_cap,
            max_posting_df=max_posting_df,
            min_score=min_score,
            lib_path=self._lib_path,
        )

    def load_index(self, path: str | os.PathLike[str]) -> RuFuzzyIndex:
        return RuFuzzyIndex.load(path, lib_path=self._lib_path)
