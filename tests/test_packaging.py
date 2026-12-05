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


if __name__ == "__main__":
    unittest.main()
