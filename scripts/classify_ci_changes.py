#!/usr/bin/env python3
"""Classify changed paths into the smallest safe Ghif CI validation set."""

from __future__ import annotations

import argparse
import os
import sys
from dataclasses import dataclass


@dataclass(frozen=True)
class ValidationPlan:
    docs: bool = False
    go: bool = False
    compose: bool = False
    container: bool = False
    full: bool = False

    def as_outputs(self) -> dict[str, str]:
        return {
            "docs": str(self.docs).lower(),
            "go": str(self.go).lower(),
            "compose": str(self.compose).lower(),
            "container": str(self.container).lower(),
            "full": str(self.full).lower(),
        }


DOC_ROOTS = ("docs/", ".agents/")
DOC_FILES = {"AGENTS.md", "CONTRIBUTING.md"}
CI_ROUTING_FILES = {
    ".github/workflows/pull-request.yml",
    "scripts/classify_ci_changes.py",
    "scripts/check_policy_gate.py",
    "tests/test_ci_change_classifier.py",
    "tests/test_policy_gate.py",
}
COMPOSE_FILES = {
    "Dockerfile",
    ".dockerignore",
    "compose.yaml",
    "compose.yml",
    "compose.e2e.yaml",
    "compose.e2e.yml",
    "compose.production.yaml",
    "compose.production.yml",
    "compose.tombstone-volume.yaml",
    "compose.tombstone-volume.yml",
}


def classify_paths(paths: list[str]) -> ValidationPlan:
    """Return a fail-closed validation plan for a set of changed repository paths."""
    normalized = [path.strip().removeprefix("./") for path in paths if path.strip()]
    if not normalized:
        return ValidationPlan(go=True, compose=True, container=True, full=True)

    docs = False
    go = compose = container = False

    for path in normalized:
        if path in CI_ROUTING_FILES or path.startswith(".github/"):
            return ValidationPlan(docs=docs, go=True, compose=True, container=True, full=True)

        if path.startswith(DOC_ROOTS) or path in DOC_FILES or path.startswith("README") or path.endswith(".md"):
            docs = True
            continue

        if path.startswith("scripts/") and path.endswith(".py"):
            continue

        if path.startswith("tests/") and path.endswith(".py"):
            continue

        if path in {"go.mod", "go.sum"} or path.endswith(".go"):
            go = compose = container = True
            continue

        if path in COMPOSE_FILES:
            compose = container = True
            continue

        # Do not silently classify new runtime, policy, schema, build, or data
        # files as documentation-only. Unknown paths receive full validation.
        return ValidationPlan(docs=docs, go=True, compose=True, container=True, full=True)

    return ValidationPlan(docs=docs, go=go, compose=compose, container=container)


def main() -> int:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--github-output", help="append GitHub Actions outputs to this file")
    args = parser.parse_args()

    plan = classify_paths(sys.stdin.read().splitlines())
    outputs = plan.as_outputs()
    for key, value in outputs.items():
        print(f"{key}={value}")
    if args.github_output:
        with open(args.github_output, "a", encoding="utf-8") as output:
            for key, value in outputs.items():
                output.write(f"{key}={value}\n")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
