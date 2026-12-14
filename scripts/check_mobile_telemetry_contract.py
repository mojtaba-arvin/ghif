#!/usr/bin/env python3
"""Validate the stable mobile telemetry OpenAPI candidate and synthetic fixtures."""

from __future__ import annotations

import json
import math
from pathlib import Path
from typing import Any

import yaml
from jsonschema import Draft202012Validator, FormatChecker

ROOT = Path(__file__).resolve().parents[1]
CONTRACT_PATH = ROOT / "docs/contracts/MOBILE_TELEMETRY_V1.yaml"
SCHEMA_PATH = ROOT / "docs/contracts/MOBILE_TELEMETRY_EVENT_V1.schema.json"
FIXTURE_DIR = ROOT / "tests/fixtures/mobile-telemetry-v1"


def load_contract() -> dict[str, Any]:
    with CONTRACT_PATH.open(encoding="utf-8") as handle:
        contract = yaml.safe_load(handle)
    if not isinstance(contract, dict) or contract.get("openapi") != "3.1.0":
        raise ValueError("telemetry contract must be an OpenAPI 3.1 document")
    if contract.get("info", {}).get("version") != "1.0.0":
        raise ValueError("telemetry contract candidate version must be 1.0.0")

    operation = contract.get("paths", {}).get("/v1/telemetry/events", {}).get("post")
    if not operation:
        raise ValueError("POST /v1/telemetry/events is required")
    if operation.get("security") != [{"bearerAuth": []}]:
        raise ValueError("telemetry ingestion must require bearer authentication")
    request_ref = operation.get("requestBody", {}).get("content", {}).get(
        "application/json", {}
    ).get("schema", {}).get("$ref")
    if request_ref != "./MOBILE_TELEMETRY_EVENT_V1.schema.json#/$defs/EventBatchRequest":
        raise ValueError("telemetry request must reference the canonical event schema")
    response_ref = operation.get("responses", {}).get("200", {}).get("content", {}).get(
        "application/json", {}
    ).get("schema", {}).get("$ref")
    if response_ref != "./MOBILE_TELEMETRY_EVENT_V1.schema.json#/$defs/EventBatchReceipt":
        raise ValueError("telemetry response must reference the canonical receipt schema")
    report = contract.get("paths", {}).get("/v1/telemetry/kpis", {}).get("get")
    if not report or report.get("security") != [{"operatorBearerAuth": []}]:
        raise ValueError("aggregate KPI reporting must require operator authentication")
    if "503" not in report.get("responses", {}):
        raise ValueError("aggregate reporting outage behavior must be documented as 503")
    report_ref = report.get("responses", {}).get("200", {}).get("content", {}).get(
        "application/json", {}
    ).get("schema", {}).get("$ref")
    if report_ref != "./MOBILE_TELEMETRY_EVENT_V1.schema.json#/$defs/KPIReport":
        raise ValueError("KPI reporting must reference the canonical aggregate response schema")
    policy = contract.get("x-ghif-telemetry-policy", {})
    if policy.get("request", {}).get("max_events_per_batch") != 50:
        raise ValueError("batch bound must remain explicit")
    if policy.get("event_time", {}).get("sequence_max") != 9007199254740991:
        raise ValueError("event sequence must remain within the safe-integer bound")
    if policy.get("retention", {}).get("raw_events") != "P90D":
        raise ValueError("raw event retention must remain explicit")
    if "503" not in operation.get("responses", {}):
        raise ValueError("telemetry outage behavior must be documented as 503")
    if not policy.get("correlation", {}).get("operation_id"):
        raise ValueError("recording lifecycle correlation must be explicit")
    if policy.get("reporting", {}).get("maximum_window") != "P400D":
        raise ValueError("aggregate reporting window must remain bounded")
    if policy.get("feature_flag", {}).get("default") is not False:
        raise ValueError("mobile telemetry must remain opt-in by default")
    if "GHIF_TELEMETRY_OPERATOR_KEY" not in policy.get("reporting", {}).get("operator_key", ""):
        raise ValueError("aggregate reporting must use the dedicated operator key")
    if policy.get("reporting", {}).get("group_by") != ["date", "platform", "app_version"]:
        raise ValueError("aggregate reporting dimensions must remain allowlisted")
    compatibility = policy.get("compatibility", {})
    if compatibility.get("path_prefix") != "/v1" or "additive-only" not in compatibility.get("policy", ""):
        raise ValueError("stable telemetry v1 candidate must define backward compatibility")
    if compatibility.get("event_schema_version") != 1:
        raise ValueError("stable telemetry v1 candidate must pin event schema version 1")
    feature = policy.get("feature_flag", {})
    if feature.get("default") is not False or feature.get("requires_auth_enabled") is not True:
        raise ValueError("telemetry must remain opt-in and require auth")
    if feature.get("required_environment") != ["GHIF_AUTH_ENABLED", "GHIF_MOBILE_TELEMETRY_ENABLED", "GHIF_TELEMETRY_OPERATOR_KEY"]:
        raise ValueError("telemetry runtime prerequisites must be explicit")
    return contract


def load_schema() -> dict[str, Any]:
    with SCHEMA_PATH.open(encoding="utf-8") as handle:
        schema = json.load(handle)
    Draft202012Validator.check_schema(schema)
    return schema


def load_fixture(name: str) -> dict[str, Any]:
    with (FIXTURE_DIR / name).open(encoding="utf-8") as handle:
        return json.load(handle)


def validate_fixture(name: str) -> list[str]:
    schema = load_schema()
    request_schema = {
        "$schema": schema["$schema"],
        "$ref": "#/$defs/EventBatchRequest",
        "$defs": schema["$defs"],
    }
    validator = Draft202012Validator(request_schema, format_checker=FormatChecker())
    errors = sorted(validator.iter_errors(load_fixture(name)), key=lambda error: list(error.path))
    return [error.message for error in errors]


def validate_kpi_fixture(name: str) -> list[str]:
    schema = load_schema()
    report_schema = {
        "$schema": schema["$schema"],
        "$ref": "#/$defs/KPIReport",
        "$defs": schema["$defs"],
    }
    validator = Draft202012Validator(report_schema, format_checker=FormatChecker())
    report = load_fixture(name)
    errors = sorted(validator.iter_errors(report), key=lambda error: list(error.path))
    messages = [error.message for error in errors]
    if messages:
        return messages
    for result in report.get("results", []):
        if result.get("unit") != "ratio":
            continue
        numerator = result["numerator"]
        denominator = result["denominator"]
        if numerator > denominator:
            messages.append("ratio numerator must not exceed denominator")
            continue
        expected = numerator / denominator
        if not math.isclose(result["value"], expected, rel_tol=1e-6, abs_tol=1e-6):
            messages.append("ratio value must equal numerator / denominator within 1e-6")
    return messages


def main() -> int:
    load_contract()
    valid = ("valid-batch.json", "out-of-order-batch.json", "duplicate-batch.json")
    invalid = (
        "forbidden-property-batch.json",
        "client-supplied-owner-batch.json",
        "free-form-property-batch.json",
        "recording-without-operation-id-batch.json",
    )
    for name in valid:
        errors = validate_fixture(name)
        if errors:
            raise SystemExit(f"{name} unexpectedly invalid: {errors}")
    for name in invalid:
        if not validate_fixture(name):
            raise SystemExit(f"{name} unexpectedly valid")
    if validate_kpi_fixture("valid-kpi-report.json"):
        raise SystemExit("valid-kpi-report.json unexpectedly invalid")
    if not validate_kpi_fixture("invalid-kpi-user-dimension.json"):
        raise SystemExit("invalid-kpi-user-dimension.json unexpectedly valid")
    if not validate_kpi_fixture("invalid-kpi-ratio.json"):
        raise SystemExit("invalid-kpi-ratio.json unexpectedly valid")
    if not validate_kpi_fixture("invalid-kpi-zero-denominator.json"):
        raise SystemExit("invalid-kpi-zero-denominator.json unexpectedly valid")
    if not validate_kpi_fixture("invalid-kpi-ratio-mismatch.json"):
        raise SystemExit("invalid-kpi-ratio-mismatch.json unexpectedly valid")
    if not validate_kpi_fixture("invalid-kpi-numerator-over-denominator.json"):
        raise SystemExit("invalid-kpi-numerator-over-denominator.json unexpectedly valid")
    print(
        "mobile telemetry contract valid: 3 valid event fixtures, 4 rejected event fixtures, "
        "1 valid KPI report, 5 rejected KPI reports, OpenAPI route/security/retention policy verified"
    )
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
