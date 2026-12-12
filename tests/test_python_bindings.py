"""Comprehensive tests for rufuzzy Python bindings (native C-ABI v1 via ctypes)."""
from __future__ import annotations

import ctypes
import json
import math
import multiprocessing
import os
import signal
import sys
import tempfile
import time
import types
import unittest
from concurrent.futures import ThreadPoolExecutor
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]
PY_SRC = ROOT / "python"
if str(PY_SRC) not in sys.path:
    sys.path.insert(0, str(PY_SRC))

import rufuzzy  # noqa: E402
from rufuzzy import (  # noqa: E402
    RuFuzzy,
    RuFuzzyError,
    RuFuzzyForkError,
    RuFuzzyIndex,
    RuFuzzyVersionError,
    check_version,
    version_info,
)


def _spawn_worker_probe(py_src: str) -> tuple[str, float]:
    if py_src not in sys.path:
        sys.path.insert(0, py_src)
    from rufuzzy import RuFuzzy as _RuFuzzy

    eng = _RuFuzzy()
    res = eng.score("ксяоми", "Xiaomi")
    return eng.version_info()["library_version"], res.score


def _fork_after_load_probe(queue: multiprocessing.Queue) -> None:
    try:
        eng = RuFuzzy()
        eng.score("ксяоми", "Xiaomi")
        queue.put(("unexpected_ok", ""))
    except RuFuzzyForkError as exc:
        queue.put(("fork_error", str(exc)))
    except Exception as exc:  # pragma: no cover
        queue.put(("other_error", f"{type(exc).__name__}: {exc}"))


class TestNativePythonBindings(unittest.TestCase):
    def test_version_info_and_checks(self) -> None:
        info = version_info()
        self.assertEqual(info["backend"], "native")
        self.assertEqual(info["package_version"], rufuzzy.__version__)
        self.assertEqual(info["library_version"], rufuzzy.__version__)
        self.assertEqual(info["abi_version"], 1)
        self.assertEqual(info["index_schema_version"], 1)
        self.assertEqual(info["phonetic_rules_version"], 12)
        self.assertGreater(info["capabilities"], 0)

        checked = check_version(min_version="0.5.7", expected_abi=1, expected_schema=1, expected_rules=12)
        self.assertEqual(checked["library_version"], info["library_version"])

        with self.assertRaises(RuFuzzyVersionError):
            check_version(min_version="9.9.0")
        with self.assertRaises(RuFuzzyVersionError):
            check_version(expected_abi=99)

    def test_stateless_phonetic_score_and_v030_guards(self) -> None:
        eng = RuFuzzy()
        self.assertEqual(eng.normalize("ООО «ТехноМир»"), "техномир")
        ph = eng.phonetic("Xiaomi")
        self.assertEqual(ph.norm, "xiaomi")
        self.assertIn("SIAMI", ph.cross_keys)
        self.assertEqual(eng.ru_metaphone("подшипник"), "ПАЧИПНИК")
        self.assertEqual(eng.ru_metaphone("подшипник"), eng.ru_metaphone("пачипник"))

        s_cross = eng.score("ксяоми", "Xiaomi")
        self.assertGreaterEqual(s_cross.score, 0.99)
        self.assertTrue(s_cross.breakdown.cross_script_pair)

        # v0.3.0 / v0.4.0 / v0.4.1 / v0.4.2 / v0.4.3 SKU compaction, cross-script & guard cases via score_batch
        pairs = [
            ("P-6000", "P6000"),
            ("BM-2300W", "BM2300W"),
            ("BM-2300W", "BM2300"),
            ("МБ-23", "МБ23"),
            ("чехол для Samsung", "смартфон Samsung"),
            ("подарки для женщин", "подарки женщинам"),
            ("5 kg", "5 кг"),
            ("5 kg", "5"),
            ("Bort BWS-900", "Bort BWS900"),
            ("DeWalt DWE-560K", "DeWalt DWE560K"),
            ("ниндзя", "Ninja"),
            ("СберСтрахование", "СберСтрахование жизни"),
            ("ASUS RT-AX 53 U", "ASUS RT-AX53U"),
            ("ASUS RT-AX 53 U", "ASUS RT-AX 55 U"),
            ("ChatGPT", "ОДКБ"),
            ("Smartavia", "Мордовия"),
            ("KP.RU", "КПРФ"),
            ("Samsung Galaxy", "Планшеты Samsung Galaxy A"),
            ("KrasnodarMedia.su", "KrasnodarMedia"),
            ("Samsung monitor", "Samsung монитор"),
            ("Apple Watch adapter", "Apple Watch адаптер"),
            ("Samsung Smart TV adapter", "Samsung Smart TV адаптер"),
            ("кабель-адаптер", "кабель-adapter"),
            ("detector404.ru", "Detector404"),
            ("dzen.ru", "Дзен"),
            ("Триколор ТВ", "Tricolor TV"),
            ("realme P", "Realme B"),
            ("Чехол для смартфона POCO", "Чехол для смартфона Nike"),
            ("Чехол для смартфона POCO", "Чехол на смартфон POCO"),
            ("чехол на поко х7 про", "Чехол на POCO X7 Pro"),
            ("Telegram-канал", "Telegram"),
            ("Telegram-канал Baza", "Telegram-канал"),
            ("The Washington Post", "Вашингтон"),
            ("progoroduhta.ru", "прокуратура"),
            ("Государственное Собрание", "Государственное Собрание (Ил Тумэн)"),
            ("Х5 group", "X5 Group"),
            ("ваулина", "VALEHINO"),
        ]
        batch = eng.score_batch(pairs, profile="product", workers=4)
        self.assertEqual(len(batch), len(pairs))
        self.assertAlmostEqual(batch[0].score, 1.0, places=4)
        self.assertAlmostEqual(batch[1].score, 1.0, places=4)
        self.assertLess(batch[2].score, 0.60)
        self.assertAlmostEqual(batch[3].score, 1.0, places=4)
        self.assertLess(batch[4].score, 0.50)
        self.assertGreater(batch[5].score, 0.65)
        self.assertAlmostEqual(batch[6].score, 1.0, places=4)
        self.assertLess(batch[7].score, 0.60)
        self.assertAlmostEqual(batch[8].score, 1.0, places=4)
        self.assertAlmostEqual(batch[9].score, 1.0, places=4)
        self.assertAlmostEqual(batch[10].score, 1.0, places=4)
        self.assertLess(batch[11].score, 0.80)
        self.assertAlmostEqual(batch[12].score, 1.0, places=4)
        self.assertLess(batch[13].score, 0.60)
        self.assertLess(batch[14].score, 0.72)
        self.assertLess(batch[15].score, 0.72)
        self.assertLess(batch[16].score, 0.72)
        self.assertLess(batch[17].score, 0.72)
        self.assertAlmostEqual(batch[18].score, 1.0, places=4)
        self.assertAlmostEqual(batch[19].score, 1.0, places=4)
        self.assertAlmostEqual(batch[20].score, 1.0, places=4)
        self.assertAlmostEqual(batch[21].score, 1.0, places=4)
        self.assertAlmostEqual(batch[22].score, 1.0, places=4)
        self.assertAlmostEqual(batch[23].score, 1.0, places=4)
        self.assertAlmostEqual(batch[24].score, 1.0, places=4)
        self.assertAlmostEqual(batch[25].score, 1.0, places=4)
        self.assertLess(batch[26].score, 0.70)
        self.assertLess(batch[27].score, 0.70)
        self.assertGreater(batch[28].score, 0.82)
        self.assertAlmostEqual(batch[29].score, 1.0, places=4)
        self.assertLess(batch[30].score, 0.70)
        self.assertLess(batch[31].score, 0.72)
        self.assertLess(batch[32].score, 0.78)
        self.assertLess(batch[33].score, 0.72)
        self.assertLess(batch[34].score, 0.72)
        self.assertAlmostEqual(batch[35].score, 1.0, places=4)
        self.assertLess(batch[36].score, 0.76)

        with self.assertRaises(ValueError):
            eng.normalize("bad\x00nul")
        with self.assertRaises(RuFuzzyError):
            eng.score("a", "b", profile="unknown_profile")

    def test_index_build_save_load_batch_and_close(self) -> None:
        corpus = [
            "Xiaomi",
            "Grundfos",
            "Kärcher",
            "ООО «ТехноМир»",
            "BM-2300W",
            "iPhone 14",
            "iPhone 15",
        ]
        with tempfile.TemporaryDirectory() as tmp:
            rfz_path = Path(tmp) / "catalog.rfz"
            with RuFuzzyIndex.build(corpus, profile="entity") as idx:
                self.assertEqual(len(idx), len(corpus))
                fp1 = idx.fingerprint
                self.assertEqual(len(fp1), 64)
                st = idx.stats()
                self.assertEqual(st["len"], len(corpus))

                hits = idx.search("ксяоми", top_k=3, min_score=0.7)
                self.assertGreaterEqual(len(hits), 1)
                self.assertEqual(hits[0].text, "Xiaomi")
                self.assertGreaterEqual(hits[0].score, 0.99)

                fp_saved = idx.save(rfz_path)
                self.assertEqual(fp_saved, fp1)

                with self.assertRaises(ValueError):
                    idx.search("ксяоми", min_score=math.nan)
                with self.assertRaises(ValueError):
                    idx.search("ксяоми", min_score=1.5)

            # Closed handle raises cleanly; double close is idempotent.
            idx.close()
            with self.assertRaises(RuFuzzyError):
                idx.search("ксяоми")

            with RuFuzzyIndex.load(rfz_path) as loaded:
                self.assertEqual(loaded.fingerprint, fp1)
                batch = loaded.search_batch(["ксяоми", "грюндфос", "BM2300W"], top_k=2, workers=2)
                self.assertEqual(len(batch), 3)
                self.assertEqual(batch[0][0].text, "Xiaomi")
                self.assertEqual(batch[1][0].text, "Grundfos")
                self.assertEqual(batch[2][0].text, "BM-2300W")

            # Corrupted .rfz fails cleanly.
            bad_rfz = Path(tmp) / "corrupt.rfz"
            bad_rfz.write_bytes(b"not-a-valid-rfz")
            with self.assertRaises(RuFuzzyError):
                RuFuzzyIndex.load(bad_rfz)

    def test_thread_pool_concurrency(self) -> None:
        corpus = ["Xiaomi", "Grundfos", "Kärcher", "ООО «ТехноМир»", "Bosch", "Boss"]
        with RuFuzzyIndex.build(corpus) as idx:
            def _worker(i: int) -> str:
                q = "ксяоми" if i % 2 == 0 else "грюндфос"
                hits = idx.search(q, top_k=2)
                return hits[0].text if hits else ""

            with ThreadPoolExecutor(max_workers=8) as pool:
                outs = list(pool.map(_worker, range(160)))
            for i, txt in enumerate(outs):
                self.assertEqual(txt, "Xiaomi" if i % 2 == 0 else "Grundfos")

    def test_multiprocessing_spawn_and_fork_guard(self) -> None:
        # 1. Spawn works cleanly with fresh native runtime in child process.
        ctx_spawn = multiprocessing.get_context("spawn")
        with ctx_spawn.Pool(processes=1) as pool:
            ver, score = pool.apply(_spawn_worker_probe, (str(PY_SRC),))
        self.assertEqual(ver, rufuzzy.__version__)
        self.assertGreaterEqual(score, 0.99)

        # 2. Fork AFTER loading native runtime must raise RuFuzzyForkError immediately.
        if hasattr(os, "fork"):
            _ = RuFuzzy().score("ксяоми", "Xiaomi")
            ctx_fork = multiprocessing.get_context("fork")
            q: multiprocessing.Queue = ctx_fork.Queue()
            proc = ctx_fork.Process(target=_fork_after_load_probe, args=(q,))
            proc.start()
            proc.join(timeout=10)
            self.assertEqual(proc.exitcode, 0)
            kind, detail = q.get(timeout=5)
            self.assertEqual(kind, "fork_error", f"expected RuFuzzyForkError, got {kind}: {detail}")

    def test_default_profile_and_validation(self) -> None:
        rf_prod = RuFuzzy(profile="product")
        self.assertEqual(rf_prod.profile, "product")
        self.assertEqual(rf_prod.score("P-6000", "P6000").score, 1.0)
        self.assertLess(rf_prod.score("5 kg", "5").score, 0.60)
        self.assertGreaterEqual(rf_prod.score("ООО «ТехноМир»", "Техномир ГК", profile="entity").score, 0.99)
        with self.assertRaises(ValueError):
            RuFuzzy(profile="unknown_profile")

    def test_capi_rejects_malformed_score_batch_pairs(self) -> None:
        from rufuzzy._native import encode_c_str, load_native, take_c_string

        lib = load_native()
        bad_payloads = [
            '{"pairs":[["a","a","b"]]}',
            '{"pairs":[["a"]]}',
            '{"pairs":[[1,"a"]]}',
            '{"pairs":[null]}',
            '{"pairs":["ab"]}',
        ]
        for raw in bad_payloads:
            with self.subTest(payload=raw):
                resp = json.loads(take_c_string(lib, lib.rufuzzy_score_batch_json(encode_c_str(raw))))
                self.assertFalse(resp["ok"])
                self.assertIn("pairs[0]", resp["error"])

    def test_fork_close_does_not_deadlock_on_held_lock(self) -> None:
        if not hasattr(os, "fork"):
            self.skipTest("os.fork not available on this platform")
        idx = RuFuzzyIndex.build(["Xiaomi", "Grundfos"])
        try:
            idx._lock.acquire()
            try:
                pid = os.fork()
                if pid == 0:
                    try:
                        # Must return immediately without touching inherited held lock or Go runtime.
                        idx.close()
                        os._exit(0)
                    except BaseException:
                        os._exit(2)
                deadline = time.monotonic() + 5.0
                finished = False
                status = 0
                while time.monotonic() < deadline:
                    wpid, status = os.waitpid(pid, os.WNOHANG)
                    if wpid == pid:
                        finished = True
                        break
                    time.sleep(0.02)
                if not finished:
                    os.kill(pid, signal.SIGKILL)
                    os.waitpid(pid, 0)
                    self.fail("child process deadlocked in RuFuzzyIndex.close() after fork()")
                self.assertTrue(os.WIFEXITED(status) and os.WEXITSTATUS(status) == 0, f"child status={status}")
            finally:
                idx._lock.release()
        finally:
            idx.close()

    def test_verify_abi_and_capabilities_before_symbol_binding(self) -> None:
        from rufuzzy._native import _verify_abi_and_capabilities

        # Missing ABI symbol must raise RuFuzzyVersionError, not AttributeError
        with self.assertRaises(RuFuzzyVersionError):
            _verify_abi_and_capabilities(types.SimpleNamespace())  # type: ignore[arg-type]

        # Wrong ABI version
        wrong_abi = types.SimpleNamespace(rufuzzy_abi_version=lambda: 99)
        with self.assertRaises(RuFuzzyVersionError):
            _verify_abi_and_capabilities(wrong_abi)  # type: ignore[arg-type]

        # Missing required capabilities bitmask
        weak_caps = types.SimpleNamespace(
            rufuzzy_abi_version=lambda: 1,
            rufuzzy_capabilities=lambda: 0x01,
        )
        with self.assertRaises(RuFuzzyVersionError):
            _verify_abi_and_capabilities(weak_caps)  # type: ignore[arg-type]

    def test_trimpath_no_host_paths_in_native_library(self) -> None:
        info = version_info()
        lib_path = Path(info["library_path"])
        self.assertTrue(lib_path.is_file())
        data = lib_path.read_bytes()
        for forbidden in (str(ROOT).encode("utf-8"), b"/home/", b"/Users/"):
            self.assertNotIn(forbidden, data, f"Host path {forbidden!r} leaked into {lib_path.name}")


if __name__ == "__main__":
    unittest.main()
