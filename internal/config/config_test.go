package config

import (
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
}

func TestLoadEnvironment(t *testing.T) {
	values := map[string]string{
		"GHIF_HTTP_ADDR":        "127.0.0.1:9090",
		"GHIF_SHUTDOWN_TIMEOUT": "3s",
		"GHIF_LOG_LEVEL":        "DEBUG",
	}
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
