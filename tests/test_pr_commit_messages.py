from __future__ import annotations

import json
import sys
import unittest
from pathlib import Path
from unittest.mock import patch

sys.path.insert(0, str(Path(__file__).resolve().parents[1] / "scripts"))
from check_pr_commit_messages import fetch_pull_request_commits, validate_pull_request


class FakeResponse:
    def __init__(self, payload, link=""):
        self._payload = json.dumps(payload).encode("utf-8")
        self.headers = {"Link": link}

    def __enter__(self):
        return self

    def __exit__(self, *_args):
        return False

    def read(self):
        return self._payload


class PullRequestPaginationTests(unittest.TestCase):
    def test_fetches_all_commit_pages_until_terminal_link(self) -> None:
        pages = [
            FakeResponse(
                [{"sha": "a" * 40, "commit": {"message": "feat(api): add first endpoint"}}],
                '<https://api.github.com/repos/o/r/pulls/9/commits?per_page=100&page=2>; rel="next"',
            ),
            FakeResponse(
                [{"sha": "b" * 40, "commit": {"message": "fix(api): preserve second endpoint"}}]
            ),
        ]
        with patch("check_pr_commit_messages.urlopen", side_effect=pages) as opener:
            commits = fetch_pull_request_commits("o/r", 9, "token")
        self.assertEqual(len(commits), 2)
        self.assertEqual(opener.call_count, 2)

    def test_invalid_non_head_commit_fails_the_pr_validation(self) -> None:
        pull = FakeResponse({"title": "feat(api): add endpoints", "body": ""})
        first_page = FakeResponse(
            [{"sha": "a" * 40, "commit": {"message": "feat(api): add first endpoint"}}],
            '<https://api.github.com/repos/o/r/pulls/9/commits?page=2>; rel="next"',
        )
        second_page = FakeResponse(
            [{"sha": "b" * 40, "commit": {"message": "updates"}}]
        )
        with patch(
            "check_pr_commit_messages.urlopen",
            side_effect=[pull, first_page, second_page],
        ):
            errors = validate_pull_request("o/r", 9, "token")
        self.assertTrue(any("updates" in error for error in errors))


    def test_merge_commits_are_skipped_but_authored_commits_are_validated(self) -> None:
        pull = FakeResponse({"title": "feat(api): add endpoints", "body": ""})
        commits = FakeResponse(
            [
                {
                    "sha": "d" * 40,
                    "parents": [{"sha": "a" * 40}, {"sha": "b" * 40}],
                    "commit": {"message": "Merge pull request #85 from owner/branch"},
                },
                {
                    "sha": "e" * 40,
                    "parents": [{"sha": "d" * 40}],
                    "commit": {"message": "docs(architecture): reflect implemented Ghif boundaries"},
                },
            ]
        )
        with patch("check_pr_commit_messages.urlopen", side_effect=[pull, commits]):
            errors = validate_pull_request("o/r", 9, "token")
        self.assertEqual(errors, [])

    def test_api_failure_fails_closed(self) -> None:
        with patch(
            "check_pr_commit_messages.urlopen",
            side_effect=OSError("network unavailable"),
        ):
            with self.assertRaises(RuntimeError):
                fetch_pull_request_commits("o/r", 9, "token")

    def test_invalid_pr_title_fails_validation(self) -> None:
        pull = FakeResponse({"title": "updates", "body": ""})
        commits = FakeResponse(
            [{"sha": "c" * 40, "commit": {"message": "feat(api): add an endpoint"}}]
        )
        with patch("check_pr_commit_messages.urlopen", side_effect=[pull, commits]):
            errors = validate_pull_request("o/r", 9, "token")
        self.assertTrue(any(error.startswith("PR title:") for error in errors))


if __name__ == "__main__":
    unittest.main()
