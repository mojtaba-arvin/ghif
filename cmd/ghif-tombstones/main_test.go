package main

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mojtaba-arvin/ghif/internal/tombstones"
)

func TestPublicKeyCommandPrintsOnlyDerivedPublicKey(t *testing.T) {
	publicKey, privateKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	env := map[string]string{
		"GHIF_TOMBSTONE_SIGNING_PRIVATE_KEY": base64.StdEncoding.EncodeToString(privateKey),
	}
	var output bytes.Buffer
	if err = run([]string{"public-key"}, func(key string) string { return env[key] }, &output); err != nil {
		t.Fatal(err)
	}
	expected := base64.StdEncoding.EncodeToString(publicKey)
	if strings.TrimSpace(output.String()) != expected {
		t.Fatalf("public-key command returned unexpected output")
	}
	if bytes.Contains(output.Bytes(), privateKey) {
		t.Fatal("public-key command exposed signing private key bytes")
	}
}

func TestVerifyCommandReportsOnlyAggregateMetadata(t *testing.T) {
	publicKey, privateKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}

	path := filepath.Join(t.TempDir(), "register.jsonl")
	event := tombstones.Event{
		EventID:    strings.Repeat("1", 64),
		EventType:  "account_deleted",
		AccountRef: strings.Repeat("a", 64),
	}
	if _, err = tombstones.Append(path, event, privateKey); err != nil {
		t.Fatal(err)
	}

	env := map[string]string{
		"GHIF_TOMBSTONE_REGISTER_PATH": path,
		"GHIF_TOMBSTONE_PUBLIC_KEY":    base64.StdEncoding.EncodeToString(publicKey),
	}
	var output bytes.Buffer
	if err = run([]string{"verify"}, func(key string) string { return env[key] }, &output); err != nil {
		t.Fatal(err)
	}

	var summary verificationSummary
	if err = json.Unmarshal(output.Bytes(), &summary); err != nil {
		t.Fatal(err)
	}
	if !summary.Verified || summary.Sequence != 1 || summary.Events != 1 || summary.ByType["account_deleted"] != 1 {
		t.Fatalf("unexpected summary: %+v", summary)
	}
	if bytes.Contains(output.Bytes(), []byte("opaque-account")) {
		t.Fatal("verification output must not disclose opaque identifiers")
	}
}

func TestVerifyCommandFailsClosedForMissingSource(t *testing.T) {
	publicKey, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}

	path := filepath.Join(t.TempDir(), "missing.jsonl")
	env := map[string]string{
		"GHIF_TOMBSTONE_REGISTER_PATH": path,
		"GHIF_TOMBSTONE_PUBLIC_KEY":    base64.StdEncoding.EncodeToString(publicKey),
	}
	var output bytes.Buffer
	if err = run([]string{"verify"}, func(key string) string { return env[key] }, &output); err == nil {
		t.Fatal("missing register must fail closed")
	}
	if _, statErr := os.Stat(path); !os.IsNotExist(statErr) {
		t.Fatalf("verification must not create missing source: %v", statErr)
	}
	if output.Len() != 0 {
		t.Fatal("failed verification must not emit a success summary")
	}
}
