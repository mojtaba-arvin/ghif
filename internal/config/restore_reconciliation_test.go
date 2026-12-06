package config

import (
	"encoding/base64"
	"testing"
)

func TestRestoreReconciliationGateRequiresCompleteConfiguration(t *testing.T) {
	base := map[string]string{
		"GHIF_RESTORE_RECONCILIATION_REQUIRED": "true",
		"GHIF_RESTORE_TOMBSTONE_REGISTER_PATH": "/recovery/tombstones.jsonl",
		"GHIF_TOMBSTONE_RECEIPT_PATH":          "/recovery/receipts.jsonl",
		"GHIF_TOMBSTONE_PUBLIC_KEY":            base64.StdEncoding.EncodeToString(make([]byte, 32)),
		"GHIF_RESTORE_IDENTIFIER_HMAC_KEY":     base64.StdEncoding.EncodeToString(make([]byte, 32)),
		"GHIF_RESTORE_BACKUP_ID":               "backup-2026-12-06T120000Z",
	}
	if _, err := Load(func(key string) string { return base[key] }); err != nil {
		t.Fatalf("complete restore gate configuration should load: %v", err)
	}

	for _, key := range []string{
		"GHIF_RESTORE_TOMBSTONE_REGISTER_PATH",
		"GHIF_TOMBSTONE_RECEIPT_PATH",
		"GHIF_TOMBSTONE_PUBLIC_KEY",
		"GHIF_RESTORE_IDENTIFIER_HMAC_KEY",
		"GHIF_RESTORE_BACKUP_ID",
	} {
		t.Run("missing_"+key, func(t *testing.T) {
			values := make(map[string]string, len(base))
			for k, v := range base {
				values[k] = v
			}
			delete(values, key)
			if _, err := Load(func(name string) string { return values[name] }); err == nil {
				t.Fatalf("missing %s must fail closed", key)
			}
		})
	}
}

func TestRestoreReconciliationGateRejectsInvalidPathsAndKey(t *testing.T) {
	valid := map[string]string{
		"GHIF_RESTORE_RECONCILIATION_REQUIRED": "true",
		"GHIF_RESTORE_TOMBSTONE_REGISTER_PATH": "/recovery/tombstones.jsonl",
		"GHIF_TOMBSTONE_RECEIPT_PATH":          "/recovery/receipts.jsonl",
		"GHIF_TOMBSTONE_PUBLIC_KEY":            base64.StdEncoding.EncodeToString(make([]byte, 32)),
		"GHIF_RESTORE_IDENTIFIER_HMAC_KEY":     base64.StdEncoding.EncodeToString(make([]byte, 32)),
		"GHIF_RESTORE_BACKUP_ID":               "backup-2026-12-06T120000Z",
	}
	cases := []struct {
		name   string
		mutate func(map[string]string)
	}{
		{name: "relative register path", mutate: func(v map[string]string) { v["GHIF_RESTORE_TOMBSTONE_REGISTER_PATH"] = "tombstones.jsonl" }},
		{name: "same paths", mutate: func(v map[string]string) {
			v["GHIF_TOMBSTONE_RECEIPT_PATH"] = v["GHIF_RESTORE_TOMBSTONE_REGISTER_PATH"]
		}},
		{name: "invalid public key", mutate: func(v map[string]string) {
			v["GHIF_TOMBSTONE_PUBLIC_KEY"] = base64.StdEncoding.EncodeToString([]byte("short"))
		}},
		{name: "invalid restore identifier key", mutate: func(v map[string]string) {
			v["GHIF_RESTORE_IDENTIFIER_HMAC_KEY"] = base64.StdEncoding.EncodeToString([]byte("short"))
		}},
		{name: "invalid enable flag", mutate: func(v map[string]string) { v["GHIF_RESTORE_RECONCILIATION_REQUIRED"] = "sometimes" }},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			values := make(map[string]string, len(valid))
			for k, v := range valid {
				values[k] = v
			}
			test.mutate(values)
			if _, err := Load(func(name string) string { return values[name] }); err == nil {
				t.Fatal("invalid restore gate configuration must fail")
			}
		})
	}
}

func TestRestoreReconciliationGateIsOptInByDefault(t *testing.T) {
	cfg, err := Load(func(string) string { return "" })
	if err != nil {
		t.Fatal(err)
	}
	if cfg.RestoreReconciliationRequired {
		t.Fatal("restore reconciliation gate must remain opt-in for non-restored deployments")
	}
}
