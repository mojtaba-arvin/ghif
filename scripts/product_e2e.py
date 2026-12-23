#!/usr/bin/env python3
"""Exercise the real local GHif -> VoxPipe -> GHif speech path."""
from __future__ import annotations

import base64
import hashlib
import json
from datetime import datetime, timedelta, timezone
import os
import secrets
import subprocess
import tempfile
import time
import urllib.error
import urllib.request
import uuid
from urllib.parse import urlencode
import wave
from pathlib import Path

try:
    from scripts import product_dev
except ModuleNotFoundError:
    import product_dev

SPOKEN_TEXT = (
    "Hello world. This is a local speech test. "
    "Please transcribe this audio. Hello world."
)
E2E_PHONE = "+12025550124"
ISOLATION_PHONE = "+12025550125"
E2E_DEVICE = "ghif-local-e2e-device-v1"
ISOLATION_DEVICE = "ghif-local-e2e-isolation-device-v1"
def api_request(
    method: str,
    path: str,
    token: str,
    *,
    body: bytes | None = None,
    headers: dict[str, str] | None = None,
    base_url: str | None = None,
) -> tuple[int, dict]:
    request_headers = {"Accept": "application/json", "Authorization": f"Bearer {token}"}
    if headers:
        request_headers.update(headers)
    request = urllib.request.Request(
        (base_url or product_dev.API_BASE) + path,
        data=body,
        headers=request_headers,
        method=method,
    )
    try:
        with urllib.request.urlopen(request, timeout=60) as response:
            status = response.status
            raw = response.read(64 * 1024 + 1)
    except urllib.error.HTTPError as error:
        status = error.code
        raw = error.read(64 * 1024 + 1)
    except urllib.error.URLError as error:
        reason = error.reason
        reason_text = f"{type(reason).__name__}: {reason}" if isinstance(reason, BaseException) else str(reason)
        raise RuntimeError(
            f"local API request to {request.host} failed ({reason_text}); inspect the local Compose services"
        ) from None
    except TimeoutError:
        raise RuntimeError(f"local API request to {request.host} timed out") from None
    if len(raw) > 64 * 1024:
        raise RuntimeError("local GHif API returned an oversized response")
    if not raw:
        return status, {}
    try:
        value = json.loads(raw)
    except (ValueError, UnicodeDecodeError):
        if status >= 400:
            return status, {"error": "non_json_error"}
        raise RuntimeError("local GHif API returned an invalid response") from None
    if not isinstance(value, dict):
        raise RuntimeError("local GHif API returned an unexpected response")
    return status, value


def create_speech_fixture(destination: Path) -> tuple[int, str]:
    fixture_id = uuid.uuid4().hex
    source_path = f"/tmp/ghif-product-e2e-{fixture_id}-source.wav"
    normalized_path = f"/tmp/ghif-product-e2e-{fixture_id}.wav"
    command = (
        f"espeak-ng -w {source_path} '{SPOKEN_TEXT}' "
        f"&& ffmpeg -hide_banner -loglevel error -y -i {source_path} "
        f"-ar 16000 -ac 1 -c:a pcm_s16le {normalized_path}"
    )
    try:
        product_dev.compose(
            "exec", "-T", "voxpipe-workflow-worker", "sh", "-ec", command
        )
        product_dev.compose(
            "cp", f"voxpipe-workflow-worker:{normalized_path}", str(destination)
        )
    finally:
        product_dev.compose(
            "exec", "-T", "voxpipe-workflow-worker", "rm", "-f",
            source_path, normalized_path, check=False,
        )
    with wave.open(str(destination), "rb") as audio:
        if audio.getnchannels() != 1 or audio.getframerate() != 16000 or audio.getsampwidth() != 2:
            raise RuntimeError("the local speech fixture is not normalized mono 16 kHz PCM WAV")
        duration_ms = round(audio.getnframes() * 1000 / audio.getframerate())
    digest = hashlib.sha256(destination.read_bytes()).hexdigest()
    if destination.stat().st_size < 4096 or duration_ms < 1000:
        raise RuntimeError("the generated local speech fixture is unexpectedly small or short")
    return duration_ms, digest


def upload_recording(audio_path: Path, duration_ms: int, digest: str, token: str) -> tuple[str, str]:
    content = audio_path.read_bytes()
    idempotency_key = secrets.token_urlsafe(24)
    payload = json.dumps({
        "content_type": "audio/wav",
        "expected_size": len(content),
        "expected_sha256": digest,
        "duration_ms": duration_ms,
    }).encode("utf-8")
    headers = {"Content-Type": "application/json", "Idempotency-Key": idempotency_key}
    status, session = api_request("POST", "/v1/recordings/uploads", token, body=payload, headers=headers)
    if status != 201:
        raise RuntimeError(f"GHif upload-session creation returned HTTP {status}")
    replay_status, replay = api_request("POST", "/v1/recordings/uploads", token, body=payload, headers=headers)
    if replay_status != 201 or replay.get("id") != session.get("id") or replay.get("recording_id") != session.get("recording_id"):
        raise RuntimeError("GHif upload-session idempotency did not return the same durable session")

    session_id = session.get("id")
    recording_id = session.get("recording_id")
    part_size = session.get("part_size")
    expected_parts = session.get("expected_parts")
    if not isinstance(session_id, str) or not isinstance(recording_id, str) or not isinstance(part_size, int) or part_size < 16:
        raise RuntimeError("GHif returned an invalid upload-session contract")
    actual_parts = (len(content) + part_size - 1) // part_size
    if expected_parts != actual_parts:
        raise RuntimeError("GHif upload-session part count does not match the source bytes")

    for index, offset in enumerate(range(0, len(content), part_size), start=1):
        part = content[offset:offset + part_size]
        part_digest = hashlib.sha256(part).hexdigest()
        part_headers = {
            "Content-Type": "application/octet-stream",
            "X-Part-SHA256": part_digest,
        }
        part_path = f"/v1/recordings/uploads/{session_id}/parts/{index}"
        part_status, receipt = api_request("PUT", part_path, token, body=part, headers=part_headers)
        if part_status != 200 or receipt.get("part_number") != index or receipt.get("sha256") != part_digest or receipt.get("size") != len(part):
            raise RuntimeError(f"GHif did not persist the expected receipt for upload part {index}")
        retry_status, retry_receipt = api_request("PUT", part_path, token, body=part, headers=part_headers)
        if retry_status != 200 or retry_receipt != receipt:
            raise RuntimeError(f"identical retry of upload part {index} was not idempotent")

    product_dev.compose("stop", "ghif-worker", "voxpipe-worker", "voxpipe-workflow-worker")
    finalize_path = f"/v1/recordings/uploads/{session_id}/finalize"
    finalize_status, recording = api_request("POST", finalize_path, token, body=b"")
    if finalize_status not in (200, 202) or recording.get("id") != recording_id:
        raise RuntimeError("GHif did not durably finalize the uploaded recording")
    replay_status, replayed_recording = api_request("POST", finalize_path, token, body=b"")
    if replay_status not in (200, 202) or replayed_recording.get("id") != recording_id:
        raise RuntimeError("repeated GHif finalization did not preserve the same recording")

    product_dev.compose("restart", "ghif-api")
    product_dev.wait_for_api()
    product_dev.compose("restart", "voxpipe-api")
    wait_for_voxpipe_api()
    product_dev.compose("start", "voxpipe-worker")
    product_dev.compose("start", "voxpipe-workflow-worker")
    wait_for_workflow_worker()
    product_dev.compose("start", "ghif-worker")
    return recording_id, idempotency_key


def wait_for_voxpipe_api(timeout_seconds: int = 180) -> None:
    deadline = time.monotonic() + timeout_seconds
    while time.monotonic() < deadline:
        result = product_dev.compose(
            "exec", "-T", "voxpipe-api", "/usr/local/bin/voxpipe-api", "healthcheck",
            check=False, capture_output=True,
        )
        if result.returncode == 0:
            return
        time.sleep(2)
    raise TimeoutError("VoxPipe Consumer API did not become healthy after restart")


def wait_for_workflow_worker(timeout_seconds: int = 600) -> None:
    probe = (
        "import os,sys,time; p='/tmp/voxpipe-workflow-worker.health'; "
        "sys.exit(0 if os.path.isfile(p) and time.time()-os.path.getmtime(p)<15 else 1)"
    )
    deadline = time.monotonic() + timeout_seconds
    while time.monotonic() < deadline:
        result = product_dev.compose(
            "exec", "-T", "voxpipe-workflow-worker", "python", "-c", probe,
            check=False, capture_output=True,
        )
        if result.returncode == 0:
            return
        time.sleep(2)
    raise TimeoutError("VoxPipe local speech worker did not become healthy after restart")


def wait_for_transcript(recording_id: str, token: str) -> dict:
    deadline = time.monotonic() + 900
    result_path = f"/v1/recordings/{recording_id}/processing/result"
    status_path = f"/v1/recordings/{recording_id}/processing"
    last_status: dict = {}
    last_result: dict = {}
    while time.monotonic() < deadline:
        status_code, status = api_request("GET", status_path, token)
        last_status = status
        if status_code != 200:
            raise RuntimeError(f"Ghif processing status returned HTTP {status_code}")
        result_code, result = api_request("GET", result_path, token)
        last_result = result
        if result_code not in (200, 202):
            raise RuntimeError(f"Ghif processing result returned HTTP {result_code}")
        state = result.get("state")
        if state == "completed":
            transcript = result.get("result")
            text = transcript.get("text") if isinstance(transcript, dict) else None
            if not isinstance(text, str) or not text.strip():
                raise RuntimeError("VoxPipe completed without a non-empty transcript projected by Ghif")
            normalized = " ".join(text.lower().split())
            required = ("hello", "world", "local", "speech", "test")
            if not all(word in normalized for word in required):
                raise RuntimeError(
                    "the real local speech transcript did not contain the expected spoken words; "
                    f"actual transcript={normalized[:240]!r}"
                )
            result_digest = result.get("sha256")
            if (
                not isinstance(result_digest, str)
                or len(result_digest) != 64
                or any(character not in "0123456789abcdef" for character in result_digest)
            ):
                raise RuntimeError("Ghif public result integrity checksum is missing or invalid")
            if status.get("state") != "completed":
                raise RuntimeError("Ghif status and result projections disagree")
            return result
        if state in ("failed", "cancelled"):
            print("GHIF_PROCESSING_FAILURE_DIAGNOSTICS=" + json.dumps({"status": status, "result": result}, sort_keys=True, default=str))
            raise RuntimeError(f"local VoxPipe processing ended in state {state}")
        time.sleep(2)
    diagnostics = {
        "recording_id": recording_id,
        "status": last_status,
        "result": last_result,
    }
    print(
        "GHIF_PROCESSING_TIMEOUT_STATE="
        + product_dev.redact_sensitive(json.dumps(diagnostics, sort_keys=True, default=str))
    )
    raise TimeoutError("the real local VoxPipe transcript did not complete within 15 minutes")


def wait_for_recording_deleted(recording_id: str, token: str, timeout_seconds: int = 300) -> dict:
    deadline = time.monotonic() + timeout_seconds
    path = f"/v1/recordings/{recording_id}"
    while time.monotonic() < deadline:
        status_code, recording = api_request("GET", path, token)
        if status_code != 200:
            raise RuntimeError(f"GHif recording status returned HTTP {status_code} during deletion")
        state = recording.get("status")
        if state == "deleted":
            if not recording.get("deleted_at"):
                raise RuntimeError("GHif marked the recording deleted without a completion timestamp")
            return recording
        if state != "deletion_pending":
            raise RuntimeError(f"GHif recording entered unexpected deletion state {state!r}")
        time.sleep(2)
    status_code, recording = api_request("GET", path, token)
    recording_uuid = str(uuid.UUID(recording_id))
    query = (
        "SELECT json_build_object("
        "'recording_state',r.status,"
        "'deleted_at_present',r.deleted_at IS NOT NULL,"
        "'cleanup_jobs',(SELECT COALESCE(json_agg(json_build_object('state',state,'attempts',attempts,'error',last_error_code)),'[]'::json) FROM recording_cleanup_jobs WHERE recording_id=r.id),"
        "'upload_parts',(SELECT COALESCE(json_agg(json_build_object('state',p.status)),'[]'::json) FROM upload_parts p JOIN upload_sessions u ON u.id=p.session_id WHERE u.recording_id=r.id),"
        "'provider_erasure_jobs',(SELECT COALESCE(json_agg(json_build_object('state',e.state,'local_state',e.provider_local_state,'attempts',e.attempts,'error',e.last_error_code,'has_erasure_id',e.provider_erasure_id IS NOT NULL)),'[]'::json) FROM recording_provider_erasure_jobs e WHERE e.recording_id=r.id),"
        "'processing_jobs',(SELECT COALESCE(json_agg(json_build_object('state',j.state,'attempts',j.attempts,'has_session',j.provider_session_id IS NOT NULL)),'[]'::json) FROM processing_jobs j WHERE j.recording_id=r.id)"
        ")::text FROM recordings r WHERE r.id='"
        + recording_uuid + "'"
    )
    database_state = product_dev.compose(
        "exec", "-T", "ghif-postgres", "psql", "-X", "-q", "-v", "ON_ERROR_STOP=1",
        "-U", "ghif", "-d", "ghif", "-Atc", query, capture_output=True,
    ).stdout.strip()
    diagnostics = {
        "http_status": status_code,
        "recording_state": recording.get("status"),
        "deleted_at_present": bool(recording.get("deleted_at")),
        "database": json.loads(database_state) if database_state else None,
    }
    print("GHIF_DELETION_DIAGNOSTICS=" + product_dev.redact_sensitive(json.dumps(diagnostics, sort_keys=True)))
    raise TimeoutError("GHif did not verify both local media cleanup and VoxPipe local erasure within five minutes")



def get_provider_job_identity(recording_id: str) -> tuple[str, str, int, int]:
    recording_uuid = str(uuid.UUID(recording_id))
    query = (
        "SELECT json_build_array(provider_session_id::text,idempotency_key,attempts,max_attempts)::text "
        "FROM processing_jobs "
        f"WHERE recording_id='{recording_uuid}' AND provider='voxpipe' "
        "AND provider_session_id IS NOT NULL ORDER BY created_at DESC LIMIT 1"
    )
    result = product_dev.compose(
        "exec", "-T", "ghif-postgres", "psql", "-U", "ghif", "-d", "ghif", "-Atc", query,
        capture_output=True,
    ).stdout.strip()
    try:
        session_id, idempotency_key, attempts, max_attempts = json.loads(result)
        session_id = str(uuid.UUID(session_id))
        idempotency_key = str(idempotency_key)
        attempts = int(attempts)
        max_attempts = int(max_attempts)
    except (ValueError, TypeError, json.JSONDecodeError):
        raise RuntimeError("GHif did not persist a valid VoxPipe session and retry identity") from None
    if (
        not idempotency_key
        or len(idempotency_key) > 256
        or any(not (character.isalnum() or character in "._:-") for character in idempotency_key)
    ):
        raise RuntimeError("GHif persisted an unsafe VoxPipe idempotency key")
    return session_id, idempotency_key, attempts, max_attempts

def verify_voxpipe_tenant_isolation(
    session_id: str,
    primary_tenant_id: str,
    primary_token: str,
    isolation_tenant_id: str,
    isolation_token: str,
) -> None:
    primary_tenant = str(uuid.UUID(primary_tenant_id))
    isolation_tenant = str(uuid.UUID(isolation_tenant_id))
    if primary_tenant == isolation_tenant or primary_token == isolation_token:
        raise RuntimeError("the VoxPipe tenant isolation fixture reused a tenant or credential")
    session_uuid = str(uuid.UUID(session_id))
    probe = "\n".join((
        "import json, os, urllib.error, urllib.request",
        "base = 'http://voxpipe-api:8080/v1/ingestions/' + os.environ['SESSION_ID'] + '/result'",
        "def probe(token):",
        "    request = urllib.request.Request(base, headers={'Accept': 'application/json', 'Authorization': 'Bearer ' + token})",
        "    try:",
        "        with urllib.request.urlopen(request, timeout=20) as response:",
        "            return response.status",
        "    except urllib.error.HTTPError as error:",
        "        return error.code",
        "print(json.dumps({'primary': probe(os.environ['PRIMARY_TOKEN']), 'other': probe(os.environ['ISOLATION_TOKEN'])}))",
    ))
    result = product_dev.compose(
        "exec", "-T",
        "-e", f"SESSION_ID={session_uuid}",
        "-e", f"PRIMARY_TOKEN={primary_token}",
        "-e", f"ISOLATION_TOKEN={isolation_token}",
        "voxpipe-fault-proxy", "python3", "-c", probe,
        capture_output=True,
    )
    try:
        evidence = json.loads(result.stdout.strip())
        own_status = int(evidence["primary"])
        other_status = int(evidence["other"])
    except (ValueError, TypeError, KeyError, json.JSONDecodeError):
        raise RuntimeError("VoxPipe tenant isolation probe returned invalid sanitized evidence") from None
    if own_status != 200:
        raise RuntimeError(f"the primary VoxPipe tenant could not read its own session result: HTTP {own_status}")
    if other_status != 404:
        raise RuntimeError(
            "a different VoxPipe tenant could access the primary tenant's ingestion result "
            f"(HTTP {other_status})"
        )

def voxpipe_tenant_query(tenant_id: str, query: str) -> str:
    tenant_uuid = str(uuid.UUID(tenant_id))
    statement = (
        "BEGIN; "
        f"SELECT set_config('voxpipe.tenant_id', '{tenant_uuid}', true); "
        f"{query.rstrip(';')}; "
        "COMMIT;"
    )
    result = product_dev.compose(
        "exec", "-T", "voxpipe-postgres", "psql", "-X", "-q", "-v", "ON_ERROR_STOP=1",
        "-U", "voxpipe_app", "-d", "voxpipe_dev", "-Atc", statement,
        capture_output=True,
    )
    rows = [
        line.strip()
        for line in result.stdout.splitlines()
        if line.strip() and line.strip() not in {"BEGIN", "COMMIT"}
    ]
    if not rows:
        raise RuntimeError("VoxPipe tenant-scoped verification query returned no result")
    return rows[-1]


def verify_local_provider_erasure(
    recording_id: str,
    tenant_id: str,
    primary_token: str,
    isolation_token: str,
) -> None:
    recording_uuid = str(uuid.UUID(recording_id))
    tenant_uuid = str(uuid.UUID(tenant_id))
    ghif_sql = (
        "SELECT count(*)::text || '|' || "
        "count(*) FILTER (WHERE e.state='completed' AND e.provider_local_state='completed' "
        "AND e.provider_erasure_id IS NOT NULL)::text || '|' || "
        "COALESCE(max(e.provider_session_id::text),'') || '|' || "
        "COALESCE(max(e.provider_erasure_id::text),'') "
        "FROM recording_provider_erasure_jobs e "
        "JOIN processing_jobs j ON j.id=e.processing_job_id "
        f"WHERE j.recording_id='{recording_uuid}'"
    )
    ghif_erasure = product_dev.compose(
        "exec", "-T", "ghif-postgres", "psql", "-U", "ghif", "-d", "ghif", "-Atc", ghif_sql,
        capture_output=True,
    ).stdout.strip().split("|")
    if len(ghif_erasure) != 4 or ghif_erasure[0:2] != ["1", "1"]:
        raise RuntimeError(f"GHif did not persist a completed local provider erasure receipt: {ghif_erasure!r}")
    session_id, erasure_id = ghif_erasure[2], ghif_erasure[3]
    session_uuid = str(uuid.UUID(session_id))
    erasure_uuid = str(uuid.UUID(erasure_id))
    probe = "\n".join((
        "import json, os, urllib.error, urllib.request",
        "base = 'http://voxpipe-api:8080/v1/erasures/' + os.environ['ERASURE_ID']",
        "def probe(token):",
        "    request = urllib.request.Request(base, headers={'Accept': 'application/json', 'Authorization': 'Bearer ' + token})",
        "    try:",
        "        with urllib.request.urlopen(request, timeout=20) as response:",
        "            raw = response.read(65537)",
        "            return response.status, json.loads(raw) if raw and len(raw) <= 65536 else {}",
        "    except urllib.error.HTTPError as error:",
        "        raw = error.read(65537)",
        "        return error.code, json.loads(raw) if raw and len(raw) <= 65536 else {}",
        "print(json.dumps({'primary': probe(os.environ['PRIMARY_TOKEN']), 'other': probe(os.environ['ISOLATION_TOKEN'])}))",
    ))
    probe_result = product_dev.compose(
        "exec", "-T",
        "-e", f"ERASURE_ID={erasure_uuid}",
        "-e", f"PRIMARY_TOKEN={primary_token}",
        "-e", f"ISOLATION_TOKEN={isolation_token}",
        "voxpipe-fault-proxy", "python3", "-c", probe,
        check=False, capture_output=True,
    )
    if probe_result.returncode != 0:
        output = product_dev.redact_sensitive((probe_result.stdout or "") + (probe_result.stderr or ""))
        raise RuntimeError("in-network VoxPipe erasure probe failed: " + output[-2000:])
    try:
        erasure_evidence = json.loads(probe_result.stdout.strip())
        own_erasure_status = int(erasure_evidence["primary"][0])
        own_erasure = erasure_evidence["primary"][1]
        other_erasure_status = int(erasure_evidence["other"][0])
    except (ValueError, TypeError, KeyError, json.JSONDecodeError):
        raise RuntimeError("in-network VoxPipe erasure probe returned invalid sanitized evidence") from None
    if own_erasure_status != 200 or own_erasure.get("local_state") != "completed":
        raise RuntimeError(f"the primary VoxPipe tenant could not read its completed erasure: HTTP {own_erasure_status}")
    if other_erasure_status != 404:
        raise RuntimeError(
            "a different VoxPipe tenant could access the primary tenant's erasure receipt "
            f"(HTTP {other_erasure_status})"
        )
    voxpipe_sql = (
        "SELECT count(*)::text || '|' || "
        "count(*) FILTER (WHERE state='completed')::text || '|' || "
        "count(*) FILTER (WHERE asset_id IS NOT NULL AND NOT EXISTS ("
        "SELECT 1 FROM audio_assets a WHERE a.tenant_id=ingestion_erasures.tenant_id "
        "AND a.asset_id=ingestion_erasures.asset_id))::text || '|' || "
        "count(*) FILTER (WHERE asset_id IS NOT NULL AND NOT EXISTS ("
        "SELECT 1 FROM workflow_runs w WHERE w.tenant_id=ingestion_erasures.tenant_id "
        "AND w.asset_id=ingestion_erasures.asset_id))::text "
        "FROM ingestion_erasures "
        f"WHERE erasure_id='{erasure_uuid}' AND tenant_id='{tenant_uuid}' AND session_id='{session_uuid}'"
    )
    voxpipe_erasure = voxpipe_tenant_query(tenant_uuid, voxpipe_sql)
    if voxpipe_erasure != "1|1|1|1":
        raise RuntimeError(
            "VoxPipe did not verify completed tenant-scoped local erasure and removal of active asset/workflow rows: "
            f"{voxpipe_erasure!r}"
        )


def verify_single_durable_workflow(
    recording_id: str,
    tenant_id: str,
    expected_audio_digest: str,
    session_id: str,
    idempotency_key: str,
) -> None:
    recording_uuid = str(uuid.UUID(recording_id))
    tenant_uuid = str(uuid.UUID(tenant_id))
    session_uuid = str(uuid.UUID(session_id))
    ghif_sql = (
        "SELECT count(*),COALESCE(max(attempts),0),COALESCE(max(max_attempts),0),"
        "count(*) FILTER (WHERE state='succeeded' AND provider_session_id IS NOT NULL) "
        "FROM processing_jobs "
        f"WHERE recording_id='{recording_uuid}' AND provider='voxpipe' "
        f"AND idempotency_key='{idempotency_key}'"
    )
    outbox_sql = (
        "SELECT count(*), count(*) FILTER (WHERE o.state='completed') "
        "FROM processing_outbox o JOIN processing_jobs j ON j.id=o.job_id "
        f"WHERE j.recording_id='{recording_uuid}'"
    )
    audio_hash_sql = (
        "SELECT count(*), count(*) FILTER (WHERE audio_sha256='"
        f"{expected_audio_digest}') FROM processing_results WHERE recording_id='{recording_uuid}'"
    )
    voxpipe_session_sql = (
        "SELECT count(*) FROM ingestion_sessions "
        f"WHERE tenant_id='{tenant_uuid}' AND idempotency_key='{idempotency_key}'"
    )
    voxpipe_sql = (
        "SELECT count(*), count(*) FILTER (WHERE w.state='completed') "
        "FROM workflow_runs w JOIN ingestion_sessions s ON s.tenant_id=w.tenant_id "
        "AND s.payload->>'asset_id'=w.asset_id::text "
        f"WHERE w.tenant_id='{tenant_uuid}' AND s.session_id='{session_uuid}'"
    )
    ghif_jobs = product_dev.compose(
        "exec", "-T", "ghif-postgres", "psql", "-U", "ghif", "-d", "ghif", "-Atc", ghif_sql,
        capture_output=True,
    ).stdout.strip()
    ghif_outbox = product_dev.compose(
        "exec", "-T", "ghif-postgres", "psql", "-U", "ghif", "-d", "ghif", "-Atc", outbox_sql,
        capture_output=True,
    ).stdout.strip()
    ghif_audio_hash = product_dev.compose(
        "exec", "-T", "ghif-postgres", "psql", "-U", "ghif", "-d", "ghif", "-Atc", audio_hash_sql,
        capture_output=True,
    ).stdout.strip()
    voxpipe_sessions = voxpipe_tenant_query(tenant_uuid, voxpipe_session_sql)
    voxpipe_workflows = voxpipe_tenant_query(tenant_uuid, voxpipe_sql)
    try:
        job_count, attempts, max_attempts, succeeded_jobs = (int(value) for value in ghif_jobs.split("|"))
    except (ValueError, TypeError):
        raise RuntimeError(f"GHif processing retry evidence was malformed: {ghif_jobs}") from None
    if (
        job_count != 1
        or succeeded_jobs != 1
        or attempts < 2
        or max_attempts < attempts
        or ghif_outbox != "1|1"
        or ghif_audio_hash != "1|1"
        or voxpipe_sessions != "1"
        or voxpipe_workflows != "1|1"
    ):
        raise RuntimeError(
            "durable dispatch, bounded retry, or source integrity was not verified: "
            f"ghif_jobs={ghif_jobs!r}, ghif_outbox={ghif_outbox!r}, "
            f"ghif_audio_hash={ghif_audio_hash!r}, voxpipe_sessions={voxpipe_sessions!r}, "
            f"voxpipe_workflows={voxpipe_workflows!r}"
        )


def verify_ambiguous_dispatch(attempts: int, max_attempts: int) -> dict:
    command = (
        "import json,urllib.request; "
        "print(json.dumps(json.load(urllib.request.urlopen("
        "'http://127.0.0.1:8080/__test__/status', timeout=5))))"
    )
    raw = product_dev.compose(
        "exec", "-T", "voxpipe-fault-proxy", "python3", "-c", command,
        capture_output=True,
    ).stdout.strip()
    try:
        status = json.loads(raw)
    except json.JSONDecodeError:
        raise RuntimeError("VoxPipe fault proxy did not return valid E2E evidence") from None
    if (
        status.get("create_response_dropped") is not True
        or status.get("retryable_503_responses") != 1
        or status.get("create_requests", 0) < 3
        or status.get("upstream_create_requests", 0) < 2
        or status.get("idempotency_key_stable") is not True
        or attempts < 2
        or attempts > max_attempts
    ):
        raise RuntimeError(
            "real VoxPipe ambiguous-create/retry evidence is incomplete: "
            + json.dumps({**status, "processing_attempts": attempts, "max_attempts": max_attempts}, sort_keys=True)
        )
    return status


def git_revision(path: Path) -> str:
    try:
        result = subprocess.run(
            ["git", "-C", str(path), "rev-parse", "HEAD"],
            check=True,
            capture_output=True,
            text=True,
            timeout=10,
        )
    except (OSError, subprocess.SubprocessError):
        raise RuntimeError("unable to determine checked-out VoxPipe source revision") from None
    revision = result.stdout.strip()
    if len(revision) != 40 or any(character not in "0123456789abcdef" for character in revision):
        raise RuntimeError("checked-out VoxPipe source revision is not a full commit SHA")
    return revision


def write_sanitized_evidence(
    transcript_characters: int,
    *,
    output_dir: Path | None = None,
    voxpipe_checkout: Path | None = None,
) -> Path:
    ghif_commit = ""
    event_path = os.environ.get("GITHUB_EVENT_PATH")
    if event_path and Path(event_path).is_file():
        try:
            event = json.loads(Path(event_path).read_text(encoding="utf-8"))
            ghif_commit = (
                event.get("pull_request", {}).get("head", {}).get("sha")
                or event.get("after")
                or ""
            )
        except (OSError, json.JSONDecodeError):
            ghif_commit = ""
    if not ghif_commit:
        ghif_commit = os.environ.get("GITHUB_SHA", "")
    if not ghif_commit:
        try:
            ghif_commit = subprocess.run(
                ["git", "rev-parse", "HEAD"], check=True, capture_output=True, text=True, timeout=10
            ).stdout.strip()
        except (OSError, subprocess.SubprocessError):
            ghif_commit = ""
    if len(ghif_commit) != 40 or any(character not in "0123456789abcdef" for character in ghif_commit):
        raise RuntimeError("unable to determine exact GHif source revision")

    expected_voxpipe_commit = os.environ.get("VOXPIPE_SOURCE_SHA", "").strip()
    checkout = voxpipe_checkout or Path(
        os.environ.get("VOXPIPE_CHECKOUT_PATH", str(product_dev.ROOT.parent / "voxpipe"))
    )
    voxpipe_commit = git_revision(checkout)
    if expected_voxpipe_commit and voxpipe_commit != expected_voxpipe_commit:
        raise RuntimeError("checked-out VoxPipe source does not match VOXPIPE_SOURCE_SHA")

    runtime_source_sha = os.environ.get("GHIF_RUNTIME_SOURCE_SHA", "").strip() or ghif_commit
    if len(runtime_source_sha) != 40 or any(character not in "0123456789abcdef" for character in runtime_source_sha):
        raise RuntimeError("GHIF_RUNTIME_SOURCE_SHA is not a full commit SHA")
    api_image = os.environ.get("GHIF_API_IMAGE", "").strip() or None
    worker_image = os.environ.get("GHIF_WORKER_IMAGE", "").strip() or None
    if bool(api_image) != bool(worker_image):
        raise RuntimeError("GHIF_API_IMAGE and GHIF_WORKER_IMAGE must be supplied together")

    evidence = {
        "schema_version": 1,
        "result": "passed",
        "integration": "real-local-ghif-voxpipe",
        "ghif_commit": ghif_commit,
        "ghif_runtime_source_sha": runtime_source_sha,
        "ghif_api_image": api_image,
        "ghif_worker_image": worker_image,
        "voxpipe_commit": voxpipe_commit,
        "voxpipe_expected_source_sha": expected_voxpipe_commit or None,
        "workflow_run_id": os.environ.get("GITHUB_RUN_ID"),
        "fixture": "synthetic-wav",
        "speech_runtime": "local-faster-whisper",
        "transcript_characters": transcript_characters,
        "verified": [
            "ghif-authenticated-upload-and-source-checksum",
            "voxpipe-versioned-consumer-api-dispatch",
            "durable-idempotent-create-and-ambiguous-response-recovery",
            "real-local-transcription-and-ghif-result-projection",
            "voxpipe-cross-tenant-result-isolation",
            "ghif-cross-account-read-and-delete-denial",
            "duplicate-recording-deletion-idempotency",
            "ghif-worker-restart-and-erasure-reconciliation",
            "local-source-and-derived-data-erasure",
            "ghif-result-invalidation",
            "mobile-telemetry-ingest-idempotency-and-kpi-operator-route",
        ],
        "not_claimed": [
            "external-provider-deletion",
            "historical-backup-expiry",
            "production-provider-delivery",
        ],
        "sensitive_material_included": False,
    }
    destination = (output_dir or Path(".artifacts")) / "local-product-e2e-evidence.json"
    destination.parent.mkdir(mode=0o700, parents=True, exist_ok=True)
    destination.write_text(json.dumps(evidence, indent=2, sort_keys=True) + "\n", encoding="utf-8")
    destination.chmod(0o600)
    return destination


def verify_mobile_telemetry_deployment(access_token: str) -> None:
    values = product_dev.read_environment_file()
    operator_key = values["GHIF_TELEMETRY_OPERATOR_KEY"]
    operator_key += "=" * (-len(operator_key) % 4)
    decoded_key = base64.urlsafe_b64decode(operator_key)
    if len(decoded_key) != 32 or values.get("GHIF_MOBILE_TELEMETRY_ENABLED") != "true":
        raise RuntimeError("local telemetry deployment configuration is invalid")
    now = datetime.now(timezone.utc)
    occurred_at = now - timedelta(seconds=2)
    event_id = str(uuid.uuid4())
    batch = {
        "schema_version": 1,
        "events": [{
            "event_id": event_id,
            "sequence": 1,
            "event_type": "app_opened",
            "occurred_at": occurred_at.isoformat().replace("+00:00", "Z"),
            "app_version": "1.0.0",
            "platform": "android",
            "properties": {"launch_source": "launcher"},
        }],
    }
    payload = json.dumps(batch, separators=(",", ":"), sort_keys=True).encode("utf-8")
    status, receipt = api_request("POST", "/v1/telemetry/events", access_token, body=payload)
    if (
        status != 200
        or receipt.get("accepted_count") != 1
        or receipt.get("duplicate_count") != 0
        or receipt.get("events") != [{"event_id": event_id, "disposition": "accepted"}]
    ):
        raise RuntimeError("local telemetry ingestion did not return the exact accepted-event receipt")
    duplicate_status, duplicate = api_request(
        "POST", "/v1/telemetry/events", access_token, body=payload
    )
    if (
        duplicate_status != 200
        or duplicate.get("accepted_count") != 0
        or duplicate.get("duplicate_count") != 1
        or duplicate.get("events") != [{"event_id": event_id, "disposition": "duplicate"}]
    ):
        raise RuntimeError("local telemetry duplicate delivery was not idempotently acknowledged")
    operator_token = base64.urlsafe_b64encode(decoded_key).decode("ascii").rstrip("=")
    report_to = datetime.now(timezone.utc)
    query = urlencode({
        "from": (report_to - timedelta(minutes=5)).isoformat().replace("+00:00", "Z"),
        "to": report_to.isoformat().replace("+00:00", "Z"),
    })
    report_status, report = api_request(
        "GET", "/v1/telemetry/kpis?" + query, operator_token
    )
    results = report.get("results", [])
    activation = next(
        (item for item in results if item.get("metric") == "telemetry_observed_activation"),
        None,
    )
    if report_status != 200 or activation is None or activation.get("source") != "client_reported":
        raise RuntimeError("local telemetry operator KPI endpoint did not expose the synthetic activation")
    for item in results:
        dimensions = item.get("dimensions", {})
        if any(key in dimensions for key in ("user_id", "device_id", "account_id", "phone_number")):
            raise RuntimeError("local telemetry KPI report exposed a prohibited identity dimension")
    print("verified: optional telemetry deployment, authenticated ingest, idempotent receipt and operator KPI report")


def run() -> int:
    if not product_dev.ENV_FILE.is_file():
        raise RuntimeError("local product stack is not configured; run python3 scripts/product_dev.py up first")
    product_dev.wait_for_api()
    wait_for_voxpipe_api()
    wait_for_workflow_worker()
    with tempfile.TemporaryDirectory(prefix="ghif-product-e2e-") as temporary:
        audio_path = Path(temporary) / "spoken-verification.wav"
        duration_ms, digest = create_speech_fixture(audio_path)
        owner_id, _device_id, owner_token = product_dev.provision_test_identity(
            phone=E2E_PHONE, client_device_id=E2E_DEVICE, display_name="GHif E2E Owner"
        )
        verify_mobile_telemetry_deployment(owner_token)
        if owner_id == product_dev.read_environment_file()["VOXPIPE_TENANT_ID"]:
            raise RuntimeError("GHif owner and VoxPipe tenant identifiers are not independent")
        recording_id, _idempotency_key = upload_recording(audio_path, duration_ms, digest, owner_token)
        result = wait_for_transcript(recording_id, owner_token)
        recording_status, recording = api_request("GET", f"/v1/recordings/{recording_id}", owner_token)
        if recording_status != 200 or recording.get("sha256") != digest or recording.get("size") != audio_path.stat().st_size:
            raise RuntimeError("GHif recording metadata does not match the original uploaded WAV bytes")
        environment = product_dev.read_environment_file()
        tenant_id = environment["VOXPIPE_TENANT_ID"]
        session_id, provider_idempotency_key, attempts, max_attempts = get_provider_job_identity(recording_id)
        verify_single_durable_workflow(
            recording_id, tenant_id, digest, session_id, provider_idempotency_key
        )
        fault_proxy_evidence = verify_ambiguous_dispatch(attempts, max_attempts)
        verify_voxpipe_tenant_isolation(
            session_id,
            tenant_id,
            environment["GHIF_VOXPIPE_LOCAL_BEARER_TOKEN"],
            environment["VOXPIPE_ISOLATION_TENANT_ID"],
            environment["VOXPIPE_ISOLATION_BEARER_TOKEN"],
        )

        _other_owner, _other_device, other_token = product_dev.provision_test_identity(
            phone=ISOLATION_PHONE,
            client_device_id=ISOLATION_DEVICE,
            display_name="GHif E2E Isolation",
        )
        isolation_status, _ = api_request(
            "GET", f"/v1/recordings/{recording_id}/processing/result", other_token
        )
        if isolation_status != 404:
            raise RuntimeError("a different GHif owner could read another account's transcript")

        other_delete_status, _ = api_request("DELETE", f"/v1/recordings/{recording_id}", other_token)
        if other_delete_status != 404:
            raise RuntimeError("a different GHif owner could delete another tenant's recording")
        # Stop the GHif worker across the delete request. The durable erasure
        # outbox must survive this restart and resume without a duplicate request.
        product_dev.compose("stop", "ghif-worker")
        try:
            deletion_status, _ = api_request("DELETE", f"/v1/recordings/{recording_id}", owner_token)
            if deletion_status != 202:
                raise RuntimeError(f"GHif recording deletion returned HTTP {deletion_status}")
            duplicate_deletion_status, _ = api_request(
                "DELETE", f"/v1/recordings/{recording_id}", owner_token
            )
            if duplicate_deletion_status != 202:
                raise RuntimeError(
                    "duplicate GHif recording deletion did not reuse the existing pending operation"
                )
            post_delete_status, _ = api_request(
                "GET", f"/v1/recordings/{recording_id}/processing/result", owner_token
            )
            if post_delete_status != 404:
                raise RuntimeError("deleted recording transcript remained readable")
            time.sleep(2)
            pending_status, pending_recording = api_request("GET", f"/v1/recordings/{recording_id}", owner_token)
            if pending_status != 200 or pending_recording.get("status") != "deletion_pending":
                raise RuntimeError("GHif finalized deletion without the stopped worker's VoxPipe erasure receipt")
        finally:
            product_dev.compose("start", "ghif-worker")
        wait_for_recording_deleted(recording_id, owner_token)
        verify_local_provider_erasure(
            recording_id,
            tenant_id,
            environment["GHIF_VOXPIPE_LOCAL_BEARER_TOKEN"],
            environment["VOXPIPE_ISOLATION_BEARER_TOKEN"],
        )

        print("REAL LOCAL VOXPIPE E2E PASSED")
        print(f"recording_id={recording_id}")
        print(f"source_sha256={digest}")
        print(f"transcript_characters={len(result['result']['text'])}")
        print("verified: independent GHif account/VoxPipe tenant IDs, a second VoxPipe tenant denied access,")
        print("versioned GHif upload, byte and part checksums,")
        print(
            "ambiguous VoxPipe create response dropped, one retryable 503, "
            f"bounded worker retry ({attempts}/{max_attempts}), stable idempotency key, "
            f"{fault_proxy_evidence['upstream_create_requests']} upstream create calls resolving to one session,"
        )
        print("idempotent session/part/finalize retries, durable dispatch across worker restart,")
        print("GHif cross-account read/delete denial and VoxPipe cross-tenant result/erasure-receipt read denial,")
        print("real local Faster-Whisper transcript, cross-owner read/delete denial, duplicate deletion reuse, and local VoxPipe erasure.")
        evidence_path = write_sanitized_evidence(len(result["result"]["text"]))
        print(f"sanitized_evidence={evidence_path}")
        print("verified: GHif remains deletion_pending until local media and VoxPipe erasure complete;")
        print("external-provider and backup-retention states remain separate and are not claimed deleted.")
    return 0


if __name__ == "__main__":
    raise SystemExit(run())
