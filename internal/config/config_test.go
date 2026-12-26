package config

import (
	"bytes"
	"crypto/ed25519"
	"encoding/base64"
	"fmt"
	"log/slog"
	"testing"
	"time"
)

func TestLoadDefaults(t *testing.T) {
	cfg, err := Load(func(string) string { return "" })
	if err != nil {
		t.Fatal(err)
	}
	if cfg.HTTPAddr != ":8080" || cfg.ShutdownTimeout != 10*time.Second || cfg.LogLevel != slog.LevelInfo {
		t.Fatalf("unexpected defaults: %+v", cfg)
	}
	if cfg.RemoteVaultAPIEnabled {
		t.Fatal("Remote Vault API must be disabled by default")
	}
	if cfg.RemoteVaultAlertWebhookURL != "" || len(cfg.RemoteVaultAlertWebhookSecret) != 0 {
		t.Fatal("Remote Vault alert delivery must be disabled by default")
	}
	if cfg.MobileTelemetryEnabled {
		t.Fatal("mobile telemetry must be disabled by default")
	}
	if cfg.PushTokenAPIEnabled || len(cfg.PushTokenEncryptionKey) != 0 {
		t.Fatal("push-token API and encryption key must remain unset by default")
	}
	if cfg.DatabaseConfigured() || cfg.StorageConfigured() {
		t.Fatal("unset dependencies must remain optional")
	}
}

func TestLoadEnvironment(t *testing.T) {
	values := map[string]string{"GHIF_HTTP_ADDR": "127.0.0.1:9090", "GHIF_SHUTDOWN_TIMEOUT": "3s", "GHIF_LOG_LEVEL": "DEBUG"}
	cfg, err := Load(func(key string) string { return values[key] })
	if err != nil {
		t.Fatal(err)
	}
	if cfg.HTTPAddr != "127.0.0.1:9090" || cfg.ShutdownTimeout != 3*time.Second || cfg.LogLevel != slog.LevelDebug {
		t.Fatalf("unexpected config: %+v", cfg)
	}
}

func TestLoadRejectsInvalidConfiguration(t *testing.T) {
	tests := []struct {
		name   string
		values map[string]string
	}{
		{name: "empty address", values: map[string]string{"GHIF_HTTP_ADDR": " "}},
		{name: "invalid timeout", values: map[string]string{"GHIF_SHUTDOWN_TIMEOUT": "later"}},
		{name: "zero timeout", values: map[string]string{"GHIF_SHUTDOWN_TIMEOUT": "0s"}},
		{name: "invalid log level", values: map[string]string{"GHIF_LOG_LEVEL": "trace"}},
		{name: "partial storage", values: map[string]string{"GHIF_S3_ENDPOINT": "localhost:9000"}},
		{name: "invalid storage ssl", values: map[string]string{"GHIF_S3_ENDPOINT": "localhost:9000", "GHIF_S3_ACCESS_KEY": "local", "GHIF_S3_SECRET_KEY": "secret", "GHIF_S3_USE_SSL": "sometimes"}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			_, err := Load(func(key string) string { return test.values[key] })
			if err == nil {
				t.Fatal("expected invalid configuration to fail")
			}
		})
	}
}

func TestLoadStorageConfiguration(t *testing.T) {
	values := map[string]string{"GHIF_S3_ENDPOINT": "localhost:9000", "GHIF_S3_ACCESS_KEY": "local", "GHIF_S3_SECRET_KEY": "local-secret", "GHIF_S3_USE_SSL": "true"}
	cfg, err := Load(func(k string) string { return values[k] })
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.StorageConfigured() || !cfg.S3UseSSL {
		t.Fatalf("storage config not loaded: %+v", cfg)
	}
}

func TestTombstoneRegisterRequiresCompleteOwnerConfiguration(t *testing.T) {
	values := map[string]string{
		"GHIF_TOMBSTONE_REGISTER_PATH": "/var/lib/ghif/tombstones.jsonl",
	}
	if _, err := Load(func(key string) string { return values[key] }); err == nil {
		t.Fatal("tombstone register path without signing and identifier keys must be rejected")
	}
	values["GHIF_TOMBSTONE_SIGNING_PRIVATE_KEY"] = base64.StdEncoding.EncodeToString(make([]byte, 32))
	if _, err := Load(func(key string) string { return values[key] }); err == nil {
		t.Fatal("missing identifier HMAC key must be rejected")
	}
}

func TestTombstoneRegisterLoadsOwnerProvidedKeys(t *testing.T) {
	values := map[string]string{
		"GHIF_TOMBSTONE_REGISTER_PATH":       " /var/lib/ghif/tombstones.jsonl ",
		"GHIF_TOMBSTONE_SIGNING_PRIVATE_KEY": base64.StdEncoding.EncodeToString(make([]byte, 32)),
		"GHIF_TOMBSTONE_IDENTIFIER_HMAC_KEY": base64.StdEncoding.EncodeToString(make([]byte, 32)),
	}
	cfg, err := Load(func(key string) string { return values[key] })
	if err != nil {
		t.Fatal(err)
	}
	if cfg.TombstoneRegisterPath != "/var/lib/ghif/tombstones.jsonl" ||
		len(cfg.TombstoneSigningPrivateKey) != 32 || len(cfg.TombstoneIdentifierHMACKey) != 32 {
		t.Fatal("owner-provided tombstone register configuration was not loaded")
	}
}

func validLocalAuthEnvironment() map[string]string {
	secret := base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{0x42}, 32))
	return map[string]string{
		"GHIF_RUNTIME_MODE":                  "local",
		"GHIF_AUTH_ENABLED":                  "true",
		"GHIF_DATABASE_URL":                  "postgres://ghif:local-password@ghif-postgres:5432/ghif?sslmode=disable",
		"GHIF_AUTH_OTP_PEPPER":               secret,
		"GHIF_AUTH_REFRESH_PEPPER":           secret,
		"GHIF_AUTH_ACCESS_TOKEN_PRIVATE_KEY": secret,
		"GHIF_AUTH_ACCESS_TOKEN_KEY_ID":      "local-v1",
		"GHIF_AUTH_ISSUER":                   "ghif-local",
		"GHIF_AUTH_AUDIENCE":                 "ghif-mobile-client",
		"GHIF_OTP_PROVIDER":                  "local",
		"GHIF_LOCAL_OTP_FILE":                "/run/ghif-dev/otp.json",
	}
}

func TestLocalOTPProviderRequiresLocalRuntimeAndPrivateSinkPath(t *testing.T) {
	values := validLocalAuthEnvironment()
	cfg, err := Load(func(key string) string { return values[key] })
	if err != nil {
		t.Fatal(err)
	}
	if cfg.RuntimeMode != "local" || cfg.OTPProvider != "local" ||
		cfg.LocalOTPFile != "/run/ghif-dev/otp.json" || !cfg.AuthEnabled {
		t.Fatal("local OTP delivery configuration was not loaded")
	}

	invalid := []struct {
		name   string
		mutate func(map[string]string)
	}{
		{name: "outside local runtime", mutate: func(v map[string]string) { v["GHIF_RUNTIME_MODE"] = "production" }},
		{name: "missing runtime mode", mutate: func(v map[string]string) { delete(v, "GHIF_RUNTIME_MODE") }},
		{name: "arbitrary output path", mutate: func(v map[string]string) { v["GHIF_LOCAL_OTP_FILE"] = "/tmp/otp.json" }},
		{name: "mixed kavenegar credentials", mutate: func(v map[string]string) { v["GHIF_KAVENEGAR_API_KEY"] = "must-not-be-used" }},
		{name: "auth disabled", mutate: func(v map[string]string) { v["GHIF_AUTH_ENABLED"] = "false" }},
	}
	for _, test := range invalid {
		t.Run(test.name, func(t *testing.T) {
			values := validLocalAuthEnvironment()
			test.mutate(values)
			if _, err := Load(func(key string) string { return values[key] }); err == nil {
				t.Fatal("invalid local OTP configuration must be rejected")
			}
		})
	}
}

func TestLocalOTPSinkPathRequiresLocalProvider(t *testing.T) {
	values := validLocalAuthEnvironment()
	values["GHIF_OTP_PROVIDER"] = "disabled"
	if _, err := Load(func(key string) string { return values[key] }); err == nil {
		t.Fatal("local OTP file path must not be accepted by a non-local provider")
	}
}

func TestAuthIsDisabledByDefault(t *testing.T) {
	cfg, err := Load(func(string) string { return "" })
	if err != nil {
		t.Fatal(err)
	}
	if cfg.AuthEnabled || cfg.OTPProvider != "disabled" {
		t.Fatalf("auth must be disabled by default: %+v", cfg)
	}
}

func TestMobileTelemetryRequiresAuth(t *testing.T) {
	values := map[string]string{"GHIF_MOBILE_TELEMETRY_ENABLED": "true"}
	if _, err := Load(func(key string) string { return values[key] }); err == nil {
		t.Fatal("mobile telemetry must require explicit authentication configuration")
	}
	values["GHIF_MOBILE_TELEMETRY_ENABLED"] = "sometimes"
	if _, err := Load(func(key string) string { return values[key] }); err == nil {
		t.Fatal("invalid mobile telemetry opt-in value must be rejected")
	}
}

func TestTelemetryOperatorKeyRequiresCanonicalBase64URL32Bytes(t *testing.T) {
	valid := base64.RawURLEncoding.EncodeToString(bytes.Repeat([]byte{0x61}, 32))
	cfg, err := Load(func(key string) string {
		if key == "GHIF_TELEMETRY_OPERATOR_KEY" {
			return valid
		}
		return ""
	})
	if err != nil || len(cfg.TelemetryOperatorKey) != 32 {
		t.Fatalf("valid operator key was not loaded: len=%d err=%v", len(cfg.TelemetryOperatorKey), err)
	}

	for _, invalid := range []string{"not-base64url", base64.RawURLEncoding.EncodeToString(bytes.Repeat([]byte{0x61}, 31)), base64.URLEncoding.EncodeToString(bytes.Repeat([]byte{0x61}, 32))} {
		t.Run(fmt.Sprintf("invalid_%d", len(invalid)), func(t *testing.T) {
			_, loadErr := Load(func(key string) string {
				if key == "GHIF_TELEMETRY_OPERATOR_KEY" {
					return invalid
				}
				return ""
			})
			if loadErr == nil {
				t.Fatal("invalid operator key must be rejected")
			}
		})
	}
}

func TestRemoteVaultAPIRequiresAuth(t *testing.T) {
	values := map[string]string{"GHIF_REMOTE_VAULT_API_ENABLED": "true"}
	if _, err := Load(func(key string) string { return values[key] }); err == nil {
		t.Fatal("Remote Vault adapter must require explicit authentication configuration")
	}
	values["GHIF_REMOTE_VAULT_API_ENABLED"] = "sometimes"
	if _, err := Load(func(key string) string { return values[key] }); err == nil {
		t.Fatal("invalid Remote Vault opt-in value must be rejected")
	}
}

func TestAuthRequiresOwnerConfiguration(t *testing.T) {
	values := map[string]string{"GHIF_AUTH_ENABLED": "true"}
	if _, err := Load(func(key string) string { return values[key] }); err == nil {
		t.Fatal("auth must require PostgreSQL")
	}
	values["GHIF_DATABASE_URL"] = "postgres://test:test@localhost:5432/ghif?sslmode=disable"
	if _, err := Load(func(key string) string { return values[key] }); err == nil {
		t.Fatal("auth must require owner-supplied secrets and provider configuration")
	}
}

func TestAuthLoadsOwnerProvidedConfiguration(t *testing.T) {
	values := map[string]string{
		"GHIF_RUNTIME_MODE":                       "production",
		"GHIF_AUTH_ENABLED":                       "true",
		"GHIF_AUTH_JWKS_URL":                      "https://issuer.example.invalid/.well-known/jwks.json",
		"GHIF_REMOTE_VAULT_API_ENABLED":           "true",
		"GHIF_REMOTE_VAULT_ALERT_WEBHOOK_URL":     "https://alerts.example.invalid/ghif/security",
		"GHIF_REMOTE_VAULT_ALERT_WEBHOOK_SECRET":  base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{0x71}, 32)),
		"GHIF_MOBILE_TELEMETRY_ENABLED":           "true",
		"GHIF_TELEMETRY_OPERATOR_KEY":             base64.RawURLEncoding.EncodeToString(bytes.Repeat([]byte{0x51}, 32)),
		"GHIF_REMOTE_VAULT_CURSOR_KEYS":           "cursor-2026:" + base64.StdEncoding.EncodeToString(make([]byte, 32)),
		"GHIF_REMOTE_VAULT_CURSOR_ACTIVE_KEY_ID":  "cursor-2026",
		"GHIF_REMOTE_VAULT_RECEIPT_ACTIVE_KEY_ID": "receipt-2026",
		"GHIF_REMOTE_VAULT_RECEIPT_KEYS":          "receipt-old:" + base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{0x31}, 32)) + ";receipt-2026:" + base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{0x41}, 32)),
		"GHIF_DATABASE_URL":                       "postgres://test:test@localhost:5432/ghif?sslmode=disable",
		"GHIF_AUTH_OTP_PEPPER":                    base64.StdEncoding.EncodeToString(make([]byte, 32)),
		"GHIF_AUTH_REFRESH_PEPPER":                base64.StdEncoding.EncodeToString(make([]byte, 32)),
		"GHIF_AUTH_ACCESS_TOKEN_PRIVATE_KEY":      base64.StdEncoding.EncodeToString(make([]byte, 32)),
		"GHIF_AUTH_ACCESS_TOKEN_KEY_ID":           "key-test",
		"GHIF_AUTH_ISSUER":                        "ghif-test",
		"GHIF_AUTH_AUDIENCE":                      "ghif-api-test",
		"GHIF_OTP_PROVIDER":                       "kavenegar",
		"GHIF_KAVENEGAR_API_KEY":                  "test-owner-key",
		"GHIF_KAVENEGAR_TEMPLATE":                 "test-owner-template",
	}
	cfg, err := Load(func(key string) string { return values[key] })
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.AuthEnabled || !cfg.RemoteVaultAPIEnabled || !cfg.MobileTelemetryEnabled || len(cfg.TelemetryOperatorKey) != 32 || len(cfg.OTPPepper) != 32 || len(cfg.RefreshTokenPepper) != 32 || len(cfg.AccessTokenPrivateKey) != 64 {
		t.Fatalf("identity configuration was not loaded: %+v", cfg)
	}
	if cfg.RuntimeMode != "production" || cfg.AuthJWKSURL != values["GHIF_AUTH_JWKS_URL"] ||
		cfg.AuthJWKSCacheTTL != 2*time.Minute || cfg.AuthJWKSMaxStale != 10*time.Minute ||
		cfg.AuthJWKSFetchTimeout != 3*time.Second || cfg.AuthJWKSRefreshCooldown != 5*time.Second ||
		cfg.AuthJWKSMaxResponseBytes != 64<<10 {
		t.Fatalf("trusted JWKS production configuration was not loaded with bounded defaults: %+v", cfg)
	}
	activePublicKey := cfg.AccessTokenPrivateKey.Public().(ed25519.PublicKey)
	if cfg.AccessTokenKeyID != "key-test" || len(cfg.AccessTokenVerifyPublicKeys) != 1 ||
		!bytes.Equal(cfg.AccessTokenVerifyPublicKeys["key-test"], activePublicKey) {
		t.Fatalf("active signing key and public verification key were not loaded: active=%q keys=%d", cfg.AccessTokenKeyID, len(cfg.AccessTokenVerifyPublicKeys))
	}
	if cfg.RemoteVaultCursorActiveKeyID != "cursor-2026" || len(cfg.RemoteVaultCursorKeys["cursor-2026"]) != 32 {
		t.Fatalf("Remote Vault cursor keyring was not loaded: active=%q keys=%v", cfg.RemoteVaultCursorActiveKeyID, len(cfg.RemoteVaultCursorKeys))
	}
	if cfg.RemoteVaultAlertWebhookURL != values["GHIF_REMOTE_VAULT_ALERT_WEBHOOK_URL"] || len(cfg.RemoteVaultAlertWebhookSecret) != 32 {
		t.Fatal("Remote Vault alert webhook configuration was not loaded")
	}
	if cfg.RemoteVaultReceiptActiveKeyID != "receipt-2026" || len(cfg.RemoteVaultReceiptHMACKey) != 32 ||
		len(cfg.RemoteVaultReceiptKeys) != 2 || !bytes.Equal(cfg.RemoteVaultReceiptHMACKey, bytes.Repeat([]byte{0x41}, 32)) ||
		!bytes.Equal(cfg.RemoteVaultReceiptKeys["receipt-old"], bytes.Repeat([]byte{0x31}, 32)) {
		t.Fatalf("Remote Vault receipt HMAC keyring was not loaded: active=%q keys=%d", cfg.RemoteVaultReceiptActiveKeyID, len(cfg.RemoteVaultReceiptKeys))
	}
	invalidAlertConfigurations := map[string]func(map[string]string){
		"insecure URL": func(v map[string]string) {
			v["GHIF_REMOTE_VAULT_ALERT_WEBHOOK_URL"] = "http://alerts.example.invalid/ghif"
		},
		"URL query": func(v map[string]string) {
			v["GHIF_REMOTE_VAULT_ALERT_WEBHOOK_URL"] = "https://alerts.example.invalid/ghif?token=secret"
		},
		"missing URL":      func(v map[string]string) { delete(v, "GHIF_REMOTE_VAULT_ALERT_WEBHOOK_URL") },
		"missing secret":   func(v map[string]string) { delete(v, "GHIF_REMOTE_VAULT_ALERT_WEBHOOK_SECRET") },
		"invalid secret":   func(v map[string]string) { v["GHIF_REMOTE_VAULT_ALERT_WEBHOOK_SECRET"] = "not-base64" },
		"adapter disabled": func(v map[string]string) { v["GHIF_REMOTE_VAULT_API_ENABLED"] = "false" },
	}
	for name, mutate := range invalidAlertConfigurations {
		t.Run("alert webhook "+name, func(t *testing.T) {
			candidate := make(map[string]string, len(values))
			for key, value := range values {
				candidate[key] = value
			}
			mutate(candidate)
			if _, loadErr := Load(func(key string) string { return candidate[key] }); loadErr == nil {
				t.Fatal("invalid Remote Vault alert webhook configuration must be rejected")
			}
		})
	}

	invalidJWKSConfigurations := map[string]func(map[string]string){
		"missing trusted URL":        func(v map[string]string) { delete(v, "GHIF_AUTH_JWKS_URL") },
		"non-HTTPS trusted URL":    func(v map[string]string) { v["GHIF_AUTH_JWKS_URL"] = "http://issuer.example.invalid/jwks.json" },
		"trusted URL query":        func(v map[string]string) { v["GHIF_AUTH_JWKS_URL"] = "https://issuer.example.invalid/jwks.json?token=secret" },
		"trusted URL userinfo":     func(v map[string]string) { v["GHIF_AUTH_JWKS_URL"] = "https://user:secret@issuer.example.invalid/jwks.json" },
		"invalid cache TTL":        func(v map[string]string) { v["GHIF_AUTH_JWKS_CACHE_TTL"] = "0s" },
		"stale window below cache TTL": func(v map[string]string) { v["GHIF_AUTH_JWKS_MAX_STALE"] = "1m" },
		"fetch timeout above bound":    func(v map[string]string) { v["GHIF_AUTH_JWKS_FETCH_TIMEOUT"] = "20s" },
		"response limit below bound":   func(v map[string]string) { v["GHIF_AUTH_JWKS_MAX_RESPONSE_BYTES"] = "512" },
	}
	for name, mutate := range invalidJWKSConfigurations {
		t.Run("trusted JWKS "+name, func(t *testing.T) {
			candidate := make(map[string]string, len(values))
			for key, value := range values {
				candidate[key] = value
			}
			mutate(candidate)
			if _, loadErr := Load(func(key string) string { return candidate[key] }); loadErr == nil {
				t.Fatal("invalid production trusted JWKS configuration must be rejected")
			}
		})
	}

	delete(values, "GHIF_REMOTE_VAULT_CURSOR_KEYS")
	if _, err = Load(func(key string) string { return values[key] }); err == nil {
		t.Fatal("Remote Vault must reject startup without an owner-provided cursor AEAD keyring")
	}
	values["GHIF_REMOTE_VAULT_CURSOR_KEYS"] = "cursor-2026:" + base64.StdEncoding.EncodeToString(make([]byte, 32))
	delete(values, "GHIF_REMOTE_VAULT_RECEIPT_KEYS")
	if _, err = Load(func(key string) string { return values[key] }); err == nil {
		t.Fatal("Remote Vault must reject startup without a dedicated receipt HMAC keyring")
	}
	values["GHIF_REMOTE_VAULT_RECEIPT_KEYS"] = "receipt-2026:" + base64.StdEncoding.EncodeToString(make([]byte, 32))
	delete(values, "GHIF_TELEMETRY_OPERATOR_KEY")
	if _, err = Load(func(key string) string { return values[key] }); err == nil {
		t.Fatal("mobile telemetry must reject startup without its dedicated operator KPI key")
	}
}

func TestRecordingLimitsDefaultsAndValidation(t *testing.T) {
	cfg, err := Load(func(string) string { return "" })
	if err != nil {
		t.Fatal(err)
	}
	if cfg.RecordingMaxBytes != 512<<20 || cfg.RecordingMaxStagedBytesPerUser != 3*(512<<20) ||
		cfg.RecordingPartBytes != 8<<20 || cfg.RecordingMaxParts != 64 {
		t.Fatalf("unexpected recording size defaults: %+v", cfg)
	}
	if cfg.RecordingSessionTTL != 24*time.Hour || cfg.RecordingRetention != 90*24*time.Hour || cfg.RecordingMaxDuration != 4*time.Hour {
		t.Fatalf("unexpected recording duration defaults: %+v", cfg)
	}
	values := map[string]string{
		"GHIF_RECORDING_MAX_BYTES":  "10",
		"GHIF_RECORDING_PART_BYTES": "8",
		"GHIF_RECORDING_MAX_PARTS":  "1",
	}
	if _, err = Load(func(key string) string { return values[key] }); err == nil {
		t.Fatal("inconsistent max bytes / part size / part count must be rejected")
	}
	quotaValues := map[string]string{
		"GHIF_RECORDING_MAX_BYTES":                 "100",
		"GHIF_RECORDING_PART_BYTES":                "16",
		"GHIF_RECORDING_MAX_PARTS":                 "7",
		"GHIF_RECORDING_MAX_STAGED_BYTES_PER_USER": "99",
	}
	if _, err = Load(func(key string) string { return quotaValues[key] }); err == nil {
		t.Fatal("per-user staged quota below one maximum-sized upload must be rejected")
	}
	quotaValues["GHIF_RECORDING_MAX_STAGED_BYTES_PER_USER"] = "300"
	cfg, err = Load(func(key string) string { return quotaValues[key] })
	if err != nil || cfg.RecordingMaxStagedBytesPerUser != 300 {
		t.Fatalf("explicit per-user staged quota was not loaded: cfg=%+v err=%v", cfg, err)
	}
}

func TestProcessingIsDisabledWithoutProviderCredentialsByDefault(t *testing.T) {
	cfg, err := Load(func(string) string { return "" })
	if err != nil {
		t.Fatal(err)
	}
	if cfg.ProcessingEnabled || cfg.ProcessingConcurrency != 1 || cfg.WorkerHTTPAddr != ":8081" {
		t.Fatalf("unexpected processing defaults: %+v", cfg)
	}
	if cfg.VoxPipeClientSecret != "" || cfg.VoxPipeTenantID != "" {
		t.Fatal("disabled processing must not require or invent provider credentials")
	}
}

func TestProcessingRequiresExplicitTenantScopedOIDCConfiguration(t *testing.T) {
	values := map[string]string{"GHIF_PROCESSING_ENABLED": "true"}
	if _, err := Load(func(key string) string { return values[key] }); err == nil {
		t.Fatal("processing must require PostgreSQL and object storage")
	}
	values["GHIF_DATABASE_URL"] = "postgres://test:test@localhost:5432/ghif?sslmode=disable"
	values["GHIF_S3_ENDPOINT"] = "localhost:9000"
	values["GHIF_S3_ACCESS_KEY"] = "local"
	values["GHIF_S3_SECRET_KEY"] = "secret"
	if _, err := Load(func(key string) string { return values[key] }); err == nil {
		t.Fatal("processing must require an explicit VoxPipe OIDC tenant mapping")
	}
}

func TestProcessingLoadsLeastPrivilegeTenantScopedOIDCConfiguration(t *testing.T) {
	values := validProcessingEnvironment()
	cfg, err := Load(func(key string) string { return values[key] })
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.ProcessingEnabled || cfg.ProcessingConcurrency != 1 || cfg.ProcessingLeaseDuration != 15*time.Minute {
		t.Fatalf("processing runtime settings were not loaded: %+v", cfg)
	}
	if cfg.VoxPipeTenantID != "8d20a4e1-4d6b-4c4a-9c2a-8b2f3e6d5a10" ||
		cfg.VoxPipeScope != "ingestion:read ingestion:write transcript:result:read" || cfg.VoxPipeClientID != "ghif-worker-test" {
		t.Fatalf("tenant-scoped VoxPipe settings were not loaded: %+v", cfg)
	}
}

func TestProcessingLoadsLocalEphemeralVoxPipeCredential(t *testing.T) {
	values := validProcessingEnvironment()
	for _, key := range []string{
		"GHIF_VOXPIPE_OIDC_TOKEN_URL", "GHIF_VOXPIPE_OIDC_CLIENT_ID",
		"GHIF_VOXPIPE_OIDC_CLIENT_SECRET", "GHIF_VOXPIPE_OIDC_ISSUER",
		"GHIF_VOXPIPE_OIDC_AUDIENCE", "GHIF_VOXPIPE_OIDC_TENANT_ID",
	} {
		delete(values, key)
	}
	values["GHIF_RUNTIME_MODE"] = "local"
	values["GHIF_VOXPIPE_BASE_URL"] = "http://voxpipe-api:8080"
	values["GHIF_VOXPIPE_LOCAL_BEARER_TOKEN"] = "ephemeral-local-token-with-at-least-32-bytes"
	values["GHIF_VOXPIPE_LOCAL_TENANT_ID"] = "11111111-1111-4111-8111-111111111111"
	cfg, err := Load(func(key string) string { return values[key] })
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.VoxPipeLocalMode || cfg.VoxPipeTenantID != values["GHIF_VOXPIPE_LOCAL_TENANT_ID"] {
		t.Fatal("local VoxPipe credential mode or explicit tenant mapping was not loaded")
	}
}

func TestProcessingRejectsLocalVoxPipeCredentialOutsideLocalRuntime(t *testing.T) {
	values := validProcessingEnvironment()
	values["GHIF_VOXPIPE_LOCAL_BEARER_TOKEN"] = "ephemeral-local-token-with-at-least-32-bytes"
	values["GHIF_VOXPIPE_LOCAL_TENANT_ID"] = "11111111-1111-4111-8111-111111111111"
	if _, err := Load(func(key string) string { return values[key] }); err == nil {
		t.Fatal("local static VoxPipe credentials must be rejected outside local runtime")
	}
}

func TestProcessingAllowsExplicitE2EFaultProxyForLocalVoxPipeCredential(t *testing.T) {
	values := validProcessingEnvironment()
	for _, key := range []string{
		"GHIF_VOXPIPE_OIDC_TOKEN_URL", "GHIF_VOXPIPE_OIDC_CLIENT_ID",
		"GHIF_VOXPIPE_OIDC_CLIENT_SECRET", "GHIF_VOXPIPE_OIDC_ISSUER",
		"GHIF_VOXPIPE_OIDC_AUDIENCE", "GHIF_VOXPIPE_OIDC_TENANT_ID",
	} {
		delete(values, key)
	}
	values["GHIF_RUNTIME_MODE"] = "local"
	values["GHIF_PRODUCT_E2E"] = "1"
	values["GHIF_VOXPIPE_BASE_URL"] = "http://voxpipe-fault-proxy:8080"
	values["GHIF_VOXPIPE_LOCAL_BEARER_TOKEN"] = "ephemeral-local-token-with-at-least-32-bytes"
	values["GHIF_VOXPIPE_LOCAL_TENANT_ID"] = "11111111-1111-4111-8111-111111111111"
	cfg, err := Load(func(key string) string { return values[key] })
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.VoxPipeLocalMode || cfg.VoxPipeTenantID != values["GHIF_VOXPIPE_LOCAL_TENANT_ID"] {
		t.Fatal("explicit E2E fault proxy did not preserve local tenant-scoped authentication")
	}
}

func TestProcessingRejectsE2EFaultProxyWithoutExplicitE2EFlag(t *testing.T) {
	values := validProcessingEnvironment()
	for _, key := range []string{
		"GHIF_VOXPIPE_OIDC_TOKEN_URL", "GHIF_VOXPIPE_OIDC_CLIENT_ID",
		"GHIF_VOXPIPE_OIDC_CLIENT_SECRET", "GHIF_VOXPIPE_OIDC_ISSUER",
		"GHIF_VOXPIPE_OIDC_AUDIENCE", "GHIF_VOXPIPE_OIDC_TENANT_ID",
	} {
		delete(values, key)
	}
	values["GHIF_RUNTIME_MODE"] = "local"
	values["GHIF_VOXPIPE_BASE_URL"] = "http://voxpipe-fault-proxy:8080"
	values["GHIF_VOXPIPE_LOCAL_BEARER_TOKEN"] = "ephemeral-local-token-with-at-least-32-bytes"
	values["GHIF_VOXPIPE_LOCAL_TENANT_ID"] = "11111111-1111-4111-8111-111111111111"
	if _, err := Load(func(key string) string { return values[key] }); err == nil {
		t.Fatal("E2E fault proxy must be rejected without GHIF_PRODUCT_E2E=1")
	}
}

func TestProcessingRejectsLocalVoxPipeCredentialForNonProductHost(t *testing.T) {
	values := validProcessingEnvironment()
	for _, key := range []string{
		"GHIF_VOXPIPE_OIDC_TOKEN_URL", "GHIF_VOXPIPE_OIDC_CLIENT_ID",
		"GHIF_VOXPIPE_OIDC_CLIENT_SECRET", "GHIF_VOXPIPE_OIDC_ISSUER",
		"GHIF_VOXPIPE_OIDC_AUDIENCE", "GHIF_VOXPIPE_OIDC_TENANT_ID",
	} {
		delete(values, key)
	}
	values["GHIF_RUNTIME_MODE"] = "local"
	values["GHIF_PRODUCT_E2E"] = "1"
	values["GHIF_VOXPIPE_BASE_URL"] = "http://external.example.invalid:8080"
	values["GHIF_VOXPIPE_LOCAL_BEARER_TOKEN"] = "ephemeral-local-token-with-at-least-32-bytes"
	values["GHIF_VOXPIPE_LOCAL_TENANT_ID"] = "11111111-1111-4111-8111-111111111111"
	if _, err := Load(func(key string) string { return values[key] }); err == nil {
		t.Fatal("local static credentials must be bound to the private product service hostname")
	}
}

func TestProcessingAllowsOptionalOperatorManagedErasureScope(t *testing.T) {
	values := validProcessingEnvironment()
	values["GHIF_VOXPIPE_OIDC_SCOPE"] += " ingestion:erase"
	cfg, err := Load(func(key string) string { return values[key] })
	if err != nil {
		t.Fatalf("explicit erasure scope was rejected: %v", err)
	}
	if cfg.VoxPipeScope != "ingestion:read ingestion:write transcript:result:read ingestion:erase" {
		t.Fatal("explicit erasure scope was not retained")
	}
	values["GHIF_VOXPIPE_OIDC_SCOPE"] += " transcript:read"
	if _, err = Load(func(key string) string { return values[key] }); err == nil {
		t.Fatal("unapproved extra scope was accepted")
	}
}

func TestProcessingRejectsUnsafeTenantScopeAndLease(t *testing.T) {
	for name, mutate := range map[string]func(map[string]string){
		"extra transcript permission": func(values map[string]string) {
			values["GHIF_VOXPIPE_OIDC_SCOPE"] = "ingestion:read ingestion:write transcript:result:read transcript:read"
		},
		"lease shorter than provider timeout": func(values map[string]string) {
			values["GHIF_PROCESSING_LEASE_DURATION"] = "5m"
		},
		"concurrency above bound": func(values map[string]string) {
			values["GHIF_PROCESSING_CONCURRENCY"] = "9"
		},
		"invalid tenant id": func(values map[string]string) {
			values["GHIF_VOXPIPE_OIDC_TENANT_ID"] = "not-a-uuid"
		},
	} {
		t.Run(name, func(t *testing.T) {
			values := validProcessingEnvironment()
			mutate(values)
			if _, err := Load(func(key string) string { return values[key] }); err == nil {
				t.Fatal("expected unsafe processing configuration to fail")
			}
		})
	}
}

func validProcessingEnvironment() map[string]string {
	return map[string]string{
		"GHIF_PROCESSING_ENABLED":         "true",
		"GHIF_DATABASE_URL":               "postgres://test:test@localhost:5432/ghif?sslmode=disable",
		"GHIF_S3_ENDPOINT":                "localhost:9000",
		"GHIF_S3_ACCESS_KEY":              "local",
		"GHIF_S3_SECRET_KEY":              "secret",
		"GHIF_VOXPIPE_BASE_URL":           "https://voxpipe.example.invalid",
		"GHIF_VOXPIPE_OIDC_TOKEN_URL":     "https://identity.example.invalid/oauth/token",
		"GHIF_VOXPIPE_OIDC_CLIENT_ID":     "ghif-worker-test",
		"GHIF_VOXPIPE_OIDC_CLIENT_SECRET": "test-client-secret",
		"GHIF_VOXPIPE_OIDC_ISSUER":        "https://identity.example.invalid/",
		"GHIF_VOXPIPE_OIDC_AUDIENCE":      "voxpipe-api",
		"GHIF_VOXPIPE_OIDC_TENANT_ID":     "8d20a4e1-4d6b-4c4a-9c2a-8b2f3e6d5a10",
		"GHIF_VOXPIPE_OIDC_SCOPE":         "ingestion:read ingestion:write transcript:result:read",
	}
}

func TestAuthLoadsActiveSigningKeyAndPublicVerificationSet(t *testing.T) {
	oldPrivate := ed25519.NewKeyFromSeed(bytes.Repeat([]byte{0x11}, ed25519.SeedSize))
	newPrivate := ed25519.NewKeyFromSeed(bytes.Repeat([]byte{0x22}, ed25519.SeedSize))
	oldPublic := oldPrivate.Public().(ed25519.PublicKey)
	newPublic := newPrivate.Public().(ed25519.PublicKey)
	values := map[string]string{
		"GHIF_AUTH_ENABLED":                  "true",
		"GHIF_DATABASE_URL":                  "postgres://test:test@localhost:5432/ghif?sslmode=disable",
		"GHIF_AUTH_OTP_PEPPER":               base64.StdEncoding.EncodeToString(make([]byte, 32)),
		"GHIF_AUTH_REFRESH_PEPPER":           base64.StdEncoding.EncodeToString(make([]byte, 32)),
		"GHIF_AUTH_ACCESS_TOKEN_PRIVATE_KEY": base64.StdEncoding.EncodeToString(newPrivate.Seed()),
		"GHIF_AUTH_ACCESS_TOKEN_KEY_ID":      "key-new",
		"GHIF_AUTH_ACCESS_TOKEN_VERIFY_KEYS": "key-old:" + base64.StdEncoding.EncodeToString(oldPublic) + ";key-new:" + base64.StdEncoding.EncodeToString(newPublic),
		"GHIF_AUTH_ISSUER":                   "https://identity.example.test",
		"GHIF_AUTH_AUDIENCE":                 "remote-vault-api",
		"GHIF_OTP_PROVIDER":                  "kavenegar",
		"GHIF_KAVENEGAR_API_KEY":             "test-owner-key",
		"GHIF_KAVENEGAR_TEMPLATE":            "test-owner-template",
	}
	cfg, err := Load(func(key string) string { return values[key] })
	if err != nil {
		t.Fatal(err)
	}
	if cfg.AccessTokenKeyID != "key-new" || !bytes.Equal(cfg.AccessTokenPrivateKey, newPrivate) {
		t.Fatal("active signing private key was not loaded")
	}
	if len(cfg.AccessTokenVerifyPublicKeys) != 2 ||
		!bytes.Equal(cfg.AccessTokenVerifyPublicKeys["key-old"], oldPublic) ||
		!bytes.Equal(cfg.AccessTokenVerifyPublicKeys["key-new"], newPublic) {
		t.Fatalf("public-only overlap key set not loaded: %+v", cfg.AccessTokenVerifyPublicKeys)
	}
}

func TestAuthRejectsInvalidAccessTokenVerificationKeySetConfiguration(t *testing.T) {
	activePrivate := ed25519.NewKeyFromSeed(bytes.Repeat([]byte{0x22}, ed25519.SeedSize))
	activePublic := activePrivate.Public().(ed25519.PublicKey)
	otherPrivate := ed25519.NewKeyFromSeed(bytes.Repeat([]byte{0x33}, ed25519.SeedSize))
	base := map[string]string{
		"GHIF_AUTH_ENABLED":                  "true",
		"GHIF_DATABASE_URL":                  "postgres://test:test@localhost:5432/ghif?sslmode=disable",
		"GHIF_AUTH_OTP_PEPPER":               base64.StdEncoding.EncodeToString(make([]byte, 32)),
		"GHIF_AUTH_REFRESH_PEPPER":           base64.StdEncoding.EncodeToString(make([]byte, 32)),
		"GHIF_AUTH_ACCESS_TOKEN_PRIVATE_KEY": base64.StdEncoding.EncodeToString(activePrivate.Seed()),
		"GHIF_AUTH_ACCESS_TOKEN_KEY_ID":      "key-new",
		"GHIF_AUTH_ACCESS_TOKEN_VERIFY_KEYS": "key-old:" + base64.StdEncoding.EncodeToString(otherPrivate.Public().(ed25519.PublicKey)) + ";key-new:" + base64.StdEncoding.EncodeToString(activePublic),
		"GHIF_AUTH_ISSUER":                   "ghif-test",
		"GHIF_AUTH_AUDIENCE":                 "ghif-api-test",
		"GHIF_OTP_PROVIDER":                  "kavenegar",
		"GHIF_KAVENEGAR_API_KEY":             "test-owner-key",
		"GHIF_KAVENEGAR_TEMPLATE":            "test-owner-template",
	}
	tests := []struct {
		name   string
		mutate func(map[string]string)
	}{
		{name: "active key missing", mutate: func(values map[string]string) {
			values["GHIF_AUTH_ACCESS_TOKEN_KEY_ID"] = "missing"
		}},
		{name: "duplicate key ID", mutate: func(values map[string]string) {
			values["GHIF_AUTH_ACCESS_TOKEN_VERIFY_KEYS"] += ";key-new:" + base64.StdEncoding.EncodeToString(activePublic)
		}},
		{name: "retired private key set rejected", mutate: func(values map[string]string) {
			values["GHIF_AUTH_ACCESS_TOKEN_KEYS"] = "key-old:" + base64.StdEncoding.EncodeToString(otherPrivate)
			values["GHIF_AUTH_ACCESS_TOKEN_ACTIVE_KEY_ID"] = "key-new"
		}},
		{name: "invalid public key length", mutate: func(values map[string]string) {
			values["GHIF_AUTH_ACCESS_TOKEN_VERIFY_KEYS"] = "key-new:" + base64.StdEncoding.EncodeToString([]byte("short"))
		}},
		{name: "active public key mismatch", mutate: func(values map[string]string) {
			values["GHIF_AUTH_ACCESS_TOKEN_VERIFY_KEYS"] = "key-new:" + base64.StdEncoding.EncodeToString(otherPrivate.Public().(ed25519.PublicKey))
		}},
		{name: "invalid active private key", mutate: func(values map[string]string) {
			values["GHIF_AUTH_ACCESS_TOKEN_PRIVATE_KEY"] = base64.StdEncoding.EncodeToString([]byte("short"))
		}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			values := make(map[string]string, len(base))
			for key, value := range base {
				values[key] = value
			}
			test.mutate(values)
			if _, err := Load(func(key string) string { return values[key] }); err == nil {
				t.Fatal("invalid access token verification configuration must fail closed")
			}
		})
	}
}

func TestParseRemoteVaultReceiptKeys(t *testing.T) {
	validOld := base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{0x31}, 32))
	validNew := base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{0x42}, 32))
	keys, err := parseRemoteVaultReceiptKeys("old-key:" + validOld + ";new-key:" + validNew)
	if err != nil || len(keys) != 2 || !bytes.Equal(keys["old-key"], bytes.Repeat([]byte{0x31}, 32)) ||
		!bytes.Equal(keys["new-key"], bytes.Repeat([]byte{0x42}, 32)) {
		t.Fatalf("valid receipt keyring was not parsed: keys=%d err=%v", len(keys), err)
	}
	invalid := []string{
		"",
		"missing-separator",
		"bad key:" + validNew,
		"duplicate:" + validOld + ";duplicate:" + validNew,
		"short:" + base64.StdEncoding.EncodeToString([]byte("short")),
		"one:" + validOld + ";two:" + validOld + ";three:" + validOld + ";four:" + validOld + ";five:" + validOld,
	}
	for _, value := range invalid {
		t.Run(fmt.Sprintf("invalid-%d", len(value)), func(t *testing.T) {
			if _, err := parseRemoteVaultReceiptKeys(value); err == nil {
				t.Fatal("invalid receipt keyring must be rejected")
			}
		})
	}
}

func TestPushTokenAPIRequiresAuthenticationAndEncryptionKey(t *testing.T) {
	tests := []struct {
		name   string
		values map[string]string
	}{
		{
			name:   "requires authentication",
			values: map[string]string{"GHIF_PUSH_TOKEN_API_ENABLED": "true"},
		},
		{
			name:   "requires encryption key",
			values: map[string]string{"GHIF_AUTH_ENABLED": "true", "GHIF_PUSH_TOKEN_API_ENABLED": "true"},
		},
		{
			name:   "rejects malformed encryption key",
			values: map[string]string{"GHIF_PUSH_TOKEN_ENCRYPTION_KEY": "not-base64"},
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			_, err := Load(func(key string) string { return test.values[key] })
			if err == nil {
				t.Fatal("expected invalid push-token configuration to fail")
			}
		})
	}
}
