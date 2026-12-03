#!/usr/bin/env python3
"""Validate a PR title and every commit message using complete GitHub pagination."""

from __future__ import annotations

import json
import os
import re
import sys
from typing import Any
from urllib.error import HTTPError, URLError
from urllib.parse import urlparse
from urllib.request import Request, urlopen

from check_commit_message import validate_commit_message

API_ROOT = "https://api.github.com"


def _request_json(url: str, token: str, opener=None) -> tuple[Any, str]:
    open_request = opener or urlopen
    request = Request(
        url,
        headers={
            "Accept": "application/vnd.github+json",
            "Authorization": f"Bearer {token}",
            "X-GitHub-Api-Version": "2022-11-28",
            "User-Agent": "ghif-commit-policy-validator",
        },
    )
    try:
        with open_request(request) as response:
            payload = json.loads(response.read().decode("utf-8"))
            link_header = response.headers.get("Link", "")
    except (HTTPError, URLError, OSError, UnicodeDecodeError, json.JSONDecodeError) as error:
        raise RuntimeError(f"GitHub API request failed for {url}: {error}") from error
    return payload, link_header


def _next_link(link_header: str) -> str | None:
    for part in link_header.split(","):
        if 'rel="next"' not in part:
            continue
        match = re.search(r"<([^>]+)>", part)
        if not match:
            raise RuntimeError("Malformed GitHub pagination Link header")
        next_url = match.group(1)
        parsed = urlparse(next_url)
        if parsed.scheme != "https" or parsed.hostname != "api.github.com":
            raise RuntimeError("Refusing an untrusted GitHub pagination URL")
        return next_url
    return None


def fetch_pull_request(repo: str, number: int, token: str, opener=None) -> dict[str, Any]:
    payload, _ = _request_json(
        f"{API_ROOT}/repos/{repo}/pulls/{number}", token, opener
    )
    if not isinstance(payload, dict) or not isinstance(payload.get("title"), str):
        raise RuntimeError("GitHub returned malformed pull-request metadata")
    if not isinstance(payload.get("body") or "", str):
        raise RuntimeError("GitHub returned malformed pull-request body")
    return payload


def fetch_pull_request_commits(
    repo: str, number: int, token: str, opener=None
) -> list[dict[str, Any]]:
    url = f"{API_ROOT}/repos/{repo}/pulls/{number}/commits?per_page=100"
    seen_urls: set[str] = set()
    commits: list[dict[str, Any]] = []

    while url:
        if url in seen_urls:
            raise RuntimeError("GitHub pagination repeated a page URL")
        seen_urls.add(url)
        payload, link_header = _request_json(url, token, opener)
        if not isinstance(payload, list):
            raise RuntimeError("GitHub returned a malformed PR commits page")
        for item in payload:
            if not isinstance(item, dict):
                raise RuntimeError("GitHub returned a malformed commit record")
            commit = item.get("commit")
            if not isinstance(commit, dict) or not isinstance(commit.get("message"), str):
                raise RuntimeError("GitHub commit record is missing its full message")
            if not isinstance(item.get("sha"), str) or not item["sha"]:
                raise RuntimeError("GitHub commit record is missing its SHA")
            commits.append(item)
        url = _next_link(link_header)

    if not commits:
        raise RuntimeError("GitHub returned no commits for the pull request")
    return commits


def validate_pull_request(repo: str, number: int, token: str, opener=None) -> list[str]:
    pull = fetch_pull_request(repo, number, token, opener)
    title = pull["title"]
    body = pull.get("body") or ""
    errors: list[str] = []

    title_error = validate_commit_message(title, require_breaking_footer=False)
    if title_error:
        errors.append(f"PR title: {title_error}")
    if title.split(":", 1)[0].endswith("!") and not re.search(
        r"(?m)^BREAKING CHANGE:[ \t]*\S", body
    ):
        errors.append(
            "PR title marks a breaking change but PR body has no non-empty BREAKING CHANGE section"
        )

    commits = fetch_pull_request_commits(repo, number, token, opener)
    for index, item in enumerate(commits, start=1):
        parents = item.get("parents")
        if isinstance(parents, list) and len(parents) > 1:
            # Merge commits preserve shared history and are not authored messages.
            continue
        message = item["commit"]["message"]
        diagnostic = validate_commit_message(message)
        if diagnostic:
            sha = item["sha"]
            subject = message.splitlines()[0] if message else "<empty>"
            errors.append(f"PR commit {index} ({sha}) {subject!r}: {diagnostic}")
    return errors


def main() -> int:
    repo = os.environ.get("GITHUB_REPOSITORY", "")
    token = os.environ.get("GITHUB_TOKEN", "")
    number_text = os.environ.get("PR_NUMBER", "")
    if not repo or not token or not number_text.isdigit():
        print(
            "GITHUB_REPOSITORY, GITHUB_TOKEN, and numeric PR_NUMBER are required",
            file=sys.stderr,
        )
        return 2

    try:
        errors = validate_pull_request(repo, int(number_text), token)
    except RuntimeError as error:
        print(f"Commit-message validation failed closed: {error}", file=sys.stderr)
        return 2

    if errors:
        for error in errors:
            print(f"Invalid: {error}", file=sys.stderr)
        return 1
    print("PR title and all paginated commit messages comply with policy")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
