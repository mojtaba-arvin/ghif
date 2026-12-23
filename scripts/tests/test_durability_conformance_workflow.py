from pathlib import Path
import unittest


ROOT = Path(__file__).resolve().parents[2]


class DurabilityConformanceWorkflowTests(unittest.TestCase):
    def test_summary_metadata_uses_literal_printf_for_markdown_code_spans(self) -> None:
        workflow = (
            ROOT / ".github" / "workflows" / "durability-conformance.yml"
        ).read_text(encoding="utf-8")

        expected = (
            "printf '%s\\n' '- Contract profile: `docs/security/DURABILITY_PROFILE.md`'",
            "printf '%s\\n' '- PostgreSQL image: `postgres@sha256:3267c505060a0052e5aa6e5175a7b41ab6b04da2f8c4540fc6e98a37210aa2d3`'",
            "printf '%s\\n' '- MinIO image: `ghcr.io/coollabsio/minio@sha256:69b55a1c1c5dc285ce04db96689f5b2102317fc77a50680a1874ca6efd1c87f9`'",
        )
        for line in expected:
            self.assertIn(line, workflow)

        self.assertNotRegex(
            workflow,
            r'(?m)^\\s*echo "[^"\\n]*`',
            "Markdown backticks inside double-quoted echo strings execute as shell substitutions.",
        )


if __name__ == "__main__":
    unittest.main()
