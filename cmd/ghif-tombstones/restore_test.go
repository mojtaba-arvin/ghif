package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mojtaba-arvin/ghif/internal/tombstones"
)

func validRestorePlanFile(t *testing.T) (string, tombstones.ReadOnlyPlan) {
	t.Helper()
	plan := tombstones.ReadOnlyPlan{
		Version: 1, BackupID: "backup-test", EvaluatedAt: time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC),
		Actions: []tombstones.PlanAction{}, Conflicts: []tombstones.PlanConflict{},
		PlanHash: strings.Repeat("a", 64),
	}
	data, err := json.Marshal(plan)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "plan.json")
	if err = os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	return path, plan
}

func TestReadRestorePlanAcceptsOneStrictVersionedDocument(t *testing.T) {
	path, expected := validRestorePlanFile(t)
	got, err := readRestorePlan(path)
	if err != nil {
		t.Fatal(err)
	}
	if got.PlanHash != expected.PlanHash || got.BackupID != expected.BackupID || got.Version != expected.Version {
		t.Fatalf("restore plan mismatch: %+v", got)
	}
}

func TestReadRestorePlanRejectsTrailingDocumentAndSymlink(t *testing.T) {
	path, plan := validRestorePlanFile(t)
	data, err := json.Marshal(plan)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(path, append(data, []byte(" {}")...), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err = readRestorePlan(path); err == nil {
		t.Fatal("trailing JSON document must be rejected")
	}
	link := filepath.Join(t.TempDir(), "plan-link.json")
	if err = os.Symlink(path, link); err != nil {
		t.Fatal(err)
	}
	if _, err = readRestorePlan(link); err == nil {
		t.Fatal("symlinked restore plan must be rejected")
	}
}

func TestRunApplyRequiresExplicitBackupIdentityBeforeConnecting(t *testing.T) {
	path, plan := validRestorePlanFile(t)
	values := map[string]string{
		"GHIF_RESTORE_RECONCILIATION_REQUIRED": "true",
	}
	var output bytes.Buffer
	err := run([]string{"apply", "--plan-file", path, "--confirm-plan-hash", plan.PlanHash},
		func(key string) string { return values[key] }, &output)
	if err == nil || !strings.Contains(err.Error(), "GHIF_RESTORE_BACKUP_ID") {
		t.Fatalf("apply must require the exact restore backup identity before connecting: %v", err)
	}
	if output.Len() != 0 {
		t.Fatal("failed apply must not emit a success summary")
	}
}

func TestRunSnapshotRequiresIndependentRestoreRegister(t *testing.T) {
	values := map[string]string{"GHIF_RESTORE_BACKUP_ID": "backup-test"}
	var output bytes.Buffer
	err := run([]string{"snapshot", "--backup-id", "backup-test", "--checkpoint-sequence", "0"},
		func(key string) string { return values[key] }, &output)
	if err == nil || !strings.Contains(err.Error(), "GHIF_RESTORE_TOMBSTONE_REGISTER_PATH") {
		t.Fatalf("snapshot must require an independent source register: %v", err)
	}
	if output.Len() != 0 {
		t.Fatal("failed snapshot must not emit a success document")
	}
}

func TestWriteRestoreSnapshotEmitsOnlyOpaqueReferencesAndAggregateState(t *testing.T) {
	snapshot := tombstones.RestoreSnapshot{
		BackupID: "backup-test", RegisterSequence: 0, RegisterHash: "",
		Accounts: []tombstones.SnapshotAccount{{Ref: strings.Repeat("a", 64)}},
		Recordings: []tombstones.SnapshotRecording{{
			Ref: strings.Repeat("b", 64), AccountRef: strings.Repeat("a", 64),
			ObjectPresent: true, ResultRows: 2, ProviderReferences: 1,
			Holds: []tombstones.SnapshotHold{},
		}},
	}
	var output bytes.Buffer
	if err := writeRestoreSnapshot(&output, snapshot); err != nil {
		t.Fatal(err)
	}
	for _, forbidden := range []string{"user_id", "recording_id", "object_key", "transcript"} {
		if strings.Contains(output.String(), forbidden) {
			t.Fatalf("snapshot disclosed forbidden field %q", forbidden)
		}
	}
	var decoded map[string]any
	if err := json.Unmarshal(output.Bytes(), &decoded); err != nil {
		t.Fatal(err)
	}
	if decoded["backup_id"] != "backup-test" {
		t.Fatalf("snapshot omitted backup identity: %v", decoded)
	}
}

func TestRunVerifyRestoreRequiresIndependentRegisterAndReceipt(t *testing.T) {
	values := map[string]string{
		"GHIF_RESTORE_BACKUP_ID":      "backup-test",
		"GHIF_TOMBSTONE_RECEIPT_PATH": filepath.Join(t.TempDir(), "receipts.jsonl"),
	}
	var output bytes.Buffer
	err := run([]string{"verify-restore"}, func(key string) string { return values[key] }, &output)
	if err == nil || !strings.Contains(err.Error(), "source-register and receipt paths") {
		t.Fatalf("verify-restore must require independent source and receipt paths: %v", err)
	}
	if output.Len() != 0 {
		t.Fatal("failed verification must not emit a success summary")
	}
}

func TestRunApplyRequiresAbsoluteIndependentRegisterPath(t *testing.T) {
	path, plan := validRestorePlanFile(t)
	values := map[string]string{
		"GHIF_RESTORE_BACKUP_ID":               "backup-test",
		"GHIF_RESTORE_RECONCILIATION_REQUIRED": "true",
		"GHIF_RESTORE_TOMBSTONE_REGISTER_PATH": "relative/register.jsonl",
	}
	var output bytes.Buffer
	err := run([]string{"apply", "--plan-file", path, "--confirm-plan-hash", plan.PlanHash},
		func(key string) string { return values[key] }, &output)
	if err == nil || !strings.Contains(err.Error(), "absolute path") {
		t.Fatalf("apply must require an absolute independent register path: %v", err)
	}
	if output.Len() != 0 {
		t.Fatal("failed apply must not emit a success summary")
	}
}
