from __future__ import annotations

import unittest

from scripts.classify_ci_changes import classify_paths


class CIChangeClassifierTests(unittest.TestCase):
    def test_docs_only_skips_all_heavy_validation(self) -> None:
        plan = classify_paths(["docs/mobile-client.md", "README.md"])
        self.assertEqual(plan.as_outputs(), {
            "docs": "true", "go": "false", "compose": "false",
            "container": "false", "full": "false",
        })

    def test_go_changes_run_go_compose_and_image_validation(self) -> None:
        plan = classify_paths(["internal/api/handler.go"])
        self.assertTrue(plan.go)
        self.assertTrue(plan.compose)
        self.assertTrue(plan.container)
        self.assertFalse(plan.full)

    def test_dependency_changes_run_all_build_dependent_checks(self) -> None:
        plan = classify_paths(["go.mod", "go.sum"])
        self.assertTrue(plan.go and plan.compose and plan.container)

    def test_compose_changes_skip_go_but_run_compose_and_images(self) -> None:
        plan = classify_paths(["compose.production.yaml"])
        self.assertFalse(plan.go)
        self.assertTrue(plan.compose)
        self.assertTrue(plan.container)

    def test_python_maintenance_changes_keep_fast_policy_suite(self) -> None:
        plan = classify_paths(["scripts/check_commit_message.py", "tests/test_commit_message.py"])
        self.assertEqual(plan.as_outputs(), {
            "docs": "false", "go": "false", "compose": "false",
            "container": "false", "full": "false",
        })

    def test_workflow_and_routing_changes_force_full_validation(self) -> None:
        for path in (".github/workflows/pull-request.yml", ".github/agent-policy.json",
                     "scripts/classify_ci_changes.py", "scripts/check_policy_gate.py"):
            with self.subTest(path=path):
                plan = classify_paths([path])
                self.assertTrue(plan.full and plan.go and plan.compose and plan.container)

    def test_unknown_paths_fail_closed(self) -> None:
        plan = classify_paths(["new-runtime-config.toml"])
        self.assertTrue(plan.full and plan.go and plan.compose and plan.container)

    def test_mixed_docs_and_code_take_the_union(self) -> None:
        plan = classify_paths(["docs/operations.md", "cmd/ghif/main.go"])
        self.assertTrue(plan.docs and plan.go and plan.compose and plan.container)
        self.assertFalse(plan.full)

    def test_full_validation_does_not_drop_documentation_checks(self) -> None:
        plan = classify_paths([".github/workflows/pull-request.yml", "docs/operations.md"])
        self.assertTrue(plan.full and plan.docs and plan.go and plan.compose and plan.container)

    def test_unknown_paths_preserve_docs_in_mixed_changes(self) -> None:
        plan = classify_paths(["docs/operations.md", "new-runtime-config.toml"])
        self.assertTrue(plan.full and plan.docs and plan.go and plan.compose and plan.container)

    def test_empty_input_fails_closed(self) -> None:
        self.assertTrue(classify_paths([]).full)


if __name__ == "__main__":
    unittest.main()
