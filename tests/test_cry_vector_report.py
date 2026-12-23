from __future__ import annotations

import json
import unittest

from scripts.report_cry_vector_results import (
    VECTOR_TESTS,
    build_vector_results,
    format_report,
    parse_go_test_events,
)


class CryVectorReportTests(unittest.TestCase):
    def events(self, action: str = "pass") -> list[str]:
        names = sorted({name for group in VECTOR_TESTS.values() for name in group})
        return [json.dumps({"Action": action, "Test": name}) for name in names]

    def test_all_vectors_pass_when_every_required_go_test_passes(self) -> None:
        statuses = parse_go_test_events(self.events())
        rows = build_vector_results(statuses)
        self.assertEqual(len(rows), 16)
        self.assertTrue(all(result == "PASS" for _, result, _ in rows))

    def test_missing_test_is_reported_as_skipped(self) -> None:
        events = self.events()
        target = "TestRemoteVaultInvalidReceiptAdaptiveThrottleEscalates"
        events = [line for line in events if json.loads(line)["Test"] != target]
        rows = dict((vector, result) for vector, result, _ in build_vector_results(parse_go_test_events(events)))
        self.assertEqual(rows["CRY-006"], "SKIP")

    def test_failed_test_fails_every_vector_that_depends_on_it(self) -> None:
        events = self.events()
        target = "TestMetadataCursorAEADIntegrityScopeExpiryAndKeyRotation"
        events.append(json.dumps({"Action": "fail", "Test": target}))
        rows = dict((vector, result) for vector, result, _ in build_vector_results(parse_go_test_events(events)))
        self.assertEqual(rows["CRY-009"], "FAIL")
        self.assertEqual(rows["CRY-010"], "FAIL")
        self.assertEqual(rows["CRY-015"], "FAIL")

    def test_failure_takes_precedence_over_a_later_pass_event(self) -> None:
        events = [
            json.dumps({"Action": "fail", "Test": "TestRemoteVaultAccountDeletionStoresOnlyKeyedReceiptDigest"}),
            json.dumps({"Action": "pass", "Test": "TestRemoteVaultAccountDeletionStoresOnlyKeyedReceiptDigest"}),
        ]
        self.assertEqual(parse_go_test_events(events)["TestRemoteVaultAccountDeletionStoresOnlyKeyedReceiptDigest"], "fail")

    def test_malformed_go_test_output_fails_closed(self) -> None:
        with self.assertRaises(ValueError):
            parse_go_test_events(["not-json"])

    def test_report_keeps_partial_external_boundaries_visible(self) -> None:
        report = format_report(build_vector_results(parse_go_test_events(self.events())))
        self.assertIn("CRY-008", report)
        self.assertIn("operator key-custody", report)
        self.assertIn("edge proxy/load-balancer redaction", report)
        self.assertIn("VECTOR_COUNTS pass=16 fail=0 skipped=0", report)


if __name__ == "__main__":
    unittest.main()
