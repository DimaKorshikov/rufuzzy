"""Regression checks for the benchmark metrics."""
import sys
import unittest
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parents[1] / "benchmarks"))
from compare_models import compute_best_f1


class BenchmarkMetricsTest(unittest.TestCase):
    def test_best_threshold_can_improve_after_first_step(self):
        best = compute_best_f1([1, 0], [0.9, 0.6])
        self.assertEqual(best["f1"], 100)
        self.assertGreater(best["threshold"], 0.6)
        self.assertLessEqual(best["threshold"], 0.9)
