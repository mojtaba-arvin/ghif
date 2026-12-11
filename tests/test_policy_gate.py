from __future__ import annotations

import subprocess
import sys
import unittest
from pathlib import Path

from scripts.check_policy_gate import policy_gate_passes


class PolicyGateTests(unittest.TestCase):
    def test_docs_only_gate_accepts_only_explicitly_skipped_heavy_jobs(self) -> None:
        self.assertTrue(policy_gate_passes(
            "success", "success", "success", "success", "skipped", "skipped", "skipped",
            True, False, False, False,
        ))

    def test_applicable_jobs_must_succeed_including_compose(self) -> None:
        baseline = ["success"] * 7
        required = (True, True, True, True)
        self.assertTrue(policy_gate_passes(*baseline, *required))
        for index in range(3, 7):
            results = baseline.copy()
            results[index] = "failure"
            with self.subTest(job=index):
                self.assertFalse(policy_gate_passes(*results, *required))

    def test_unexpected_failure_is_not_ignored_for_non_required_job(self) -> None:
        self.assertFalse(policy_gate_passes(
            "success", "success", "success", "skipped", "skipped", "failure", "skipped",
            False, False, False, False,
        ))

    def test_changes_branch_and_commit_checks_are_always_required(self) -> None:
        for index in range(3):
            results = ["success"] * 7
            results[index] = "failure"
            self.assertFalse(policy_gate_passes(*results, False, False, False, False))

    def test_skipped_required_job_fails(self) -> None:
        self.assertFalse(policy_gate_passes(
            "success", "success", "success", "success", "success", "skipped", "success",
            True, True, True, True,
        ))

    def test_gate_cli_exit_codes(self) -> None:
        root = Path(__file__).resolve().parents[1]
        script = root / "scripts" / "check_policy_gate.py"
        passed = subprocess.run(
            [sys.executable, str(script), "success", "success", "success",
             "success", "skipped", "skipped", "skipped",
             "true", "false", "false", "false"],
            cwd=root, capture_output=True, text=True, check=False,
        )
        self.assertEqual(passed.returncode, 0)
        failed = subprocess.run(
            [sys.executable, str(script), "success", "success", "success",
             "success", "success", "failure", "success",
             "true", "true", "true", "true"],
            cwd=root, capture_output=True, text=True, check=False,
        )
        self.assertEqual(failed.returncode, 1)
        self.assertIn("Policy gate failed", failed.stderr)


if __name__ == "__main__":
    unittest.main()
