import base64
import json
import unittest

from scripts.real_provider_preflight import EXPECTED_SCOPE, REQUIRED, run, validate_claims, validate_config


class RealProviderPreflightTests(unittest.TestCase):
    def setUp(self):
        self.env = {
            "GHIF_VOXPIPE_BASE_URL": "https://voxpipe.example.test",
            "GHIF_VOXPIPE_OIDC_TOKEN_URL": "https://identity.example.test/oauth/token",
            "GHIF_VOXPIPE_OIDC_CLIENT_ID": "ghif-worker",
            "GHIF_VOXPIPE_OIDC_CLIENT_SECRET": "not-a-real-secret",
            "GHIF_VOXPIPE_OIDC_ISSUER": "https://identity.example.test/",
            "GHIF_VOXPIPE_OIDC_AUDIENCE": "voxpipe-api",
            "GHIF_VOXPIPE_OIDC_TENANT_ID": "11111111-1111-4111-8111-111111111111",
            "GHIF_VOXPIPE_OIDC_SCOPE": EXPECTED_SCOPE,
        }

    def claims(self):
        return {
            "iss": self.env["GHIF_VOXPIPE_OIDC_ISSUER"],
            "aud": [self.env["GHIF_VOXPIPE_OIDC_AUDIENCE"]],
            "tenant_id": self.env["GHIF_VOXPIPE_OIDC_TENANT_ID"],
            "scope": EXPECTED_SCOPE,
            "exp": 2000,
            "nbf": 900,
            "azp": self.env["GHIF_VOXPIPE_OIDC_CLIENT_ID"],
        }

    def test_complete_config_is_accepted(self):
        self.assertEqual(validate_config(self.env), [])

    def test_missing_and_http_configuration_fail_closed(self):
        env = dict(self.env)
        env.pop("GHIF_VOXPIPE_OIDC_CLIENT_SECRET")
        env["GHIF_VOXPIPE_BASE_URL"] = "http://voxpipe.example.test"
        invalid = validate_config(env)
        self.assertIn("GHIF_VOXPIPE_OIDC_CLIENT_SECRET", invalid)
        self.assertIn("GHIF_VOXPIPE_BASE_URL", invalid)

    def test_exact_identity_scope_and_time_claims_are_required(self):
        claims = self.claims()
        validate_claims(claims, self.env, now=1000)
        for key, value in [
            ("iss", "https://wrong.example.test/"),
            ("tenant_id", "22222222-2222-4222-8222-222222222222"),
            ("scope", "ingestion:read ingestion:write"),
            ("exp", 1050),
            ("nbf", 1040),
            ("azp", "other-client"),
        ]:
            changed = dict(claims)
            changed[key] = value
            with self.assertRaises(ValueError, msg=key):
                validate_claims(changed, self.env, now=1000)

    def test_token_claims_decoder_rejects_malformed_jwt(self):
        from scripts.real_provider_preflight import decode_claims
        with self.assertRaises(ValueError):
            decode_claims("not-a-jwt")

    def test_preflight_does_not_echo_secret_values(self):
        code, result = run({**self.env, "GHIF_VOXPIPE_BASE_URL": "http://insecure.example.test"})
        rendered = json.dumps(result)
        self.assertEqual(code, 2)
        self.assertNotIn(self.env["GHIF_VOXPIPE_OIDC_CLIENT_SECRET"], rendered)


if __name__ == "__main__":
    unittest.main()
