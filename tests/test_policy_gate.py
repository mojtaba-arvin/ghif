from __future__ import annotations

import subprocess
import sys
import unittest
from pathlib import Path

from scripts.check_policy_gate import policy_gate_passes


class PolicyGateTests(unittest.TestCase):
    def test_gate_passes_only_when_all_jobs_succeed(self) -> None:
        self.assertTrue(policy_gate_passes("success", "success", "success"))
        self.assertTrue(policy_gate_passes("success", "success", "success", "success"))
        self.assertFalse(policy_gate_passes("success", "success", "success", "failure"))

    def test_gate_fails_for_every_non_success_dependency_state(self) -> None:
        cases = (
            ("failure", "success", "success"),
            ("success", "failure", "success"),
            ("success", "success", "failure"),
            ("skipped", "success", "success"),
            ("success", "cancelled", "success"),
            ("success", "success", "skipped"),
            ("cancelled", "cancelled", "cancelled"),
        )
        for branch, commit, go in cases:
            with self.subTest(branch=branch, commit=commit, go=go):
                self.assertFalse(policy_gate_passes(branch, commit, go))

    def test_gate_cli_exit_codes(self) -> None:
        root = Path(__file__).resolve().parents[1]
        script = root / "scripts" / "check_policy_gate.py"
        passed = subprocess.run(
            [sys.executable, str(script), "success", "success", "success", "success"],
            cwd=root, capture_output=True, text=True, check=False,
        )
        self.assertEqual(passed.returncode, 0)
        failed = subprocess.run(
            [sys.executable, str(script), "success", "skipped", "success", "success"],
            cwd=root, capture_output=True, text=True, check=False,
        )
        self.assertEqual(failed.returncode, 1)
        self.assertIn("Policy gate failed", failed.stderr)


if __name__ == "__main__":
    unittest.main()
