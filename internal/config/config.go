package config

import (
	"fmt"
	"log/slog"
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
}

func Load(getenv func(string) string) (Config, error) {
	cfg := Config{
		HTTPAddr:        ":8080",
		ShutdownTimeout: 10 * time.Second,
		LogLevel:        slog.LevelInfo,
		S3Bucket:        "ghif-audio",
		S3Region:        "us-east-1",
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
	return cfg, nil
}

func (c Config) DatabaseConfigured() bool { return c.DatabaseURL != "" }
func (c Config) StorageConfigured() bool  { return c.S3Endpoint != "" }
