#!/usr/bin/env python3
"""Fail unless every required PR policy validation succeeded."""

from __future__ import annotations

import argparse
import sys


def policy_gate_passes(
    changes_result: str,
    branch_result: str,
    commit_result: str,
    docs_result: str,
    go_result: str,
    compose_result: str,
    container_result: str,
    docs_required: bool,
    go_required: bool,
    compose_required: bool,
    container_required: bool,
) -> bool:
    if any(result != "success" for result in (changes_result, branch_result, commit_result)):
        return False

    optional = (
        (docs_result, docs_required),
        (go_result, go_required),
        (compose_result, compose_required),
        (container_result, container_required),
    )
    return all(
        result == "success" if required else result in {"success", "skipped"}
        for result, required in optional
    )


def _required(value: str) -> bool:
    if value not in {"true", "false"}:
        raise argparse.ArgumentTypeError("expected true or false")
    return value == "true"


def main() -> int:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("changes_result")
    parser.add_argument("branch_result")
    parser.add_argument("commit_result")
    parser.add_argument("docs_result")
    parser.add_argument("go_result")
    parser.add_argument("compose_result")
    parser.add_argument("container_result")
    parser.add_argument("docs_required", type=_required)
    parser.add_argument("go_required", type=_required)
    parser.add_argument("compose_required", type=_required)
    parser.add_argument("container_required", type=_required)
    args = parser.parse_args()

    if not policy_gate_passes(
        args.changes_result, args.branch_result, args.commit_result,
        args.docs_result, args.go_result, args.compose_result, args.container_result,
        args.docs_required, args.go_required, args.compose_required, args.container_required,
    ):
        print(
            "Policy gate failed: "
            f"changes={args.changes_result}, branch={args.branch_result}, "
            f"commit={args.commit_result}, docs={args.docs_result} (required={args.docs_required}), "
            f"go={args.go_result} (required={args.go_required}), "
            f"compose={args.compose_result} (required={args.compose_required}), "
            f"container={args.container_result} (required={args.container_required})",
            file=sys.stderr,
        )
        return 1
    print("All applicable pull-request policy validations succeeded")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
