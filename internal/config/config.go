package config

import (
	"crypto/ed25519"
	"encoding/base64"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"time"
)

type Config struct {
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

	AuthEnabled           bool
	OTPProvider           string
	OTPPepper             []byte
	RefreshTokenPepper    []byte
	AccessTokenPrivateKey []byte
	AccessTokenKeyID      string
	AuthIssuer            string
	AuthAudience          string
	KavenegarAPIKey       string
	KavenegarTemplate     string

	RecordingMaxBytes    int64
	RecordingPartBytes   int64
	RecordingMaxParts    int
	RecordingSessionTTL  time.Duration
	RecordingRetention   time.Duration
	RecordingMaxDuration time.Duration

	ProcessingEnabled     bool
	ProcessingProvider    string
	VoxPipeBaseURL        string
	VoxPipeAPIToken       string
	ProcessingLease       time.Duration
	ProcessingPollInterval time.Duration
	ProcessingJobTimeout  time.Duration
	ProcessingHTTPTimeout time.Duration
	ProcessingMaxAttempts int
}

func Load(getenv func(string) string) (Config, error) {
	cfg := Config{
		HTTPAddr:             ":8080",
		ShutdownTimeout:      10 * time.Second,
		LogLevel:             slog.LevelInfo,
		S3Bucket:             "ghif-audio",
		S3Region:             "us-east-1",
		OTPProvider:          "disabled",
		RecordingMaxBytes:    512 << 20,
		RecordingPartBytes:   8 << 20,
		RecordingMaxParts:    64,
		RecordingSessionTTL:  24 * time.Hour,
		RecordingRetention:   90 * 24 * time.Hour,
		RecordingMaxDuration: 4 * time.Hour,
		ProcessingProvider: "voxpipe",
		ProcessingLease: 2 * time.Minute,
		ProcessingPollInterval: 10 * time.Second,
		ProcessingJobTimeout: 24 * time.Hour,
		ProcessingHTTPTimeout: 30 * time.Second,
		ProcessingMaxAttempts: 5,
	}
	var err error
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
	if cfg.RecordingMaxBytes < 16 || cfg.RecordingPartBytes < 16 || cfg.RecordingPartBytes > cfg.RecordingMaxBytes ||
		cfg.RecordingMaxParts <= 0 || (cfg.RecordingMaxBytes-1)/cfg.RecordingPartBytes+1 > int64(cfg.RecordingMaxParts) ||
		cfg.RecordingSessionTTL <= 0 || cfg.RecordingRetention <= 0 || cfg.RecordingMaxDuration <= 0 {
		return Config{}, fmt.Errorf("recording size, part, part-count, session TTL, retention and duration limits must be positive and internally consistent")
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

	authEnabled, err := parseBool(getenv("GHIF_AUTH_ENABLED"), false)
	if err != nil {
		return Config{}, fmt.Errorf("GHIF_AUTH_ENABLED: %w", err)
	}
	cfg.AuthEnabled = authEnabled
	cfg.OTPProvider = strings.ToLower(strings.TrimSpace(valueOr(getenv("GHIF_OTP_PROVIDER"), "disabled")))
	cfg.KavenegarAPIKey = strings.TrimSpace(getenv("GHIF_KAVENEGAR_API_KEY"))
	cfg.KavenegarTemplate = strings.TrimSpace(getenv("GHIF_KAVENEGAR_TEMPLATE"))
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
		privateKeyBytes, keyErr := decodeSecret(getenv("GHIF_AUTH_ACCESS_TOKEN_PRIVATE_KEY"), 32)
		if keyErr != nil {
			return Config{}, fmt.Errorf("GHIF_AUTH_ACCESS_TOKEN_PRIVATE_KEY: %w", keyErr)
		}
		switch len(privateKeyBytes) {
		case ed25519.SeedSize:
			cfg.AccessTokenPrivateKey = ed25519.NewKeyFromSeed(privateKeyBytes)
		case ed25519.PrivateKeySize:
			cfg.AccessTokenPrivateKey = privateKeyBytes
		default:
			return Config{}, fmt.Errorf("GHIF_AUTH_ACCESS_TOKEN_PRIVATE_KEY must decode to 32-byte seed or 64-byte private key")
		}
		cfg.AccessTokenKeyID = strings.TrimSpace(getenv("GHIF_AUTH_ACCESS_TOKEN_KEY_ID"))
		cfg.AuthIssuer = strings.TrimSpace(getenv("GHIF_AUTH_ISSUER"))
		cfg.AuthAudience = strings.TrimSpace(getenv("GHIF_AUTH_AUDIENCE"))
		if cfg.AccessTokenKeyID == "" || cfg.AuthIssuer == "" || cfg.AuthAudience == "" {
			return Config{}, fmt.Errorf("GHIF_AUTH_ACCESS_TOKEN_KEY_ID, GHIF_AUTH_ISSUER and GHIF_AUTH_AUDIENCE are required when auth is enabled")
		}
		if cfg.OTPProvider != "kavenegar" || cfg.KavenegarAPIKey == "" || cfg.KavenegarTemplate == "" {
			return Config{}, fmt.Errorf("auth requires GHIF_OTP_PROVIDER=kavenegar and owner-provided GHIF_KAVENEGAR_API_KEY and GHIF_KAVENEGAR_TEMPLATE")
		}
	}

	processingEnabled, err := parseBool(getenv("GHIF_PROCESSING_ENABLED"), false)
	if err != nil {
		return Config{}, fmt.Errorf("GHIF_PROCESSING_ENABLED: %w", err)
	}
	cfg.ProcessingEnabled = processingEnabled
	cfg.ProcessingProvider = strings.ToLower(strings.TrimSpace(valueOr(getenv("GHIF_PROCESSING_PROVIDER"), "voxpipe")))
	cfg.VoxPipeBaseURL = strings.TrimSpace(getenv("GHIF_VOXPIPE_BASE_URL"))
	cfg.VoxPipeAPIToken = strings.TrimSpace(getenv("GHIF_VOXPIPE_API_TOKEN"))
	if raw := strings.TrimSpace(getenv("GHIF_PROCESSING_LEASE")); raw != "" {
		cfg.ProcessingLease, err = time.ParseDuration(raw)
		if err != nil || cfg.ProcessingLease <= 0 {
			return Config{}, fmt.Errorf("GHIF_PROCESSING_LEASE must be a positive duration")
		}
	}
	if raw := strings.TrimSpace(getenv("GHIF_PROCESSING_POLL_INTERVAL")); raw != "" {
		cfg.ProcessingPollInterval, err = time.ParseDuration(raw)
		if err != nil || cfg.ProcessingPollInterval <= 0 {
			return Config{}, fmt.Errorf("GHIF_PROCESSING_POLL_INTERVAL must be a positive duration")
		}
	}
	if raw := strings.TrimSpace(getenv("GHIF_PROCESSING_JOB_TIMEOUT")); raw != "" {
		cfg.ProcessingJobTimeout, err = time.ParseDuration(raw)
		if err != nil || cfg.ProcessingJobTimeout <= 0 {
			return Config{}, fmt.Errorf("GHIF_PROCESSING_JOB_TIMEOUT must be a positive duration")
		}
	}
	if raw := strings.TrimSpace(getenv("GHIF_PROCESSING_HTTP_TIMEOUT")); raw != "" {
		cfg.ProcessingHTTPTimeout, err = time.ParseDuration(raw)
		if err != nil || cfg.ProcessingHTTPTimeout <= 0 {
			return Config{}, fmt.Errorf("GHIF_PROCESSING_HTTP_TIMEOUT must be a positive duration")
		}
	}
	cfg.ProcessingMaxAttempts, err = parseInt(getenv("GHIF_PROCESSING_MAX_ATTEMPTS"), cfg.ProcessingMaxAttempts)
	if err != nil || cfg.ProcessingMaxAttempts < 1 || cfg.ProcessingMaxAttempts > 20 {
		return Config{}, fmt.Errorf("GHIF_PROCESSING_MAX_ATTEMPTS must be between 1 and 20")
	}
	if cfg.ProcessingEnabled {
		if !cfg.AuthEnabled || !cfg.DatabaseConfigured() || !cfg.StorageConfigured() {
			return Config{}, fmt.Errorf("processing requires enabled auth, PostgreSQL and S3-compatible storage")
		}
		if cfg.ProcessingProvider != "voxpipe" || cfg.VoxPipeBaseURL == "" || cfg.VoxPipeAPIToken == "" {
			return Config{}, fmt.Errorf("processing requires GHIF_PROCESSING_PROVIDER=voxpipe and owner-provided GHIF_VOXPIPE_BASE_URL and GHIF_VOXPIPE_API_TOKEN")
		}
	}

	return cfg, nil
}

func (c Config) DatabaseConfigured() bool { return c.DatabaseURL != "" }
func (c Config) StorageConfigured() bool  { return c.S3Endpoint != "" }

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
