"""Low-level ctypes loader for librufuzzy (C-ABI v1) with fork-after-load protection."""
from __future__ import annotations

import ctypes
import json
import os
import platform
import threading
from pathlib import Path
from typing import Any

from . import EXPECTED_ABI_VERSION

# Required C-ABI v1 capability bitmask (phonetic | score | score_batch | index |
# index_save_load | index_search_batch | fingerprint).
REQUIRED_CAPABILITIES = 0x7F


class RuFuzzyError(RuntimeError):
    """Base error raised by rufuzzy Python bindings."""


class RuFuzzyVersionError(RuFuzzyError):
    """Raised when the native library version, ABI, schema, capabilities, or phonetic rules are incompatible."""


class RuFuzzyForkError(RuFuzzyError):
    """Raised when a process forks AFTER loading the Go C-shared runtime (unsafe in Go)."""


_LOCK = threading.Lock()
_LIB: ctypes.CDLL | None = None
_LIB_PATH: Path | None = None
_LOADED_PID: int | None = None
_LOADING = False
_FORKED_AFTER_LOAD = False
_DLL_DIR_HANDLES: list[Any] = []


def _on_fork_child() -> None:
    """Reset loader lock in a forked child and poison calls if Go runtime was loading or loaded."""
    global _LOCK, _FORKED_AFTER_LOAD
    if _LIB is not None or _LOADING or _LOADED_PID is not None:
        _FORKED_AFTER_LOAD = True
    _LOCK = threading.Lock()


if hasattr(os, "register_at_fork"):
    os.register_at_fork(after_in_child=_on_fork_child)


def shared_lib_filename() -> str:
    sys_name = platform.system()
    if sys_name == "Darwin":
        return "librufuzzy.dylib"
    if sys_name == "Windows":
        return "rufuzzy.dll"
    return "librufuzzy.so"


def _find_library(explicit_path: str | os.PathLike[str] | None = None) -> Path:
    candidates: list[Path] = []
    if explicit_path is not None:
        p = Path(explicit_path)
        if not p.is_file():
            raise RuFuzzyError(f"rufuzzy shared library not found at explicit path: {p}")
        return p

    env_path = os.environ.get("RUFUZZY_LIB_PATH")
    if env_path:
        p = Path(env_path)
        if p.is_file():
            return p
        raise RuFuzzyError(f"RUFUZZY_LIB_PATH points to a missing file: {p}")

    lib_name = shared_lib_filename()
    pkg_dir = Path(__file__).resolve().parent
    candidates.append(pkg_dir / lib_name)
    candidates.append(pkg_dir.parent.parent / "python" / "rufuzzy" / lib_name)
    candidates.append(pkg_dir.parent.parent / lib_name)
    for cand in candidates:
        if cand.is_file():
            return cand
    searched = ", ".join(str(c) for c in candidates)
    raise RuFuzzyError(
        f"Native rufuzzy shared library ({lib_name}) not found. Searched: {searched}. "
        "Run `make build-capi` or install a prebuilt rufuzzy wheel."
    )


def _require_symbol(lib: ctypes.CDLL, name: str) -> Any:
    fn = getattr(lib, name, None)
    if fn is None:
        raise RuFuzzyVersionError(
            f"Incompatible rufuzzy native library: missing required C-ABI symbol {name!r}."
        )
    return fn


def _verify_abi_and_capabilities(lib: ctypes.CDLL) -> None:
    """Validate ABI version and required capability flags BEFORE binding working symbols."""
    abi_fn = _require_symbol(lib, "rufuzzy_abi_version")
    abi_fn.argtypes = []
    abi_fn.restype = ctypes.c_int

    abi = int(abi_fn())
    if abi != EXPECTED_ABI_VERSION:
        raise RuFuzzyVersionError(
            f"Incompatible rufuzzy C-ABI version: library reports {abi}, "
            f"Python package requires {EXPECTED_ABI_VERSION}."
        )

    caps_fn = _require_symbol(lib, "rufuzzy_capabilities")
    caps_fn.argtypes = []
    caps_fn.restype = ctypes.c_uint64

    caps = int(caps_fn())
    missing = REQUIRED_CAPABILITIES & ~caps
    if missing:
        raise RuFuzzyVersionError(
            f"Incompatible rufuzzy C-ABI capabilities: library reports 0x{caps:x}, "
            f"missing required bitmask 0x{missing:x}."
        )


def _configure_work_signatures(lib: ctypes.CDLL) -> None:
    c_char_p = ctypes.c_char_p
    c_void_p = ctypes.c_void_p
    c_int = ctypes.c_int
    c_int64 = ctypes.c_int64

    # All string-returning C-ABI functions use c_void_p so we keep the exact raw pointer
    # and release it via rufuzzy_free_str (required for safe cross-CRT memory freeing on Windows).
    specs: list[tuple[str, list[Any], Any]] = [
        ("rufuzzy_index_schema_version", [], c_int),
        ("rufuzzy_phonetic_rules_version", [], c_int),
        ("rufuzzy_version", [], c_void_p),
        ("rufuzzy_version_info_json", [], c_void_p),
        ("rufuzzy_free_str", [c_void_p], None),
        ("rufuzzy_normalize_json", [c_char_p, c_char_p], c_void_p),
        ("rufuzzy_phonetic_json", [c_char_p, c_char_p], c_void_p),
        ("rufuzzy_score_json", [c_char_p, c_char_p, c_char_p], c_void_p),
        ("rufuzzy_score_batch_json", [c_char_p], c_void_p),
        ("rufuzzy_index_build_json", [c_char_p], c_void_p),
        ("rufuzzy_index_load_json", [c_char_p], c_void_p),
        ("rufuzzy_index_save_json", [c_int64, c_char_p], c_void_p),
        ("rufuzzy_index_stats_json", [c_int64], c_void_p),
        ("rufuzzy_index_search_json", [c_int64, c_char_p], c_void_p),
        ("rufuzzy_index_search_batch_json", [c_int64, c_char_p], c_void_p),
        ("rufuzzy_index_free", [c_int64], c_int),
    ]
    for sym, argtypes, restype in specs:
        fn = _require_symbol(lib, sym)
        fn.argtypes = argtypes
        fn.restype = restype


def check_fork_safety() -> None:
    """Reject calls from a child process forked AFTER loading the Go C-shared runtime."""
    if _FORKED_AFTER_LOAD or (_LOADED_PID is not None and os.getpid() != _LOADED_PID):
        owner = _LOADED_PID if _LOADED_PID is not None else "parent"
        raise RuFuzzyForkError(
            f"rufuzzy native library was loaded in PID {owner} before fork() "
            f"(current PID {os.getpid()}). Go C-shared runtimes cannot be used across fork(). "
            "Use multiprocessing start method 'spawn', fork BEFORE loading rufuzzy, "
            "or use ThreadPoolExecutor."
        )


def load_native(lib_path: str | os.PathLike[str] | None = None) -> ctypes.CDLL:
    global _LIB, _LIB_PATH, _LOADED_PID, _LOADING
    check_fork_safety()
    if _LIB is not None:
        return _LIB
    with _LOCK:
        check_fork_safety()
        if _LIB is not None:
            return _LIB
        path = _find_library(lib_path)
        _LOADING = True
        try:
            if platform.system() == "Windows" and hasattr(os, "add_dll_directory"):
                _DLL_DIR_HANDLES.append(os.add_dll_directory(str(path.parent)))
            lib = ctypes.CDLL(str(path))
            # Once dlopen succeeds, Go runtime threads are live in this PID.
            _LOADED_PID = os.getpid()
            _verify_abi_and_capabilities(lib)
            _configure_work_signatures(lib)
            _LIB = lib
            _LIB_PATH = path
            return _LIB
        finally:
            _LOADING = False


def loaded_library_path() -> Path | None:
    return _LIB_PATH


def take_c_string(lib: ctypes.CDLL, ptr: int | None) -> str:
    if not ptr:
        raise RuFuzzyError("rufuzzy native call returned NULL string pointer")
    try:
        return ctypes.string_at(ptr).decode("utf-8")
    finally:
        lib.rufuzzy_free_str(ptr)


def take_json_envelope(lib: ctypes.CDLL, ptr: int | None) -> dict[str, Any]:
    raw = take_c_string(lib, ptr)
    try:
        data = json.loads(raw)
    except json.JSONDecodeError as exc:
        raise RuFuzzyError(f"rufuzzy native call returned invalid JSON: {exc}") from exc
    if not isinstance(data, dict):
        raise RuFuzzyError("rufuzzy native call returned unexpected JSON payload")
    if not data.get("ok", False):
        raise RuFuzzyError(str(data.get("error") or "unknown native rufuzzy error"))
    return data


def encode_c_str(s: str) -> bytes:
    if "\x00" in s:
        raise ValueError("NUL byte (\\x00) is not allowed in C-ABI string arguments")
    return s.encode("utf-8")


def encode_c_json(payload: dict[str, Any]) -> bytes:
    # json.dumps escapes U+0000 as \u0000, so the resulting UTF-8 payload never contains raw NUL bytes.
    return json.dumps(payload, ensure_ascii=False, allow_nan=False, separators=(",", ":")).encode("utf-8")
