from __future__ import annotations

import unittest

from scripts.check_mobile_telemetry_contract import (
    load_contract,
    load_fixture,
    validate_fixture,
    validate_kpi_fixture,
)


class MobileTelemetryContractTests(unittest.TestCase):
    def test_stable_v1_contract_version_and_compatibility(self) -> None:
        contract = load_contract()
        self.assertEqual(contract["info"]["version"], "1.0.0")
        compatibility = contract["x-ghif-telemetry-policy"]["compatibility"]
        self.assertEqual(compatibility["path_prefix"], "/v1")
        self.assertEqual(compatibility["event_schema_version"], 1)
        self.assertIn("additive-only", compatibility["policy"])
        feature = contract["x-ghif-telemetry-policy"]["feature_flag"]
        self.assertFalse(feature["default"])
        self.assertTrue(feature["requires_auth_enabled"])
        self.assertEqual(
            feature["required_environment"],
            ["GHIF_AUTH_ENABLED", "GHIF_MOBILE_TELEMETRY_ENABLED", "GHIF_TELEMETRY_OPERATOR_KEY"],
        )

    def test_valid_batch_matches_schema(self) -> None:
        self.assertEqual(validate_fixture("valid-batch.json"), [])

    def test_out_of_order_delivery_is_schema_valid(self) -> None:
        batch = load_fixture("out-of-order-batch.json")
        self.assertEqual(
            [event["sequence"] for event in batch["events"]],
            [12, 11],
        )
        self.assertEqual(validate_fixture("out-of-order-batch.json"), [])

    def test_exact_duplicate_fixture_is_schema_valid(self) -> None:
        events = load_fixture("duplicate-batch.json")["events"]
        self.assertEqual(events[0], events[1])
        self.assertEqual(validate_fixture("duplicate-batch.json"), [])

    def test_phone_number_property_is_rejected(self) -> None:
        self.assertTrue(validate_fixture("forbidden-property-batch.json"))

    def test_client_cannot_choose_account_or_device(self) -> None:
        self.assertTrue(validate_fixture("client-supplied-owner-batch.json"))

    def test_recording_lifecycle_requires_operation_id(self) -> None:
        self.assertTrue(validate_fixture("recording-without-operation-id-batch.json"))

    def test_arbitrary_high_cardinality_property_is_rejected(self) -> None:
        self.assertTrue(validate_fixture("free-form-property-batch.json"))

    def test_valid_kpi_report_matches_aggregate_schema(self) -> None:
        self.assertEqual(validate_kpi_fixture("valid-kpi-report.json"), [])

    def test_kpi_report_rejects_account_level_dimensions(self) -> None:
        self.assertTrue(validate_kpi_fixture("invalid-kpi-user-dimension.json"))
        self.assertTrue(validate_kpi_fixture("invalid-kpi-ratio.json"))
        self.assertTrue(validate_kpi_fixture("invalid-kpi-zero-denominator.json"))
        self.assertTrue(validate_kpi_fixture("invalid-kpi-ratio-mismatch.json"))
        self.assertTrue(validate_kpi_fixture("invalid-kpi-numerator-over-denominator.json"))

    def test_contract_requires_auth_and_explicit_bounds(self) -> None:
        contract = load_contract()
        policy = contract["x-ghif-telemetry-policy"]
        self.assertEqual(policy["request"]["max_events_per_batch"], 50)
        self.assertEqual(policy["offline_queue"]["max_events"], 500)
        self.assertEqual(policy["offline_queue"]["max_bytes"], 1048576)
        self.assertEqual(policy["retention"]["raw_events"], "P90D")
        self.assertEqual(policy["retention"]["per_user_daily_contributions"], "P400D")
        self.assertIn("operation_id", policy["correlation"])
        self.assertIn("503", contract["paths"]["/v1/telemetry/events"]["post"]["responses"])
        self.assertEqual(policy["feature_flag"]["default"], False)
        self.assertIn("GHIF_TELEMETRY_OPERATOR_KEY", policy["reporting"]["operator_key"])
        self.assertIn("store_installs", policy["authoritative_sources"])
        self.assertEqual(
            contract["paths"]["/v1/telemetry/events"]["post"]["security"],
            [{"bearerAuth": []}],
        )
        self.assertEqual(
            contract["paths"]["/v1/telemetry/kpis"]["get"]["security"],
            [{"operatorBearerAuth": []}],
        )
        self.assertIn("503", contract["paths"]["/v1/telemetry/kpis"]["get"]["responses"])

    def test_kpi_definitions_distinguish_install_from_activation(self) -> None:
        from pathlib import Path

        document = (
            Path(__file__).resolve().parents[1]
            / "docs/analytics/KPI_DEFINITIONS.md"
        ).read_text(encoding="utf-8")
        self.assertIn("Store-reported installs", document)
        self.assertIn("Telemetry-observed activation", document)
        self.assertIn("Not an install count", document)
        self.assertIn("not proof of upload", document.lower())
        self.assertIn("operation_id", document)
        self.assertIn("denominator` MUST be greater than zero", document)
        self.assertIn("numerator / denominator", document)


if __name__ == "__main__":
    unittest.main()
