package main

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mojtaba-arvin/ghif/internal/tombstones"
)

func TestRunPlanProducesDeterministicContentFreePlan(t *testing.T) {
	publicKey, privateKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	registerPath := filepath.Join(t.TempDir(), "tombstones.jsonl")
	if _, err := tombstones.Append(registerPath, tombstones.Event{
		EventID: strings.Repeat("1", 64), EventType: "account_deleted",
		AccountRef: strings.Repeat("a", 64),
	}, privateKey); err != nil {
		t.Fatal(err)
	}
	snapshotPath := filepath.Join(t.TempDir(), "snapshot.json")
	snapshot := fmt.Sprintf(
		`{"backup_id":"backup-test","register_sequence":0,"register_hash":"","accounts":[{"ref":"%s"}],"recordings":[]}`,
		strings.Repeat("a", 64),
	)
	if err := os.WriteFile(snapshotPath, []byte(snapshot), 0o600); err != nil {
		t.Fatal(err)
	}
	values := map[string]string{
		"GHIF_TOMBSTONE_REGISTER_PATH": registerPath,
		"GHIF_TOMBSTONE_PUBLIC_KEY":    base64.StdEncoding.EncodeToString(publicKey),
	}
	getenv := func(key string) string { return values[key] }
	args := []string{
		"plan", "--snapshot-file", snapshotPath, "--backup-id", "backup-test",
		"--checkpoint-sequence", "0", "--checkpoint-event-hash", "",
		"--evaluated-at", "2026-12-05T12:00:00Z",
	}
	var first bytes.Buffer
	if err := run(args, getenv, &first); err != nil {
		t.Fatal(err)
	}
	var second bytes.Buffer
	if err := run(args, getenv, &second); err != nil {
		t.Fatal(err)
	}
	if first.String() != second.String() {
		t.Fatalf("same register, snapshot and evaluation time produced different plans")
	}
	var plan tombstones.ReadOnlyPlan
	if err := json.Unmarshal(first.Bytes(), &plan); err != nil {
		t.Fatal(err)
	}
	if plan.PlanHash == "" || plan.PlanID == "" || plan.Summary.AccountsToFence != 1 ||
		len(plan.Actions) != 1 || plan.Actions[0].Operation != "fence_account" {
		t.Fatalf("unexpected restore plan: %+v", plan)
	}
}

func TestRunPlanRejectsTrailingSnapshotDocument(t *testing.T) {
	publicKey, privateKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	registerPath := filepath.Join(t.TempDir(), "tombstones.jsonl")
	if _, err := tombstones.Append(registerPath, tombstones.Event{
		EventID: strings.Repeat("2", 64), EventType: "account_deleted",
		AccountRef: strings.Repeat("b", 64),
	}, privateKey); err != nil {
		t.Fatal(err)
	}
	snapshotPath := filepath.Join(t.TempDir(), "snapshot.json")
	content := fmt.Sprintf(
		`{"backup_id":"backup-test","register_sequence":0,"register_hash":"","accounts":[{"ref":"%s"}],"recordings":[]} {}`,
		strings.Repeat("b", 64),
	)
	if err := os.WriteFile(snapshotPath, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	values := map[string]string{
		"GHIF_TOMBSTONE_REGISTER_PATH": registerPath,
		"GHIF_TOMBSTONE_PUBLIC_KEY":    base64.StdEncoding.EncodeToString(publicKey),
	}
	err = run([]string{"plan", "--snapshot-file", snapshotPath, "--backup-id", "backup-test",
		"--checkpoint-sequence", "0", "--evaluated-at", "2026-12-05T12:00:00Z"},
		func(key string) string { return values[key] }, &bytes.Buffer{})
	if err == nil {
		t.Fatal("trailing JSON document must be rejected")
	}
}


func TestRunPlanRejectsRecordingWithoutExplicitHoldInventory(t *testing.T) {
	publicKey, privateKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	registerPath := filepath.Join(t.TempDir(), "tombstones.jsonl")
	if _, err := tombstones.Append(registerPath, tombstones.Event{
		EventID: strings.Repeat("3", 64), EventType: "account_deleted",
		AccountRef: strings.Repeat("c", 64),
	}, privateKey); err != nil {
		t.Fatal(err)
	}
	snapshotPath := filepath.Join(t.TempDir(), "snapshot.json")
	content := fmt.Sprintf(
		`{"backup_id":"backup-test","register_sequence":0,"register_hash":"","accounts":[],"recordings":[{"ref":"%s","account_ref":"%s","object_present":true,"result_rows":0,"provider_references":0}]}`,
		strings.Repeat("d", 64), strings.Repeat("c", 64),
	)
	if err := os.WriteFile(snapshotPath, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	values := map[string]string{
		"GHIF_TOMBSTONE_REGISTER_PATH": registerPath,
		"GHIF_TOMBSTONE_PUBLIC_KEY":    base64.StdEncoding.EncodeToString(publicKey),
	}
	err = run([]string{"plan", "--snapshot-file", snapshotPath, "--backup-id", "backup-test",
		"--checkpoint-sequence", "0", "--evaluated-at", "2026-12-05T12:00:00Z"},
		func(key string) string { return values[key] }, &bytes.Buffer{})
	if err == nil {
		t.Fatal("snapshot without an explicit hold inventory must fail closed")
	}
}
