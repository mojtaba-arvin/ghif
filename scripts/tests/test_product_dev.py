from __future__ import annotations

import base64
import hashlib
import json
import stat
import subprocess
import tempfile
import unittest
import uuid
from pathlib import Path
from unittest.mock import patch

from scripts import product_dev


class ProductDevelopmentBootstrapTests(unittest.TestCase):
    def test_environment_is_ephemeral_private_and_maps_a_distinct_voxpipe_tenant(self):
        with tempfile.TemporaryDirectory() as temporary:
            path = Path(temporary) / ".env.product.local"
            values = product_dev.write_environment_file(path)
            self.assertEqual(stat.S_IMODE(path.stat().st_mode), 0o600)
            self.assertEqual(set(product_dev.REQUIRED_ENV).difference(values), set())
            tenant = uuid.UUID(values["VOXPIPE_TENANT_ID"])
            self.assertEqual(str(tenant), values["GHIF_VOXPIPE_LOCAL_TENANT_ID"])
            self.assertEqual(values["POSTGRES_PASSWORD"], values["VOXPIPE_POSTGRES_PASSWORD"])
            self.assertEqual(values["APP_DB_PASSWORD"], values["VOXPIPE_APP_DB_PASSWORD"])
            self.assertEqual(values["TENANT_ID"], values["VOXPIPE_TENANT_ID"])
            self.assertEqual(values["API_TOKEN_HASHES"], values["VOXPIPE_API_TOKEN_HASHES"])
            service_token = values["GHIF_VOXPIPE_LOCAL_BEARER_TOKEN"]
            digest = hashlib.sha256(service_token.encode("utf-8")).hexdigest()
            self.assertEqual(
                values["VOXPIPE_API_TOKEN_HASHES"],
                f"{digest}:{tenant}:ingestion:read,ingestion:write,transcript:result:read",
            )
            self.assertNotIn(service_token, values["VOXPIPE_API_TOKEN_HASHES"])
            self.assertEqual(values["GHIF_RUNTIME_MODE"], "local")
            self.assertEqual(values["GHIF_OTP_PROVIDER"], "local")
            self.assertEqual(values["GHIF_AUTH_ENABLED"], "true")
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

    def test_otp_sink_parser_copies_from_distroless_container_and_accepts_only_six_digits(self):
        def copy_otp(raw):
            def compose_copy(*arguments, **kwargs):
                self.assertEqual(arguments[:2], ("cp", "ghif-api:/run/ghif-dev/otp.json"))
                destination = Path(arguments[2])
                destination.write_text(raw, encoding="utf-8")
                return None
            return compose_copy

        with patch.object(product_dev, "compose", side_effect=copy_otp(json.dumps({"code": "123456"}))):
            self.assertEqual(product_dev.read_local_otp(), "123456")
        for raw in ('{"code":"12345"}', '{"code":"12345x"}', '{"destination":"+12025550123"}', "not-json"):
            with self.subTest(raw=raw):
                with patch.object(product_dev, "compose", side_effect=copy_otp(raw)):
                    with self.assertRaises(RuntimeError):
                        product_dev.read_local_otp()

    def test_otp_sink_waits_for_atomic_delivery_before_failing(self):
        calls = 0

        def delayed_copy(*arguments, **kwargs):
            nonlocal calls
            calls += 1
            if calls < 3:
                raise subprocess.CalledProcessError(1, ["docker", "compose", "cp"])
            destination = Path(arguments[2])
            destination.write_text(json.dumps({"code": "123456"}), encoding="utf-8")

        with patch.object(product_dev, "compose", side_effect=delayed_copy):
            with patch.object(product_dev.time, "sleep"):
                self.assertEqual(product_dev.read_local_otp(timeout_seconds=1), "123456")
        self.assertEqual(calls, 3)

    def test_reset_removes_missing_or_incomplete_environment_after_successful_teardown(self):
        for initial_content in (None, "BROKEN=1\\n"):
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
            env_path.write_text("BROKEN=1\\n", encoding="utf-8")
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


if __name__ == "__main__":
    unittest.main()
