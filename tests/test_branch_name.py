from __future__ import annotations

import subprocess
import sys
import unittest
from pathlib import Path

from scripts.check_branch_name import is_valid_branch_name
from scripts.branch_name_policy import load_branch_name_policy


class BranchNameTests(unittest.TestCase):
    def test_main_is_the_only_non_issue_exception(self) -> None:
        self.assertTrue(is_valid_branch_name("main"))

    def test_every_allowed_type_accepts_issue_linked_kebab_slug(self) -> None:
        types = (
            "feat", "fix", "test", "docs", "refactor", "perf",
            "ci", "build", "chore", "audit", "quality",
        )
        for branch_type in types:
            with self.subTest(branch_type=branch_type):
                self.assertTrue(
                    is_valid_branch_name(
                        f"{branch_type}/issue-123-add-recording-ingestion"
                    )
                )

    def test_rejects_missing_issue_marker_or_number(self) -> None:
        for name in ("feat/add-recording", "feat/issue-add-recording",
                     "feat/issue-x-add-recording", "feat/issue--add-recording"):
            with self.subTest(name=name):
                self.assertFalse(is_valid_branch_name(name))

    def test_rejects_missing_slug(self) -> None:
        for name in ("feat/issue-1-", "feat/issue-1", "feat/issue-1--"):
            with self.subTest(name=name):
                self.assertFalse(is_valid_branch_name(name))

    def test_rejects_unsupported_and_legacy_prefixes(self) -> None:
        for name in ("master", "develop", "release/issue-1-release",
                     "hotfix/issue-1-fix", "agent/issue-1-work",
                     "feature/issue-1-work", "dependabot/issue-1-update"):
            with self.subTest(name=name):
                self.assertFalse(is_valid_branch_name(name))

    def test_rejects_uppercase_underscores_spaces_and_bad_separators(self) -> None:
        invalid = (
            "Feat/issue-1-add-feature",
            "feat/issue-1/Add-feature",
            "feat/issue-1-add_feature",
            "feat/issue-1-add feature",
            "feat/issue-1--add-feature",
            "feat/issue-1-add-feature-",
            "feat//issue-1-add-feature",
            "feat/issue-1-add-feature/extra",
        )
        for name in invalid:
            with self.subTest(name=name):
                self.assertFalse(is_valid_branch_name(name))

    def test_rejects_whitespace_newlines_and_empty_input(self) -> None:
        for name in ("", " main", "main ", "main\n",
                     "feat/issue-1-add-feature\n"):
            with self.subTest(name=repr(name)):
                self.assertFalse(is_valid_branch_name(name))

    def test_cli_exit_codes_and_diagnostics(self) -> None:
        root = Path(__file__).resolve().parents[1]
        script = root / "scripts" / "check_branch_name.py"
        valid = subprocess.run(
            [sys.executable, str(script), "main"],
            cwd=root, capture_output=True, text=True, check=False,
        )
        self.assertEqual(valid.returncode, 0)
        self.assertIn("Valid branch name", valid.stdout)

        invalid = subprocess.run(
            [sys.executable, str(script), "agent/issue-1-work"],
            cwd=root, capture_output=True, text=True, check=False,
        )
        self.assertEqual(invalid.returncode, 1)
        self.assertIn("Invalid branch name", invalid.stderr)


    def test_portable_resolver_uses_the_canonical_ghif_validator(self) -> None:
        root = Path(__file__).resolve().parents[1]
        policy = load_branch_name_policy(root)
        self.assertEqual(
            policy.source,
            "consumer validator scripts/validate_branch_name.py",
        )
        valid_names = (
            "main",
            "docs/issue-549-reconcile-repository-state",
            "fix/issue-550-expose-existing-branch-validator",
        )
        invalid_names = (
            "docs/issue-549-Reconcile-repository-state",
            "docs/issue-549-reconcile_repository_state",
            "docs/issue-549",
            "agent/issue-550-work",
        )
        for name in valid_names + invalid_names:
            with self.subTest(name=name):
                self.assertEqual(
                    policy.accepts(name),
                    is_valid_branch_name(name),
                )


if __name__ == "__main__":
    unittest.main()
