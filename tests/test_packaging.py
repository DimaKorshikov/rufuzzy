"""Unit tests for rufuzzy Python packaging (setup.py, PyPI README rewriting, conda-forge recipe, CI pins)."""
from __future__ import annotations

import importlib.util
import os
import re
import struct
import tempfile
import types
import unittest
from pathlib import Path
from unittest import mock

ROOT = Path(__file__).resolve().parents[1]


def _load_setup_module():
    spec = importlib.util.spec_from_file_location("rufuzzy_setup_mod", ROOT / "setup.py")
    assert spec is not None and spec.loader is not None
    mod = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(mod)
    return mod


def _make_elf(e_type: int, e_machine: int, ei_class: int = 2, ei_data: int = 1) -> bytes:
    endian = "<" if ei_data == 1 else ">"
    return b"\x7fELF" + bytes([ei_class, ei_data]) + b"\x00" * 10 + struct.pack(endian + "HH", e_type, e_machine) + b"\x00" * 16


def _make_macho(cputype: int, filetype: int = 6) -> bytes:
    return b"\xcf\xfa\xed\xfe" + struct.pack("<III", cputype, 0, filetype) + b"\x00" * 16


def _make_pe(machine: int, characteristics: int = 0x2002) -> bytes:
    dos = bytearray(0x40)
    dos[0:2] = b"MZ"
    struct.pack_into("<I", dos, 0x3C, 0x40)
    pe = b"PE\x00\x00" + struct.pack("<H", machine) + b"\x00" * 16 + struct.pack("<H", characteristics)
    return bytes(dos) + pe + b"\x00" * 16


class TestPackagingHelpers(unittest.TestCase):
    @classmethod
    def setUpClass(cls) -> None:
        cls.setup_mod = _load_setup_module()

    def test_project_version_matches_go(self) -> None:
        go_ver = re.search(r'Version\s*=\s*"([^"]+)"', (ROOT / "version.go").read_text(encoding="utf-8"))
        self.assertIsNotNone(go_ver)
        assert go_ver is not None
        self.assertEqual(self.setup_mod.read_project_version(), go_ver.group(1))

    def test_build_pypi_readme_rewrites_assets_srcset_and_respects_fence_length(self) -> None:
        ver = self.setup_mod.read_project_version()
        rewritten = self.setup_mod.build_pypi_readme()
        expected_raw = f"https://raw.githubusercontent.com/DimaKorshikov/rufuzzy/v{ver}/assets/"
        expected_blob = f"https://github.com/DimaKorshikov/rufuzzy/blob/v{ver}/"
        expected_tree = f"https://github.com/DimaKorshikov/rufuzzy/tree/v{ver}/"

        self.assertIn(f'{expected_raw}cover.jpg"', rewritten)
        self.assertIn(f'{expected_raw}benchmark-light.svg"', rewritten)
        self.assertIn(f'{expected_raw}benchmark-dark.svg"', rewritten)
        self.assertIn(f'{expected_raw}pipeline-light.svg"', rewritten)
        self.assertIn(f'{expected_raw}pipeline-dark.svg"', rewritten)
        self.assertIn(f'href="{expected_blob}ROADMAP.md"', rewritten)
        self.assertIn(f'href="{expected_blob}CHANGELOG.md"', rewritten)
        self.assertIn(f'href="{expected_blob}LICENSE"', rewritten)
        self.assertIn(f'href="{expected_tree}examples/10_browser_wasm/"', rewritten)
        self.assertIn(f"({expected_tree}packaging/conda-forge/)", rewritten)

        # Every <img src> and <source srcset> candidate pointing to repo assets MUST use exact tag v{ver}
        expected_asset_urls = {
            f"{expected_raw}cover.jpg",
            f"{expected_raw}benchmark-light.svg",
            f"{expected_raw}benchmark-dark.svg",
            f"{expected_raw}pipeline-light.svg",
            f"{expected_raw}pipeline-dark.svg",
        }
        spec_rc = importlib.util.spec_from_file_location("rufuzzy_release_check", ROOT / "tools" / "release_check.py")
        assert spec_rc is not None and spec_rc.loader is not None
        rc_mod = importlib.util.module_from_spec(spec_rc)
        spec_rc.loader.exec_module(rc_mod)

        found_asset_urls: set[str] = set()
        for m_img in re.finditer(r'<img\b[^>]*\bsrc="([^"]+)"', rewritten):
            url = m_img.group(1).strip()
            if "/assets/" in url or url.startswith("assets/"):
                self.assertTrue(url.startswith(expected_raw), f"Asset URL does not match release tag v{ver}: {url}")
                found_asset_urls.add(url)
        for m_src in re.finditer(r'<source\b[^>]*\bsrcset="([^"]+)"', rewritten):
            for url in rc_mod._split_srcset_candidates(m_src.group(1)):
                if "/assets/" in url or url.startswith("assets/"):
                    self.assertTrue(url.startswith(expected_raw), f"Asset URL does not match release tag v{ver}: {url}")
                    found_asset_urls.add(url)
        self.assertEqual(found_asset_urls, expected_asset_urls)
        # Ensure data: URI with comma inside srcset is not mis-split
        self.assertEqual(
            rc_mod._split_srcset_candidates("data:image/png;base64,AAAA 1x, https://example.com/assets/b.png 2x"),
            ["data:image/png;base64,AAAA", "https://example.com/assets/b.png"],
        )

        # In-page anchors stay relative
        self.assertIn('href="#быстрый-старт"', rewritten)
        self.assertIn('href="#сравнение-качества-поиска"', rewritten)

        # No relative asset or repo HTML attributes remain
        self.assertNotIn('src="assets/', rewritten)
        self.assertNotIn('srcset="assets/', rewritten)
        self.assertNotIn('href="LICENSE"', rewritten)
        self.assertNotIn('href="ROADMAP.md"', rewritten)

        # Multi-candidate srcset (including data: URI with comma) and 4-backtick outer fence enclosing 3-backtick inner fence
        sample = (
            'Outside: <img srcset="assets/a.svg 1x, assets/b.svg 2x" src="assets/a.svg" /> [doc](ROADMAP.md)\n'
            'DataSrcset: <img srcset="data:image/png;base64,AAAA 1x, assets/b.png 2x" />\n'
            "````markdown\n"
            "```html\n"
            '<img src="assets/inside3.svg" />\n'
            "```\n"
            '<img src="assets/still-inside4.svg" /> [doc](ROADMAP.md)\n'
            "````\n"
            "After: [dir](examples/)\n"
        )
        out = self.setup_mod.build_pypi_readme(sample, version="1.2.3")
        self.assertIn(
            'srcset="https://raw.githubusercontent.com/DimaKorshikov/rufuzzy/v1.2.3/assets/a.svg 1x, '
            'https://raw.githubusercontent.com/DimaKorshikov/rufuzzy/v1.2.3/assets/b.svg 2x"',
            out,
        )
        self.assertIn(
            'srcset="data:image/png;base64,AAAA 1x, '
            'https://raw.githubusercontent.com/DimaKorshikov/rufuzzy/v1.2.3/assets/b.png 2x"',
            out,
        )
        self.assertIn('<img src="assets/inside3.svg" />', out)
        self.assertIn('<img src="assets/still-inside4.svg" /> [doc](ROADMAP.md)', out)
        self.assertIn("https://github.com/DimaKorshikov/rufuzzy/tree/v1.2.3/examples/", out)

    def test_platform_tag_parsing_universal2_and_conda_cross_tags(self) -> None:
        m = self.setup_mod
        self.assertEqual(m.target_platforms_from_plat("manylinux_2_28_x86_64"), ("Linux", {"x86_64"}))
        self.assertEqual(m.target_platforms_from_plat("manylinux_2_28_aarch64"), ("Linux", {"aarch64"}))
        self.assertEqual(m.target_platforms_from_plat("macosx_11_0_arm64"), ("Darwin", {"aarch64"}))
        self.assertEqual(m.target_platforms_from_plat("macosx_11_0_x86_64"), ("Darwin", {"x86_64"}))
        self.assertEqual(m.target_platforms_from_plat("macosx_11_0_universal2"), ("Darwin", {"x86_64", "aarch64"}))
        self.assertEqual(m.target_platforms_from_plat("win_amd64"), ("Windows", {"x86_64"}))
        self.assertEqual(
            m.target_platforms_from_plat("manylinux_2_28_x86_64.manylinux2014_x86_64"),
            ("Linux", {"x86_64"}),
        )

        for bad in ("linux_x86_64.win_amd64", "bad tag", "manylinux_2_28_x86_64..linux_x86_64", "unknown_arch"):
            with self.assertRaises(RuntimeError):
                m.target_platforms_from_plat(bad)

        # Implicit macOS universal2 tag narrows to single compiled arch, keeping deployment target prefix
        self.assertEqual(
            m.adapt_implicit_wheel_plat("macosx_11_0_universal2", "Darwin", {"aarch64"}),
            "macosx_11_0_arm64",
        )
        self.assertEqual(
            m.adapt_implicit_wheel_plat("macosx_12_0_universal2", "Darwin", {"x86_64"}),
            "macosx_12_0_x86_64",
        )
        self.assertEqual(
            m.adapt_implicit_wheel_plat("macosx_11_0_universal2", "Darwin", {"x86_64", "aarch64"}),
            "macosx_11_0_universal2",
        )

        # Conda-forge cross-compilation tags align with GOOS/GOARCH target instead of host interpreter
        self.assertEqual(
            m.adapt_implicit_wheel_plat("macosx_11_0_x86_64", "Darwin", {"aarch64"}),
            "macosx_11_0_arm64",
        )
        self.assertEqual(
            m.adapt_implicit_wheel_plat("linux_x86_64", "Linux", {"aarch64"}),
            "linux_aarch64",
        )
        self.assertEqual(
            m.adapt_implicit_wheel_plat("manylinux_2_28_x86_64", "Linux", {"x86_64"}),
            "manylinux_2_28_x86_64",
        )

        with mock.patch.dict(os.environ, {"GOOS": "darwin", "GOARCH": "arm64"}, clear=False):
            self.assertEqual(m.go_build_platform(), ("Darwin", "aarch64"))
        with mock.patch.dict(os.environ, {"GOOS": "windows", "GOARCH": "amd64"}, clear=False):
            self.assertEqual(m.go_build_platform(), ("Windows", "x86_64"))
        with mock.patch.dict(os.environ, {"GOOS": "plan9"}, clear=False):
            with self.assertRaises(RuntimeError):
                m.go_build_platform()

    def test_bdist_wheel_get_tag_universal2_and_conda_cross_builds(self) -> None:
        m = self.setup_mod
        if not hasattr(m, "bdist_wheel"):
            self.skipTest("bdist_wheel not available in this setuptools environment")
        base_cls = m._bdist_wheel

        with tempfile.TemporaryDirectory() as td:
            build_lib = Path(td)
            pkg_out = build_lib / "rufuzzy"
            pkg_out.mkdir(parents=True, exist_ok=True)
            (pkg_out / "librufuzzy.dylib").write_bytes(_make_macho(0x0100000C, filetype=6))
            (pkg_out / "librufuzzy.so").write_bytes(_make_elf(e_type=3, e_machine=183))

            fake_build_py = types.SimpleNamespace(build_lib=str(build_lib))

            def _run_get_tag(default_plat: str, env: dict[str, str], explicit_plat: str | None = None) -> tuple[str, str, str]:
                dist = m.BinaryDistribution({"name": "rufuzzy", "version": "0.5.0"})
                cmd = m.bdist_wheel(dist)
                cmd.plat_name = explicit_plat
                cmd.finalize_options()
                with (
                    mock.patch.dict(os.environ, env, clear=False),
                    mock.patch.object(base_cls, "get_tag", return_value=("py3", "none", default_plat)),
                    mock.patch.object(cmd, "get_finalized_command", return_value=fake_build_py),
                ):
                    return cmd.get_tag()

            # 1. macOS universal2 Python building single-arch arm64 Go dylib -> narrows to macosx_11_0_arm64
            tag = _run_get_tag(
                "macosx_11_0_universal2",
                {"GOOS": "darwin", "GOARCH": "arm64", "RUFUZZY_PLAT_NAME": ""},
            )
            self.assertEqual(tag, ("py3", "none", "macosx_11_0_arm64"))

            # 2. conda-forge osx-arm64 cross-compile on osx-64 host -> emits macosx_11_0_arm64
            tag_cf_mac = _run_get_tag(
                "macosx_11_0_x86_64",
                {"GOOS": "darwin", "GOARCH": "arm64", "RUFUZZY_PLAT_NAME": ""},
            )
            self.assertEqual(tag_cf_mac, ("py3", "none", "macosx_11_0_arm64"))

            # 3. conda-forge linux-aarch64 cross-compile on linux-64 host -> emits linux_aarch64
            tag_cf_lin = _run_get_tag(
                "linux_x86_64",
                {"GOOS": "linux", "GOARCH": "arm64", "RUFUZZY_PLAT_NAME": ""},
            )
            self.assertEqual(tag_cf_lin, ("py3", "none", "linux_aarch64"))

            # 4. Explicit RUFUZZY_PLAT_NAME=macosx_11_0_universal2 is NOT narrowed (strictly requires fat dylib)
            tag_explicit = _run_get_tag(
                "macosx_11_0_universal2",
                {"GOOS": "darwin", "GOARCH": "arm64", "RUFUZZY_PLAT_NAME": "macosx_11_0_universal2"},
            )
            self.assertEqual(tag_explicit, ("py3", "none", "macosx_11_0_universal2"))
            with self.assertRaises(RuntimeError):
                m.validate_prebuilt_binary(pkg_out / "librufuzzy.dylib", "Darwin", "universal2")

    def test_binary_header_and_image_type_validation_synthetic_and_host(self) -> None:
        m = self.setup_mod
        with tempfile.TemporaryDirectory() as td:
            root = Path(td)

            # Linux ELF ET_DYN (3) accepted; ET_REL (1) & ET_EXEC (2) rejected
            elf_x64 = root / "librufuzzy.so"
            elf_x64.write_bytes(_make_elf(e_type=3, e_machine=62))
            m.validate_prebuilt_binary(elf_x64, "Linux", {"x86_64"})
            with self.assertRaises(RuntimeError):
                m.validate_prebuilt_binary(elf_x64, "Linux", {"aarch64"})
            with self.assertRaises(RuntimeError):
                m.validate_prebuilt_binary(elf_x64, "Windows", {"x86_64"})

            elf_obj = root / "obj.so"
            elf_obj.write_bytes(_make_elf(e_type=1, e_machine=62))
            with self.assertRaises(RuntimeError):
                m.validate_prebuilt_binary(elf_obj, "Linux", {"x86_64"})

            # macOS Mach-O MH_DYLIB (6) accepted; MH_OBJECT (1) rejected; fat universal2 verified
            mach_arm = root / "librufuzzy.dylib"
            mach_arm.write_bytes(_make_macho(0x0100000C, filetype=6))
            m.validate_prebuilt_binary(mach_arm, "Darwin", {"aarch64"})
            with self.assertRaises(RuntimeError):
                m.validate_prebuilt_binary(mach_arm, "Darwin", {"x86_64"})
            with self.assertRaises(RuntimeError):
                m.validate_prebuilt_binary(mach_arm, "Darwin", "universal2")

            mach_obj = root / "obj.dylib"
            mach_obj.write_bytes(_make_macho(0x0100000C, filetype=1))
            with self.assertRaises(RuntimeError):
                m.validate_prebuilt_binary(mach_obj, "Darwin", {"aarch64"})

            slice1 = _make_macho(0x01000007, filetype=6)
            slice2 = _make_macho(0x0100000C, filetype=6)
            off1 = 8 + 2 * 20
            off2 = off1 + len(slice1)
            fat_hdr = (
                b"\xca\xfe\xba\xbe"
                + struct.pack(">I", 2)
                + struct.pack(">IIIII", 0x01000007, 0, off1, len(slice1), 0)
                + struct.pack(">IIIII", 0x0100000C, 0, off2, len(slice2), 0)
            )
            mach_fat = root / "fat.dylib"
            mach_fat.write_bytes(fat_hdr + slice1 + slice2)
            m.validate_prebuilt_binary(mach_fat, "Darwin", "universal2")

            # Windows PE DLL (IMAGE_FILE_DLL=0x2000) accepted; plain EXE rejected
            pe_x64 = root / "rufuzzy.dll"
            pe_x64.write_bytes(_make_pe(0x8664, characteristics=0x2002))
            m.validate_prebuilt_binary(pe_x64, "Windows", {"x86_64"})
            with self.assertRaises(RuntimeError):
                m.validate_prebuilt_binary(pe_x64, "Windows", {"aarch64"})

            pe_exe = root / "not_a_dll.dll"
            pe_exe.write_bytes(_make_pe(0x8664, characteristics=0x0002))
            with self.assertRaises(RuntimeError):
                m.validate_prebuilt_binary(pe_exe, "Windows", {"x86_64"})

        # Validate real compiled library if present in checkout
        host_os, host_arch = m.host_platform()
        real_lib = ROOT / "python" / "rufuzzy" / m.shared_lib_name(host_os)
        if real_lib.is_file():
            m.validate_prebuilt_binary(real_lib, host_os, {host_arch})

    def test_conda_forge_recipe_and_workflow_security(self) -> None:
        recipe_path = ROOT / "packaging" / "conda-forge" / "recipe.yaml"
        self.assertTrue(recipe_path.is_file())
        recipe_text = recipe_path.read_text(encoding="utf-8")
        ver = self.setup_mod.read_project_version()
        self.assertIn("schema_version: 1", recipe_text)
        self.assertIn(f'version: "{ver}"', recipe_text)
        self.assertIn("homepage: https://rulemma.ru/", recipe_text)
        self.assertIn("documentation: https://rulemma.ru/", recipe_text)
        self.assertNotIn("doc_url:", recipe_text)
        self.assertIn("license: MIT", recipe_text)
        self.assertIn("- DimaKorshikov", recipe_text)
        self.assertIn("https://pypi.org/packages/source/", recipe_text)

        # Verify all GitHub Actions in both workflows are SHA-pinned
        sha_pin_re = re.compile(r"^\s*-?\s*uses:\s+([^@\s]+)@([0-9a-f]{40})\b")
        any_uses_re = re.compile(r"^\s*-?\s*uses:\s+(\S+)")
        for wf in sorted((ROOT / ".github" / "workflows").glob("*.yml")):
            lines = wf.read_text(encoding="utf-8").splitlines()
            uses_lines = [line for line in lines if any_uses_re.match(line)]
            self.assertGreater(len(uses_lines), 0, f"No uses: found in {wf.name}")
            for line in uses_lines:
                self.assertIsNotNone(sha_pin_re.match(line), f"Unpinned action in {wf.name}: {line.strip()}")

    def test_release_freshness_gate_catches_stale_benchmarks_svgs_and_readme(self) -> None:
        import copy
        import json

        spec = importlib.util.spec_from_file_location("rufuzzy_release_check", ROOT / "tools" / "release_check.py")
        assert spec is not None and spec.loader is not None
        rc = importlib.util.module_from_spec(spec)
        spec.loader.exec_module(rc)

        ver = self.setup_mod.read_project_version()
        good_data = json.loads((ROOT / "benchmarks" / "results.json").read_text(encoding="utf-8"))
        good_svgs = {
            f"assets/{kind}-{theme}.svg": (ROOT / f"assets/{kind}-{theme}.svg").read_text(encoding="utf-8")
            for theme in ("light", "dark")
            for kind in ("benchmark", "pipeline")
        }
        good_readme = (ROOT / "README.md").read_text(encoding="utf-8")

        errs: list[str] = []
        rc.validate_release_freshness(ver, good_data, good_svgs, good_readme, errs)
        self.assertEqual(errs, [])

        # 0. Russian pluralization in header subtitle works for singular/few/many fp_at_080 and neg_n
        for fp_val, neg_val, expected_frag in (
            (1, 161, "1 ложное совпадение из 161 отрицательной пары"),
            (2, 111, "2 ложных совпадения из 111 отрицательных пар"),
            (5, 101, "5 ложных совпадений из 101 отрицательной пары"),
            (11, 121, "11 ложных совпадений из 121 отрицательной пары"),
            (21, 156, "21 ложное совпадение из 156 отрицательных пар"),
        ):
            d_pl = copy.deepcopy(good_data)
            ru_pl = next(m for m in d_pl["quality"] if m["key"] == "rufuzzy_v01")
            ru_pl["golden_pairwise"]["fp_at_080"] = fp_val
            ru_pl["golden_pairwise"]["neg_n"] = neg_val
            r_pl = re.sub(
                r"\d+ ложн\S+ совпаден\S+ из \d+ отрицательн\S+ пар\S*",
                expected_frag,
                good_readme,
                count=1,
            )
            e_pl: list[str] = []
            rc.validate_release_freshness(ver, d_pl, good_svgs, r_pl, e_pl)
            self.assertEqual(e_pl, [], f"failed for {expected_frag}: {e_pl}")

        # 1. Stale ONLY <img src> pointing to v0.4.3 while <source srcset> stays fresh
        stale_img_readme = good_readme.replace(
            '<img src="assets/benchmark-light.svg"',
            '<img src="https://raw.githubusercontent.com/DimaKorshikov/rufuzzy/v0.4.3/assets/benchmark-light.svg"',
            1,
        )
        e1: list[str] = []
        rc.validate_release_freshness(ver, good_data, good_svgs, stale_img_readme, e1)
        self.assertTrue(any("v0.4.3" in msg for msg in e1), e1)

        # 2. Missing 10000 scaling size
        d_no_10k = copy.deepcopy(good_data)
        del d_no_10k["scaling"]["10000"]
        e2: list[str] = []
        rc.validate_release_freshness(ver, d_no_10k, good_svgs, good_readme, e2)
        self.assertTrue(any("10000" in msg for msg in e2), e2)

        # 3. Missing single non-highlighted worker (rapidfuzz_ratio in 50000)
        d_no_ratio = copy.deepcopy(good_data)
        d_no_ratio["scaling"]["50000"] = [r for r in d_no_ratio["scaling"]["50000"] if r["key"] != "rapidfuzz_ratio"]
        e3a: list[str] = []
        rc.validate_release_freshness(ver, d_no_ratio, good_svgs, good_readme, e3a)
        self.assertTrue(any("rapidfuzz_ratio" in msg and "50000" in msg for msg in e3a), e3a)

        # 4. Missing pg_trgm block
        d_no_pg = copy.deepcopy(good_data)
        del d_no_pg["pg_trgm"]
        e3b: list[str] = []
        rc.validate_release_freshness(ver, d_no_pg, good_svgs, good_readme, e3b)
        self.assertTrue(any("pg_trgm" in msg for msg in e3b), e3b)

        # 5. Null / zero WASM node_init_ms and chromium_init_ms (must be finite > 0)
        for field in ("node_init_ms", "chromium_init_ms"):
            for bad_val in (None, 0, 0.0, -1.0, float("nan"), True):
                d_bad_init = copy.deepcopy(good_data)
                d_bad_init["wasm"][field] = bad_val
                e_init: list[str] = []
                rc.validate_release_freshness(ver, d_bad_init, good_svgs, good_readme, e_init)
                self.assertTrue(any(field in msg for msg in e_init), (field, bad_val, e_init))

        # 6. Empty go_competitors.rows
        d_no_go = copy.deepcopy(good_data)
        d_no_go["go_competitors"]["rows"] = []
        e3: list[str] = []
        rc.validate_release_freshness(ver, d_no_go, good_svgs, good_readme, e3)
        self.assertTrue(any("go_competitors.rows" in msg for msg in e3), e3)

        # 7. Stale version in stage
        d_stale_stage = copy.deepcopy(good_data)
        d_stale_stage["stage"] = d_stale_stage["stage"].replace(ver, "0.4.3")
        e4: list[str] = []
        rc.validate_release_freshness(ver, d_stale_stage, good_svgs, good_readme, e4)
        self.assertTrue(any("stage" in msg for msg in e4), e4)

        # 8. Missing WASM 50000 catalog
        d_no_w50 = copy.deepcopy(good_data)
        d_no_w50["wasm"]["catalogs"] = [c for c in d_no_w50["wasm"]["catalogs"] if c["size"] != 50000]
        e5: list[str] = []
        rc.validate_release_freshness(ver, d_no_w50, good_svgs, good_readme, e5)
        self.assertTrue(any("50000" in msg for msg in e5), e5)

        # 9. Swapped WASM 10k and 50k timings ONLY in overview table row (detailed paragraph unchanged)
        c10_s = f"{good_data['wasm']['catalogs'][0]['p50_ms']:.2f}"
        c50_s = f"{good_data['wasm']['catalogs'][1]['p50_ms']:.2f}"
        swapped_ov_readme = good_readme.replace(
            f"10k за {c10_s} мс / 50k за {c50_s} мс",
            f"10k за {c50_s} мс / 50k за {c10_s} мс",
            1,
        )
        self.assertNotEqual(swapped_ov_readme, good_readme)
        e6: list[str] = []
        rc.validate_release_freshness(ver, good_data, good_svgs, swapped_ov_readme, e6)
        self.assertTrue(any("overview WASM row" in msg for msg in e6), e6)

        # 10. Swapped WASM 10k and 50k timings ONLY in detailed paragraph (overview table unchanged)
        swapped_det_readme = good_readme.replace(
            f"10 000 организаций составляет p50 = {c10_s} мс",
            f"10 000 организаций составляет p50 = {c50_s} мс",
            1,
        ).replace(
            f"50 000 организаций — p50 = {c50_s} мс",
            f"50 000 организаций — p50 = {c10_s} мс",
            1,
        )
        e6b: list[str] = []
        rc.validate_release_freshness(ver, good_data, good_svgs, swapped_det_readme, e6b)
        self.assertTrue(any("WASM 10k" in msg for msg in e6b) and any("WASM 50k" in msg for msg in e6b), e6b)

        # 11. Tampered competitor p50 (AnyAscii -> 999.99)
        any_row = next(r for r in good_data["scaling"]["200000"] if r["key"] == "rapidfuzz_anyascii_ratio")
        bad_comp_readme = good_readme.replace(f"| {any_row['p50_ms']:.2f} мс |", "| 999.99 мс |", 1)
        e7: list[str] = []
        rc.validate_release_freshness(ver, good_data, good_svgs, bad_comp_readme, e7)
        self.assertTrue(any("AnyAscii + RapidFuzz ratio" in msg for msg in e7), e7)

        # 12a. SVG missing version in <title>
        bad_svg_title = dict(good_svgs)
        bad_svg_title["assets/benchmark-light.svg"] = re.sub(
            r"<title>[^<]+</title>", "<title>Без версии</title>", bad_svg_title["assets/benchmark-light.svg"]
        )
        e8a: list[str] = []
        rc.validate_release_freshness(ver, good_data, bad_svg_title, good_readme, e8a)
        self.assertTrue(any("<title>" in msg for msg in e8a), e8a)

        # 12b. SVG carrying stale version label
        bad_svg_ver = dict(good_svgs)
        bad_svg_ver["assets/pipeline-light.svg"] = bad_svg_ver["assets/pipeline-light.svg"].replace(
            "</svg>", "<text>v0.4.1</text></svg>"
        )
        e8b: list[str] = []
        rc.validate_release_freshness(ver, good_data, bad_svg_ver, good_readme, e8b)
        self.assertTrue(any("0.4.1" in msg for msg in e8b), e8b)

        # 13. Every repeated WASM gzip mention & caveat #3 BuildIndex duration in README
        gz_str = f"{good_data['wasm']['gzip_mib']:.2f}"
        for target_snippet in (
            f'alt="WebAssembly {gz_str} MB gzip"',
            f"компактный бинарник `{gz_str} МБ gzip`",
            f"WebAssembly: браузер и Node.js ({gz_str} МБ gzip,",
            f"WebAssembly ({gz_str} МБ gzip, -trimpath)",
        ):
            mut = good_readme.replace(target_snippet, target_snippet.replace(gz_str, "9.99"), 1)
            self.assertNotEqual(mut, good_readme, target_snippet)
            em: list[str] = []
            rc.validate_release_freshness(ver, good_data, good_svgs, mut, em)
            self.assertTrue(any("WASM" in msg for msg in em), (target_snippet, em))

        go_200 = next(r for r in good_data["scaling"]["200000"] if r["key"] == "rufuzzy_v01")
        build_s = f"~{go_200['build_ms'] / 1000.0:.1f} с в Go"
        mut_build = good_readme.replace(build_s, "~99.9 с в Go", 1)
        self.assertNotEqual(mut_build, good_readme)
        eb: list[str] = []
        rc.validate_release_freshness(ver, good_data, good_svgs, mut_build, eb)
        self.assertTrue(any("BuildIndex" in msg for msg in eb), eb)

        # 14. PostgreSQL fresh vs archived provenance labeling in render_results_md & release_check
        import sys

        bench_dir = str(ROOT / "benchmarks")
        if bench_dir not in sys.path:
            sys.path.insert(0, bench_dir)
        from compare_models import render_results_md

        d_pg_fresh = copy.deepcopy(good_data)
        d_pg_fresh["pg_trgm"]["date"] = d_pg_fresh["scaling_date"]
        d_pg_fresh["pg_trgm"]["rufuzzy_version"] = ver
        md_fresh = render_results_md(d_pg_fresh)
        self.assertNotIn("архивный ориентир", md_fresh)
        readme_fresh = good_readme.replace("(GIN %, архив)", "(GIN %)").replace("(GiST KNN, архив)", "(GiST KNN)")
        ef: list[str] = []
        rc.validate_release_freshness(ver, d_pg_fresh, good_svgs, readme_fresh, ef)
        self.assertEqual(ef, [])

        d_pg_old_ver = copy.deepcopy(d_pg_fresh)
        d_pg_old_ver["pg_trgm"]["rufuzzy_version"] = "0.5.0"
        self.assertIn("архивный ориентир", render_results_md(d_pg_old_ver))
        eo: list[str] = []
        rc.validate_release_freshness(ver, d_pg_old_ver, good_svgs, readme_fresh, eo)
        self.assertTrue(any("PostgreSQL" in msg for msg in eo), eo)


if __name__ == "__main__":
    unittest.main()
