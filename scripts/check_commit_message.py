#!/usr/bin/env python3
"""Validate a Ghif Conventional Commit message."""

from __future__ import annotations

import argparse
import re
import sys
from pathlib import Path

ALLOWED_TYPES = (
    "feat", "fix", "docs", "test", "style", "refactor", "perf",
    "ci", "build", "chore", "security", "revert",
)
HEADER_PATTERN = re.compile(
    r"^(?P<type>" + "|".join(ALLOWED_TYPES) + r")"
    r"(?:\((?P<scope>[a-z0-9]+(?:-[a-z0-9]+)*)\))?"
    r"(?P<breaking>!)?: (?P<summary>\S.*)$"
)
VAGUE_SUMMARIES = {"updates", "work", "misc", "fix stuff", "wip"}
ALLOWED_SUMMARY_PROPER_NOUNS = {"GHif", "Ghif", "VoxPipe", "Compose", "PR", "HTTP", "API", "OTP", "Consumer", "Faster-Whisper", "TypeError", "E2E", "CI", "JSON", "MinIO", "Docker", "non-JSON", "pre-OTP", "Remote", "Vault", "iOS", "ID"}


def validate_commit_message(message: str, *, require_breaking_footer: bool = True) -> str | None:
    """Return a diagnostic when message violates the policy, otherwise None."""
    if not isinstance(message, str) or not message:
        return "message must not be empty"

    lines = message.splitlines()
    if not lines or not lines[0].strip():
        return "message must start with a non-empty Conventional Commit header"

    header = lines[0]
    match = HEADER_PATTERN.fullmatch(header)
    if match is None:
        return (
            "header must use "
            "<type>(<optional-scope>)<optional-!>: <lowercase summary>"
        )

    if len(header) > 100:
        return f"header is {len(header)} characters; maximum is 100"
    if header != header.strip():
        return "header must not have leading or trailing whitespace"

    summary = match.group("summary")
    summary_tokens = re.findall(r"[A-Za-z0-9][A-Za-z0-9-]*", summary)
    if any(
        token != token.lower() and token not in ALLOWED_SUMMARY_PROPER_NOUNS
        for token in summary_tokens
    ):
        return "summary must be lowercase except for approved project/product names"
    if summary.endswith("."):
        return "summary must not end with a period"
    if summary.strip() in VAGUE_SUMMARIES:
        return "summary is too vague; describe the actual change"

    breaking = match.group("breaking") == "!"
    footer_indexes = [
        index for index, line in enumerate(lines)
        if line.startswith("BREAKING CHANGE:")
    ]
    if len(footer_indexes) > 1:
        return "message must contain at most one BREAKING CHANGE footer"

    if breaking and require_breaking_footer:
        if not footer_indexes:
            return "breaking header requires a non-empty BREAKING CHANGE footer"
        footer_index = footer_indexes[0]
        if footer_index == 0 or lines[footer_index - 1] != "":
            return "BREAKING CHANGE footer must follow a blank line"
        if not lines[footer_index][len("BREAKING CHANGE:"):].strip():
            return "BREAKING CHANGE footer must contain migration details"
    elif footer_indexes and not breaking:
        return "BREAKING CHANGE footer requires ! in the header"

    return None


def main() -> int:
    parser = argparse.ArgumentParser(description=__doc__)
    source = parser.add_mutually_exclusive_group(required=True)
    source.add_argument("--message", help="commit message text")
    source.add_argument("--file", type=Path, help="path to a Git commit-msg file")
    args = parser.parse_args()

    try:
        message = args.message if args.message is not None else args.file.read_text()
    except OSError as error:
        print(f"Unable to read commit message: {error}", file=sys.stderr)
        return 2

    diagnostic = validate_commit_message(message)
    if diagnostic:
        print(f"Invalid commit message: {diagnostic}", file=sys.stderr)
        return 1
    print("Valid commit message")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
