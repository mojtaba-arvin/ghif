#!/usr/bin/env python3
"""Secret-safe, live VoxPipe service-credential preflight for Ghif issue #91.

The script never prints tokens, client secrets, token responses, or JWT claims.
JWT claim inspection is a configuration check only; VoxPipe verifies signatures.
"""
from __future__ import annotations

import base64
import json
import os
import sys
import time
import urllib.error
import urllib.parse
import urllib.request
import uuid


REQUIRED = {
    "GHIF_VOXPIPE_BASE_URL",
    "GHIF_VOXPIPE_OIDC_TOKEN_URL",
    "GHIF_VOXPIPE_OIDC_CLIENT_ID",
    "GHIF_VOXPIPE_OIDC_CLIENT_SECRET",
    "GHIF_VOXPIPE_OIDC_ISSUER",
    "GHIF_VOXPIPE_OIDC_AUDIENCE",
    "GHIF_VOXPIPE_OIDC_TENANT_ID",
    "GHIF_VOXPIPE_OIDC_SCOPE",
}
EXPECTED_SCOPE = "ingestion:read ingestion:write transcript:result:read"
PROBE_INGESTION_ID = "00000000-0000-4000-8000-000000000000"


class NoRedirect(urllib.request.HTTPRedirectHandler):
    def redirect_request(self, req, fp, code, msg, headers, newurl):
        raise urllib.error.HTTPError(req.full_url, code, "redirect refused", headers, fp)


def _https_url(value: str) -> bool:
    parsed = urllib.parse.urlsplit(value)
    return parsed.scheme == "https" and bool(parsed.hostname) and not parsed.username and not parsed.password and not parsed.fragment


def validate_config(env: dict[str, str]) -> list[str]:
    missing = sorted(name for name in REQUIRED if not env.get(name, "").strip())
    invalid = []
    for name in ("GHIF_VOXPIPE_BASE_URL", "GHIF_VOXPIPE_OIDC_TOKEN_URL"):
        if env.get(name) and not _https_url(env[name]):
            invalid.append(name)
    if env.get("GHIF_VOXPIPE_OIDC_TENANT_ID"):
        try:
            uuid.UUID(env["GHIF_VOXPIPE_OIDC_TENANT_ID"])
        except (ValueError, AttributeError):
            invalid.append("GHIF_VOXPIPE_OIDC_TENANT_ID")
    if env.get("GHIF_VOXPIPE_OIDC_SCOPE"):
        fields = env["GHIF_VOXPIPE_OIDC_SCOPE"].split()
        if len(fields) != 3 or set(fields) != set(EXPECTED_SCOPE.split()):
            invalid.append("GHIF_VOXPIPE_OIDC_SCOPE")
    return missing + [name for name in invalid if name not in missing]


def decode_claims(token: str) -> dict:
    parts = token.split(".")
    if len(parts) != 3 or len(parts[1]) > 44000:
        raise ValueError("invalid_jwt_shape")
    payload = parts[1]
    payload += "=" * (-len(payload) % 4)
    try:
        decoded = base64.urlsafe_b64decode(payload.encode("ascii"))
        claims = json.loads(decoded)
    except (ValueError, UnicodeError, json.JSONDecodeError):
        raise ValueError("invalid_jwt_claims") from None
    if not isinstance(claims, dict):
        raise ValueError("invalid_jwt_claims")
    return claims


def validate_claims(claims: dict, env: dict[str, str], now: float | None = None) -> None:
    now = time.time() if now is None else now
    required = ("iss", "aud", "tenant_id", "scope", "exp")
    if any(key not in claims for key in required):
        raise ValueError("missing_identity_claims")
    aud = claims["aud"]
    audience_ok = aud == env["GHIF_VOXPIPE_OIDC_AUDIENCE"] if isinstance(aud, str) else (
        isinstance(aud, list) and env["GHIF_VOXPIPE_OIDC_AUDIENCE"] in aud
    )
    if claims["iss"] != env["GHIF_VOXPIPE_OIDC_ISSUER"] or not audience_ok:
        raise ValueError("issuer_or_audience_mismatch")
    if str(claims["tenant_id"]).lower() != env["GHIF_VOXPIPE_OIDC_TENANT_ID"].lower():
        raise ValueError("tenant_mapping_mismatch")
    if not isinstance(claims["scope"], str) or set(claims["scope"].split()) != set(EXPECTED_SCOPE.split()) or len(claims["scope"].split()) != 3:
        raise ValueError("scope_mismatch")
    if not isinstance(claims["exp"], int) or claims["exp"] <= int(now) + 60:
        raise ValueError("token_expired_or_too_short")
    if "nbf" in claims and (not isinstance(claims["nbf"], int) or claims["nbf"] > int(now) + 30):
        raise ValueError("token_not_yet_valid")
    if "azp" in claims and claims["azp"] != env["GHIF_VOXPIPE_OIDC_CLIENT_ID"]:
        raise ValueError("authorized_party_mismatch")


def _opener():
    return urllib.request.build_opener(NoRedirect())


def acquire_token(env: dict[str, str]) -> str:
    form = urllib.parse.urlencode({
        "grant_type": "client_credentials",
        "client_id": env["GHIF_VOXPIPE_OIDC_CLIENT_ID"],
        "client_secret": env["GHIF_VOXPIPE_OIDC_CLIENT_SECRET"],
        "audience": env["GHIF_VOXPIPE_OIDC_AUDIENCE"],
        "scope": EXPECTED_SCOPE,
    }).encode("utf-8")
    request = urllib.request.Request(
        env["GHIF_VOXPIPE_OIDC_TOKEN_URL"],
        data=form,
        headers={"Accept": "application/json", "Content-Type": "application/x-www-form-urlencoded"},
        method="POST",
    )
    try:
        with _opener().open(request, timeout=10) as response:
            if response.status != 200:
                raise ValueError("token_endpoint_rejected_request")
            raw = response.read(65537)
    except (OSError, urllib.error.URLError, urllib.error.HTTPError):
        raise ValueError("token_endpoint_unavailable_or_rejected") from None
    if len(raw) > 65536:
        raise ValueError("token_response_too_large")
    try:
        result = json.loads(raw)
    except (ValueError, json.JSONDecodeError):
        raise ValueError("invalid_token_response") from None
    token = result.get("access_token") if isinstance(result, dict) else None
    if not isinstance(token, str) or not token or len(token) > 16384 or str(result.get("token_type", "")).lower() != "bearer":
        raise ValueError("invalid_token_response")
    if not isinstance(result.get("expires_in"), int) or result["expires_in"] < 60:
        raise ValueError("invalid_token_expiry")
    claims = decode_claims(token)
    validate_claims(claims, env)
    if claims["exp"] > time.time() + result["expires_in"] + 60:
        # A longer JWT expiry is acceptable; the client still bounds cache by expires_in.
        pass
    return token


def verify_voxpipe_accepts_token(base_url: str, token: str) -> None:
    url = base_url.rstrip("/") + "/v1/ingestions/" + PROBE_INGESTION_ID
    request = urllib.request.Request(url, headers={"Accept": "application/json", "Authorization": "Bearer " + token})
    try:
        with _opener().open(request, timeout=10) as response:
            status = response.status
    except urllib.error.HTTPError as error:
        status = error.code
    except (OSError, urllib.error.URLError):
        raise ValueError("voxpipe_api_unreachable") from None
    # 404 proves the API accepted authentication and ingestion:read, while
    # revealing no tenant data. 200 is also a valid authenticated response.
    if status not in (200, 404):
        if status in (401, 403):
            raise ValueError("voxpipe_rejected_service_identity_or_scope")
        raise ValueError("voxpipe_preflight_probe_failed")


def run(env: dict[str, str]) -> tuple[int, dict]:
    invalid = validate_config(env)
    if invalid:
        return 2, {"ready": False, "invalid_or_missing": invalid}
    try:
        token = acquire_token(env)
        verify_voxpipe_accepts_token(env["GHIF_VOXPIPE_BASE_URL"], token)
    except ValueError as error:
        return 1, {"ready": False, "failure": str(error)}
    return 0, {"ready": True, "checks": [
        "required_configuration_present",
        "oidc_issuer_audience_tenant_scope_expiry_claims_match",
        "voxpipe_signature_and_ingestion_read_authorization_accepted",
    ]}


if __name__ == "__main__":
    code, result = run(dict(os.environ))
    print(json.dumps(result, sort_keys=True))
    sys.exit(code)
