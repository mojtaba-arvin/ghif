from __future__ import annotations

import json
import re
import sys
from pathlib import Path
from typing import Any

import yaml
from jsonschema import Draft202012Validator, FormatChecker


REQUIRED_OPERATIONS = {
    "/v1/auth/otp/challenges": {"post": "requestOtpChallenge"},
    "/v1/auth/otp/verify": {"post": "verifyOtpChallenge"},
    "/v1/auth/refresh": {"post": "refreshSession"},
    "/v1/auth/session": {"get": "inspectCurrentSession"},
    "/v1/auth/logout": {"post": "logoutCurrentSession"},
    "/v1/devices": {"get": "listDevices", "post": "registerDevice"},
    "/v1/devices/{deviceID}": {"delete": "revokeDevice"},
    "/v1/push-tokens": {"get": "listPushTokenRegistrations", "post": "registerOrRotatePushToken"},
    "/v1/push-tokens/{provider}": {"delete": "revokePushToken"},
    "/v1/account": {"delete": "requestAccountDeletion"},
    "/v1/account/deletion": {"get": "getAccountDeletionStatus"},
    "/v1/recordings/uploads": {"post": "createRecordingUpload"},
    "/v1/recordings/uploads/{sessionID}/parts/{partNumber}": {"put": "uploadRecordingPart"},
    "/v1/recordings/uploads/{sessionID}": {
        "get": "getRecordingUpload",
        "delete": "cancelRecordingUpload",
    },
    "/v1/recordings/uploads/{sessionID}/finalize": {"post": "finalizeRecordingUpload"},
    "/v1/recordings": {"get": "listRecordings"},
    "/v1/recordings/{recordingID}": {
        "get": "getRecording",
        "delete": "deleteRecording",
    },
    "/v1/recording-validations/{recordingID}": {"get": "getRecordingValidation"},
    "/v1/recording-events/{recordingID}": {"get": "listRecordingEvents"},
    "/v1/recordings/{recordingID}/processing": {"get": "getRecordingProcessingStatus"},
    "/v1/recordings/{recordingID}/processing/result": {"get": "getRecordingProcessingResult"},
}
HTTP_METHODS = {"get", "post", "put", "patch", "delete", "options", "head"}


class ContractError(ValueError):
    pass


def _resolve_pointer(document: dict[str, Any], reference: str) -> Any:
    if not reference.startswith("#/"):
        raise ContractError(f"only local OpenAPI references are allowed: {reference}")
    value: Any = document
    for part in reference[2:].split("/"):
        part = part.replace("~1", "/").replace("~0", "~")
        if not isinstance(value, dict) or part not in value:
            raise ContractError(f"unresolved OpenAPI reference: {reference}")
        value = value[part]
    return value


def _dereference(value: Any, document: dict[str, Any], seen: frozenset[str] = frozenset()) -> Any:
    if isinstance(value, list):
        return [_dereference(item, document, seen) for item in value]
    if not isinstance(value, dict):
        return value
    if "$ref" in value:
        reference = value["$ref"]
        if reference in seen:
            raise ContractError(f"recursive schema reference is not supported in client fixtures: {reference}")
        target = _resolve_pointer(document, reference)
        merged = dict(target)
        merged.update({key: item for key, item in value.items() if key != "$ref"})
        return _dereference(merged, document, seen | {reference})
    return {key: _dereference(item, document, seen) for key, item in value.items()}


def _registered_routes(http_sources: list[str]) -> set[tuple[str, str]]:
    routes: set[tuple[str, str]] = set()
    for http_source in http_sources:
        if "func NewRemoteVaultProjectionHandler" in http_source:
            http_source = http_source.split("func NewRemoteVaultProjectionHandler", 1)[0]
        patterns = re.findall(r'(?:mux|v1Routes)\.Handle(?:Func)?\("([A-Z]+) ([^"]+)"', http_source)
        routes.update((method.lower(), path) for method, path in patterns)
    return routes


def _operation(spec: dict[str, Any], path: str, method: str) -> dict[str, Any]:
    try:
        value = spec["paths"][path][method]
    except KeyError as error:
        raise ContractError(f"fixture or required route has no OpenAPI operation: {method.upper()} {path}") from error
    if not isinstance(value, dict):
        raise ContractError(f"OpenAPI operation is not an object: {method.upper()} {path}")
    return value


def validate(root: Path) -> dict[str, int | str]:
    spec_path = root / "docs/contracts/MOBILE_CLIENT_API_V1.yaml"
    fixture_path = root / "tests/fixtures/mobile-client-api-v1.json"
    handler_paths = [
        root / "internal/identity/http.go",
        root / "internal/pushtokens/http.go",
        root / "internal/recordings/http.go",
        root / "internal/processing/http.go",
        root / "cmd/ghif/main.go",
    ]

    try:
        spec = yaml.safe_load(spec_path.read_text(encoding="utf-8"))
        fixtures_document = json.loads(fixture_path.read_text(encoding="utf-8"))
        handler_sources = [path.read_text(encoding="utf-8") for path in handler_paths]
    except (OSError, yaml.YAMLError, json.JSONDecodeError) as error:
        raise ContractError(f"cannot load contract inputs: {error}") from error

    if not isinstance(spec, dict) or spec.get("openapi") != "3.1.0":
        raise ContractError("mobile contract must be an OpenAPI 3.1.0 document")
    info = spec.get("info") or {}
    version = info.get("version", "")
    if not re.fullmatch(r"1\.0\.0(?:-draft\.\d+)?", version):
        raise ContractError(f"unsupported mobile contract version: {version!r}")

    servers = spec.get("servers")
    if not isinstance(servers, list) or not servers or not isinstance(servers[0], dict) or servers[0].get("url") != "/":
        raise ContractError("self-hosted mobile contract must use a relative '/' server URL")

    routes = _registered_routes(handler_sources)
    operation_ids: set[str] = set()
    operation_count = 0
    for path, methods in REQUIRED_OPERATIONS.items():
        for method, expected_id in methods.items():
            operation = _operation(spec, path, method)
            operation_id = operation.get("operationId")
            if operation_id != expected_id:
                raise ContractError(
                    f"{method.upper()} {path} operationId={operation_id!r}, expected {expected_id!r}"
                )
            if operation_id in operation_ids:
                raise ContractError(f"duplicate operationId: {operation_id}")
            operation_ids.add(operation_id)
            operation_count += 1
            if (method, path) not in routes:
                raise ContractError(f"OpenAPI route is not registered by NewHTTPHandler: {method.upper()} {path}")
            if not operation.get("responses"):
                raise ContractError(f"operation has no responses: {method.upper()} {path}")
            if "requestBody" in operation:
                request_content = operation["requestBody"]["content"]
                media_type = "application/json" if "application/json" in request_content else next(iter(request_content))
                request_schema = request_content[media_type]["schema"]
                resolved = _dereference(request_schema, spec)
                if resolved.get("type") == "object" and resolved.get("additionalProperties") is not False:
                    raise ContractError(f"request object must reject unknown fields: {method.upper()} {path}")

    rate_limited = _dereference(spec["components"]["responses"]["RateLimited"], spec)
    retry_after = rate_limited.get("headers", {}).get("Retry-After", {}).get("schema", {})
    if retry_after.get("type") != "integer":
        raise ContractError("RateLimited response must document the Retry-After integer header")

    fixtures = fixtures_document.get("fixtures")
    if fixtures_document.get("contract_version") != version or not isinstance(fixtures, list) or not fixtures:
        raise ContractError("fixture bundle must be non-empty and pinned to the exact OpenAPI version")

    names: set[str] = set()
    fixture_coverage: set[tuple[str, str, str, str]] = set()
    for fixture in fixtures:
        name = fixture.get("name")
        if not isinstance(name, str) or not name or name in names:
            raise ContractError(f"fixture name is missing or duplicated: {name!r}")
        names.add(name)
        path, method, direction = fixture.get("path"), fixture.get("method"), fixture.get("direction")
        if not isinstance(path, str) or not isinstance(method, str) or method not in HTTP_METHODS:
            raise ContractError(f"fixture {name} has invalid path or method")
        if direction not in {"request", "response"}:
            raise ContractError(f"fixture {name} has invalid direction")
        operation = _operation(spec, path, method)
        if direction == "request":
            request_body = operation.get("requestBody")
            if not request_body:
                raise ContractError(f"fixture {name} targets an operation without a request body")
            request_content = request_body["content"]
            media_type = "application/json" if "application/json" in request_content else next(iter(request_content))
            schema = request_content[media_type]["schema"]
            status = ""
        else:
            status = str(fixture.get("status", ""))
            response = operation.get("responses", {}).get(status)
            if response is None:
                raise ContractError(f"fixture {name} references undocumented response {status}")
            response = _dereference(response, spec)
            if "content" not in response:
                if fixture.get("body") is not None:
                    raise ContractError(f"fixture {name}: bodyless responses must not have a body")
                fixture_coverage.add((path, method, "response", status))
                continue
            schema = response.get("content", {}).get("application/json", {}).get("schema")
            if schema is None:
                raise ContractError(f"fixture {name} has no documented JSON response schema")

        resolved_schema = _dereference(schema, spec)
        Draft202012Validator(resolved_schema, format_checker=FormatChecker()).validate(fixture.get("body"))
        fixture_coverage.add((path, method, direction, status))

    for path, methods in REQUIRED_OPERATIONS.items():
        for method in methods:
            operation = _operation(spec, path, method)
            if "requestBody" in operation and not any(
                item[:3] == (path, method, "request") for item in fixture_coverage
            ):
                raise ContractError(f"missing request fixture for {method.upper()} {path}")
            success_statuses = [status for status in operation["responses"] if status.startswith("2")]
            if not any((path, method, "response", str(status)) in fixture_coverage for status in success_statuses):
                raise ContractError(f"missing success response fixture for {method.upper()} {path}")

    return {"version": version, "operations": operation_count, "fixtures": len(fixtures)}


def main() -> int:
    root = Path(__file__).resolve().parents[1]
    try:
        summary = validate(root)
    except Exception as error:
        print(f"mobile client contract validation failed: {error}", file=sys.stderr)
        return 1
    print(
        f"Mobile OpenAPI {summary['version']}: "
        f"{summary['operations']} routes and {summary['fixtures']} request/response fixtures validated."
    )
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
