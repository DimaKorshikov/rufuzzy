"""Custom setuptools build hook: compiles librufuzzy C-shared library cleanly into build_lib."""
from __future__ import annotations

import platform
import shutil
import subprocess
from pathlib import Path

from setuptools import Distribution, setup
from setuptools.command.build_py import build_py as _build_py

try:
    from setuptools.command.bdist_wheel import bdist_wheel as _bdist_wheel
except ImportError:  # pragma: no cover - fallback for older setuptools (<70.1)
    try:
        from wheel.bdist_wheel import bdist_wheel as _bdist_wheel
    except ImportError:
        _bdist_wheel = None

ROOT = Path(__file__).resolve().parent


def shared_lib_name() -> str:
    sys_name = platform.system()
    if sys_name == "Darwin":
        return "librufuzzy.dylib"
    if sys_name == "Windows":
        return "rufuzzy.dll"
    return "librufuzzy.so"


class build_py(_build_py):
    def run(self) -> None:
        super().run()
        lib_name = shared_lib_name()
        if self.editable_mode:
            out_dir = ROOT / "python" / "rufuzzy"
        else:
            out_dir = Path(self.build_lib) / "rufuzzy"
        out_dir.mkdir(parents=True, exist_ok=True)
        out_lib = out_dir / lib_name

        go_bin = shutil.which("go")
        capi_src = ROOT / "capi" / "capi.go"
        if go_bin and capi_src.exists():
            subprocess.check_call(
                [
                    go_bin,
                    "build",
                    "-trimpath",
                    "-buildvcs=false",
                    "-buildmode=c-shared",
                    "-ldflags=-s -w",
                    "-o",
                    str(out_lib),
                    "./capi",
                ],
                cwd=str(ROOT),
            )
            hdr = out_lib.with_suffix(".h")
            if hdr.exists():
                hdr.unlink()
            return

        prebuilt = ROOT / "python" / "rufuzzy" / lib_name
        if prebuilt.is_file():
            if prebuilt.resolve() != out_lib.resolve():
                shutil.copy2(prebuilt, out_lib)
            return

        raise RuntimeError(
            f"Cannot build rufuzzy native library ({lib_name}): Go compiler not found in PATH "
            f"and no prebuilt library exists at {prebuilt}. Install Go 1.23+ or use a prebuilt wheel."
        )


class BinaryDistribution(Distribution):
    """Mark the distribution as platform-specific so wheel places librufuzzy directly in platlib."""

    def has_ext_modules(self) -> bool:
        return True


cmdclass: dict[str, type] = {"build_py": build_py}
if _bdist_wheel is not None:

    class bdist_wheel(_bdist_wheel):  # type: ignore[misc]
        """Always emit a platform-specific wheel tag (py3-none-<plat>) for native librufuzzy."""

        def finalize_options(self) -> None:
            super().finalize_options()
            self.root_is_pure = False

        def get_tag(self) -> tuple[str, str, str]:
            _, _, plat = super().get_tag()
            return "py3", "none", plat

    cmdclass["bdist_wheel"] = bdist_wheel

setup(distclass=BinaryDistribution, cmdclass=cmdclass)
