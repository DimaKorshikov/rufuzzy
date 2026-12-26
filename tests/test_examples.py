"""Integration tests verifying public Go/Python examples and Jupyter notebooks."""
from __future__ import annotations

import json
import re
import shutil
import subprocess
import sys
import unittest
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]
EXAMPLES_DIR = ROOT / "examples"


class TestPublicExamples(unittest.TestCase):
    def test_go_examples_run(self) -> None:
        go_bin = shutil.which("go") or str(Path.home() / ".local" / "bin" / "go")
        if not Path(go_bin).exists():
            self.skipTest("go binary not available")
        go_dirs = sorted({p.parent for p in EXAMPLES_DIR.glob("[0-9][0-9]_*/main.go")})
        self.assertGreaterEqual(len(go_dirs), 7)
        for d in go_dirs:
            with self.subTest(example=d.name):
                proc = subprocess.run(
                    [go_bin, "run", f"./examples/{d.name}"],
                    cwd=str(ROOT),
                    capture_output=True,
                    text=True,
                    check=False,
                )
                self.assertEqual(
                    proc.returncode,
                    0,
                    f"go run ./examples/{d.name} failed:\nSTDOUT:\n{proc.stdout}\nSTDERR:\n{proc.stderr}",
                )
                self.assertNotIn("[DIFF]", proc.stdout)
                self.assertTrue(proc.stdout.strip(), f"Empty stdout from {d.name}")

    def test_cli_shell_example_runs(self) -> None:
        go_bin = shutil.which("go") or str(Path.home() / ".local" / "bin" / "go")
        if not Path(go_bin).exists():
            self.skipTest("go binary not available")
        script = EXAMPLES_DIR / "07_cli_tsv_matching" / "pipeline.sh"
        self.assertTrue(script.is_file(), f"Missing {script}")
        proc = subprocess.run(
            ["bash", str(script)],
            cwd=str(ROOT),
            capture_output=True,
            text=True,
            check=False,
        )
        self.assertEqual(proc.returncode, 0, f"CLI example failed:\nSTDOUT:\n{proc.stdout}\nSTDERR:\n{proc.stderr}")
        self.assertIn("Xiaomi", proc.stdout)
        self.assertIn("Grundfos", proc.stdout)
        self.assertIn("ООО «ТехноМир»", proc.stdout)

    def test_python_example_runs(self) -> None:
        script = EXAMPLES_DIR / "08_python_ctypes_bindings" / "demo.py"
        self.assertTrue(script.is_file(), f"Missing {script}")
        proc = subprocess.run(
            [sys.executable, str(script)],
            cwd=str(ROOT),
            capture_output=True,
            text=True,
            check=False,
        )
        self.assertEqual(
            proc.returncode,
            0,
            f"Python example failed:\nSTDOUT:\n{proc.stdout}\nSTDERR:\n{proc.stderr}",
        )
        self.assertNotIn("[DIFF]", proc.stdout)
        self.assertIn("Nike P-6000", proc.stdout)
        self.assertIn("Байтовый индекс .rfz", proc.stdout)

    def test_sku_kit_and_direction_example_runs(self) -> None:
        script = EXAMPLES_DIR / "11_sku_kit_and_direction_gate" / "main.py"
        self.assertTrue(script.is_file(), f"Missing {script}")
        proc = subprocess.run(
            [sys.executable, str(script)],
            cwd=str(ROOT),
            capture_output=True,
            text=True,
            check=False,
        )
        self.assertEqual(
            proc.returncode,
            0,
            f"SKU kit/direction example failed:\nSTDOUT:\n{proc.stdout}\nSTDERR:\n{proc.stderr}",
        )
        self.assertIn("[OK]", proc.stdout)
        self.assertIn("[CORE]", proc.stdout)
        self.assertIn("Запрос Q2:", proc.stdout)
        q2_block = proc.stdout.split("Запрос Q2:", 1)[1].split("Запрос Q3:", 1)[0]
        self.assertIn("[ABSTAIN] SKU-BOX", q2_block)
        self.assertIn("[REJECT ] SKU-KIT", q2_block)
        self.assertIn("[ABSTAIN] SKU-UNK", q2_block)
        self.assertIn("[MERGE  ] SKU-DP-HDMI", proc.stdout)
        self.assertIn("[ABSTAIN] SKU-DIR-UNK", proc.stdout)

    def test_jupyter_notebooks_valid(self) -> None:
        nb_dir = EXAMPLES_DIR / "notebooks"
        notebooks = sorted(nb_dir.glob("[0-9][0-9]_*.ipynb"))
        self.assertGreaterEqual(len(notebooks), 3)

        secret_re = re.compile(r"rlm_live_[A-Za-z0-9_-]{12,}")
        path_leak_re = re.compile(r"(/home/[a-zA-Z0-9._-]+/|/Users/[a-zA-Z0-9._-]+/|C:\\Users\\)")

        for nb_path in notebooks:
            with self.subTest(notebook=nb_path.name):
                data = json.loads(nb_path.read_text(encoding="utf-8"))
                self.assertEqual(data.get("nbformat"), 4)
                cells = data.get("cells", [])
                self.assertGreaterEqual(len(cells), 6)

                first = cells[0]
                self.assertEqual(first.get("cell_type"), "markdown")
                first_src = "".join(first.get("source", []))
                self.assertIn("https://colab.research.google.com/github/DimaKorshikov/rufuzzy/", first_src)
                self.assertIn("https://rulemma.ru/", first_src)

                code_cells = 0
                for idx, cell in enumerate(cells):
                    src = "".join(cell.get("source", []))
                    self.assertIsNone(secret_re.search(src), f"Hardcoded API key in {nb_path.name} cell {idx}")
                    self.assertIsNone(path_leak_re.search(src), f"Local path leak in {nb_path.name} cell {idx}")
                    if cell.get("cell_type") == "code":
                        code_cells += 1
                        self.assertEqual(cell.get("outputs"), [], f"Non-empty outputs in {nb_path.name} cell {idx}")
                        self.assertIsNone(cell["execution_count"])
                        compile(src, f"{nb_path.name}#cell{idx}", "exec")
                self.assertGreaterEqual(code_cells, 4)

    def test_comparison_notebook_runs_from_checkout(self) -> None:
        path = EXAMPLES_DIR / "notebooks" / "01_rufuzzy_vs_rapidfuzz.ipynb"
        cells = json.loads(path.read_text(encoding="utf-8"))["cells"]
        code = "\n\n".join("".join(c["source"]) for c in cells if c["cell_type"] == "code")
        proc = subprocess.run([sys.executable, "-c", code], cwd=path.parent,
                              capture_output=True, text=True, check=True)
        self.assertIn("AnyAscii + RapidFuzz ratio", proc.stdout)
        self.assertIn("[OK]", proc.stdout)
        self.assertNotIn("[DIFF]", proc.stdout)

    def test_index_notebook_runs_from_checkout(self) -> None:
        path = EXAMPLES_DIR / "notebooks" / "02_index_200k_and_cli.ipynb"
        cells = json.loads(path.read_text(encoding="utf-8"))["cells"]
        code = "\n\n".join("".join(c["source"]) for c in cells if c["cell_type"] == "code")
        proc = subprocess.run([sys.executable, "-c", code], cwd=path.parent,
                              capture_output=True, text=True, check=True)
        self.assertIn("Top-5 hit", proc.stdout)
        self.assertIn("[OK]", proc.stdout)
        self.assertNotIn("[DIFF]", proc.stdout)

    def test_rulemma_rufuzzy_notebook_runs_from_checkout(self) -> None:
        path = EXAMPLES_DIR / "notebooks" / "03_rulemma_and_rufuzzy.ipynb"
        cells = json.loads(path.read_text(encoding="utf-8"))["cells"]
        code = "\n\n".join("".join(c["source"]) for c in cells if c["cell_type"] == "code")
        proc = subprocess.run([sys.executable, "-c", code], cwd=path.parent,
                              capture_output=True, text=True, check=True)
        self.assertIn("[OK]", proc.stdout)
        self.assertIn("[EXACT ]", proc.stdout)
        self.assertIn("[FUZZY ]", proc.stdout)
        self.assertIn("DeWalt DWE560K", proc.stdout)
        self.assertNotIn("[DIFF]", proc.stdout)


if __name__ == "__main__":
    unittest.main()
