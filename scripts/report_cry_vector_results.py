#!/usr/bin/env python3
"""Report explicit CRY-001..016 implementation-test outcomes from go test -json."""

from __future__ import annotations

import argparse
import json
from pathlib import Path
import sys
from typing import Iterable

VECTOR_TESTS: dict[str, tuple[str, ...]] = {
    "CRY-001": ("TestRemoteVaultAccountDeletionStoresOnlyKeyedReceiptDigest",),
    "CRY-002": ("TestRemoteVaultCRY002CRY003ReceiptCanonicalEncoding",),
    "CRY-003": ("TestRemoteVaultCRY002CRY003ReceiptCanonicalEncoding",),
    "CRY-004": (
        "TestRemoteVaultCRY002CRY003ReceiptCanonicalEncoding",
        "TestRemoteVaultInvalidReceiptResponsesAreUniformAndRateLimited",
        "TestRemoteVaultDeletionReceiptTamperingFailsClosed",
    ),
    "CRY-005": (
        "TestRemoteVaultDeletionReceiptCannotBeReboundAcrossSubjects",
        "TestRemoteVaultDeletionReceiptConcurrentReuseHasSingleOwner",
    ),
    "CRY-006": (
        "TestRemoteVaultReceiptRateLimitsUseHMACBuckets",
        "TestRemoteVaultStatusRateLimitEnforcesNetworkBucket",
        "TestRemoteVaultStatusRateLimitEnforcesGlobalBucket",
        "TestRemoteVaultInvalidReceiptRateLimitEnforcesNetworkAndGlobalBuckets",
        "TestRemoteVaultInvalidReceiptDetectsDistributedGuessing",
        "TestRemoteVaultInvalidReceiptAdaptiveThrottleEscalates",
    ),
    "CRY-007": ("TestRemoteVaultReceiptKeyRotationPreservesExistingReceipts",),
    "CRY-008": ("TestRemoteVaultReceiptKeyRotationPreservesExistingReceipts",),
    "CRY-009": ("TestMetadataCursorAEADIntegrityScopeExpiryAndKeyRotation",),
    "CRY-010": (
        "TestMetadataCursorAEADIntegrityScopeExpiryAndKeyRotation",
        "TestMetadataCursorRejectsImplausibleFutureIssuedAt",
    ),
    "CRY-011": ("TestMetadataCursorAEADIntegrityScopeExpiryAndKeyRotation",),
    "CRY-012": ("TestMetadataCursorAEADIntegrityScopeExpiryAndKeyRotation",),
    "CRY-013": ("TestMetadataCursorAEADIntegrityScopeExpiryAndKeyRotation",),
    "CRY-014": ("TestMetadataCursorAEADIntegrityScopeExpiryAndKeyRotation",),
    "CRY-015": ("TestMetadataCursorAEADIntegrityScopeExpiryAndKeyRotation",),
    "CRY-016": ("TestRemoteVaultSecurityLogsExcludeReceiptCursorAndClientAddress",),
}

PARTIAL_BOUNDARIES = {
    "CRY-008": "Implementation test only; operator key-custody, compromise, retirement and alert drills remain external.",
    "CRY-016": "Application-log test only; deployed edge proxy/load-balancer redaction remains external.",
}


def parse_go_test_events(lines: Iterable[str]) -> dict[str, str]:
    """Return terminal status by Go test name; fail closed on malformed JSON."""
    statuses: dict[str, str] = {}
    rank = {"pass": 1, "skip": 2, "fail": 3}
    for line_number, line in enumerate(lines, start=1):
        if not line.strip():
            continue
        try:
            event = json.loads(line)
        except json.JSONDecodeError as error:
            raise ValueError(f"invalid go test JSON on line {line_number}") from error
        if not isinstance(event, dict):
            raise ValueError(f"invalid go test event on line {line_number}")
        name, action = event.get("Test"), event.get("Action")
        if isinstance(name, str) and action in rank:
            previous = statuses.get(name)
            if previous is None or rank[action] > rank[previous]:
                statuses[name] = action
    return statuses


def build_vector_results(statuses: dict[str, str]) -> list[tuple[str, str, str]]:
    """Build deterministic vector rows without treating missing tests as passes."""
    rows = []
    for vector, test_names in VECTOR_TESTS.items():
        observed = [statuses.get(name, "skip") for name in test_names]
        if "fail" in observed:
            result = "FAIL"
        elif all(state == "pass" for state in observed):
            result = "PASS"
        else:
            result = "SKIP"
        boundary = PARTIAL_BOUNDARIES.get(vector, "Go implementation evidence only; not production acceptance.")
        rows.append((vector, result, boundary))
    return rows


def format_report(rows: list[tuple[str, str, str]]) -> str:
    counts = {
        state: sum(result == state for _, result, _ in rows)
        for state in ("PASS", "FAIL", "SKIP")
    }
    lines = [
        "### CRY-001..016 Go implementation vector results",
        "",
        "| Vector | Result | Evidence boundary |",
        "|---|---|---|",
    ]
    lines.extend(f"| {vector} | **{result}** | {boundary} |" for vector, result, boundary in rows)
    lines.extend(
        [
            "",
            f"`VECTOR_COUNTS pass={counts['PASS']} fail={counts['FAIL']} skipped={counts['SKIP']}`",
            "",
            "These are GHif Go implementation-test results only. They do not claim full Kotlin/Swift adapter execution, production key operations, edge-proxy redaction, provider erasure, or stable Remote Vault v1 acceptance.",
        ]
    )
    return "\n".join(lines) + "\n"


def main() -> int:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("input", type=Path, help="go test -json output file")
    parser.add_argument("--summary", type=Path, help="optional GitHub Actions step-summary path")
    args = parser.parse_args()
    try:
        with args.input.open(encoding="utf-8") as stream:
            statuses = parse_go_test_events(stream)
    except (OSError, ValueError) as error:
        print(f"Unable to read Go test results: {error}", file=sys.stderr)
        return 2

    report = format_report(build_vector_results(statuses))
    print(report, end="")
    if args.summary:
        try:
            with args.summary.open("a", encoding="utf-8") as stream:
                stream.write(report)
        except OSError as error:
            print(f"Unable to append GitHub step summary: {error}", file=sys.stderr)
            return 2

    return 0 if all(result == "PASS" for _, result, _ in build_vector_results(statuses)) else 1


if __name__ == "__main__":
    raise SystemExit(main())
