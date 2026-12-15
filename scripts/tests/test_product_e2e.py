import io
import unittest
from unittest.mock import patch
from urllib.error import HTTPError

from scripts import product_e2e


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
