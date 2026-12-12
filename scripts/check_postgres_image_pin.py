#!/usr/bin/env python3
"""Guard the immutable PostgreSQL image pin used by durability evidence."""

from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]
POSTGRES_IMAGE = (
    "postgres@sha256:"
    "3267c505060a0052e5aa6e5175a7b41ab6b04da2f8c4540fc6e98a37210aa2d3"
)
PINNED_FILES = (
    ".github/workflows/pull-request.yml",
    ".github/workflows/remote-vault-live-conformance.yml",
    "compose.yaml",
    "cmd/ghif-backup-restore-drill/main.go",
)


def validate() -> None:
    for relative in PINNED_FILES:
        content = (ROOT / relative).read_text(encoding="utf-8")
        if POSTGRES_IMAGE not in content:
            raise ValueError(f"{relative} must use the immutable PostgreSQL image digest")
        if "postgres:17.2" in content:
            raise ValueError(f"{relative} contains a mutable PostgreSQL 17.2 tag")


if __name__ == "__main__":
    validate()
    print("PostgreSQL 17.2 image pin verified across CI, Compose, backup/restore and live conformance")
