from pathlib import Path
import unittest

from scripts.real_provider_preflight import REQUIRED


ROOT = Path(__file__).resolve().parents[1]


class RealProviderPreflightWorkflowTests(unittest.TestCase):
    def test_manual_live_job_maps_only_operator_managed_secrets(self) -> None:
        workflow = (
            ROOT / ".github" / "workflows" / "real-provider-preflight.yml"
        ).read_text(encoding="utf-8")

        self.assertIn("workflow_dispatch:", workflow)
        self.assertIn("if: github.event_name == 'workflow_dispatch'", workflow)
        self.assertIn("python3 scripts/real_provider_preflight.py", workflow)
        self.assertIn("GITHUB_STEP_SUMMARY", workflow)
        for name in REQUIRED:
            self.assertIn(f"{name}: ${{{{ secrets.{name} }}}}", workflow)

        self.assertNotRegex(
            workflow,
            r'(?im)^\\s*echo\\s+.*(?:secrets\\.|CLIENT_SECRET|access_token)',
            "The live preflight workflow must never echo secret values or token material.",
        )

    def test_pr_and_push_job_remains_secret_free(self) -> None:
        workflow = (
            ROOT / ".github" / "workflows" / "real-provider-preflight.yml"
        ).read_text(encoding="utf-8")
        self.assertIn('python3 -m unittest discover -s tests -p "test_real_provider_preflight*.py"', workflow)
        self.assertIn("pull_request:", workflow)
        self.assertIn("push:", workflow)


if __name__ == "__main__":
    unittest.main()
