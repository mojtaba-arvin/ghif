from __future__ import annotations

import base64
import hashlib
import io
import json
import os
import stat
import subprocess
import tempfile
import unittest
import uuid
from contextlib import redirect_stdout
from pathlib import Path
from unittest.mock import patch

from scripts import product_dev, product_e2e


class ReadyResponse:
    status = 200

    def __enter__(self):
        return self

    def __exit__(self, *_args):
        return False

    def read(self, _limit):
        return b"{}"


class ProductDevelopmentBootstrapTests(unittest.TestCase):
    def test_wait_for_api_retries_a_connection_reset_during_restart(self):
        responses = [
            ConnectionResetError("API container is restarting"),
            ReadyResponse(),
            ReadyResponse(),
        ]
        with patch.object(product_dev.LOCAL_HTTP, "open", side_effect=responses) as opener:
            with patch.object(product_dev.time, "sleep"):
                product_dev.wait_for_api(timeout_seconds=5)
        self.assertEqual(opener.call_count, 3)

    def test_wait_for_api_timeout_includes_sanitized_ghif_and_voxpipe_database_diagnostics(self):
        def result(stdout="", stderr="", returncode=0):
            return type("Result", (), {
                "stdout": stdout, "stderr": stderr, "returncode": returncode,
            })()

        logs = (
            "ghif-postgres | FATAL: the database system is in recovery mode\n"
            "voxpipe-postgres | FATAL: the database system is in recovery mode\n"
            "voxpipe-api | database connection unavailable\n"
            "Authorization: Bearer sensitive-service-token\n"
        )
        states = '[{"Service":"ghif-postgres","State":"running","Health":"healthy"},{"Service":"voxpipe-postgres","State":"restarting","Health":"unhealthy"}]'
        with patch.object(
            product_dev,
            "compose",
            side_effect=[result(logs), result(states), result("127.0.0.1:8080\n")],
        ) as compose:
            with self.assertRaises(TimeoutError) as raised:
                product_dev.wait_for_api(timeout_seconds=0)

        message = str(raised.exception)
        self.assertIn("ghif-postgres", message)
        self.assertIn("voxpipe-postgres", message)
        self.assertIn("recovery mode", message)
        self.assertIn("restarting", message)
        self.assertNotIn("sensitive-service-token", message)
        compose.assert_any_call(
            "logs", "--no-color", "--timestamps", "--tail", "120",
            "ghif-api", "ghif-worker", "ghif-postgres", "ghif-minio",
            "ghif-minio-ready", "voxpipe-postgres", "voxpipe-bootstrap",
            "voxpipe-api", "voxpipe-worker", "voxpipe-workflow-worker",
            check=False, capture_output=True, timeout_seconds=15,
        )
        compose.assert_any_call(
            "ps", "--all", "--format", "json",
            check=False, capture_output=True, timeout_seconds=15,
        )

    def test_wait_for_api_keeps_collecting_diagnostics_when_docker_commands_time_out(self):
        def result(stdout="", stderr="", returncode=0):
            return type("Result", (), {
                "stdout": stdout, "stderr": stderr, "returncode": returncode,
            })()

        timeout = subprocess.TimeoutExpired(
            ["docker", "compose", "logs"], 15,
            output=b"Authorization: Bearer sensitive-service-token",
        )
        with patch.object(
            product_dev, "compose",
            side_effect=[timeout, result("service state unavailable"), result("port unavailable")],
        ) as compose:
            with self.assertRaises(TimeoutError) as raised:
                product_dev.wait_for_api(timeout_seconds=0)

        message = str(raised.exception)
        self.assertIn("command timed out after 15s", message)
        self.assertIn("service state unavailable", message)
        self.assertIn("port unavailable", message)
        self.assertNotIn("sensitive-service-token", message)
        self.assertEqual(compose.call_count, 3)
        for call in compose.call_args_list:
            self.assertEqual(call.kwargs["timeout_seconds"], 15)

    def test_environment_is_ephemeral_private_and_maps_a_distinct_voxpipe_tenant(self):
        with tempfile.TemporaryDirectory() as temporary:
            path = Path(temporary) / ".env.product.local"
            values = product_dev.write_environment_file(path)
            self.assertEqual(stat.S_IMODE(path.stat().st_mode), 0o600)
            self.assertEqual(set(product_dev.REQUIRED_ENV).difference(values), set())
            tenant = uuid.UUID(values["VOXPIPE_TENANT_ID"])
            isolation_tenant = uuid.UUID(values["VOXPIPE_ISOLATION_TENANT_ID"])
            self.assertNotEqual(tenant, isolation_tenant)
            self.assertEqual(str(tenant), values["GHIF_VOXPIPE_LOCAL_TENANT_ID"])
            self.assertEqual(values["POSTGRES_PASSWORD"], values["VOXPIPE_POSTGRES_PASSWORD"])
            self.assertEqual(values["APP_DB_PASSWORD"], values["VOXPIPE_APP_DB_PASSWORD"])
            self.assertEqual(values["TENANT_ID"], values["VOXPIPE_TENANT_ID"])
            self.assertEqual(values["API_TOKEN_HASHES"], values["VOXPIPE_API_TOKEN_HASHES"])
            service_token = values["GHIF_VOXPIPE_LOCAL_BEARER_TOKEN"]
            digest = hashlib.sha256(service_token.encode("utf-8")).hexdigest()
            isolation_token = values["VOXPIPE_ISOLATION_BEARER_TOKEN"]
            isolation_digest = hashlib.sha256(isolation_token.encode("utf-8")).hexdigest()
            expected_grants = (
                f"{digest}:{tenant}:ingestion:read,ingestion:write,ingestion:erase,transcript:result:read;"
                f"{isolation_digest}:{isolation_tenant}:ingestion:read,transcript:result:read"
            )
            self.assertEqual(values["VOXPIPE_API_TOKEN_HASHES"], expected_grants)
            self.assertNotIn(service_token, values["VOXPIPE_API_TOKEN_HASHES"])
            self.assertNotIn(isolation_token, values["VOXPIPE_API_TOKEN_HASHES"])
            self.assertNotEqual(service_token, isolation_token)
            self.assertEqual(values["GHIF_RUNTIME_MODE"], "local")
            self.assertEqual(values["GHIF_OTP_PROVIDER"], "local")
            self.assertEqual(values["GHIF_AUTH_ENABLED"], "true")
            self.assertEqual(values["GHIF_MOBILE_TELEMETRY_ENABLED"], "true")
            telemetry_key = values["GHIF_TELEMETRY_OPERATOR_KEY"]
            telemetry_key += "=" * (-len(telemetry_key) % 4)
            self.assertEqual(len(base64.urlsafe_b64decode(telemetry_key)), 32)
            for key in (
                "GHIF_AUTH_OTP_PEPPER", "GHIF_AUTH_REFRESH_PEPPER",
                "GHIF_AUTH_ACCESS_TOKEN_PRIVATE_KEY",
            ):
                self.assertEqual(len(base64.b64decode(values[key], validate=True)), 32)
            self.assertNotEqual(values["GHIF_AUTH_OTP_PEPPER"], values["GHIF_AUTH_REFRESH_PEPPER"])
            self.assertNotEqual(values["GHIF_AUTH_OTP_PEPPER"], values["GHIF_AUTH_ACCESS_TOKEN_PRIVATE_KEY"])

    def test_environment_file_rejects_symlink_paths(self):
        with tempfile.TemporaryDirectory() as temporary:
            root = Path(temporary)
            target = root / "target.env"
            alias = root / ".env.product.local"
            product_dev.write_environment_file(target)
            alias.symlink_to(target)
            with self.assertRaisesRegex(RuntimeError, "must not be a symlink"):
                product_dev.write_environment_file(alias)

    def test_existing_environment_is_reused_and_insecure_mode_is_rejected(self):
        with tempfile.TemporaryDirectory() as temporary:
            path = Path(temporary) / ".env.product.local"
            first = product_dev.write_environment_file(path)
            second = product_dev.write_environment_file(path)
            self.assertEqual(first, second)
            path.chmod(0o644)
            with self.assertRaisesRegex(RuntimeError, "permissions are too broad"):
                product_dev.write_environment_file(path)

    def test_existing_environment_cannot_enable_production_mode(self):
        with tempfile.TemporaryDirectory() as temporary:
            path = Path(temporary) / ".env.product.local"
            product_dev.write_environment_file(path)
            content = path.read_text(encoding="utf-8").replace(
                "GHIF_RUNTIME_MODE=local", "GHIF_RUNTIME_MODE=production"
            )
            path.write_text(content, encoding="utf-8")
            path.chmod(0o600)
            with self.assertRaisesRegex(RuntimeError, "local-only"):
                product_dev.write_environment_file(path)

    def test_otp_reader_uses_the_local_api_binary_and_accepts_only_six_digits(self):
        def read_code(code):
            return type("Result", (), {"stdout": code + "\n"})()

        with patch.object(product_dev, "compose", return_value=read_code("123456")) as compose_mock:
            self.assertEqual(product_dev.read_local_otp(), "123456")
        compose_mock.assert_called_once_with("exec", "-T", "ghif-api", "/ghif", "local-otp-read", capture_output=True)
        for raw in ("12345", "12345x", "not-a-code"):
            with self.subTest(raw=raw):
                with patch.object(product_dev, "compose", return_value=read_code(raw)):
                    with self.assertRaises(RuntimeError):
                        product_dev.read_local_otp()

    def test_reset_removes_missing_or_incomplete_environment_after_successful_teardown(self):
        for initial_content in (None, "BROKEN=1\n"):
            with self.subTest(initial_content=initial_content), tempfile.TemporaryDirectory() as temporary:
                env_path = Path(temporary) / ".env.product.local"
                if initial_content is not None:
                    env_path.write_text(initial_content, encoding="utf-8")
                    env_path.chmod(0o600)

                def compose_teardown(*arguments, env_file):
                    self.assertEqual(arguments, ("down", "--volumes", "--remove-orphans"))
                    self.assertTrue(env_file.is_file())
                    self.assertEqual(stat.S_IMODE(env_file.stat().st_mode), 0o600)
                    self.assertNotEqual(env_file, env_path)

                with patch.object(product_dev, "ENV_FILE", env_path):
                    with patch.object(product_dev, "compose", side_effect=compose_teardown):
                        with patch("sys.argv", ["product_dev.py", "reset"]):
                            self.assertEqual(product_dev.main(), 0)
                self.assertFalse(env_path.exists())

    def test_reset_preserves_existing_environment_if_compose_teardown_fails(self):
        with tempfile.TemporaryDirectory() as temporary:
            env_path = Path(temporary) / ".env.product.local"
            env_path.write_text("BROKEN=1\n", encoding="utf-8")
            env_path.chmod(0o600)
            with patch.object(product_dev, "ENV_FILE", env_path):
                with patch.object(product_dev, "compose", side_effect=RuntimeError("docker unavailable")):
                    with patch("sys.argv", ["product_dev.py", "reset"]):
                        with self.assertRaisesRegex(RuntimeError, "docker unavailable"):
                            product_dev.main()
            self.assertTrue(env_path.is_file())

    def test_down_works_without_a_persistent_environment_file(self):
        with tempfile.TemporaryDirectory() as temporary:
            env_path = Path(temporary) / ".env.product.local"

            def compose_teardown(*arguments, env_file):
                self.assertEqual(arguments, ("down", "--remove-orphans"))
                self.assertTrue(env_file.is_file())
                self.assertNotEqual(env_file, env_path)

            with patch.object(product_dev, "ENV_FILE", env_path):
                with patch.object(product_dev, "compose", side_effect=compose_teardown):
                    with patch("sys.argv", ["product_dev.py", "down"]):
                        self.assertEqual(product_dev.main(), 0)
            self.assertFalse(env_path.exists())

    def test_jwt_subject_is_extracted_without_emitting_the_token(self):
        subject = str(uuid.uuid4())
        payload = base64.urlsafe_b64encode(
            json.dumps({"sub": subject}).encode("utf-8")
        ).decode("ascii").rstrip("=")
        token = f"header.{payload}.signature"
        self.assertEqual(product_dev.jwt_subject(token), subject)
        with self.assertRaises(RuntimeError):
            product_dev.jwt_subject("not-a-jwt")


    def test_log_redaction_removes_bearer_and_ephemeral_environment_tokens(self):
        raw = (
            "Authorization: Bearer live-service-token\n"
            "GHIF_VOXPIPE_LOCAL_BEARER_TOKEN=local-service-token\n"
            "access_token=local-user-token\n"
            '"access_token":"json-user-token"\n'
            '"Authorization":"Bearer json-service-token"\n'
        )
        redacted = product_dev.redact_sensitive(raw)
        self.assertNotIn("live-service-token", redacted)
        self.assertNotIn("local-service-token", redacted)
        self.assertNotIn("local-user-token", redacted)
        self.assertNotIn("json-user-token", redacted)
        self.assertNotIn("json-service-token", redacted)
        self.assertIn("Authorization: Bearer <redacted>", redacted)

    def test_logs_command_sanitizes_captured_service_output(self):
        result = type("Result", (), {
            "returncode": 0,
            "stdout": "Authorization: Bearer live-service-token\n",
            "stderr": "GHIF_VOXPIPE_LOCAL_BEARER_TOKEN=local-service-token\n",
        })()
        output = io.StringIO()
        with patch.object(product_dev, "compose", return_value=result) as compose:
            with redirect_stdout(output):
                self.assertEqual(product_dev.logs(), 0)
        compose.assert_called_once_with(
            "logs", "--no-color", "--tail", "100", check=False, capture_output=True
        )
        self.assertNotIn("live-service-token", output.getvalue())
        self.assertNotIn("local-service-token", output.getvalue())

    def test_identity_command_prints_only_disposable_ids_not_access_token(self):
        with tempfile.TemporaryDirectory() as temporary:
            env_path = Path(temporary) / ".env.product.local"
            env_path.write_text("LOCAL=1\n", encoding="utf-8")
            output = io.StringIO()
            with patch.object(product_dev, "ENV_FILE", env_path):
                with patch.object(product_dev, "wait_for_api"):
                    with patch.object(
                        product_dev,
                        "provision_test_identity",
                        return_value=("account-123", "device-456", "sensitive-access-token"),
                    ) as provision:
                        with patch("sys.argv", ["product_dev.py", "identity"]):
                            with redirect_stdout(output):
                                self.assertEqual(product_dev.main(), 0)
            provision.assert_called_once()
            self.assertTrue(provision.call_args.kwargs["phone"].startswith("+120255501"))
            self.assertNotEqual(provision.call_args.kwargs["phone"], product_dev.TEST_PHONE)
            self.assertEqual(provision.call_args.kwargs["display_name"], "Ghif Local Device")
            self.assertIn("account-123", output.getvalue())
            self.assertIn("device-456", output.getvalue())
            self.assertNotIn("sensitive-access-token", output.getvalue())

    def test_e2e_command_enables_private_override_then_restores_default_stack(self):
        with tempfile.TemporaryDirectory() as temporary:
            env_path = Path(temporary) / ".env.product.local"
            values = product_dev.generate_environment()
            env_path.write_text("".join(f"{key}={value}\n" for key, value in values.items()), encoding="utf-8")
            os.chmod(env_path, stat.S_IRUSR | stat.S_IWUSR)
            compose_result = type("ComposeResult", (), {"returncode": 0, "stdout": "", "stderr": ""})()
            script_result = type("ScriptResult", (), {"returncode": 17})()
            compose_modes = []

            def compose_call(*_arguments, **_kwargs):
                compose_modes.append(os.environ.get("GHIF_PRODUCT_E2E"))
                return compose_result

            with patch.object(product_dev, "ENV_FILE", env_path):
                with patch.object(product_dev, "compose", side_effect=compose_call) as compose:
                    with patch.object(product_dev, "wait_for_api"):
                        with patch.object(product_dev.subprocess, "run", return_value=script_result) as run:
                            with patch("sys.argv", ["product_dev.py", "e2e"]):
                                self.assertEqual(product_dev.main(), 17)
            self.assertEqual(compose.call_count, 11)
            self.assertEqual(compose_modes, ["1"] * 10 + [None])
            self.assertEqual(compose.call_args_list[0].args, ("rm", "-sf", "voxpipe-fault-proxy"))
            self.assertEqual(compose.call_args_list[1].args, ("up", "--detach", "--wait", "--force-recreate", "voxpipe-api", "voxpipe-fault-proxy"))
            self.assertEqual(compose.call_args_list[2].args, ("config", "--format", "json"))
            self.assertEqual(compose.call_args_list[3].args, ("ps", "-a"))
            self.assertEqual(
                compose.call_args_list[4].args[:4],
                ("logs", "--no-color", "--tail=160", "ghif-worker"),
            )
            self.assertEqual(compose.call_args_list[9].args, ("rm", "-sf", "voxpipe-fault-proxy"))
            self.assertEqual(run.call_args.args[0][-1], str(product_dev.ROOT / "scripts" / "product_e2e.py"))
            self.assertEqual(run.call_args.kwargs["env"]["GHIF_PRODUCT_E2E"], "1")
            self.assertNotIn("GHIF_PRODUCT_E2E", os.environ)

    def test_compose_e2e_override_is_opt_in(self):
        with tempfile.TemporaryDirectory() as temporary:
            env_path = Path(temporary) / ".env.product.local"
            env_path.write_text("LOCAL=1\n", encoding="utf-8")
            with patch.dict(os.environ, {}, clear=True):
                with patch.object(product_dev.subprocess, "run") as run:
                    product_dev.compose("config", env_file=env_path)
                    default_command = run.call_args.args[0]
                    self.assertNotIn(str(product_dev.ROOT / "compose.product.e2e.yaml"), default_command)
            with patch.dict(os.environ, {"GHIF_PRODUCT_E2E": "1"}, clear=True):
                with patch.object(product_dev.subprocess, "run") as run:
                    product_dev.compose("config", env_file=env_path)
                    e2e_command = run.call_args.args[0]
                    self.assertIn(str(product_dev.ROOT / "compose.product.e2e.yaml"), e2e_command)

    def test_mobile_command_documents_emulator_and_simulator_host_routes(self):
        output = io.StringIO()
        with patch("sys.argv", ["product_dev.py", "mobile"]):
            with redirect_stdout(output):
                self.assertEqual(product_dev.main(), 0)
        self.assertIn("http://10.0.2.2:8080", output.getvalue())
        self.assertIn("http://127.0.0.1:8080", output.getvalue())
        self.assertIn("trusted HTTPS development proxy", output.getvalue())

    def test_minio_pull_retries_transient_registry_timeout(self):
        failed = type("Result", (), {
            "returncode": 1,
            "stdout": "",
            "stderr": "net/http: timeout awaiting response headers",
        })()
        succeeded = type("Result", (), {"returncode": 0, "stdout": "", "stderr": ""})()
        with patch.object(product_dev.subprocess, "run", side_effect=[failed, succeeded]) as run:
            with patch.object(product_dev.time, "sleep") as sleep:
                product_dev.ensure_minio_image()
        self.assertEqual(run.call_count, 2)
        sleep.assert_called_once_with(5)
        run.assert_called_with(
            ["docker", "pull", product_dev.MINIO_IMAGE],
            check=False,
            capture_output=True,
            text=True,
            timeout=product_dev.MINIO_PULL_TIMEOUT_SECONDS,
        )

    def test_minio_pull_retries_a_bounded_subprocess_timeout(self):
        timed_out = subprocess.TimeoutExpired(
            ["docker", "pull", product_dev.MINIO_IMAGE],
            product_dev.MINIO_PULL_TIMEOUT_SECONDS,
            output="partial progress",
            stderr="connection timed out",
        )
        succeeded = type("Result", (), {"returncode": 0, "stdout": "", "stderr": ""})()
        with patch.object(product_dev.subprocess, "run", side_effect=[timed_out, succeeded]) as run:
            with patch.object(product_dev.time, "sleep") as sleep:
                product_dev.ensure_minio_image()
        self.assertEqual(run.call_count, 2)
        sleep.assert_called_once_with(5)
        self.assertEqual(run.call_args.kwargs["timeout"], product_dev.MINIO_PULL_TIMEOUT_SECONDS)

    def test_minio_pull_stops_after_bounded_transient_timeouts(self):
        timed_out = subprocess.TimeoutExpired(
            ["docker", "pull", product_dev.MINIO_IMAGE],
            product_dev.MINIO_PULL_TIMEOUT_SECONDS,
            stderr="connection timed out",
        )
        with patch.object(product_dev.subprocess, "run", side_effect=timed_out) as run:
            with patch.object(product_dev.time, "sleep"):
                with self.assertRaisesRegex(RuntimeError, "after 3 bounded transient attempts"):
                    product_dev.ensure_minio_image()
        self.assertEqual(run.call_count, 3)

    def test_minio_pull_does_not_retry_non_transient_registry_errors(self):
        failed = type("Result", (), {
            "returncode": 1,
            "stdout": "",
            "stderr": "manifest unknown",
        })()
        with patch.object(product_dev.subprocess, "run", return_value=failed) as run:
            with self.assertRaisesRegex(RuntimeError, "manifest unknown"):
                product_dev.ensure_minio_image()
        run.assert_called_once()

    def test_minio_image_digest_is_the_compose_pinned_image(self):
        self.assertIn(product_dev.MINIO_IMAGE, (product_dev.ROOT / "compose.yaml").read_text(encoding="utf-8"))




class VoxPipeTenantScopedEvidenceTests(unittest.TestCase):
    def test_database_evidence_sets_tenant_context_in_the_same_transaction(self):
        tenant_id = str(uuid.uuid4())
        completed = subprocess.CompletedProcess(
            args=[],
            returncode=0,
            stdout="\n".join(("BEGIN", tenant_id, "1", "COMMIT", "")),
            stderr="",
        )
        with patch.object(product_dev, "compose", return_value=completed) as compose:
            result = product_e2e.voxpipe_tenant_query(
                tenant_id, "SELECT count(*) FROM ingestion_sessions"
            )

        self.assertEqual(result, "1")
        arguments = compose.call_args.args
        statement = arguments[-1]
        self.assertIn("BEGIN;", statement)
        self.assertIn(
            f"set_config('voxpipe.tenant_id', '{tenant_id}', true)",
            statement,
        )
        self.assertIn("SELECT count(*) FROM ingestion_sessions;", statement)
        self.assertIn("COMMIT;", statement)
        self.assertIn("ON_ERROR_STOP=1", arguments)


if __name__ == "__main__":
    unittest.main()
