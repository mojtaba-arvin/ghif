from __future__ import annotations

import unittest

from scripts.check_policy_gate import policy_gate_passes


class PolicyGateTests(unittest.TestCase):
    def test_gate_passes_only_when_both_jobs_succeed(self) -> None:
        self.assertTrue(policy_gate_passes("success", "success"))

    def test_gate_fails_for_every_non_success_dependency_state(self) -> None:
        for branch, commit in (
            ("failure", "success"),
            ("success", "failure"),
            ("skipped", "success"),
            ("success", "cancelled"),
            ("cancelled", "cancelled"),
        ):
            with self.subTest(branch=branch, commit=commit):
                self.assertFalse(policy_gate_passes(branch, commit))


if __name__ == "__main__":
    unittest.main()
