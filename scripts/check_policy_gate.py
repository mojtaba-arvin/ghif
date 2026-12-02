#!/usr/bin/env python3
"""Fail unless every required pull-request policy job succeeded."""

from __future__ import annotations

import argparse
import sys


def policy_gate_passes(branch_result: str, commit_result: str, go_result: str, container_result: str | None = None) -> bool:
    required = (branch_result, commit_result, go_result)
    if container_result is not None:
        required += (container_result,)
    return all(result == "success" for result in required)


def main() -> int:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("branch_result")
    parser.add_argument("commit_result")
    parser.add_argument("go_result")
    parser.add_argument("container_result", nargs="?")
    args = parser.parse_args()

    if not policy_gate_passes(args.branch_result, args.commit_result, args.go_result, args.container_result):
        print(
            "Policy gate failed: "
            f"branch-name={args.branch_result}, commit-message={args.commit_result}, "
            f"go-test={args.go_result}, container-images={args.container_result}",
            file=sys.stderr,
        )
        return 1
    print("All required pull-request policy jobs succeeded")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
