from __future__ import annotations

import subprocess
import sys
import unittest
from pathlib import Path

from scripts.check_commit_message import validate_commit_message


class CommitMessageTests(unittest.TestCase):
    def test_valid_headers(self) -> None:
        messages = (
            "feat(ingestion): add resumable upload sessions",
            "fix(storage): preserve committed object metadata",
            "docs: clarify the repository policy",
            "test(identity): cover expired otp challenges",
            "style(processing): format worker integration tests",
            "docs(architecture): reflect implemented Ghif boundaries",
            "test(ci): verify processing Compose profile fails closed",
            "fix(privacy): retain in-flight VoxPipe deletion references",
            "ci(go): run gofmt once for PR formatting",
            "ci(workflows): validate every pull request commit",
            "security(e2e): keep VoxPipe API private in Compose overlay",
            "revert(api): restore previous error response",
        )
        for message in messages:
            with self.subTest(message=message):
                self.assertIsNone(validate_commit_message(message))

    def test_valid_breaking_change(self) -> None:
        message = (
            "feat(api)!: remove the legacy response field\n\n"
            "BREAKING CHANGE: clients must use the replacement field"
        )
        self.assertIsNone(validate_commit_message(message))

    def test_allows_ios_platform_name_in_summary(self) -> None:
        self.assertIsNone(
            validate_commit_message("docs(roadmap): refresh native iOS integration status")
        )

    def test_allows_standard_id_acronym_in_summary(self) -> None:
        self.assertIsNone(
            validate_commit_message("test(remote-vault): bind crash helper to recording ID")
        )

    def test_allows_remote_vault_product_name_in_summary(self) -> None:
        self.assertIsNone(
            validate_commit_message(
                "fix(conformance): pin current Remote Vault contract"
            )
        )

    def test_allows_canonical_ghif_brand_casing(self) -> None:
        self.assertIsNone(
            validate_commit_message(
                "test(ci): validate GHif image Compose model"
            )
        )

    def test_allows_standard_http_acronym_in_summary(self) -> None:
        self.assertIsNone(
            validate_commit_message(
                "test(recordings): remove unrelated HTTP handler from service test"
            )
        )

    def test_allows_standard_api_acronym_in_summary(self) -> None:
        self.assertIsNone(
            validate_commit_message(
                "fix(processing): decode versioned Consumer API status timestamps"
            )
        )

    def test_allows_standard_otp_acronym_in_summary(self) -> None:
        self.assertIsNone(
            validate_commit_message(
                "fix(auth): instrument OTP persistence stages"
            )
        )

    def test_allows_pre_otp_compound_in_summary(self) -> None:
        self.assertIsNone(
            validate_commit_message(
                "test(product): snapshot Docker health before pre-OTP diagnostics"
            )
        )

    def test_allows_faster_whisper_and_python_error_names_in_summary(self) -> None:
        self.assertIsNone(
            validate_commit_message(
                "test(product): classify Faster-Whisper TypeError failures"
            )
        )

    def test_allows_standard_e2e_acronym_in_summary(self) -> None:
        self.assertIsNone(
            validate_commit_message(
                "ci(product): run live E2E when backend checkout changes"
            )
        )

    def test_allows_standard_json_and_minio_names_in_summary(self) -> None:
        for message in (
            "fix(devex): retry transient MinIO registry pulls",
            "test(e2e): cover non-JSON access-denial responses",
        ):
            with self.subTest(message=message):
                self.assertIsNone(validate_commit_message(message))

    def test_rejects_unknown_type_and_malformed_header(self) -> None:
        for message in (
            "update(api): add a feature",
            "Feat(api): add a feature",
            "feat(API): add a feature",
            "feat(api): Add a feature",
            "feat(api): \tadd a feature",
            "feat(api) add a feature",
            "feat(api): add a feature.",
            "feat(api): updates",
            "WIP",
            "",
        ):
            with self.subTest(message=message):
                self.assertIsNotNone(validate_commit_message(message))

    def test_rejects_long_header(self) -> None:
        message = "docs: " + ("a" * 95)
        self.assertIsNotNone(validate_commit_message(message))

    def test_breaking_marker_and_footer_must_match(self) -> None:
        self.assertIsNotNone(
            validate_commit_message("feat(api)!: remove a field")
        )
        self.assertIsNotNone(
            validate_commit_message(
                "feat(api): add a field\n\nBREAKING CHANGE: migration"
            )
        )
        self.assertIsNotNone(
            validate_commit_message(
                "feat(api)!: remove a field\n\nBREAKING CHANGE:"
            )
        )
        self.assertIsNotNone(
            validate_commit_message(
                "feat(api)!: remove a field\nBREAKING CHANGE: migration"
            )
        )

    def test_pr_title_can_be_checked_without_commit_footer(self) -> None:
        self.assertIsNone(
            validate_commit_message(
                "feat(api)!: remove the legacy response field",
                require_breaking_footer=False,
            )
        )

    def test_cli_exit_codes_and_diagnostics(self) -> None:
        root = Path(__file__).resolve().parents[1]
        script = root / "scripts" / "check_commit_message.py"
        valid = subprocess.run(
            [sys.executable, str(script), "--message",
             "feat(api): add a valid endpoint"],
            cwd=root, capture_output=True, text=True, check=False,
        )
        self.assertEqual(valid.returncode, 0)
        self.assertIn("Valid commit message", valid.stdout)

        invalid = subprocess.run(
            [sys.executable, str(script), "--message", "updates"],
            cwd=root, capture_output=True, text=True, check=False,
        )
        self.assertEqual(invalid.returncode, 1)
        self.assertIn("Invalid commit message", invalid.stderr)


if __name__ == "__main__":
    unittest.main()
