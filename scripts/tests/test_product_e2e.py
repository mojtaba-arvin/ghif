import io
import json
import os
import subprocess
import tempfile
import unittest
from pathlib import Path
from unittest.mock import patch
from urllib.error import HTTPError

from scripts import product_e2e


class ProductE2EEvidenceTests(unittest.TestCase):
    def test_evidence_records_actual_checkout_and_runtime_image_pins(self):
        ghif_sha = "13f838098dfaa78456af10f978318609d4ab26b7"
        runtime_sha = "b4edef1926510140d1d6d5641a4515c8093386f0"
        voxpipe_sha = "a09d3bb4057e37a967f9daa88f57e1738799418c"
        api_image = "ghcr.io/mojtaba-arvin/ghif-api@sha256:" + "1" * 64
        worker_image = "ghcr.io/mojtaba-arvin/ghif-worker@sha256:" + "2" * 64
        completed = subprocess.CompletedProcess(
            args=["git", "rev-parse", "HEAD"], returncode=0, stdout=voxpipe_sha + chr(10), stderr=""
        )
        with tempfile.TemporaryDirectory() as temporary:
            output_dir = Path(temporary) / "artifacts"
            with patch.dict(os.environ, {
                "GITHUB_EVENT_PATH": "",
                "GITHUB_SHA": ghif_sha,
                "GITHUB_RUN_ID": "51434779551",
                "GHIF_RUNTIME_SOURCE_SHA": runtime_sha,
                "GHIF_API_IMAGE": api_image,
                "GHIF_WORKER_IMAGE": worker_image,
                "VOXPIPE_SOURCE_SHA": voxpipe_sha,
            }, clear=True), patch.object(product_e2e.subprocess, "run", return_value=completed) as git:
                evidence_path = product_e2e.write_sanitized_evidence(
                    84, output_dir=output_dir, voxpipe_checkout=Path(temporary) / "voxpipe"
                )
            evidence = json.loads(evidence_path.read_text(encoding="utf-8"))
        self.assertEqual(evidence["ghif_commit"], ghif_sha)
        self.assertEqual(evidence["ghif_runtime_source_sha"], runtime_sha)
        self.assertEqual(evidence["ghif_api_image"], api_image)
        self.assertEqual(evidence["ghif_worker_image"], worker_image)
        self.assertEqual(evidence["voxpipe_commit"], voxpipe_sha)
        self.assertEqual(evidence["voxpipe_expected_source_sha"], voxpipe_sha)
        self.assertFalse(evidence["sensitive_material_included"])
        git.assert_called_once()

    def test_evidence_rejects_mismatched_voxpipe_checkout(self):
        expected = "a09d3bb4057e37a967f9daa88f57e1738799418c"
        actual = "dde55d6ffbeb08ab28448a7826c0f66317e52b07"
        completed = subprocess.CompletedProcess(
            args=["git", "rev-parse", "HEAD"], returncode=0, stdout=actual + chr(10), stderr=""
        )
        with tempfile.TemporaryDirectory() as temporary:
            with patch.dict(os.environ, {
                "GITHUB_EVENT_PATH": "",
                "GITHUB_SHA": "13f838098dfaa78456af10f978318609d4ab26b7",
                "VOXPIPE_SOURCE_SHA": expected,
            }, clear=True), patch.object(product_e2e.subprocess, "run", return_value=completed):
                with self.assertRaisesRegex(RuntimeError, "does not match VOXPIPE_SOURCE_SHA"):
                    product_e2e.write_sanitized_evidence(
                        84, output_dir=Path(temporary) / "artifacts",
                        voxpipe_checkout=Path(temporary) / "voxpipe",
                    )
            self.assertFalse((Path(temporary) / "artifacts" / "local-product-e2e-evidence.json").exists())


class ProductE2EHTTPTests(unittest.TestCase):
    def test_api_request_accepts_plain_text_tenant_denial(self):
        error = HTTPError(
            "http://127.0.0.1:8080/v1/recordings/test/processing/result",
            404,
            "Not Found",
            {},
            io.BytesIO(b"not found"),
        )
        with patch.object(product_e2e.urllib.request, "urlopen", side_effect=error):
            status, payload = product_e2e.api_request(
                "GET",
                "/v1/recordings/test/processing/result",
                "disposable-test-token",
            )
        self.assertEqual(status, 404)
        self.assertEqual(payload, {"error": "non_json_error"})

    def test_api_request_still_rejects_non_json_success(self):
        class Response:
            status = 200

            def __enter__(self):
                return self

            def __exit__(self, *_args):
                return False

            def read(self, _limit):
                return b"not-json"

        with patch.object(product_e2e.urllib.request, "urlopen", return_value=Response()):
            with self.assertRaisesRegex(RuntimeError, "invalid response"):
                product_e2e.api_request("GET", "/health/ready", "disposable-test-token")


if __name__ == "__main__":
    unittest.main()
