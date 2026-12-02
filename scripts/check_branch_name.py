#!/usr/bin/env python3
"""Validate a human-authored Ghif branch name."""

from __future__ import annotations

import argparse
import re
import sys

BRANCH_PATTERN = re.compile(
    r"^(main|(feat|fix|test|docs|refactor|perf|ci|build|chore|audit|quality)"
    r"/issue-[0-9]+-[a-z0-9]+(-[a-z0-9]+)*)$"
)


def is_valid_branch_name(name: str) -> bool:
    """Return whether name matches the complete canonical branch contract."""
    return BRANCH_PATTERN.fullmatch(name) is not None


def main() -> int:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("branch_name", help="exact branch name to validate")
    args = parser.parse_args()

    if not is_valid_branch_name(args.branch_name):
        print(
            "Invalid branch name. Use main or "
            "<feat|fix|test|docs|refactor|perf|ci|build|chore|audit|quality>"
            "/issue-<number>-<lowercase-kebab-slug>.",
            file=sys.stderr,
        )
        return 1
    print(f"Valid branch name: {args.branch_name}")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
