from __future__ import annotations

import base64
import hashlib
import json
import stat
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

    def test_otp_sink_parser_accepts_only_six_digit_codes(self):
        with patch.object(product_dev, "compose", return_value=type("Result", (), {"stdout": json.dumps({"code": "123456"})})()):
            self.assertEqual(product_dev.read_local_otp(), "123456")
        for raw in ('{"code":"12345"}', '{"code":"12345x"}', '{"destination":"+15555550100"}', "not-json"):
            with self.subTest(raw=raw):
                with patch.object(product_dev, "compose", return_value=type("Result", (), {"stdout": raw})()):
                    with self.assertRaises(RuntimeError):
                        product_dev.read_local_otp()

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
