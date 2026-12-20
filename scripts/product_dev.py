#!/usr/bin/env python3
"""Provision and operate a disposable local GHif + VoxPipe product stack."""
from __future__ import annotations

import argparse
import base64
import hashlib
import json
import os
import re
import secrets
import stat
import subprocess
import sys
import tempfile
import time
import urllib.error
import urllib.request
import uuid
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]
ENV_FILE = ROOT / ".env.product.local"
COMPOSE_FILE = ROOT / "compose.product.yaml"
PUBLISHED_GHIF_IMAGES_COMPOSE_FILE = ROOT / "compose.product.published-ghif-images.yaml"
VOXPIPE_BUILD_SERVICES = (
    "voxpipe-postgres",
    "voxpipe-bootstrap",
    "voxpipe-api",
    "voxpipe-worker",
    "voxpipe-model-init",
    "voxpipe-workflow-worker",
)
API_BASE = "http://127.0.0.1:8080"
MINIO_IMAGE = "ghcr.io/coollabsio/minio@sha256:69b55a1c1c5dc285ce04db96689f5b2102317fc77a50680a1874ca6efd1c87f9"
MINIO_PULL_TIMEOUT_SECONDS = 120
LOCAL_HTTP = urllib.request.build_opener(urllib.request.ProxyHandler({}))
TEST_PHONE = "+12025550123"
CLIENT_DEVICE_ID = "ghif-local-development-device-v1"
DEVICE_NAME = "GHif Local Development"
DEVICE_PLATFORM = "android"
REQUIRED_ENV = {
    "GHIF_POSTGRES_PASSWORD", "GHIF_MINIO_ROOT_USER", "GHIF_MINIO_ROOT_PASSWORD",
    "GHIF_AUTH_OTP_PEPPER", "GHIF_AUTH_REFRESH_PEPPER",
    "GHIF_AUTH_ACCESS_TOKEN_PRIVATE_KEY", "GHIF_AUTH_ACCESS_TOKEN_KEY_ID",
    "GHIF_AUTH_ISSUER", "GHIF_AUTH_AUDIENCE", "GHIF_RUNTIME_MODE",
    "GHIF_AUTH_ENABLED", "GHIF_OTP_PROVIDER", "GHIF_LOCAL_OTP_FILE",
    "GHIF_MOBILE_TELEMETRY_ENABLED", "GHIF_TELEMETRY_OPERATOR_KEY",
    "GHIF_VOXPIPE_BASE_URL", "GHIF_VOXPIPE_LOCAL_BEARER_TOKEN",
    "GHIF_VOXPIPE_LOCAL_TENANT_ID", "VOXPIPE_TENANT_ID",
    "POSTGRES_PASSWORD", "APP_DB_PASSWORD", "TENANT_ID", "API_TOKEN_HASHES",
    "VOXPIPE_POSTGRES_PASSWORD", "VOXPIPE_APP_DB_PASSWORD",
    "VOXPIPE_API_TOKEN_HASHES", "VOXPIPE_ISOLATION_TENANT_ID",
    "VOXPIPE_ISOLATION_BEARER_TOKEN",
}


def _b64secret() -> str:
    return base64.b64encode(secrets.token_bytes(32)).decode("ascii")


def _b64urlsecret() -> str:
    return base64.urlsafe_b64encode(secrets.token_bytes(32)).decode("ascii").rstrip("=")


def generate_environment() -> dict[str, str]:
    service_token = secrets.token_urlsafe(48)
    tenant_id = str(uuid.uuid4())
    isolation_token = secrets.token_urlsafe(48)
    isolation_tenant_id = str(uuid.uuid4())
    voxpipe_postgres_password = secrets.token_urlsafe(32)
    voxpipe_app_db_password = secrets.token_urlsafe(32)
    token_digest = hashlib.sha256(service_token.encode("utf-8")).hexdigest()
    isolation_digest = hashlib.sha256(isolation_token.encode("utf-8")).hexdigest()
    primary_grant = f"{token_digest}:{tenant_id}:ingestion:read,ingestion:write,ingestion:erase,transcript:result:read"
    isolation_grant = f"{isolation_digest}:{isolation_tenant_id}:ingestion:read,transcript:result:read"
    api_token_hashes = f"{primary_grant};{isolation_grant}"
    return {
        "GHIF_POSTGRES_PASSWORD": secrets.token_urlsafe(32),
        "GHIF_MINIO_ROOT_USER": "ghif-local",
        "GHIF_MINIO_ROOT_PASSWORD": secrets.token_urlsafe(32),
        "GHIF_AUTH_OTP_PEPPER": _b64secret(),
        "GHIF_AUTH_REFRESH_PEPPER": _b64secret(),
        "GHIF_AUTH_ACCESS_TOKEN_PRIVATE_KEY": _b64secret(),
        "GHIF_AUTH_ACCESS_TOKEN_KEY_ID": "local-ephemeral-1",
        "GHIF_AUTH_ISSUER": "ghif-local",
        "GHIF_AUTH_AUDIENCE": "ghif-api",
        "GHIF_RUNTIME_MODE": "local",
        "GHIF_AUTH_ENABLED": "true",
        "GHIF_MOBILE_TELEMETRY_ENABLED": "true",
        "GHIF_TELEMETRY_OPERATOR_KEY": _b64urlsecret(),
        "GHIF_OTP_PROVIDER": "local",
        "GHIF_LOCAL_OTP_FILE": "/run/ghif-dev/otp.json",
        "GHIF_VOXPIPE_BASE_URL": "http://voxpipe-api:8080",
        "GHIF_VOXPIPE_LOCAL_BEARER_TOKEN": service_token,
        "GHIF_VOXPIPE_LOCAL_TENANT_ID": tenant_id,
        "VOXPIPE_TENANT_ID": tenant_id,
        "VOXPIPE_ISOLATION_TENANT_ID": isolation_tenant_id,
        "VOXPIPE_ISOLATION_BEARER_TOKEN": isolation_token,
        # Compose interpolates the upstream VoxPipe file before applying product overrides.
        # These aliases satisfy its required placeholders; the actual services still receive
        # the explicitly namespaced values below and retain independent credentials.
        "POSTGRES_PASSWORD": voxpipe_postgres_password,
        "APP_DB_PASSWORD": voxpipe_app_db_password,
        "TENANT_ID": tenant_id,
        "API_TOKEN_HASHES": api_token_hashes,
        "VOXPIPE_POSTGRES_PASSWORD": voxpipe_postgres_password,
        "VOXPIPE_APP_DB_PASSWORD": voxpipe_app_db_password,
        "VOXPIPE_API_TOKEN_HASHES": api_token_hashes,
    }


def validate_environment(values: dict[str, str]) -> None:
    try:
        tenant_id = str(uuid.UUID(values["VOXPIPE_TENANT_ID"]))
        isolation_tenant_id = str(uuid.UUID(values["VOXPIPE_ISOLATION_TENANT_ID"]))
        service_token = values["GHIF_VOXPIPE_LOCAL_BEARER_TOKEN"]
        isolation_token = values["VOXPIPE_ISOLATION_BEARER_TOKEN"]
        digest = hashlib.sha256(service_token.encode("utf-8")).hexdigest()
        isolation_digest = hashlib.sha256(isolation_token.encode("utf-8")).hexdigest()
        primary_grant = f"{digest}:{tenant_id}:ingestion:read,ingestion:write,ingestion:erase,transcript:result:read"
        isolation_grant = f"{isolation_digest}:{isolation_tenant_id}:ingestion:read,transcript:result:read"
        expected_grants = f"{primary_grant};{isolation_grant}"
        for key in (
            "GHIF_AUTH_OTP_PEPPER", "GHIF_AUTH_REFRESH_PEPPER",
            "GHIF_AUTH_ACCESS_TOKEN_PRIVATE_KEY",
        ):
            if len(base64.b64decode(values[key], validate=True)) != 32:
                raise ValueError
        telemetry_key = values["GHIF_TELEMETRY_OPERATOR_KEY"]
        telemetry_key += "=" * (-len(telemetry_key) % 4)
        if len(base64.urlsafe_b64decode(telemetry_key)) != 32:
            raise ValueError
    except (KeyError, ValueError, TypeError):
        raise RuntimeError("local product secrets or tenant mapping are invalid") from None
    if (
        values.get("GHIF_RUNTIME_MODE") != "local"
        or values.get("GHIF_OTP_PROVIDER") != "local"
        or values.get("GHIF_AUTH_ENABLED") != "true"
        or values.get("GHIF_MOBILE_TELEMETRY_ENABLED") != "true"
        or values.get("GHIF_LOCAL_OTP_FILE") != "/run/ghif-dev/otp.json"
        or values.get("GHIF_VOXPIPE_BASE_URL") != "http://voxpipe-api:8080"
        or values.get("GHIF_VOXPIPE_LOCAL_TENANT_ID") != tenant_id
        or values.get("POSTGRES_PASSWORD") != values.get("VOXPIPE_POSTGRES_PASSWORD")
        or values.get("APP_DB_PASSWORD") != values.get("VOXPIPE_APP_DB_PASSWORD")
        or values.get("TENANT_ID") != tenant_id
        or values.get("API_TOKEN_HASHES") != expected_grants
        or values.get("VOXPIPE_API_TOKEN_HASHES") != expected_grants
        or isolation_tenant_id == tenant_id
        or len(service_token) < 32
        or len(isolation_token) < 32
        or isolation_token == service_token
    ):
        raise RuntimeError("local product environment failed its local-only and least-privilege checks")


def write_environment_file(path: Path = ENV_FILE) -> dict[str, str]:
    if path.is_symlink():
        raise RuntimeError("local product environment must not be a symlink")
    if path.exists():
        if not path.is_file():
            raise RuntimeError("local product environment must be a regular file")
        mode = stat.S_IMODE(path.stat().st_mode)
        if mode & 0o077:
            raise RuntimeError("local product environment permissions are too broad; run chmod 600 .env.product.local")
        values = read_environment_file(path)
        missing = REQUIRED_ENV.difference(values)
        if missing:
            raise RuntimeError("local product environment is incomplete; run product_dev.py reset before recreating it")
        validate_environment(values)
        return values
    values = generate_environment()
    validate_environment(values)
    data = "".join(f"{key}={value}\n" for key, value in values.items())
    descriptor = os.open(path, os.O_WRONLY | os.O_CREAT | os.O_EXCL, 0o600)
    with os.fdopen(descriptor, "w", encoding="utf-8") as stream:
        stream.write(data)
        stream.flush()
        os.fsync(stream.fileno())
    return values


def read_environment_file(path: Path = ENV_FILE) -> dict[str, str]:
    values: dict[str, str] = {}
    for line in path.read_text(encoding="utf-8").splitlines():
        if not line or line.lstrip().startswith("#") or "=" not in line:
            continue
        key, value = line.split("=", 1)
        values[key] = value
    return values


def compose(
    *arguments: str,
    check: bool = True,
    capture_output: bool = False,
    env_file: Path = ENV_FILE,
    timeout_seconds: int | None = None,
):
    if not env_file.is_file():
        raise RuntimeError("local product environment is missing; run product_dev.py up first")
    compose_files = [COMPOSE_FILE]
    if os.environ.get("GHIF_PRODUCT_E2E") == "1":
        e2e_compose_file = ROOT / "compose.product.e2e.yaml"
        if not e2e_compose_file.is_file():
            raise RuntimeError("local E2E Compose override is missing")
        compose_files.append(e2e_compose_file)
    if pinned_ghif_images_enabled():
        if not PUBLISHED_GHIF_IMAGES_COMPOSE_FILE.is_file():
            raise RuntimeError("pinned GHif image Compose override is missing")
        compose_files.append(PUBLISHED_GHIF_IMAGES_COMPOSE_FILE)
    command = ["docker", "compose", "--env-file", str(env_file)]
    for compose_file in compose_files:
        command.extend(["-f", str(compose_file)])
    command.extend(arguments)
    return subprocess.run(
        command, cwd=ROOT, check=check, capture_output=capture_output,
        text=capture_output, timeout=timeout_seconds,
    )



def record_pre_otp_runtime_state() -> None:
    """Capture bounded, non-secret Docker/Compose health immediately before OTP."""
    try:
        info = subprocess.run(
            ["docker", "info", "--format", "server_version={{.ServerVersion}} storage_driver={{.Driver}}"],
            check=False, capture_output=True, text=True, timeout=10,
        )
    except subprocess.TimeoutExpired:
        print("Pre-OTP Docker daemon probe timed out.")
    except OSError as error:
        print(f"Pre-OTP Docker daemon probe unavailable ({type(error).__name__}).")
    else:
        if info.returncode == 0:
            print(f"Pre-OTP Docker daemon: {info.stdout.strip()}")
        else:
            print(f"Pre-OTP Docker daemon probe failed: exit_code={info.returncode}")

    try:
        state = compose(
            "ps", "--all", "--format", "json",
            check=False, capture_output=True, timeout_seconds=10,
        )
    except subprocess.TimeoutExpired:
        print("Pre-OTP Compose service snapshot timed out.")
    except OSError as error:
        print(f"Pre-OTP Compose service snapshot unavailable ({type(error).__name__}).")
    else:
        stdout = state.stdout if isinstance(state.stdout, str) else ""
        stderr = state.stderr if isinstance(state.stderr, str) else ""
        if not isinstance(state.returncode, int):
            print("Pre-OTP Compose service snapshot unavailable.")
            return
        output = redact_sensitive(stdout + stderr)
        if state.returncode == 0:
            print("Pre-OTP Compose service snapshot:")
            if output:
                print(output, end="" if output.endswith("\n") else "\n")
        else:
            print(f"Pre-OTP Compose service snapshot failed: exit_code={state.returncode}")


def pinned_ghif_images_enabled(environ: dict[str, str] | None = None) -> bool:
    """Return whether both GHif services use caller-supplied immutable OCI digests."""
    values = os.environ if environ is None else environ
    api_image = values.get("GHIF_API_IMAGE", "").strip()
    worker_image = values.get("GHIF_WORKER_IMAGE", "").strip()
    if not api_image and not worker_image:
        return False
    if not api_image or not worker_image:
        raise RuntimeError("GHIF_API_IMAGE and GHIF_WORKER_IMAGE must be supplied together")

    for key, image in (
        ("GHIF_API_IMAGE", api_image),
        ("GHIF_WORKER_IMAGE", worker_image),
    ):
        if any(character.isspace() for character in image) or "@sha256:" not in image:
            raise RuntimeError(f"{key} must be an immutable OCI sha256 digest reference")
        name, digest = image.rsplit("@sha256:", 1)
        if (
            not re.fullmatch(r"[A-Za-z0-9][A-Za-z0-9._:/-]*", name)
            or not re.fullmatch(r"[a-f0-9]{64}", digest)
            or ":" in name.rsplit("/", 1)[-1]
        ):
            raise RuntimeError(f"{key} must be an immutable OCI sha256 digest reference")
    return True


def redact_sensitive(value: str) -> str:
    value = re.sub(
        r'(?i)("(?:authorization|access[_-]?token|refresh[_-]?token|service[_-]?token|bearer[_-]?token|secret|password|pepper|private[_-]?key|otp|code)"\s*:\s*")([^"]+)(")',
        r"\1<redacted>\3",
        value,
    )
    value = re.sub(
        r"(?i)(authorization\s*[:=]\s*bearer\s+)[^\s,;\"']+",
        r"\1<redacted>",
        value,
    )
    return re.sub(
        r"(?i)(access[_-]?token|refresh[_-]?token|service[_-]?token|bearer[_-]?token|secret|password|pepper|private[_-]?key|otp|code)(\s*[:=]\s*)([^,\s;\"']+)",
        r"\1\2<redacted>",
        value,
    )


def ensure_minio_image(attempts: int = 3) -> None:
    transient_markers = (
        "timeout awaiting response headers",
        "i/o timeout",
        "connection reset",
        "unexpected eof",
        "tls handshake timeout",
        "temporary failure",
        "request canceled",
        "timed out",
    )
    last_output = ""
    for attempt in range(1, attempts + 1):
        try:
            result = subprocess.run(
                ["docker", "pull", MINIO_IMAGE],
                check=False,
                capture_output=True,
                text=True,
                timeout=MINIO_PULL_TIMEOUT_SECONDS,
            )
            if result.returncode == 0:
                return
            last_output = redact_sensitive((result.stdout or "") + (result.stderr or ""))
        except subprocess.TimeoutExpired as error:
            stdout = error.stdout or ""
            stderr = error.stderr or ""
            if isinstance(stdout, bytes):
                stdout = stdout.decode("utf-8", errors="replace")
            if isinstance(stderr, bytes):
                stderr = stderr.decode("utf-8", errors="replace")
            last_output = redact_sensitive(
                (stdout + stderr + f"\ndocker pull timed out after {MINIO_PULL_TIMEOUT_SECONDS} seconds")
            )
        if not any(marker in last_output.lower() for marker in transient_markers):
            raise RuntimeError("unable to pull the pinned local MinIO image: " + last_output[-2000:])
        if attempt < attempts:
            time.sleep(5 * attempt)
    raise RuntimeError(
        f"unable to pull the pinned local MinIO image after {attempts} bounded transient attempts: "
        + last_output[-2000:]
    )

def cleanup_stack(*arguments: str, remove_environment: bool = False) -> None:
    # Teardown must still work if the user deleted or damaged the local env file.
    # Compose project and volume names are fixed in compose.product.yaml, so a
    # throwaway complete interpolation file is sufficient for down/reset.
    with tempfile.TemporaryDirectory(prefix="ghif-product-cleanup-") as temporary:
        cleanup_env = Path(temporary) / ".env.product.cleanup"
        write_environment_file(cleanup_env)
        compose(*arguments, env_file=cleanup_env)
    if remove_environment and ENV_FILE.exists():
        ENV_FILE.unlink()


def request_json(path: str, payload: dict | None = None, bearer: str = "") -> dict:
    data = None if payload is None else json.dumps(payload).encode("utf-8")
    headers = {"Accept": "application/json"}
    if data is not None:
        headers["Content-Type"] = "application/json"
    if bearer:
        headers["Authorization"] = f"Bearer {bearer}"
    request = urllib.request.Request(API_BASE + path, data=data, headers=headers)
    try:
        with LOCAL_HTTP.open(request, timeout=15) as response:
            raw = response.read(64 * 1024 + 1)
    except urllib.error.HTTPError as error:
        raise RuntimeError(f"local GHif API returned HTTP {error.code} for {path}") from None
    except (urllib.error.URLError, TimeoutError):
        raise RuntimeError(f"local GHif API request failed for {path}; inspect docker compose logs ghif-api") from None
    if len(raw) > 64 * 1024:
        raise RuntimeError("local GHif API returned an oversized response")
    try:
        value = json.loads(raw)
    except (ValueError, UnicodeDecodeError):
        raise RuntimeError("local GHif API returned an invalid response") from None
    if not isinstance(value, dict):
        raise RuntimeError("local GHif API returned an unexpected response")
    return value


def wait_for_api(timeout_seconds: int = 180) -> None:
    deadline = time.monotonic() + timeout_seconds
    last_liveness = (0, "not checked")
    last_readiness = (0, "not checked")

    def probe(path: str) -> tuple[int, str]:
        try:
            request = urllib.request.Request(API_BASE + path, headers={"Accept": "application/json"})
            with LOCAL_HTTP.open(request, timeout=3) as response:
                return response.status, response.read(2048).decode("utf-8", errors="replace")
        except urllib.error.HTTPError as error:
            return error.code, error.read(2048).decode("utf-8", errors="replace")
        except (urllib.error.URLError, TimeoutError, OSError):
            return 0, "connection unavailable"

    while time.monotonic() < deadline:
        last_liveness = probe("/healthz")
        if last_liveness[0] == 200:
            last_readiness = probe("/readyz")
            if last_readiness[0] == 200:
                return
        time.sleep(2)

    services = (
        "ghif-api",
        "ghif-worker",
        "ghif-postgres",
        "ghif-minio",
        "ghif-minio-ready",
        "voxpipe-postgres",
        "voxpipe-bootstrap",
        "voxpipe-api",
        "voxpipe-worker",
        "voxpipe-workflow-worker",
    )
    def diagnostic_output(*arguments: str) -> str:
        timeout = 15
        try:
            result = compose(
                *arguments, check=False, capture_output=True,
                timeout_seconds=timeout,
            )
        except subprocess.TimeoutExpired as error:
            partial = error.output or error.stderr or ""
            if isinstance(partial, bytes):
                partial = partial.decode("utf-8", errors="replace")
            return redact_sensitive(
                f"command timed out after {timeout}s; partial output: {partial}"
            )
        except OSError as error:
            return f"command could not run ({type(error).__name__})"
        output = redact_sensitive((result.stdout or "") + (result.stderr or ""))
        if result.returncode:
            return f"exit_code={result.returncode}; {output}"
        return output or "<no output>"

    logs = diagnostic_output(
        "logs", "--no-color", "--timestamps", "--tail", "120", *services,
    )
    states = diagnostic_output("ps", "--all", "--format", "json")
    ports = diagnostic_output("port", "ghif-api", "8080").strip()
    raise TimeoutError(
        f"GHif API readiness timed out; liveness={last_liveness!r}, "
        f"readiness={last_readiness!r}. Published API port={ports or '<none>'}; "
        f"Compose service states={states[-6000:] or '<unavailable>'}. "
        f"Sanitized GHif/VoxPipe service logs:\n{logs[-12000:]}"
    )


def read_local_otp() -> str:
    result = compose("exec", "-T", "ghif-api", "/ghif", "local-otp-read", capture_output=True)
    code = result.stdout.strip()
    if re.fullmatch(r"[0-9]{6}", code) is None:
        raise RuntimeError("local OTP reader returned an invalid challenge code")
    return code


def jwt_subject(access_token: str) -> str:
    try:
        parts = access_token.split(".")
        if len(parts) != 3:
            raise ValueError
        payload = parts[1] + "=" * (-len(parts[1]) % 4)
        claims = json.loads(base64.urlsafe_b64decode(payload.encode("ascii")))
        subject = claims["sub"]
        uuid.UUID(subject)
        return subject
    except (ValueError, KeyError, TypeError, UnicodeDecodeError):
        raise RuntimeError("GHif issued a token without a valid local account subject") from None


def provision_test_identity(
    phone: str = TEST_PHONE,
    client_device_id: str = CLIENT_DEVICE_ID,
    display_name: str = DEVICE_NAME,
    platform: str = DEVICE_PLATFORM,
) -> tuple[str, str, str]:
    challenge = request_json(
        "/v1/auth/otp/challenges",
        {"phone": phone, "region": "US"},
    )
    challenge_id = challenge.get("challenge_id")
    if not isinstance(challenge_id, str) or not challenge_id:
        raise RuntimeError("GHif did not issue a local OTP challenge")
    code = read_local_otp()
    tokens = request_json(
        "/v1/auth/otp/verify",
        {
            "challenge_id": challenge_id,
            "code": code,
            "client_device_id": client_device_id,
            "display_name": display_name,
            "platform": platform,
        },
    )
    access_token = tokens.get("access_token")
    if not isinstance(access_token, str) or len(access_token) < 32:
        raise RuntimeError("GHif did not issue an access token for the local test identity")
    session = request_json("/v1/auth/session", bearer=access_token)
    device_id = session.get("device_id")
    if not isinstance(device_id, str) or not device_id:
        raise RuntimeError("GHif did not bind the local test session to a device")
    devices = request_json("/v1/devices", bearer=access_token).get("devices")
    if not isinstance(devices, list) or not any(
        isinstance(item, dict) and item.get("id") == device_id and
        item.get("client_device_id") == client_device_id and item.get("revoked_at") in (None, "")
        for item in devices
    ):
        raise RuntimeError("GHif did not persist the expected local test device")
    return jwt_subject(access_token), device_id, access_token


def up() -> int:
    use_published_images = pinned_ghif_images_enabled()
    values = write_environment_file()
    ensure_minio_image()
    if use_published_images:
        # Keep VoxPipe on its pinned sibling source while GHif API/worker use published digests.
        compose("build", *VOXPIPE_BUILD_SERVICES)
        compose("up", "--no-build", "--detach")
    else:
        compose("up", "--build", "--detach")
    wait_for_api()
    record_pre_otp_runtime_state()
    account_id, device_id, _access_token = provision_test_identity()
    if account_id == values["VOXPIPE_TENANT_ID"]:
        raise RuntimeError("GHif account and VoxPipe tenant identifiers must remain independent")
    print("Local GHif + VoxPipe product stack is ready.")
    print(f"GHif API: {API_BASE}")
    print("Test phone: reserved fictitious US fixture (value withheld)")
    print(f"GHif test account: {account_id}")
    print(f"GHif test device: {device_id}")
    print(f"VoxPipe tenant: {values['VOXPIPE_TENANT_ID']} (independent of the GHif account ID)")
    print("No OTP, access token, refresh token, or service credential was printed.")
    print("For native-app login, read the current one-time code with: docker compose --env-file .env.product.local -f compose.product.yaml exec -T ghif-api /ghif local-otp-read")
    print("Stop with: python3 scripts/product_dev.py down")
    print("Erase only this disposable product stack and its volumes with: python3 scripts/product_dev.py reset")
    print("Android Emulator API: http://10.0.2.2:8080")
    print("iOS Simulator API: http://127.0.0.1:8080")
    print("Android Ghif Local: (cd ../android-sim-call-recorder && ./gradlew :app:installGhifLocalDebug)")
    print("iOS Ghif Local: (cd ../ios-sim-call-recorder && SIMULATOR_NAME='iPhone 16' bash scripts/ios/run_ghif_local_simulator.sh)")
    print("Run the real local VoxPipe E2E with: python3 scripts/product_dev.py e2e")
    return 0


def logs() -> int:
    result = compose("logs", "--no-color", "--tail", "100", check=False, capture_output=True)
    output = redact_sensitive((result.stdout or "") + (result.stderr or ""))
    if output:
        print(output, end="" if output.endswith("\n") else "\n")
    return result.returncode


def identity() -> int:
    if not ENV_FILE.is_file():
        raise RuntimeError("local product environment is missing; run product_dev.py up first")
    wait_for_api()
    suffix = secrets.randbelow(96) + 1
    if suffix >= 23:
        suffix += 3
    phone = f"+120255501{suffix:02d}"
    client_device_id = str(uuid.uuid4())
    account_id, device_id, _access_token = provision_test_identity(
        phone=phone,
        client_device_id=client_device_id,
        display_name="Ghif Local Device",
        platform=DEVICE_PLATFORM,
    )
    print("Disposable local Ghif identity and device are ready.")
    print(f"GHif test phone: {phone} (reserved fictitious US test range)")
    print(f"GHif test account: {account_id}")
    print(f"GHif test device: {device_id}")
    print("The access token and OTP were not printed.")
    return 0


def capture_product_e2e_diagnostics() -> None:
    try:
        config = compose("config", "--format", "json", check=False, capture_output=True)
        try:
            services = json.loads(config.stdout or "{}").get("services", {})
            ports = services.get("voxpipe-api", {}).get("ports", [])
            print("LOCAL_PRODUCT_E2E_VOXPIPE_API_PORTS=" + json.dumps(ports, sort_keys=True))
        except (ValueError, AttributeError, TypeError):
            print("LOCAL_PRODUCT_E2E_COMPOSE_CONFIG=unavailable")
        ps = compose("ps", "-a", check=False, capture_output=True)
        output = redact_sensitive((ps.stdout or "") + (ps.stderr or ""))
        print("LOCAL_PRODUCT_COMPOSE_PS=" + output[-12000:])
        for service in (
            "ghif-worker",
            "voxpipe-api",
            "voxpipe-worker",
            "voxpipe-workflow-worker",
            "voxpipe-fault-proxy",
        ):
            try:
                result = compose(
                    "logs", "--no-color", "--tail=160", service,
                    check=False, capture_output=True,
                )
                output = redact_sensitive((result.stdout or "") + (result.stderr or ""))
                print(f"LOCAL_PRODUCT_SERVICE_LOGS[{service}]=" + output[-16000:])
            except Exception as error:
                print(f"LOCAL_PRODUCT_SERVICE_LOGS_ERROR[{service}]=" + redact_sensitive(str(error)))
    except Exception as error:
        print("LOCAL_PRODUCT_DIAGNOSTICS_ERROR=" + redact_sensitive(str(error)))


def e2e() -> int:
    if not ENV_FILE.is_file():
        raise RuntimeError("local product environment is missing; run product_dev.py up first")
    read_environment_file(ENV_FILE)
    os.environ["GHIF_PRODUCT_E2E"] = "1"
    result_code = 1
    try:
        compose("rm", "-sf", "voxpipe-fault-proxy", check=False, capture_output=True)
        compose("up", "--detach", "--wait", "--force-recreate", "voxpipe-api", "voxpipe-fault-proxy")
        wait_for_api()
        result = subprocess.run(
            [sys.executable, str(ROOT / "scripts" / "product_e2e.py")],
            cwd=ROOT,
            check=False,
            env=os.environ.copy(),
        )
        result_code = result.returncode
    finally:
        if result_code != 0:
            capture_product_e2e_diagnostics()
        proxy_removed = compose("rm", "-sf", "voxpipe-fault-proxy", check=False, capture_output=True)
        os.environ.pop("GHIF_PRODUCT_E2E", None)
        restored = compose("up", "--detach", check=False, capture_output=True)
        if restored.returncode != 0:
            output = redact_sensitive((restored.stdout or "") + (restored.stderr or ""))
            raise RuntimeError("unable to restore the default private VoxPipe Compose network: " + output[-2000:])
        if proxy_removed.returncode != 0:
            output = redact_sensitive((proxy_removed.stdout or "") + (proxy_removed.stderr or ""))
            raise RuntimeError("unable to remove the temporary VoxPipe fault proxy: " + output[-2000:])
        wait_for_api()
    return result_code


def mobile() -> int:
    print("Android Emulator API: http://10.0.2.2:8080")
    print("iOS Simulator API: http://127.0.0.1:8080")
    print("Android Ghif Local: (cd ../android-sim-call-recorder && ./gradlew :app:installGhifLocalDebug)")
    print("iOS Ghif Local: (cd ../ios-sim-call-recorder && SIMULATOR_NAME='iPhone 16' bash scripts/ios/run_ghif_local_simulator.sh)")
    print("Physical devices are not exposed by the default loopback-only stack; use a trusted HTTPS development proxy and runtime API configuration, never a hard-coded source URL.")
    return 0


def main() -> int:
    parser = argparse.ArgumentParser(description="Provision the local GHif + VoxPipe development product stack.")
    parser.add_argument("command", choices=("up", "down", "reset", "status", "logs", "identity", "e2e", "mobile"))
    command = parser.parse_args().command
    if command == "up":
        return up()
    if command == "status":
        if not ENV_FILE.exists():
            print("No local product environment exists.")
            return 0
        compose("ps")
        return 0
    if command == "down":
        cleanup_stack("down", "--remove-orphans")
        print("The disposable GHif + VoxPipe services were stopped; local data and ephemeral configuration were preserved.")
        return 0
    if command == "logs":
        return logs()
    if command == "identity":
        return identity()
    if command == "e2e":
        return e2e()
    if command == "mobile":
        return mobile()
    cleanup_stack("down", "--volumes", "--remove-orphans", remove_environment=True)
    print("The disposable GHif + VoxPipe containers, named volumes, and local secrets were removed.")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
