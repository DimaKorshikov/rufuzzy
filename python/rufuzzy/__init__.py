"""rufuzzy — Russian & cross-script (EN<->RU) phonetic and indexed fuzzy matching.

Zero external Python dependencies (stdlib only). Wraps the native Go C-ABI v1
library (`librufuzzy`) via `ctypes` for stateless scoring, phonetic encoding,
and thread-safe in-process byte-arena index search (`RuFuzzy`, `RuFuzzyIndex`).
"""
from __future__ import annotations

__version__ = "0.5.6"
EXPECTED_ABI_VERSION = 1
EXPECTED_INDEX_SCHEMA_VERSION = 1
EXPECTED_PHONETIC_RULES_VERSION = 11

from .client import (
    IndexMeta,
    MatchResult,
    PhoneticResult,
    RuFuzzy,
    RuFuzzyError,
    RuFuzzyForkError,
    RuFuzzyIndex,
    RuFuzzyVersionError,
    ScoreBreakdown,
    ScoreResult,
    check_version,
    version_info,
)

__all__ = [
    "__version__",
    "EXPECTED_ABI_VERSION",
    "EXPECTED_INDEX_SCHEMA_VERSION",
    "EXPECTED_PHONETIC_RULES_VERSION",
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
