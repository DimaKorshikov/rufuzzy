"""Custom setuptools build hook: builds librufuzzy C-shared library cleanly into build_lib.

Design invariants (v0.5.0):
- Never pollutes the source tree (`python/rufuzzy/`) during non-editable builds (`sdist -> wheel`).
- Validates binary container headers (ELF ET_DYN / Mach-O MH_DYLIB / PE DLL) and CPU architecture(s)
  against the wheel tag.
- On Windows (`win_amd64`), statically links `libgcc` (`-extldflags "-static-libgcc"`) so `rufuzzy.dll`
  runs on clean machines without MinGW/MSYS runtime DLLs on PATH.
- Rewrites relative repository image/file links in `README.md` to immutable GitHub tag URLs for PyPI.
- Emits platform-specific `py3-none-<plat>` wheel tags because the ctypes C-ABI binding is Python-ABI-independent.
"""
from __future__ import annotations

import os
import platform
import re
import shutil
import struct
import subprocess
from pathlib import Path

from setuptools import Distribution, setup
from setuptools.command.build_py import build_py as _build_py

try:
    from setuptools.command.bdist_wheel import bdist_wheel as _bdist_wheel
except ImportError:  # pragma: no cover - fallback for older setuptools (<70.1)
    try:
        from wheel.bdist_wheel import bdist_wheel as _bdist_wheel  # type: ignore[no-redef]
    except ImportError:
        _bdist_wheel = None

ROOT = Path(__file__).resolve().parent
PKG_DIR = ROOT / "python" / "rufuzzy"
REPO_SLUG = "DimaKorshikov/rufuzzy"

_DISTUTILS_MACOS_PLAT_RE = re.compile(r"^macosx-\d+\.\d+-[A-Za-z0-9_]+$", re.IGNORECASE)
_MD_LINK_RE = re.compile(r"(!?)\[([^\]]*)\]\(([^)\s]+)\)")
_HTML_ATTR_RE = re.compile(r'\b(src|srcset|href)="([^"]+)"')
_FENCE_RE = re.compile(r"^\s*(`{3,}|~{3,})")

_GOOS_MAP = {
    "linux": "Linux",
    "darwin": "Darwin",
    "windows": "Windows",
}

_GOARCH_MAP = {
    "amd64": "x86_64",
    "arm64": "aarch64",
    "386": "x86",
}


def read_project_version() -> str:
    """Read [project].version from pyproject.toml without external dependencies (Python 3.9+)."""
    text = (ROOT / "pyproject.toml").read_text(encoding="utf-8")
    in_project = False
    for line in text.splitlines():
        stripped = line.strip()
        if stripped.startswith("["):
            in_project = stripped == "[project]"
            continue
        if in_project:
            m = re.match(r'^version\s*=\s*"([^"]+)"', stripped)
            if m:
                return m.group(1)
    raise RuntimeError("Could not find [project].version in pyproject.toml")


def _rewrite_rel_url(url: str, *, ref: str, is_asset: bool) -> str:
    if not url or url.startswith(("#", "http://", "https://", "mailto:", "data:")):
        return url
    clean = url[2:] if url.startswith("./") else url
    if is_asset or clean.startswith("assets/"):
        return f"https://raw.githubusercontent.com/{REPO_SLUG}/{ref}/{clean}"
    if clean.endswith("/"):
        return f"https://github.com/{REPO_SLUG}/tree/{ref}/{clean}"
    return f"https://github.com/{REPO_SLUG}/blob/{ref}/{clean}"


def _rewrite_srcset(value: str, *, ref: str) -> str:
    """Parse HTML srcset candidates without splitting commas inside data: URIs."""
    parts: list[str] = []
    pos = 0
    n = len(value)
    while pos < n:
        while pos < n and value[pos] in " \t\r\n,":
            pos += 1
        if pos >= n:
            break
        # Read URL token: per HTML srcset syntax, a data: URI may contain commas until whitespace.
        url_start = pos
        is_data_uri = value[pos:].lower().startswith("data:")
        if is_data_uri:
            while pos < n and not value[pos].isspace():
                pos += 1
        else:
            while pos < n and not value[pos].isspace() and value[pos] != ",":
                pos += 1
        url = value[url_start:pos]
        if is_data_uri and url.endswith(","):
            url = url[:-1]
            rewritten = _rewrite_rel_url(url, ref=ref, is_asset=True)
            parts.append(rewritten)
            continue
        # Skip whitespace and read optional descriptor up to next comma.
        while pos < n and value[pos].isspace():
            pos += 1
        desc_start = pos
        while pos < n and value[pos] != ",":
            pos += 1
        desc = value[desc_start:pos].strip()
        if pos < n and value[pos] == ",":
            pos += 1
        rewritten = _rewrite_rel_url(url, ref=ref, is_asset=True)
        parts.append(f"{rewritten} {desc}" if desc else rewritten)
    return ", ".join(parts)


def build_pypi_readme(readme_text: str | None = None, version: str | None = None) -> str:
    """Rewrite relative README links/images to immutable GitHub tag URLs outside fenced code blocks."""
    ver = version if version is not None else read_project_version()
    ref = f"v{ver}" if not ver.endswith("-dev") else "main"
    src_text = readme_text if readme_text is not None else (ROOT / "README.md").read_text(encoding="utf-8")

    out_lines: list[str] = []
    fence_char: str | None = None
    fence_len = 0
    for line in src_text.splitlines(keepends=True):
        m_fence = _FENCE_RE.match(line)
        if m_fence:
            marker = m_fence.group(1)
            ch = marker[0]
            if fence_char is None:
                fence_char = ch
                fence_len = len(marker)
            elif ch == fence_char and len(marker) >= fence_len and not line[m_fence.end() :].strip():
                fence_char = None
                fence_len = 0
            out_lines.append(line)
            continue

        if fence_char is not None:
            out_lines.append(line)
            continue

        def _replace_html(m: re.Match[str]) -> str:
            attr, val = m.group(1), m.group(2)
            if attr == "srcset":
                rewritten = _rewrite_srcset(val, ref=ref)
            else:
                rewritten = _rewrite_rel_url(val, ref=ref, is_asset=attr == "src")
            return f'{attr}="{rewritten}"'

        def _replace_md(m: re.Match[str]) -> str:
            bang, label, target = m.group(1), m.group(2), m.group(3)
            rewritten = _rewrite_rel_url(target, ref=ref, is_asset=bool(bang))
            return f"{bang}[{label}]({rewritten})"

        updated = _HTML_ATTR_RE.sub(_replace_html, line)
        updated = _MD_LINK_RE.sub(_replace_md, updated)
        out_lines.append(updated)

    return "".join(out_lines)


def normalize_arch(raw: str) -> str:
    low = raw.strip().lower()
    if low in ("x86_64", "amd64", "x64"):
        return "x86_64"
    if low in ("aarch64", "arm64"):
        return "aarch64"
    if low in ("i386", "i686", "x86", "win32"):
        return "x86"
    if low == "universal2":
        return "universal2"
    return low


def host_platform() -> tuple[str, str]:
    return platform.system(), normalize_arch(platform.machine())


def go_build_platform() -> tuple[str, str]:
    """Resolve effective Go compilation target (honoring GOOS/GOARCH for conda-forge cross-builds)."""
    host_os, host_arch = host_platform()
    goos = os.environ.get("GOOS", "").strip().lower()
    goarch = os.environ.get("GOARCH", "").strip().lower()
    if goos:
        if goos not in _GOOS_MAP:
            raise RuntimeError(f"Unsupported GOOS={goos!r} for rufuzzy native build")
        build_os = _GOOS_MAP[goos]
    else:
        build_os = host_os
    if goarch:
        if goarch not in _GOARCH_MAP:
            raise RuntimeError(f"Unsupported GOARCH={goarch!r} for rufuzzy native build")
        build_arch = _GOARCH_MAP[goarch]
    else:
        build_arch = host_arch
    return build_os, build_arch


def parse_single_plat(tag: str) -> tuple[str, str]:
    """Parse one PEP 425 platform tag into canonical (target_os, target_arch)."""
    if not tag or any(ch.isspace() for ch in tag):
        raise RuntimeError(f"Invalid empty/whitespace platform tag component in {tag!r}")
    low = tag.lower()
    if low.startswith("win") or low in ("win32", "win_amd64", "win_arm64"):
        target_os = "Windows"
    elif low.startswith("macosx") or "darwin" in low:
        target_os = "Darwin"
    elif "linux" in low:
        target_os = "Linux"
    else:
        raise RuntimeError(f"Unsupported platform tag {tag!r}: cannot determine target OS")

    if target_os == "Darwin" and low.endswith("_universal2"):
        target_arch = "universal2"
    elif low.endswith(("_amd64", "_x86_64")):
        target_arch = "x86_64"
    elif low.endswith(("_arm64", "_aarch64")):
        target_arch = "aarch64"
    elif low == "win32" or low.endswith(("_i686", "_i386")):
        target_arch = "x86"
    else:
        raise RuntimeError(f"Unsupported platform tag {tag!r}: cannot determine target architecture")

    return target_os, target_arch


def target_platforms_from_plat(plat_name: str | None) -> tuple[str, set[str]]:
    """Resolve canonical (target_os, required_arches) from a single or dot-compressed PEP 425 platform tag."""
    if plat_name is None or plat_name == "":
        build_os, build_arch = go_build_platform()
        return build_os, {build_arch}
    if any(ch.isspace() for ch in plat_name):
        raise RuntimeError(f"Invalid whitespace in platform tag {plat_name!r}")
    parts = plat_name.split(".")
    if not parts or any(not p for p in parts):
        raise RuntimeError(f"Malformed platform tag {plat_name!r}: contains empty component")
    oses: set[str] = set()
    arches: set[str] = set()
    for part in parts:
        part_os, part_arch = parse_single_plat(part)
        oses.add(part_os)
        if part_arch == "universal2":
            arches.update(("x86_64", "aarch64"))
        else:
            arches.add(part_arch)
    if len(oses) != 1:
        raise RuntimeError(
            f"Platform tag {plat_name!r} mixes multiple operating systems: {sorted(oses)}"
        )
    return next(iter(oses)), arches


def adapt_implicit_wheel_plat(
    default_plat: str,
    actual_os: str,
    actual_arches: set[str],
) -> str:
    """Align an implicit wheel platform tag with the actually compiled shared library.

    Handles macOS universal2 Python installers building a single-arch Go dylib (`macosx_11_0_universal2`
    -> `macosx_11_0_arm64` / `macosx_11_0_x86_64`) and conda-forge cross-compilations where GOOS/GOARCH
    targets a different OS/arch than the host Python interpreter.
    """
    if actual_os == "Darwin":
        m = re.match(r"^(macosx_\d+_\d+)_", default_plat.lower())
        if m:
            prefix = m.group(1)
        else:
            deploy = os.environ.get("MACOSX_DEPLOYMENT_TARGET", "11.0").strip() or "11.0"
            ver_parts = deploy.split(".")
            major = ver_parts[0]
            minor = ver_parts[1] if len(ver_parts) > 1 else "0"
            prefix = f"macosx_{major}_{minor}"
        if actual_arches == {"x86_64", "aarch64"}:
            return f"{prefix}_universal2"
        if actual_arches == {"aarch64"}:
            return f"{prefix}_arm64"
        if actual_arches == {"x86_64"}:
            return f"{prefix}_x86_64"
        if actual_arches == {"x86"}:
            return f"{prefix}_i386"
        raise RuntimeError(f"Unsupported Darwin architectures for wheel tag: {sorted(actual_arches)}")

    if actual_os == "Windows":
        if actual_arches == {"x86_64"}:
            return "win_amd64"
        if actual_arches == {"aarch64"}:
            return "win_arm64"
        if actual_arches == {"x86"}:
            return "win32"
        raise RuntimeError(f"Unsupported Windows architectures for wheel tag: {sorted(actual_arches)}")

    # Linux: preserve manylinux/musllinux prefix when default_plat already matches OS & arch,
    # otherwise emit canonical linux_<arch> matching the compiled binary.
    if len(actual_arches) != 1:
        raise RuntimeError(f"Linux wheel cannot target multiple architectures: {sorted(actual_arches)}")
    arch = next(iter(actual_arches))
    try:
        def_os, def_arches = target_platforms_from_plat(default_plat)
        if def_os == "Linux" and def_arches == {arch}:
            return default_plat
    except RuntimeError:
        pass
    arch_suffix = "i686" if arch == "x86" else arch
    return f"linux_{arch_suffix}"


def shared_lib_name(target_os: str | None = None) -> str:
    sys_name = target_os or platform.system()
    if sys_name == "Darwin":
        return "librufuzzy.dylib"
    if sys_name == "Windows":
        return "rufuzzy.dll"
    return "librufuzzy.so"


def _parse_single_macho_header(hdr: bytes, path: Path) -> str:
    if len(hdr) < 16:
        raise RuntimeError(f"Native library ({path}) has truncated Mach-O header")
    cpu_map = {0x01000007: "x86_64", 0x0100000C: "aarch64", 0x00000007: "x86"}
    magic = hdr[:4]
    if magic in (b"\xcf\xfa\xed\xfe", b"\xce\xfa\xed\xfe"):
        endian = "<"
    elif magic in (b"\xfe\xed\xfa\xcf", b"\xfe\xed\xfa\xce"):
        endian = ">"
    else:
        raise RuntimeError(f"Native library ({path}) is not a valid macOS Mach-O .dylib for target OS Darwin")
    cputype = struct.unpack(endian + "I", hdr[4:8])[0]
    filetype = struct.unpack(endian + "I", hdr[12:16])[0]
    if filetype != 6:  # MH_DYLIB
        raise RuntimeError(
            f"Native library ({path}) is not a Mach-O shared library (MH_DYLIB=6, got filetype={filetype})"
        )
    if cputype not in cpu_map:
        raise RuntimeError(f"Native library ({path}) has unsupported Mach-O cputype 0x{cputype:08x}")
    return cpu_map[cputype]


def detect_binary_arches(path: Path, target_os: str) -> set[str]:
    """Validate binary suffix, image type (ET_DYN/MH_DYLIB/PE DLL), and CPU architectures."""
    if not path.is_file():
        raise RuntimeError(f"Native library is missing: {path}")
    size = path.stat().st_size

    if target_os == "Windows":
        if path.suffix.lower() != ".dll" or size < 64:
            raise RuntimeError(
                f"Native library ({path}) is not a valid Windows PE .dll for target OS Windows"
            )
        with path.open("rb") as f:
            dos = f.read(64)
            if dos[:2] != b"MZ":
                raise RuntimeError(
                    f"Native library ({path}) is not a valid Windows PE .dll for target OS Windows"
                )
            pe_offset = struct.unpack("<I", dos[0x3C:0x40])[0]
            if pe_offset + 24 > size:
                raise RuntimeError(
                    f"Native library ({path}) has invalid Windows PE header offset {pe_offset}"
                )
            f.seek(pe_offset)
            pe_hdr = f.read(24)
        if pe_hdr[:4] != b"PE\x00\x00":
            raise RuntimeError(
                f"Native library ({path}) is not a valid Windows PE .dll for target OS Windows"
            )
        machine = struct.unpack("<H", pe_hdr[4:6])[0]
        characteristics = struct.unpack("<H", pe_hdr[22:24])[0]
        if (characteristics & 0x2000) == 0:  # IMAGE_FILE_DLL
            raise RuntimeError(
                f"Native library ({path}) is not a Windows PE DLL (missing IMAGE_FILE_DLL flag, chars=0x{characteristics:04x})"
            )
        pe_map = {0x8664: "x86_64", 0xAA64: "aarch64", 0x014C: "x86"}
        if machine not in pe_map:
            raise RuntimeError(
                f"Native library ({path}) has unsupported Windows PE machine 0x{machine:04x}"
            )
        return {pe_map[machine]}

    if target_os == "Darwin":
        if path.suffix.lower() != ".dylib" or size < 16:
            raise RuntimeError(
                f"Native library ({path}) is not a valid macOS Mach-O .dylib for target OS Darwin"
            )
        with path.open("rb") as f:
            hdr = f.read(16)
            magic = hdr[:4]
            if magic in (b"\xcf\xfa\xed\xfe", b"\xce\xfa\xed\xfe", b"\xfe\xed\xfa\xcf", b"\xfe\xed\xfa\xce"):
                return {_parse_single_macho_header(hdr, path)}
            if magic in (b"\xca\xfe\xba\xbe", b"\xca\xfe\xba\xbf"):
                is_fat64 = magic == b"\xca\xfe\xba\xbf"
                stride = 32 if is_fat64 else 20
                nfat = struct.unpack(">I", hdr[4:8])[0]
                if nfat < 1 or nfat > 16 or 8 + nfat * stride > size:
                    raise RuntimeError(
                        f"Native library ({path}) has invalid Mach-O fat header (nfat={nfat})"
                    )
                arches: set[str] = set()
                for idx in range(nfat):
                    f.seek(8 + idx * stride)
                    entry = f.read(stride)
                    slice_off = struct.unpack(">Q", entry[8:16])[0] if is_fat64 else struct.unpack(">I", entry[8:12])[0]
                    if slice_off + 16 > size:
                        raise RuntimeError(f"Native library ({path}) has invalid Mach-O fat slice offset {slice_off}")
                    f.seek(slice_off)
                    arches.add(_parse_single_macho_header(f.read(16), path))
                return arches
        raise RuntimeError(
            f"Native library ({path}) is not a valid macOS Mach-O .dylib for target OS Darwin"
        )

    # Linux ELF
    if path.suffix.lower() != ".so" or size < 20:
        raise RuntimeError(
            f"Native library ({path}) is not a valid Linux ELF .so for target OS Linux"
        )
    with path.open("rb") as f:
        hdr = f.read(20)
    if hdr[:4] != b"\x7fELF":
        raise RuntimeError(
            f"Native library ({path}) is not a valid Linux ELF .so for target OS Linux"
        )
    ei_class = hdr[4]
    ei_data = hdr[5]
    if ei_data == 1:
        endian = "<"
    elif ei_data == 2:
        endian = ">"
    else:
        raise RuntimeError(f"Native library ({path}) has invalid ELF endianness {ei_data}")
    e_type = struct.unpack(endian + "H", hdr[16:18])[0]
    if e_type != 3:  # ET_DYN
        raise RuntimeError(
            f"Native library ({path}) is not a Linux ELF shared library (ET_DYN=3, got e_type={e_type})"
        )
    e_machine = struct.unpack(endian + "H", hdr[18:20])[0]
    elf_map = {(2, 62): "x86_64", (2, 183): "aarch64", (1, 3): "x86"}
    key = (ei_class, e_machine)
    if key not in elf_map:
        raise RuntimeError(
            f"Native library ({path}) has unsupported Linux ELF class/machine ({ei_class}, {e_machine})"
        )
    return {elf_map[key]}


def validate_prebuilt_binary(
    path: Path, target_os: str, required_arches: str | set[str] | None = None
) -> None:
    """Verify that a shared library matches target_os and every required CPU architecture."""
    arches = detect_binary_arches(path, target_os)
    if not required_arches:
        return
    if isinstance(required_arches, str):
        needed = {"x86_64", "aarch64"} if required_arches == "universal2" else {required_arches}
    else:
        needed = set()
        for item in required_arches:
            if item == "universal2":
                needed.update(("x86_64", "aarch64"))
            else:
                needed.add(item)
    if not needed.issubset(arches):
        raise RuntimeError(
            f"Native library ({path}) architecture mismatch for {target_os}/{sorted(needed)}: "
            f"found {sorted(arches)}"
        )


def find_go_binary() -> str | None:
    env_go = os.environ.get("GO")
    if env_go and Path(env_go).is_file():
        return env_go
    found = shutil.which("go")
    if found:
        return found
    local_go = Path.home() / ".local" / "bin" / "go"
    if local_go.is_file():
        return str(local_go)
    return None


class build_py(_build_py):
    def run(self) -> None:
        super().run()
        plat_override = os.environ.get("RUFUZZY_PLAT_NAME")
        build_os, build_arch = go_build_platform()
        target_os, required_arches = target_platforms_from_plat(plat_override)
        lib_name = shared_lib_name(target_os)
        go_bin = find_go_binary()
        target_pkg_dir = PKG_DIR if self.editable_mode else (Path(self.build_lib) / "rufuzzy")
        target_pkg_dir.mkdir(parents=True, exist_ok=True)
        out_lib = target_pkg_dir / lib_name

        prebuilt = os.environ.get("RUFUZZY_PREBUILT_LIB", "").strip()
        prebuilt_resolved = Path(prebuilt).resolve() if prebuilt else None

        # Prevent stale shared libraries copied from the source tree or another OS from leaking into the wheel
        if not self.editable_mode:
            for stale in ("librufuzzy.so", "librufuzzy.dylib", "rufuzzy.dll", "librufuzzy.dll"):
                p = target_pkg_dir / stale
                if p.is_file() and (prebuilt_resolved is None or p.resolve() != prebuilt_resolved):
                    p.unlink()

        if prebuilt:
            prebuilt_path = Path(prebuilt)
            validate_prebuilt_binary(prebuilt_path, target_os, required_arches)
            if prebuilt_path.resolve() != out_lib.resolve():
                shutil.copy2(prebuilt_path, out_lib)
        elif target_os != build_os or required_arches != {build_arch}:
            raise RuntimeError(
                f"RUFUZZY_PLAT_NAME={plat_override!r} targets {target_os}/{sorted(required_arches)}, "
                f"which differs from Go build target {build_os}/{build_arch}. "
                f"Provide a matching {lib_name} via RUFUZZY_PREBUILT_LIB or build for {target_os}/{sorted(required_arches)}."
            )
        elif go_bin and (ROOT / "capi" / "capi.go").is_file():
            # On Windows (win_amd64), statically link libgcc into rufuzzy.dll so the wheel
            # runs cleanly without MinGW/MSYS runtime DLLs on PATH.
            ldflags = '-s -w -extldflags "-static-libgcc"' if target_os == "Windows" else "-s -w"
            env = os.environ.copy()
            env.setdefault("CGO_ENABLED", "1")
            subprocess.check_call(
                [
                    go_bin,
                    "build",
                    "-trimpath",
                    "-buildvcs=false",
                    "-buildmode=c-shared",
                    f"-ldflags={ldflags}",
                    "-o",
                    str(out_lib.resolve()),
                    "./capi",
                ],
                cwd=str(ROOT),
                env=env,
            )
            hdr = out_lib.with_suffix(".h")
            if hdr.exists():
                hdr.unlink()
        elif (PKG_DIR / lib_name).is_file():
            validate_prebuilt_binary(PKG_DIR / lib_name, target_os, required_arches)
            if not self.editable_mode:
                shutil.copy2(PKG_DIR / lib_name, out_lib)
        else:
            raise RuntimeError(
                f"Cannot build rufuzzy native library ({lib_name}): Go compiler not found "
                f"and no prebuilt library exists at {PKG_DIR / lib_name}. "
                "Install Go >= 1.23 or use a prebuilt wheel from PyPI."
            )

        if not out_lib.is_file() or out_lib.stat().st_size == 0:
            raise RuntimeError(f"Expected compiled native library at {out_lib}, but it is missing or empty.")
        validate_prebuilt_binary(out_lib, target_os, required_arches)

        if not self.editable_mode:
            lic_src = ROOT / "LICENSE"
            if not lic_src.is_file():
                raise FileNotFoundError(f"Missing required license file for distribution bundle: {lic_src}")
            shutil.copy2(lic_src, target_pkg_dir / "LICENSE")


class BinaryDistribution(Distribution):
    """Mark distribution as platform-specific so librufuzzy lands directly in platlib root."""

    def has_ext_modules(self) -> bool:
        return True


cmdclass: dict[str, type] = {"build_py": build_py}
if _bdist_wheel is not None:

    class bdist_wheel(_bdist_wheel):  # type: ignore[misc]
        """Always emit a platform-specific py3-none-<plat> wheel tag (bundles native librufuzzy)."""

        def finalize_options(self) -> None:
            self._explicit_plat_name: str | None = self.plat_name
            super().finalize_options()
            self.root_is_pure = False

        def get_tag(self) -> tuple[str, str, str]:
            _, _, plat = super().get_tag()
            override = os.environ.get("RUFUZZY_PLAT_NAME")
            if override is not None and override != "":
                plat = override
            elif self._explicit_plat_name:
                raw = self._explicit_plat_name
                if any(ch.isspace() for ch in raw):
                    raise RuntimeError(f"Invalid whitespace in --plat-name {raw!r}")
                if not _DISTUTILS_MACOS_PLAT_RE.match(raw):
                    plat = raw.lower().replace("-", "_")
            else:
                build_os, build_arch = go_build_platform()
                actual_arches = {build_arch}
                build_py_cmd = self.get_finalized_command("build_py")
                candidate = Path(build_py_cmd.build_lib) / "rufuzzy" / shared_lib_name(build_os)
                if candidate.is_file():
                    actual_arches = detect_binary_arches(candidate, build_os)
                plat = adapt_implicit_wheel_plat(plat, build_os, actual_arches)
            target_platforms_from_plat(plat)
            return "py3", "none", plat

        def run(self) -> None:
            if not self.skip_build:
                self.run_command("build")
            _, _, plat = self.get_tag()
            tag_os, required_arches = target_platforms_from_plat(plat)
            build_py_cmd = self.get_finalized_command("build_py")
            expected_lib = Path(build_py_cmd.build_lib) / "rufuzzy" / shared_lib_name(tag_os)
            validate_prebuilt_binary(expected_lib, tag_os, required_arches)
            super().run()

    cmdclass["bdist_wheel"] = bdist_wheel


if __name__ == "__main__":
    setup(
        distclass=BinaryDistribution,
        cmdclass=cmdclass,
        long_description=build_pypi_readme(),
        long_description_content_type="text/markdown",
    )
