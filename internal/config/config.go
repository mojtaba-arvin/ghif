package config

import (
	"bytes"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"log/slog"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

type Config struct {
	RuntimeMode     string
	LocalOTPFile    string
	HTTPAddr        string
	ShutdownTimeout time.Duration
	LogLevel        slog.Level
	DatabaseURL     string
	S3Endpoint      string
	S3AccessKey     string
	S3SecretKey     string
	S3Bucket        string
	S3Region        string
	S3UseSSL        bool

	AuthEnabled                   bool
	RemoteVaultAPIEnabled         bool
	MobileTelemetryEnabled        bool
	PushTokenAPIEnabled           bool
	PushTokenEncryptionKey        []byte
	TelemetryOperatorKey          []byte
	RemoteVaultCursorActiveKeyID  string
	RemoteVaultCursorKeys         map[string][]byte
	RemoteVaultReceiptActiveKeyID string
	RemoteVaultReceiptHMACKey     []byte
	RemoteVaultReceiptKeys        map[string][]byte
	RemoteVaultAlertWebhookURL    string
	RemoteVaultAlertWebhookSecret []byte
	OTPProvider                   string
	OTPPepper                     []byte
	RefreshTokenPepper            []byte
	AccessTokenPrivateKey         ed25519.PrivateKey
	AccessTokenKeyID              string
	AccessTokenVerifyPublicKeys   map[string]ed25519.PublicKey
	AuthIssuer                    string
	AuthAudience                  string
	AuthJWKSURL                   string
	AuthJWKSCacheTTL              time.Duration
	AuthJWKSMaxStale              time.Duration
	AuthJWKSFetchTimeout          time.Duration
	AuthJWKSRefreshCooldown       time.Duration
	AuthJWKSMaxResponseBytes      int64
	KavenegarAPIKey               string
	KavenegarTemplate             string

	TombstoneRegisterPath         string
	TombstoneSigningPrivateKey    []byte
	TombstoneIdentifierHMACKey    []byte
	TombstoneReceiptPath          string
	RestoreTombstoneRegisterPath  string
	TombstonePublicKey            []byte
	RestoreIdentifierHMACKey      []byte
	RestoreBackupID               string
	RestoreReconciliationRequired bool

	RecordingMaxBytes              int64
	RecordingMaxStagedBytesPerUser int64
	RecordingPartBytes             int64
	RecordingMaxParts              int
	RecordingSessionTTL            time.Duration
	RecordingRetention             time.Duration
	RecordingMaxDuration           time.Duration

	ProcessingEnabled        bool
	ProcessingConcurrency    int
	ProcessingPollInterval   time.Duration
	ProcessingLeaseDuration  time.Duration
	ProcessingRetryBaseDelay time.Duration
	ProcessingRetryMaxDelay  time.Duration
	WorkerHTTPAddr           string
	VoxPipeBaseURL           string
	VoxPipeTokenURL          string
	VoxPipeClientID          string
	VoxPipeClientSecret      string
	VoxPipeBearerToken       string
	VoxPipeLocalMode         bool
	VoxPipeIssuer            string
	VoxPipeAudience          string
	VoxPipeTenantID          string
	VoxPipeScope             string
	VoxPipeTokenTimeout      time.Duration
	VoxPipeRequestTimeout    time.Duration
	VoxPipeMaxResponseBytes  int64
}

func Load(getenv func(string) string) (Config, error) {
	cfg := Config{
		HTTPAddr:                       ":8080",
		ShutdownTimeout:                10 * time.Second,
		LogLevel:                       slog.LevelInfo,
		S3Bucket:                       "ghif-audio",
		S3Region:                       "us-east-1",
		OTPProvider:                    "disabled",
		RecordingMaxBytes:              512 << 20,
		RecordingMaxStagedBytesPerUser: 3 * (512 << 20),
		RecordingPartBytes:             8 << 20,
		RecordingMaxParts:              64,
		RecordingSessionTTL:            24 * time.Hour,
		RecordingRetention:             90 * 24 * time.Hour,
		RecordingMaxDuration:           4 * time.Hour,
		ProcessingConcurrency:          1,
		ProcessingPollInterval:         15 * time.Second,
		ProcessingLeaseDuration:        15 * time.Minute,
		ProcessingRetryBaseDelay:       5 * time.Second,
		ProcessingRetryMaxDelay:        5 * time.Minute,
		WorkerHTTPAddr:                 ":8081",
		VoxPipeScope:                   "ingestion:read ingestion:write transcript:result:read",
		VoxPipeTokenTimeout:            10 * time.Second,
		VoxPipeRequestTimeout:          5 * time.Minute,
		VoxPipeMaxResponseBytes:        1 << 20,
		AuthJWKSCacheTTL:               2 * time.Minute,
		AuthJWKSMaxStale:               10 * time.Minute,
		AuthJWKSFetchTimeout:           3 * time.Second,
		AuthJWKSRefreshCooldown:        5 * time.Second,
		AuthJWKSMaxResponseBytes:       64 << 10,
	}
	var err error
	cfg.RuntimeMode = strings.ToLower(strings.TrimSpace(getenv("GHIF_RUNTIME_MODE")))
	if cfg.RuntimeMode != "" && cfg.RuntimeMode != "local" && cfg.RuntimeMode != "production" {
		return Config{}, fmt.Errorf("GHIF_RUNTIME_MODE must be local or production")
	}
	if raw := getenv("GHIF_HTTP_ADDR"); raw != "" {
		cfg.HTTPAddr = strings.TrimSpace(raw)
	}
	if cfg.HTTPAddr == "" {
		return Config{}, fmt.Errorf("GHIF_HTTP_ADDR must not be empty")
	}
	if raw := strings.TrimSpace(getenv("GHIF_SHUTDOWN_TIMEOUT")); raw != "" {
		d, err := time.ParseDuration(raw)
		if err != nil || d <= 0 {
			return Config{}, fmt.Errorf("GHIF_SHUTDOWN_TIMEOUT must be a positive duration")
		}
		cfg.ShutdownTimeout = d
	}
	if raw := strings.TrimSpace(getenv("GHIF_LOG_LEVEL")); raw != "" {
		switch strings.ToLower(raw) {
		case "debug":
			cfg.LogLevel = slog.LevelDebug
		case "info":
			cfg.LogLevel = slog.LevelInfo
		case "warn", "warning":
			cfg.LogLevel = slog.LevelWarn
		case "error":
			cfg.LogLevel = slog.LevelError
		default:
			return Config{}, fmt.Errorf("GHIF_LOG_LEVEL must be debug, info, warn, or error")
		}
	}
	cfg.RecordingMaxBytes, err = parseInt64(getenv("GHIF_RECORDING_MAX_BYTES"), cfg.RecordingMaxBytes)
	if err != nil {
		return Config{}, fmt.Errorf("GHIF_RECORDING_MAX_BYTES: %w", err)
	}
	cfg.RecordingMaxStagedBytesPerUser, err = parseInt64(getenv("GHIF_RECORDING_MAX_STAGED_BYTES_PER_USER"), cfg.RecordingMaxStagedBytesPerUser)
	if err != nil {
		return Config{}, fmt.Errorf("GHIF_RECORDING_MAX_STAGED_BYTES_PER_USER: %w", err)
	}
	cfg.RecordingPartBytes, err = parseInt64(getenv("GHIF_RECORDING_PART_BYTES"), cfg.RecordingPartBytes)
	if err != nil {
		return Config{}, fmt.Errorf("GHIF_RECORDING_PART_BYTES: %w", err)
	}
	cfg.RecordingMaxParts, err = parseInt(getenv("GHIF_RECORDING_MAX_PARTS"), cfg.RecordingMaxParts)
	if err != nil {
		return Config{}, fmt.Errorf("GHIF_RECORDING_MAX_PARTS: %w", err)
	}
	if raw := strings.TrimSpace(getenv("GHIF_RECORDING_SESSION_TTL")); raw != "" {
		cfg.RecordingSessionTTL, err = time.ParseDuration(raw)
		if err != nil {
			return Config{}, fmt.Errorf("GHIF_RECORDING_SESSION_TTL must be a duration")
		}
	}
	if raw := strings.TrimSpace(getenv("GHIF_RECORDING_RETENTION")); raw != "" {
		cfg.RecordingRetention, err = time.ParseDuration(raw)
		if err != nil {
			return Config{}, fmt.Errorf("GHIF_RECORDING_RETENTION must be a duration")
		}
	}
	if raw := strings.TrimSpace(getenv("GHIF_RECORDING_MAX_DURATION")); raw != "" {
		cfg.RecordingMaxDuration, err = time.ParseDuration(raw)
		if err != nil {
			return Config{}, fmt.Errorf("GHIF_RECORDING_MAX_DURATION must be a duration")
		}
	}
	if cfg.RecordingMaxBytes < 16 || cfg.RecordingMaxStagedBytesPerUser < cfg.RecordingMaxBytes ||
		cfg.RecordingPartBytes < 16 || cfg.RecordingPartBytes > cfg.RecordingMaxBytes ||
		cfg.RecordingMaxParts <= 0 || (cfg.RecordingMaxBytes-1)/cfg.RecordingPartBytes+1 > int64(cfg.RecordingMaxParts) ||
		cfg.RecordingSessionTTL <= 0 || cfg.RecordingRetention <= 0 || cfg.RecordingMaxDuration <= 0 {
		return Config{}, fmt.Errorf("recording size, per-user staged quota, part, part-count, session TTL, retention and duration limits must be positive and internally consistent")
	}

	cfg.DatabaseURL = strings.TrimSpace(getenv("GHIF_DATABASE_URL"))
	cfg.S3Endpoint = strings.TrimSpace(getenv("GHIF_S3_ENDPOINT"))
	cfg.S3AccessKey = getenv("GHIF_S3_ACCESS_KEY")
	cfg.S3SecretKey = getenv("GHIF_S3_SECRET_KEY")
	if v := strings.TrimSpace(getenv("GHIF_S3_BUCKET")); v != "" {
		cfg.S3Bucket = v
	}
	if v := strings.TrimSpace(getenv("GHIF_S3_REGION")); v != "" {
		cfg.S3Region = v
	}
	if v := strings.TrimSpace(getenv("GHIF_S3_USE_SSL")); v != "" {
		switch strings.ToLower(v) {
		case "true", "1", "yes":
			cfg.S3UseSSL = true
		case "false", "0", "no":
			cfg.S3UseSSL = false
		default:
			return Config{}, fmt.Errorf("GHIF_S3_USE_SSL must be a boolean")
		}
	}
	s3Fields := 0
	for _, v := range []string{cfg.S3Endpoint, cfg.S3AccessKey, cfg.S3SecretKey} {
		if v != "" {
			s3Fields++
		}
	}
	if s3Fields != 0 && s3Fields != 3 {
		return Config{}, fmt.Errorf("GHIF_S3_ENDPOINT, GHIF_S3_ACCESS_KEY and GHIF_S3_SECRET_KEY must be configured together")
	}

	processingEnabled, err := parseBool(getenv("GHIF_PROCESSING_ENABLED"), false)
	if err != nil {
		return Config{}, fmt.Errorf("GHIF_PROCESSING_ENABLED: %w", err)
	}
	cfg.ProcessingEnabled = processingEnabled
	cfg.ProcessingConcurrency, err = parseInt(getenv("GHIF_PROCESSING_CONCURRENCY"), cfg.ProcessingConcurrency)
	if err != nil {
		return Config{}, fmt.Errorf("GHIF_PROCESSING_CONCURRENCY: %w", err)
	}
	cfg.WorkerHTTPAddr = strings.TrimSpace(valueOr(getenv("GHIF_WORKER_HTTP_ADDR"), cfg.WorkerHTTPAddr))
	if cfg.WorkerHTTPAddr == "" {
		return Config{}, fmt.Errorf("GHIF_WORKER_HTTP_ADDR must not be empty")
	}
	for _, item := range []struct {
		name  string
		value string
		dest  *time.Duration
	}{
		{"GHIF_PROCESSING_POLL_INTERVAL", getenv("GHIF_PROCESSING_POLL_INTERVAL"), &cfg.ProcessingPollInterval},
		{"GHIF_PROCESSING_LEASE_DURATION", getenv("GHIF_PROCESSING_LEASE_DURATION"), &cfg.ProcessingLeaseDuration},
		{"GHIF_PROCESSING_RETRY_BASE_DELAY", getenv("GHIF_PROCESSING_RETRY_BASE_DELAY"), &cfg.ProcessingRetryBaseDelay},
		{"GHIF_PROCESSING_RETRY_MAX_DELAY", getenv("GHIF_PROCESSING_RETRY_MAX_DELAY"), &cfg.ProcessingRetryMaxDelay},
		{"GHIF_VOXPIPE_TOKEN_TIMEOUT", getenv("GHIF_VOXPIPE_TOKEN_TIMEOUT"), &cfg.VoxPipeTokenTimeout},
		{"GHIF_VOXPIPE_REQUEST_TIMEOUT", getenv("GHIF_VOXPIPE_REQUEST_TIMEOUT"), &cfg.VoxPipeRequestTimeout},
	} {
		if raw := strings.TrimSpace(item.value); raw != "" {
			parsed, parseErr := time.ParseDuration(raw)
			if parseErr != nil || parsed <= 0 {
				return Config{}, fmt.Errorf("%s must be a positive duration", item.name)
			}
			*item.dest = parsed
		}
	}
	cfg.VoxPipeMaxResponseBytes, err = parseInt64(getenv("GHIF_VOXPIPE_MAX_RESPONSE_BYTES"), cfg.VoxPipeMaxResponseBytes)
	if err != nil {
		return Config{}, fmt.Errorf("GHIF_VOXPIPE_MAX_RESPONSE_BYTES: %w", err)
	}
	cfg.VoxPipeBaseURL = strings.TrimSpace(getenv("GHIF_VOXPIPE_BASE_URL"))
	cfg.VoxPipeTokenURL = strings.TrimSpace(getenv("GHIF_VOXPIPE_OIDC_TOKEN_URL"))
	cfg.VoxPipeClientID = strings.TrimSpace(getenv("GHIF_VOXPIPE_OIDC_CLIENT_ID"))
	cfg.VoxPipeClientSecret = strings.TrimSpace(getenv("GHIF_VOXPIPE_OIDC_CLIENT_SECRET"))
	cfg.VoxPipeIssuer = strings.TrimSpace(getenv("GHIF_VOXPIPE_OIDC_ISSUER"))
	cfg.VoxPipeAudience = strings.TrimSpace(getenv("GHIF_VOXPIPE_OIDC_AUDIENCE"))
	cfg.VoxPipeScope = strings.TrimSpace(valueOr(getenv("GHIF_VOXPIPE_OIDC_SCOPE"), cfg.VoxPipeScope))
	runtimeMode := cfg.RuntimeMode
	// The fault proxy is accepted only for the disposable local E2E worker.
	e2eFaultProxyAllowed := strings.TrimSpace(getenv("GHIF_PRODUCT_E2E")) == "1" &&
		cfg.VoxPipeBaseURL == "http://voxpipe-fault-proxy:8080"
	cfg.VoxPipeBearerToken = strings.TrimSpace(getenv("GHIF_VOXPIPE_LOCAL_BEARER_TOKEN"))
	if cfg.VoxPipeBearerToken != "" {
		cfg.VoxPipeTenantID = strings.TrimSpace(getenv("GHIF_VOXPIPE_LOCAL_TENANT_ID"))
		if runtimeMode != "local" {
			return Config{}, fmt.Errorf("GHIF_VOXPIPE_LOCAL_BEARER_TOKEN is accepted only when GHIF_RUNTIME_MODE=local")
		}
		if len(cfg.VoxPipeBearerToken) < 32 || !validUUID(cfg.VoxPipeTenantID) ||
			(cfg.VoxPipeBaseURL != "http://voxpipe-api:8080" && !e2eFaultProxyAllowed) {
			return Config{}, fmt.Errorf("local VoxPipe auth requires a generated token, explicit tenant UUID and the private voxpipe-api service URL (or the explicit E2E fault proxy)")
		}
		if cfg.VoxPipeTokenURL != "" || cfg.VoxPipeClientID != "" || cfg.VoxPipeClientSecret != "" ||
			cfg.VoxPipeIssuer != "" || cfg.VoxPipeAudience != "" || strings.TrimSpace(getenv("GHIF_VOXPIPE_OIDC_TENANT_ID")) != "" {
			return Config{}, fmt.Errorf("configure local VoxPipe bearer authentication or OIDC authentication, not both")
		}
		cfg.VoxPipeLocalMode = true
	} else {
		cfg.VoxPipeTenantID = strings.TrimSpace(getenv("GHIF_VOXPIPE_OIDC_TENANT_ID"))
	}
	if cfg.ProcessingConcurrency < 1 || cfg.ProcessingConcurrency > 8 ||
		cfg.ProcessingPollInterval <= 0 || cfg.ProcessingLeaseDuration <= cfg.VoxPipeRequestTimeout ||
		cfg.ProcessingRetryBaseDelay <= 0 || cfg.ProcessingRetryMaxDelay < cfg.ProcessingRetryBaseDelay ||
		cfg.VoxPipeTokenTimeout <= 0 || cfg.VoxPipeRequestTimeout <= 0 ||
		cfg.VoxPipeMaxResponseBytes < 256 || cfg.VoxPipeMaxResponseBytes > 1<<20 {
		return Config{}, fmt.Errorf("processing concurrency, polling, lease, retry and VoxPipe response limits are invalid")
	}
	if cfg.ProcessingEnabled {
		if !cfg.DatabaseConfigured() || !cfg.StorageConfigured() {
			return Config{}, fmt.Errorf("GHIF_DATABASE_URL and complete GHIF_S3_* settings are required when GHIF_PROCESSING_ENABLED is true")
		}
		if cfg.VoxPipeLocalMode {
			if runtimeMode != "local" || cfg.VoxPipeBearerToken == "" ||
				(cfg.VoxPipeBaseURL != "http://voxpipe-api:8080" && !e2eFaultProxyAllowed) ||
				!validUUID(cfg.VoxPipeTenantID) {
				return Config{}, fmt.Errorf("local VoxPipe authentication requires GHIF_RUNTIME_MODE=local, an ephemeral bearer token and explicit tenant UUID mapping")
			}
		} else if cfg.VoxPipeBaseURL == "" || cfg.VoxPipeTokenURL == "" || cfg.VoxPipeClientID == "" ||
			cfg.VoxPipeClientSecret == "" || cfg.VoxPipeIssuer == "" || cfg.VoxPipeAudience == "" ||
			!validUUID(cfg.VoxPipeTenantID) {
			return Config{}, fmt.Errorf("processing requires GHIF_VOXPIPE_BASE_URL and an OIDC client credential with explicit issuer, audience and tenant UUID mapping")
		}
		if !validIngestionScopes(cfg.VoxPipeScope) {
			return Config{}, fmt.Errorf("GHIF_VOXPIPE_OIDC_SCOPE must contain ingestion:read, ingestion:write and transcript:result:read; ingestion:erase is optional and operator-managed")
		}
		if cfg.ProcessingLeaseDuration <= cfg.VoxPipeRequestTimeout+30*time.Second {
			return Config{}, fmt.Errorf("GHIF_PROCESSING_LEASE_DURATION must exceed GHIF_VOXPIPE_REQUEST_TIMEOUT by at least 30s")
		}
	}

	authEnabled, err := parseBool(getenv("GHIF_AUTH_ENABLED"), false)
	if err != nil {
		return Config{}, fmt.Errorf("GHIF_AUTH_ENABLED: %w", err)
	}
	cfg.AuthEnabled = authEnabled
	mobileTelemetryEnabled, err := parseBool(getenv("GHIF_MOBILE_TELEMETRY_ENABLED"), false)
	if err != nil {
		return Config{}, fmt.Errorf("GHIF_MOBILE_TELEMETRY_ENABLED: %w", err)
	}
	cfg.MobileTelemetryEnabled = mobileTelemetryEnabled
	if cfg.MobileTelemetryEnabled && !cfg.AuthEnabled {
		return Config{}, fmt.Errorf("GHIF_MOBILE_TELEMETRY_ENABLED requires GHIF_AUTH_ENABLED=true")
	}
	pushTokenEnabled, err := parseBool(getenv("GHIF_PUSH_TOKEN_API_ENABLED"), false)
	if err != nil {
		return Config{}, fmt.Errorf("GHIF_PUSH_TOKEN_API_ENABLED: %w", err)
	}
	cfg.PushTokenAPIEnabled = pushTokenEnabled
	if raw := strings.TrimSpace(getenv("GHIF_PUSH_TOKEN_ENCRYPTION_KEY")); raw != "" {
		cfg.PushTokenEncryptionKey, err = decodeBase64URLSecret(raw, 32)
		if err != nil {
			return Config{}, fmt.Errorf("GHIF_PUSH_TOKEN_ENCRYPTION_KEY: %w", err)
		}
	}
	if cfg.PushTokenAPIEnabled && !cfg.AuthEnabled {
		return Config{}, fmt.Errorf("GHIF_PUSH_TOKEN_API_ENABLED requires GHIF_AUTH_ENABLED=true")
	}
	if cfg.PushTokenAPIEnabled && len(cfg.PushTokenEncryptionKey) != 32 {
		return Config{}, fmt.Errorf("GHIF_PUSH_TOKEN_API_ENABLED requires a 32-byte GHIF_PUSH_TOKEN_ENCRYPTION_KEY")
	}
	if raw := strings.TrimSpace(getenv("GHIF_TELEMETRY_OPERATOR_KEY")); raw != "" {
		cfg.TelemetryOperatorKey, err = decodeBase64URLSecret(raw, 32)
		if err != nil {
			return Config{}, fmt.Errorf("GHIF_TELEMETRY_OPERATOR_KEY: %w", err)
		}
	}
	if cfg.MobileTelemetryEnabled && len(cfg.TelemetryOperatorKey) != 32 {
		return Config{}, fmt.Errorf("GHIF_MOBILE_TELEMETRY_ENABLED requires a 32-byte GHIF_TELEMETRY_OPERATOR_KEY")
	}
	cfg.OTPProvider = strings.ToLower(strings.TrimSpace(valueOr(getenv("GHIF_OTP_PROVIDER"), "disabled")))
	cfg.KavenegarAPIKey = strings.TrimSpace(getenv("GHIF_KAVENEGAR_API_KEY"))
	cfg.KavenegarTemplate = strings.TrimSpace(getenv("GHIF_KAVENEGAR_TEMPLATE"))
	cfg.LocalOTPFile = strings.TrimSpace(getenv("GHIF_LOCAL_OTP_FILE"))
	if cfg.OTPProvider != "disabled" && cfg.OTPProvider != "kavenegar" && cfg.OTPProvider != "local" {
		return Config{}, fmt.Errorf("GHIF_OTP_PROVIDER must be disabled, kavenegar, or local")
	}
	if cfg.OTPProvider == "local" {
		if cfg.RuntimeMode != "local" || cfg.LocalOTPFile != "/run/ghif-dev/otp.json" {
			return Config{}, fmt.Errorf("local OTP delivery requires GHIF_RUNTIME_MODE=local and GHIF_LOCAL_OTP_FILE=/run/ghif-dev/otp.json")
		}
		if cfg.KavenegarAPIKey != "" || cfg.KavenegarTemplate != "" {
			return Config{}, fmt.Errorf("local OTP delivery must not be combined with Kavenegar credentials")
		}
	} else if cfg.LocalOTPFile != "" {
		return Config{}, fmt.Errorf("GHIF_LOCAL_OTP_FILE is accepted only with GHIF_OTP_PROVIDER=local")
	}
	if cfg.OTPProvider == "local" && !cfg.AuthEnabled {
		return Config{}, fmt.Errorf("local OTP delivery requires GHIF_AUTH_ENABLED=true")
	}
	if cfg.AuthEnabled {
		if !cfg.DatabaseConfigured() {
			return Config{}, fmt.Errorf("GHIF_DATABASE_URL is required when GHIF_AUTH_ENABLED is true")
		}
		cfg.OTPPepper, err = decodeSecret(getenv("GHIF_AUTH_OTP_PEPPER"), 32)
		if err != nil {
			return Config{}, fmt.Errorf("GHIF_AUTH_OTP_PEPPER: %w", err)
		}
		cfg.RefreshTokenPepper, err = decodeSecret(getenv("GHIF_AUTH_REFRESH_PEPPER"), 32)
		if err != nil {
			return Config{}, fmt.Errorf("GHIF_AUTH_REFRESH_PEPPER: %w", err)
		}
		legacyPrivateSet := strings.TrimSpace(getenv("GHIF_AUTH_ACCESS_TOKEN_KEYS"))
		legacyActiveKeyID := strings.TrimSpace(getenv("GHIF_AUTH_ACCESS_TOKEN_ACTIVE_KEY_ID"))
		privateKeyRaw := strings.TrimSpace(getenv("GHIF_AUTH_ACCESS_TOKEN_PRIVATE_KEY"))
		activeKeyID := strings.TrimSpace(getenv("GHIF_AUTH_ACCESS_TOKEN_KEY_ID"))
		verifyKeySetRaw := strings.TrimSpace(getenv("GHIF_AUTH_ACCESS_TOKEN_VERIFY_KEYS"))
		if legacyPrivateSet != "" || legacyActiveKeyID != "" {
			return Config{}, fmt.Errorf("GHIF_AUTH_ACCESS_TOKEN_KEYS is no longer accepted because retired private keys must not be retained; configure one active private key and GHIF_AUTH_ACCESS_TOKEN_VERIFY_KEYS")
		}
		if privateKeyRaw == "" || !validAccessTokenKeyID(activeKeyID) {
			return Config{}, fmt.Errorf("GHIF_AUTH_ACCESS_TOKEN_PRIVATE_KEY and GHIF_AUTH_ACCESS_TOKEN_KEY_ID are required")
		}
		privateKeyBytes, keyErr := decodeSecret(privateKeyRaw, 32)
		if keyErr != nil {
			return Config{}, fmt.Errorf("GHIF_AUTH_ACCESS_TOKEN_PRIVATE_KEY: %w", keyErr)
		}
		privateKey, keyErr := normalizeAccessTokenPrivateKey(privateKeyBytes)
		if keyErr != nil {
			return Config{}, fmt.Errorf("GHIF_AUTH_ACCESS_TOKEN_PRIVATE_KEY: %w", keyErr)
		}
		activePublicKey := privateKey.Public().(ed25519.PublicKey)
		if verifyKeySetRaw == "" {
			cfg.AccessTokenVerifyPublicKeys = map[string]ed25519.PublicKey{activeKeyID: append(ed25519.PublicKey(nil), activePublicKey...)}
		} else {
			cfg.AccessTokenVerifyPublicKeys, err = parseAccessTokenPublicKeySet(verifyKeySetRaw)
			if err != nil {
				return Config{}, fmt.Errorf("GHIF_AUTH_ACCESS_TOKEN_VERIFY_KEYS: %w", err)
			}
			configuredActiveKey, ok := cfg.AccessTokenVerifyPublicKeys[activeKeyID]
			if !ok || !bytes.Equal(configuredActiveKey, activePublicKey) {
				return Config{}, fmt.Errorf("GHIF_AUTH_ACCESS_TOKEN_VERIFY_KEYS must include the active key ID with its matching public key")
			}
		}
		cfg.AccessTokenPrivateKey = append(ed25519.PrivateKey(nil), privateKey...)
		cfg.AccessTokenKeyID = activeKeyID
		cfg.AuthIssuer = strings.TrimSpace(getenv("GHIF_AUTH_ISSUER"))
		cfg.AuthAudience = strings.TrimSpace(getenv("GHIF_AUTH_AUDIENCE"))
		if cfg.AuthIssuer == "" || cfg.AuthAudience == "" {
			return Config{}, fmt.Errorf("GHIF_AUTH_ISSUER and GHIF_AUTH_AUDIENCE are required when auth is enabled")
		}
		cfg.AuthJWKSURL = strings.TrimSpace(getenv("GHIF_AUTH_JWKS_URL"))
		if cfg.RuntimeMode == "production" && cfg.AuthJWKSURL == "" {
			return Config{}, fmt.Errorf("GHIF_AUTH_JWKS_URL is required when production auth is enabled")
		}
		if cfg.AuthJWKSURL != "" {
			jwksURL, parseErr := url.Parse(cfg.AuthJWKSURL)
			if parseErr != nil || jwksURL == nil || jwksURL.Scheme != "https" || jwksURL.Host == "" ||
				jwksURL.User != nil || jwksURL.RawQuery != "" || jwksURL.ForceQuery || jwksURL.Fragment != "" || strings.Contains(cfg.AuthJWKSURL, "#") {
				return Config{}, fmt.Errorf("GHIF_AUTH_JWKS_URL must be an absolute HTTPS URL without userinfo, query or fragment")
			}
		}
		if raw := strings.TrimSpace(getenv("GHIF_AUTH_JWKS_CACHE_TTL")); raw != "" {
			d, parseErr := time.ParseDuration(raw)
			if parseErr != nil || d <= 0 || d > 15*time.Minute {
				return Config{}, fmt.Errorf("GHIF_AUTH_JWKS_CACHE_TTL must be a positive duration no greater than 15m")
			}
			cfg.AuthJWKSCacheTTL = d
		}
		if raw := strings.TrimSpace(getenv("GHIF_AUTH_JWKS_MAX_STALE")); raw != "" {
			d, parseErr := time.ParseDuration(raw)
			if parseErr != nil || d <= 0 || d > 15*time.Minute {
				return Config{}, fmt.Errorf("GHIF_AUTH_JWKS_MAX_STALE must be a positive duration no greater than 15m")
			}
			cfg.AuthJWKSMaxStale = d
		}
		if cfg.AuthJWKSMaxStale < cfg.AuthJWKSCacheTTL {
			return Config{}, fmt.Errorf("GHIF_AUTH_JWKS_MAX_STALE must be greater than or equal to GHIF_AUTH_JWKS_CACHE_TTL")
		}
		if raw := strings.TrimSpace(getenv("GHIF_AUTH_JWKS_FETCH_TIMEOUT")); raw != "" {
			d, parseErr := time.ParseDuration(raw)
			if parseErr != nil || d <= 0 || d > 15*time.Second {
				return Config{}, fmt.Errorf("GHIF_AUTH_JWKS_FETCH_TIMEOUT must be a positive duration no greater than 15s")
			}
			cfg.AuthJWKSFetchTimeout = d
		}
		if raw := strings.TrimSpace(getenv("GHIF_AUTH_JWKS_REFRESH_COOLDOWN")); raw != "" {
			d, parseErr := time.ParseDuration(raw)
			if parseErr != nil || d <= 0 || d > time.Minute {
				return Config{}, fmt.Errorf("GHIF_AUTH_JWKS_REFRESH_COOLDOWN must be a positive duration no greater than 1m")
			}
			cfg.AuthJWKSRefreshCooldown = d
		}
		cfg.AuthJWKSMaxResponseBytes, err = parseInt64(getenv("GHIF_AUTH_JWKS_MAX_RESPONSE_BYTES"), cfg.AuthJWKSMaxResponseBytes)
		if err != nil || cfg.AuthJWKSMaxResponseBytes < 1024 || cfg.AuthJWKSMaxResponseBytes > 256<<10 {
			return Config{}, fmt.Errorf("GHIF_AUTH_JWKS_MAX_RESPONSE_BYTES must be between 1024 and 262144")
		}
		if cfg.OTPProvider == "local" {
			if cfg.RuntimeMode != "local" || cfg.LocalOTPFile != "/run/ghif-dev/otp.json" {
				return Config{}, fmt.Errorf("local OTP delivery is permitted only in the local runtime")
			}
		} else if cfg.OTPProvider != "kavenegar" || cfg.KavenegarAPIKey == "" || cfg.KavenegarTemplate == "" {
			return Config{}, fmt.Errorf("auth requires Kavenegar credentials or the explicitly local OTP sink")
		}
	}
	remoteVaultEnabled, err := parseBool(getenv("GHIF_REMOTE_VAULT_API_ENABLED"), false)
	if err != nil {
		return Config{}, fmt.Errorf("GHIF_REMOTE_VAULT_API_ENABLED: %w", err)
	}
	cfg.RemoteVaultAPIEnabled = remoteVaultEnabled
	if cfg.RemoteVaultAPIEnabled && !cfg.AuthEnabled {
		return Config{}, fmt.Errorf("GHIF_REMOTE_VAULT_API_ENABLED requires GHIF_AUTH_ENABLED=true")
	}
	if cfg.RemoteVaultAPIEnabled {
		cfg.RemoteVaultCursorActiveKeyID = strings.TrimSpace(getenv("GHIF_REMOTE_VAULT_CURSOR_ACTIVE_KEY_ID"))
		cfg.RemoteVaultCursorKeys, err = parseRemoteVaultCursorKeys(getenv("GHIF_REMOTE_VAULT_CURSOR_KEYS"))
		if err != nil {
			return Config{}, fmt.Errorf("GHIF_REMOTE_VAULT_CURSOR_KEYS: %w", err)
		}
		if _, ok := cfg.RemoteVaultCursorKeys[cfg.RemoteVaultCursorActiveKeyID]; !ok || cfg.RemoteVaultCursorActiveKeyID == "" {
			return Config{}, fmt.Errorf("GHIF_REMOTE_VAULT_CURSOR_ACTIVE_KEY_ID must name one key in GHIF_REMOTE_VAULT_CURSOR_KEYS")
		}
		cfg.RemoteVaultReceiptActiveKeyID = strings.TrimSpace(getenv("GHIF_REMOTE_VAULT_RECEIPT_ACTIVE_KEY_ID"))
		if !validRemoteVaultReceiptKeyID(cfg.RemoteVaultReceiptActiveKeyID) {
			return Config{}, fmt.Errorf("GHIF_REMOTE_VAULT_RECEIPT_ACTIVE_KEY_ID must be a valid key ID")
		}
		keyringValue := strings.TrimSpace(getenv("GHIF_REMOTE_VAULT_RECEIPT_KEYS"))
		legacyKeyValue := strings.TrimSpace(getenv("GHIF_REMOTE_VAULT_RECEIPT_HMAC_KEY"))
		if keyringValue != "" && legacyKeyValue != "" {
			return Config{}, fmt.Errorf("configure GHIF_REMOTE_VAULT_RECEIPT_KEYS or legacy GHIF_REMOTE_VAULT_RECEIPT_HMAC_KEY, not both")
		}
		if keyringValue != "" {
			cfg.RemoteVaultReceiptKeys, err = parseRemoteVaultReceiptKeys(keyringValue)
			if err != nil {
				return Config{}, fmt.Errorf("GHIF_REMOTE_VAULT_RECEIPT_KEYS: %w", err)
			}
		} else {
			cfg.RemoteVaultReceiptHMACKey, err = decodeSecret(legacyKeyValue, 32)
			if err != nil {
				return Config{}, fmt.Errorf("GHIF_REMOTE_VAULT_RECEIPT_HMAC_KEY: %w", err)
			}
			cfg.RemoteVaultReceiptKeys = map[string][]byte{cfg.RemoteVaultReceiptActiveKeyID: cfg.RemoteVaultReceiptHMACKey}
		}
		activeKey, ok := cfg.RemoteVaultReceiptKeys[cfg.RemoteVaultReceiptActiveKeyID]
		if !ok {
			return Config{}, fmt.Errorf("GHIF_REMOTE_VAULT_RECEIPT_ACTIVE_KEY_ID must name one key in GHIF_REMOTE_VAULT_RECEIPT_KEYS")
		}
		cfg.RemoteVaultReceiptHMACKey = append([]byte(nil), activeKey...)
	}

	alertWebhookURL := strings.TrimSpace(getenv("GHIF_REMOTE_VAULT_ALERT_WEBHOOK_URL"))
	alertWebhookSecret := strings.TrimSpace(getenv("GHIF_REMOTE_VAULT_ALERT_WEBHOOK_SECRET"))
	if alertWebhookURL != "" || alertWebhookSecret != "" {
		if !cfg.RemoteVaultAPIEnabled {
			return Config{}, fmt.Errorf("Remote Vault security alert delivery requires GHIF_REMOTE_VAULT_API_ENABLED=true")
		}
		if alertWebhookURL == "" || alertWebhookSecret == "" {
			return Config{}, fmt.Errorf("GHIF_REMOTE_VAULT_ALERT_WEBHOOK_URL and GHIF_REMOTE_VAULT_ALERT_WEBHOOK_SECRET must be configured together")
		}
		if err := validateRemoteVaultAlertWebhookURL(alertWebhookURL); err != nil {
			return Config{}, fmt.Errorf("GHIF_REMOTE_VAULT_ALERT_WEBHOOK_URL: %w", err)
		}
		cfg.RemoteVaultAlertWebhookSecret, err = decodeSecret(alertWebhookSecret, 32)
		if err != nil {
			return Config{}, fmt.Errorf("GHIF_REMOTE_VAULT_ALERT_WEBHOOK_SECRET: %w", err)
		}
		cfg.RemoteVaultAlertWebhookURL = alertWebhookURL
	}

	cfg.TombstoneRegisterPath = strings.TrimSpace(getenv("GHIF_TOMBSTONE_REGISTER_PATH"))
	tombstoneSigningKey := strings.TrimSpace(getenv("GHIF_TOMBSTONE_SIGNING_PRIVATE_KEY"))
	tombstoneIdentifierKey := strings.TrimSpace(getenv("GHIF_TOMBSTONE_IDENTIFIER_HMAC_KEY"))
	if cfg.TombstoneRegisterPath != "" || tombstoneSigningKey != "" || tombstoneIdentifierKey != "" {
		if cfg.TombstoneRegisterPath == "" || tombstoneSigningKey == "" || tombstoneIdentifierKey == "" {
			return Config{}, fmt.Errorf("GHIF_TOMBSTONE_REGISTER_PATH, GHIF_TOMBSTONE_SIGNING_PRIVATE_KEY and GHIF_TOMBSTONE_IDENTIFIER_HMAC_KEY must be configured together")
		}
		cfg.TombstoneSigningPrivateKey, err = decodeSecret(tombstoneSigningKey, 32)
		if err != nil || (len(cfg.TombstoneSigningPrivateKey) != ed25519.SeedSize && len(cfg.TombstoneSigningPrivateKey) != ed25519.PrivateKeySize) {
			return Config{}, fmt.Errorf("GHIF_TOMBSTONE_SIGNING_PRIVATE_KEY must decode to a 32-byte seed or 64-byte Ed25519 private key")
		}
		cfg.TombstoneIdentifierHMACKey, err = decodeSecret(tombstoneIdentifierKey, 32)
		if err != nil {
			return Config{}, fmt.Errorf("GHIF_TOMBSTONE_IDENTIFIER_HMAC_KEY must decode to at least 32 bytes")
		}
	}

	restoreRequired, err := parseBool(getenv("GHIF_RESTORE_RECONCILIATION_REQUIRED"), false)
	if err != nil {
		return Config{}, fmt.Errorf("GHIF_RESTORE_RECONCILIATION_REQUIRED: %w", err)
	}
	cfg.RestoreReconciliationRequired = restoreRequired
	cfg.TombstoneReceiptPath = strings.TrimSpace(getenv("GHIF_TOMBSTONE_RECEIPT_PATH"))
	cfg.RestoreTombstoneRegisterPath = strings.TrimSpace(getenv("GHIF_RESTORE_TOMBSTONE_REGISTER_PATH"))
	cfg.RestoreBackupID = strings.TrimSpace(getenv("GHIF_RESTORE_BACKUP_ID"))
	if encodedIdentifierKey := strings.TrimSpace(getenv("GHIF_RESTORE_IDENTIFIER_HMAC_KEY")); encodedIdentifierKey != "" {
		cfg.RestoreIdentifierHMACKey, err = decodeSecret(encodedIdentifierKey, 32)
		if err != nil {
			return Config{}, fmt.Errorf("GHIF_RESTORE_IDENTIFIER_HMAC_KEY: %w", err)
		}
	}
	if encodedPublicKey := strings.TrimSpace(getenv("GHIF_TOMBSTONE_PUBLIC_KEY")); encodedPublicKey != "" {
		cfg.TombstonePublicKey, err = base64.StdEncoding.DecodeString(encodedPublicKey)
		if err != nil || len(cfg.TombstonePublicKey) != ed25519.PublicKeySize {
			return Config{}, fmt.Errorf("GHIF_TOMBSTONE_PUBLIC_KEY must be a base64-encoded Ed25519 public key")
		}
	}
	if cfg.RestoreReconciliationRequired {
		if cfg.RestoreTombstoneRegisterPath == "" || cfg.TombstoneReceiptPath == "" ||
			len(cfg.TombstonePublicKey) != ed25519.PublicKeySize || len(cfg.RestoreIdentifierHMACKey) < 32 || cfg.RestoreBackupID == "" {
			return Config{}, fmt.Errorf("restore reconciliation requires GHIF_RESTORE_TOMBSTONE_REGISTER_PATH, GHIF_TOMBSTONE_RECEIPT_PATH, GHIF_TOMBSTONE_PUBLIC_KEY, GHIF_RESTORE_IDENTIFIER_HMAC_KEY and GHIF_RESTORE_BACKUP_ID")
		}
		if !filepath.IsAbs(cfg.RestoreTombstoneRegisterPath) || !filepath.IsAbs(cfg.TombstoneReceiptPath) ||
			cfg.RestoreTombstoneRegisterPath == cfg.TombstoneReceiptPath {
			return Config{}, fmt.Errorf("restore register and receipt paths must be distinct absolute paths")
		}
	}
	return cfg, nil
}

func (c Config) DatabaseConfigured() bool { return c.DatabaseURL != "" }
func (c Config) StorageConfigured() bool  { return c.S3Endpoint != "" }

func validUUID(value string) bool {
	parts := strings.Split(value, "-")
	if len(parts) != 5 || len(parts[0]) != 8 || len(parts[1]) != 4 ||
		len(parts[2]) != 4 || len(parts[3]) != 4 || len(parts[4]) != 12 {
		return false
	}
	for _, part := range parts {
		if _, err := hex.DecodeString(part); err != nil {
			return false
		}
	}
	return true
}

func validIngestionScopes(value string) bool {
	scopes := strings.Fields(value)
	if len(scopes) != 3 && len(scopes) != 4 {
		return false
	}
	seen := map[string]bool{}
	for _, scope := range scopes {
		if seen[scope] {
			return false
		}
		switch scope {
		case "ingestion:read", "ingestion:write", "transcript:result:read", "ingestion:erase":
		default:
			return false
		}
		seen[scope] = true
	}
	required := seen["ingestion:read"] && seen["ingestion:write"] && seen["transcript:result:read"]
	return required && (len(scopes) == 3 || seen["ingestion:erase"])
}

func valueOr(value, fallback string) string {
	if strings.TrimSpace(value) == "" {
		return fallback
	}
	return value
}

func parseBool(value string, fallback bool) (bool, error) {
	if strings.TrimSpace(value) == "" {
		return fallback, nil
	}
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "true", "1", "yes":
		return true, nil
	case "false", "0", "no":
		return false, nil
	default:
		return false, fmt.Errorf("must be a boolean")
	}
}

func decodeSecret(value string, minimum int) ([]byte, error) {
	decoded, err := base64.StdEncoding.DecodeString(strings.TrimSpace(value))
	if err != nil {
		return nil, fmt.Errorf("must be base64 encoded")
	}
	if len(decoded) < minimum {
		return nil, fmt.Errorf("decoded value must contain at least %d bytes", minimum)
	}
	return decoded, nil
}

func decodeBase64URLSecret(value string, expected int) ([]byte, error) {
	decoded, err := base64.RawURLEncoding.DecodeString(strings.TrimSpace(value))
	if err != nil {
		return nil, fmt.Errorf("must be base64url encoded")
	}
	if len(decoded) != expected {
		return nil, fmt.Errorf("decoded value must contain exactly %d bytes", expected)
	}
	return decoded, nil
}

func parseInt64(value string, fallback int64) (int64, error) {
	if strings.TrimSpace(value) == "" {
		return fallback, nil
	}
	parsed, err := strconv.ParseInt(strings.TrimSpace(value), 10, 64)
	if err != nil {
		return 0, fmt.Errorf("must be an integer")
	}
	return parsed, nil
}

func parseInt(value string, fallback int) (int, error) {
	if strings.TrimSpace(value) == "" {
		return fallback, nil
	}
	parsed, err := strconv.Atoi(strings.TrimSpace(value))
	if err != nil {
		return 0, fmt.Errorf("must be an integer")
	}
	return parsed, nil
}

func parseAccessTokenPublicKeySet(value string) (map[string]ed25519.PublicKey, error) {
	entries := strings.Split(value, ";")
	if len(entries) == 0 || len(entries) > 4 {
		return nil, fmt.Errorf("at most four public verification keys may be configured during overlap")
	}
	keys := make(map[string]ed25519.PublicKey, len(entries))
	for _, entry := range entries {
		keyID, encoded, ok := strings.Cut(strings.TrimSpace(entry), ":")
		if !ok || !validAccessTokenKeyID(keyID) {
			return nil, fmt.Errorf("each entry must use a valid key-id:base64 format")
		}
		if _, exists := keys[keyID]; exists {
			return nil, fmt.Errorf("duplicate access token key ID %q", keyID)
		}
		keyBytes, err := base64.StdEncoding.DecodeString(strings.TrimSpace(encoded))
		if err != nil {
			return nil, fmt.Errorf("access token public key %q must be standard base64", keyID)
		}
		if len(keyBytes) != ed25519.PublicKeySize {
			return nil, fmt.Errorf("access token public key %q must decode to 32 bytes", keyID)
		}
		keys[keyID] = append(ed25519.PublicKey(nil), keyBytes...)
	}
	return keys, nil
}

func normalizeAccessTokenPrivateKey(value []byte) (ed25519.PrivateKey, error) {
	switch len(value) {
	case ed25519.SeedSize:
		return ed25519.NewKeyFromSeed(value), nil
	case ed25519.PrivateKeySize:
		derived := ed25519.NewKeyFromSeed(value[:ed25519.SeedSize])
		if !bytes.Equal(derived, value) {
			return nil, fmt.Errorf("private key is inconsistent")
		}
		return append(ed25519.PrivateKey(nil), value...), nil
	default:
		return nil, fmt.Errorf("must decode to a 32-byte seed or 64-byte Ed25519 private key")
	}
}

func validAccessTokenKeyID(value string) bool {
	if len(value) < 1 || len(value) > 32 {
		return false
	}
	for i := 0; i < len(value); i++ {
		ch := value[i]
		if !((ch >= 'a' && ch <= 'z') || (ch >= 'A' && ch <= 'Z') ||
			(ch >= '0' && ch <= '9') || ch == '-' || ch == '_' || ch == '.') {
			return false
		}
	}
	return true
}

func parseRemoteVaultCursorKeys(value string) (map[string][]byte, error) {
	if strings.TrimSpace(value) == "" {
		return nil, fmt.Errorf("must contain one or more key-id:base64 entries")
	}
	entries := strings.Split(value, ";")
	if len(entries) > 4 {
		return nil, fmt.Errorf("at most four cursor keys may be configured during rotation")
	}
	keys := make(map[string][]byte, len(entries))
	for _, entry := range entries {
		keyID, encoded, ok := strings.Cut(strings.TrimSpace(entry), ":")
		if !ok || !validRemoteVaultCursorKeyID(keyID) {
			return nil, fmt.Errorf("each entry must use a valid key-id:base64 format")
		}
		if _, exists := keys[keyID]; exists {
			return nil, fmt.Errorf("duplicate cursor key ID %q", keyID)
		}
		key, err := base64.StdEncoding.DecodeString(encoded)
		if err != nil || len(key) != 32 {
			return nil, fmt.Errorf("cursor key %q must decode to exactly 32 bytes", keyID)
		}
		keys[keyID] = key
	}
	return keys, nil
}

func parseRemoteVaultReceiptKeys(value string) (map[string][]byte, error) {
	if strings.TrimSpace(value) == "" {
		return nil, fmt.Errorf("must contain one or more key-id:base64 entries")
	}
	entries := strings.Split(value, ";")
	if len(entries) > 4 {
		return nil, fmt.Errorf("at most four receipt keys may be configured during rotation")
	}
	keys := make(map[string][]byte, len(entries))
	for _, entry := range entries {
		keyID, encoded, ok := strings.Cut(strings.TrimSpace(entry), ":")
		if !ok || !validRemoteVaultReceiptKeyID(keyID) {
			return nil, fmt.Errorf("each entry must use a valid key-id:base64 format")
		}
		if _, exists := keys[keyID]; exists {
			return nil, fmt.Errorf("duplicate receipt key ID %q", keyID)
		}
		key, err := base64.StdEncoding.DecodeString(encoded)
		if err != nil || len(key) < 32 {
			return nil, fmt.Errorf("receipt key %q must decode to at least 32 bytes", keyID)
		}
		keys[keyID] = key
	}
	return keys, nil
}

func validRemoteVaultReceiptKeyID(value string) bool {
	if len(value) < 1 || len(value) > 32 {
		return false
	}
	for i := 0; i < len(value); i++ {
		ch := value[i]
		if !((ch >= 'a' && ch <= 'z') || (ch >= 'A' && ch <= 'Z') ||
			(ch >= '0' && ch <= '9') || ch == '-' || ch == '_' || ch == '.') {
			return false
		}
	}
	return true
}

func validRemoteVaultCursorKeyID(value string) bool {
	if len(value) < 1 || len(value) > 32 {
		return false
	}
	for i := 0; i < len(value); i++ {
		ch := value[i]
		if !((ch >= 'a' && ch <= 'z') || (ch >= 'A' && ch <= 'Z') ||
			(ch >= '0' && ch <= '9') || ch == '-' || ch == '_' || ch == '.') {
			return false
		}
	}
	return true
}

func validateRemoteVaultAlertWebhookURL(value string) error {
	parsed, err := url.ParseRequestURI(value)
	if err != nil || parsed.Scheme != "https" || parsed.Host == "" || parsed.User != nil ||
		parsed.RawQuery != "" || parsed.Fragment != "" || parsed.Opaque != "" {
		return fmt.Errorf("must be an HTTPS URL without user info, query parameters, or fragment")
	}
	return nil
}
