package main

import (
	"bytes"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/mojtaba-arvin/ghif/internal/tombstones"
)

const maxRestoreSnapshotBytes = 16 << 20

type restoreSnapshotInput struct {
	BackupID         string                     `json:"backup_id"`
	RegisterSequence *uint64                    `json:"register_sequence"`
	RegisterHash     *string                    `json:"register_hash"`
	Accounts         []restoreSnapshotAccount   `json:"accounts"`
	Recordings       []restoreSnapshotRecording `json:"recordings"`
}

type restoreSnapshotAccount struct {
	Ref string `json:"ref"`
}

type restoreSnapshotRecording struct {
	Ref                string                `json:"ref"`
	AccountRef         string                `json:"account_ref"`
	ObjectPresent      *bool                 `json:"object_present"`
	ResultRows         *int                  `json:"result_rows"`
	ProviderReferences *int                  `json:"provider_references"`
	Holds              []restoreSnapshotHold `json:"holds"`
}

type restoreSnapshotHold struct {
	Ref               string     `json:"ref"`
	ReasonCode        string     `json:"reason_code"`
	ReferenceHash     string     `json:"reference_hash"`
	ActorRole         string     `json:"actor_role"`
	ExpiresAt         *time.Time `json:"expires_at"`
	ReleasedAt        *time.Time `json:"released_at"`
	ReleasedBy        string     `json:"released_by"`
	ReleaseReasonCode string     `json:"release_reason_code"`
}

// runPlan verifies the independent register and creates a deterministic plan
// from a content-free, operator-supplied snapshot. It never opens a database or
// object store and never mutates the register or snapshot.
func runPlan(args []string, getenv environment, output io.Writer) error {
	flags := flag.NewFlagSet("plan", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	snapshotPath := flags.String("snapshot-file", "", "content-free restore snapshot JSON")
	backupID := flags.String("backup-id", "", "paired database/object-store backup identifier")
	checkpointSequence := flags.Uint64("checkpoint-sequence", 0, "register sequence represented by the backup")
	checkpointEventHash := flags.String("checkpoint-event-hash", "", "register event hash at the backup checkpoint")
	evaluatedAtText := flags.String("evaluated-at", "", "fixed RFC3339 timestamp used for deterministic hold evaluation")
	if err := flags.Parse(args); err != nil || flags.NArg() != 0 {
		return errors.New("invalid plan arguments")
	}
	if strings.TrimSpace(*snapshotPath) == "" || strings.TrimSpace(*backupID) == "" || strings.TrimSpace(*evaluatedAtText) == "" {
		return errors.New("--snapshot-file, --backup-id and --evaluated-at are required")
	}
	evaluatedAt, err := time.Parse(time.RFC3339Nano, *evaluatedAtText)
	if err != nil {
		return errors.New("--evaluated-at must be RFC3339 with an explicit timezone")
	}
	registerPath := strings.TrimSpace(getenv("GHIF_TOMBSTONE_REGISTER_PATH"))
	if registerPath == "" {
		return errors.New("GHIF_TOMBSTONE_REGISTER_PATH is required")
	}
	encodedKey := strings.TrimSpace(getenv("GHIF_TOMBSTONE_PUBLIC_KEY"))
	publicKeyBytes, err := base64.StdEncoding.DecodeString(encodedKey)
	if err != nil || len(publicKeyBytes) != 32 {
		return errors.New("GHIF_TOMBSTONE_PUBLIC_KEY must be a base64-encoded Ed25519 public key")
	}
	publicKey := ed25519.PublicKey(publicKeyBytes)
	events, err := tombstones.Verify(registerPath, publicKey)
	if err != nil {
		return fmt.Errorf("verify external register: %w", err)
	}
	snapshot, err := readRestoreSnapshot(*snapshotPath)
	if err != nil {
		return err
	}
	checkpoint := tombstones.RestoreCheckpoint{
		BackupID:             *backupID,
		Sequence:             *checkpointSequence,
		EventHash:            strings.TrimSpace(*checkpointEventHash),
		SourceKeyFingerprint: tombstones.PublicKeyFingerprint(publicKey),
	}
	plan, err := tombstones.BuildReadOnlyPlan(events, publicKey, checkpoint, snapshot, evaluatedAt.UTC())
	if err != nil {
		return fmt.Errorf("build read-only restore plan: %w", err)
	}
	encoder := json.NewEncoder(output)
	encoder.SetIndent("", "  ")
	if err := encoder.Encode(plan); err != nil {
		return errors.New("restore plan could not be written")
	}
	return nil
}

func readRestoreSnapshot(path string) (tombstones.RestoreSnapshot, error) {
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() {
		return tombstones.RestoreSnapshot{}, errors.New("restore snapshot must be an existing regular file")
	}
	file, err := os.Open(path)
	if err != nil {
		return tombstones.RestoreSnapshot{}, errors.New("restore snapshot could not be opened")
	}
	defer file.Close()
	openedInfo, err := file.Stat()
	if err != nil || !openedInfo.Mode().IsRegular() || !os.SameFile(info, openedInfo) {
		return tombstones.RestoreSnapshot{}, errors.New("restore snapshot changed while opening")
	}
	data, err := io.ReadAll(io.LimitReader(file, maxRestoreSnapshotBytes+1))
	if err != nil || len(data) > maxRestoreSnapshotBytes {
		return tombstones.RestoreSnapshot{}, errors.New("restore snapshot exceeds the 16 MiB limit or could not be read")
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	var input restoreSnapshotInput
	if err := decoder.Decode(&input); err != nil {
		return tombstones.RestoreSnapshot{}, errors.New("restore snapshot JSON is invalid")
	}
	if input.BackupID == "" || input.RegisterSequence == nil || input.RegisterHash == nil || input.Accounts == nil || input.Recordings == nil {
		return tombstones.RestoreSnapshot{}, errors.New("restore snapshot must explicitly include backup_id, register_sequence, register_hash, accounts and recordings")
	}
	var trailing any
	if err := decoder.Decode(&trailing); !errors.Is(err, io.EOF) {
		return tombstones.RestoreSnapshot{}, errors.New("restore snapshot must contain exactly one JSON document")
	}
	snapshot := tombstones.RestoreSnapshot{
		BackupID: input.BackupID, RegisterSequence: *input.RegisterSequence,
		RegisterHash: *input.RegisterHash,
		Accounts:     make([]tombstones.SnapshotAccount, 0, len(input.Accounts)),
		Recordings:   make([]tombstones.SnapshotRecording, 0, len(input.Recordings)),
	}
	for _, account := range input.Accounts {
		snapshot.Accounts = append(snapshot.Accounts, tombstones.SnapshotAccount{Ref: account.Ref})
	}
	for _, recording := range input.Recordings {
		if recording.ObjectPresent == nil || recording.ResultRows == nil || recording.ProviderReferences == nil || recording.Holds == nil {
			return tombstones.RestoreSnapshot{}, errors.New("each restore snapshot recording must explicitly include object_present, result_rows, provider_references and holds")
		}
		mapped := tombstones.SnapshotRecording{
			Ref: recording.Ref, AccountRef: recording.AccountRef,
			ObjectPresent: *recording.ObjectPresent, ResultRows: *recording.ResultRows,
			ProviderReferences: *recording.ProviderReferences,
			Holds:              make([]tombstones.SnapshotHold, 0, len(recording.Holds)),
		}
		for _, hold := range recording.Holds {
			mapped.Holds = append(mapped.Holds, tombstones.SnapshotHold{
				Ref: hold.Ref, ReasonCode: hold.ReasonCode, ReferenceHash: hold.ReferenceHash,
				ActorRole: hold.ActorRole, ExpiresAt: hold.ExpiresAt, ReleasedAt: hold.ReleasedAt,
				ReleasedBy: hold.ReleasedBy, ReleaseReasonCode: hold.ReleaseReasonCode,
			})
		}
		snapshot.Recordings = append(snapshot.Recordings, mapped)
	}
	return snapshot, nil
}
