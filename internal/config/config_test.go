package config

import (
	"encoding/base64"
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

func TestAuthIsDisabledByDefault(t *testing.T) {
	cfg, err := Load(func(string) string { return "" })
	if err != nil {
		t.Fatal(err)
	}
	if cfg.AuthEnabled || cfg.OTPProvider != "disabled" {
		t.Fatalf("auth must be disabled by default: %+v", cfg)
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
		"GHIF_AUTH_ENABLED":                  "true",
		"GHIF_DATABASE_URL":                  "postgres://test:test@localhost:5432/ghif?sslmode=disable",
		"GHIF_AUTH_OTP_PEPPER":               base64.StdEncoding.EncodeToString(make([]byte, 32)),
		"GHIF_AUTH_REFRESH_PEPPER":           base64.StdEncoding.EncodeToString(make([]byte, 32)),
		"GHIF_AUTH_ACCESS_TOKEN_PRIVATE_KEY": base64.StdEncoding.EncodeToString(make([]byte, 32)),
		"GHIF_AUTH_ACCESS_TOKEN_KEY_ID":      "key-test",
		"GHIF_AUTH_ISSUER":                   "ghif-test",
		"GHIF_AUTH_AUDIENCE":                 "ghif-api-test",
		"GHIF_OTP_PROVIDER":                  "kavenegar",
		"GHIF_KAVENEGAR_API_KEY":             "test-owner-key",
		"GHIF_KAVENEGAR_TEMPLATE":            "test-owner-template",
	}
	cfg, err := Load(func(key string) string { return values[key] })
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.AuthEnabled || len(cfg.OTPPepper) != 32 || len(cfg.RefreshTokenPepper) != 32 || len(cfg.AccessTokenPrivateKey) != 64 {
		t.Fatalf("identity configuration was not loaded: %+v", cfg)
	}
}


func TestRecordingLimitsDefaultsAndValidation(t *testing.T) {
	cfg, err := Load(func(string) string { return "" })
	if err != nil {
		t.Fatal(err)
	}
	if cfg.RecordingMaxBytes != 512<<20 || cfg.RecordingPartBytes != 8<<20 || cfg.RecordingMaxParts != 64 {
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
}
