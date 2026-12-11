package tombstones

import (
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"
)

var ErrInvalidRestorePlan = errors.New("restore reconciliation plan input is invalid")

// RestoreCheckpoint binds a plan to one paired database/object-store backup and
// the exact signed-register prefix known to be represented by that backup.
type RestoreCheckpoint struct {
	BackupID             string
	Sequence             uint64
	EventHash            string
	SourceKeyFingerprint string
}

type SnapshotAccount struct {
	Ref string
}

type SnapshotHold struct {
	Ref               string
	ReasonCode        string
	ReferenceHash     string
	ActorRole         string
	ExpiresAt         *time.Time
	ReleasedAt        *time.Time
	ReleasedBy        string
	ReleaseReasonCode string
}

type SnapshotRecording struct {
	Ref                string
	AccountRef         string
	ObjectPresent      bool
	ResultRows         int
	ProviderReferences int
	Holds              []SnapshotHold
}

// RestoreSnapshot contains only opaque references and aggregate state. The
// database/object-store reader that builds it must use a read-only transaction.
type RestoreSnapshot struct {
	BackupID         string
	RegisterSequence uint64
	RegisterHash     string
	Accounts         []SnapshotAccount
	Recordings       []SnapshotRecording
}

type PlanAction struct {
	Sequence           uint64 `json:"sequence"`
	EventID            string `json:"event_id"`
	Operation          string `json:"operation"`
	Outcome            string `json:"outcome"`
	AccountRef         string `json:"account_ref,omitempty"`
	RecordingRef       string `json:"recording_ref,omitempty"`
	HoldRef            string `json:"hold_ref,omitempty"`
	ObjectPresent      bool   `json:"object_present,omitempty"`
	ResultRows         int    `json:"result_rows,omitempty"`
	ProviderReferences int    `json:"provider_references,omitempty"`
}

type PlanConflict struct {
	Sequence uint64 `json:"sequence"`
	Code     string `json:"code"`
	Scope    string `json:"scope"`
}

type PlanSummary struct {
	EventsToReplay      int `json:"events_to_replay"`
	Actions             int `json:"actions"`
	Conflicts           int `json:"conflicts"`
	AccountsToFence     int `json:"accounts_to_fence"`
	RecordingsToClean   int `json:"recordings_to_clean"`
	HoldsToRestore      int `json:"holds_to_restore"`
	RetentionExceptions int `json:"retention_exceptions"`
}

type ReadOnlyPlan struct {
	Version              int            `json:"version"`
	BackupID             string         `json:"backup_id"`
	CheckpointSequence   uint64         `json:"checkpoint_sequence"`
	EventFrom            uint64         `json:"event_from_sequence"`
	EventThrough         uint64         `json:"event_through_sequence"`
	RegisterHeadHash     string         `json:"register_head_hash"`
	SourceKeyFingerprint string         `json:"source_key_fingerprint"`
	EvaluatedAt          time.Time      `json:"evaluated_at"`
	Summary              PlanSummary    `json:"summary"`
	Actions              []PlanAction   `json:"actions"`
	Conflicts            []PlanConflict `json:"conflicts"`
	PlanID               string         `json:"plan_id"`
	PlanHash             string         `json:"plan_hash"`
}

type planHold struct {
	created  Event
	released bool
}

type planDigest struct {
	Version              int
	BackupID             string
	CheckpointSequence   uint64
	EventFrom            uint64
	EventThrough         uint64
	RegisterHeadHash     string
	SourceKeyFingerprint string
	EvaluatedAt          time.Time
	Summary              PlanSummary
	Actions              []PlanAction
	Conflicts            []PlanConflict
}

// BuildReadOnlyPlan accepts the complete event stream and verifies every
// signature before deriving a deterministic plan. It never writes to the
// snapshot, register, database, object store, or provider.
func BuildReadOnlyPlan(events []Event, publicKey ed25519.PublicKey, checkpoint RestoreCheckpoint, snapshot RestoreSnapshot, evaluatedAt time.Time) (ReadOnlyPlan, error) {
	if !validBackupID(checkpoint.BackupID) || len(publicKey) != ed25519.PublicKeySize || evaluatedAt.IsZero() ||
		!validReferenceHash(checkpoint.SourceKeyFingerprint) || checkpoint.SourceKeyFingerprint != PublicKeyFingerprint(publicKey) {
		return ReadOnlyPlan{}, ErrInvalidRestorePlan
	}
	if err := verifyPlanEvents(events, publicKey); err != nil {
		return ReadOnlyPlan{}, err
	}
	if checkpoint.Sequence > uint64(len(events)) {
		return ReadOnlyPlan{}, ErrInvalidRestorePlan
	}
	expectedHash := ""
	if checkpoint.Sequence > 0 {
		expectedHash = events[checkpoint.Sequence-1].EventHash
	}
	if checkpoint.EventHash != expectedHash ||
		snapshot.BackupID != checkpoint.BackupID ||
		snapshot.RegisterSequence != checkpoint.Sequence ||
		snapshot.RegisterHash != checkpoint.EventHash {
		return ReadOnlyPlan{}, fmt.Errorf("%w: backup checkpoint does not match the verified register", ErrInvalidRestorePlan)
	}

	accounts := make(map[string]struct{}, len(snapshot.Accounts))
	for _, account := range snapshot.Accounts {
		if !validReferenceHash(account.Ref) {
			return ReadOnlyPlan{}, ErrInvalidRestorePlan
		}
		if _, exists := accounts[account.Ref]; exists {
			return ReadOnlyPlan{}, ErrInvalidRestorePlan
		}
		accounts[account.Ref] = struct{}{}
	}
	recordings := make(map[string]SnapshotRecording, len(snapshot.Recordings))
	snapshotHolds := make(map[string]SnapshotHold)
	snapshotHoldOwners := make(map[string]SnapshotRecording)
	for _, recording := range snapshot.Recordings {
		if !validReferenceHash(recording.Ref) || !validReferenceHash(recording.AccountRef) ||
			recording.ResultRows < 0 || recording.ProviderReferences < 0 {
			return ReadOnlyPlan{}, ErrInvalidRestorePlan
		}
		if _, exists := recordings[recording.Ref]; exists {
			return ReadOnlyPlan{}, ErrInvalidRestorePlan
		}
		recording.Holds = append([]SnapshotHold(nil), recording.Holds...)
		sort.Slice(recording.Holds, func(i, j int) bool { return recording.Holds[i].Ref < recording.Holds[j].Ref })
		for _, hold := range recording.Holds {
			if !validReferenceHash(hold.Ref) || !validSnapshotHoldReason(hold.ReasonCode) {
				return ReadOnlyPlan{}, ErrInvalidRestorePlan
			}
			if _, exists := snapshotHolds[hold.Ref]; exists {
				return ReadOnlyPlan{}, ErrInvalidRestorePlan
			}
			snapshotHolds[hold.Ref] = hold
			snapshotHoldOwners[hold.Ref] = recording
		}
		recordings[recording.Ref] = recording
	}

	holdStates := make(map[string]planHold)
	holdCreates := make(map[string]Event)
	holdReleases := make(map[string]Event)
	for i, event := range events {
		if event.EventType == "retention_hold_created" {
			holdCreates[event.HoldRef] = event
		}
		if event.EventType == "retention_hold_released" {
			holdReleases[event.HoldRef] = event
		}
		if uint64(i+1) <= checkpoint.Sequence {
			if err := applyHoldLifecycleFromPlan(holdStates, event); err != nil {
				return ReadOnlyPlan{}, err
			}
		}
	}

	conflicts := make([]PlanConflict, 0)
	addConflict := func(sequence uint64, code, scope string) {
		conflicts = append(conflicts, PlanConflict{Sequence: sequence, Code: code, Scope: scope})
	}

	// A snapshot must contain every hold row created by the checkpoint prefix,
	// and must not contain a hold first created after that prefix.
	for ref, created := range holdCreates {
		createdBeforeCheckpoint := created.Sequence <= checkpoint.Sequence
		_, present := snapshotHolds[ref]
		state := holdStates[ref]
		if created.SchemaVersion == LegacySchemaVersion && !state.released &&
			(created.ExpiresAt == nil || evaluatedAt.Before(*created.ExpiresAt)) {
			addConflict(created.Sequence, "manual_recovery_required", ref)
		}
		if createdBeforeCheckpoint != present {
			addConflict(created.Sequence, "snapshot_hold_checkpoint_mismatch", ref)
			continue
		}
		if present {
			hold := snapshotHolds[ref]
			if hold.ReasonCode != created.ReasonCode ||
				(created.SchemaVersion == SchemaVersion &&
					(hold.ReferenceHash != created.ReferenceHash || hold.ActorRole != created.ActorRole)) ||
				!samePlanExpiry(hold.ExpiresAt, created.ExpiresAt) {
				addConflict(created.Sequence, "snapshot_hold_metadata_mismatch", ref)
			}
			if (hold.ReleasedAt != nil) != state.released {
				addConflict(created.Sequence, "snapshot_hold_release_mismatch", ref)
			}
			if state.released {
				release := holdReleases[ref]
				if hold.ReleasedBy != release.ActorRole || hold.ReleaseReasonCode != release.ReasonCode {
					addConflict(release.Sequence, "snapshot_hold_release_metadata_mismatch", ref)
				}
			}
		}
	}
	for ref := range snapshotHolds {
		created, exists := holdCreates[ref]
		if !exists {
			addConflict(checkpoint.Sequence, "snapshot_hold_missing_register_event", ref)
			continue
		}
		owner := snapshotHoldOwners[ref]
		if owner.Ref != created.RecordingRef || owner.AccountRef != created.AccountRef {
			addConflict(created.Sequence, "snapshot_hold_scope_mismatch", ref)
		}
	}

	plan := ReadOnlyPlan{
		Version:              1,
		BackupID:             checkpoint.BackupID,
		CheckpointSequence:   checkpoint.Sequence,
		EventFrom:            checkpoint.Sequence + 1,
		EventThrough:         uint64(len(events)),
		RegisterHeadHash:     checkpoint.EventHash,
		SourceKeyFingerprint: checkpoint.SourceKeyFingerprint,
		EvaluatedAt:          evaluatedAt.UTC(),
		Actions:              make([]PlanAction, 0),
		Conflicts:            conflicts,
	}
	if len(events) > 0 {
		plan.RegisterHeadHash = events[len(events)-1].EventHash
	}

	// Rebuild the hold state at the checkpoint, then advance it in event order.
	holdStates = make(map[string]planHold)
	for i, event := range events {
		if uint64(i+1) > checkpoint.Sequence {
			break
		}
		if err := applyHoldLifecycleFromPlan(holdStates, event); err != nil {
			return ReadOnlyPlan{}, err
		}
	}

	scheduledCleanup := make(map[string]bool)
	pendingDeletions := make(map[string]SnapshotRecording)
	recordingRefs := make([]string, 0, len(recordings))
	for ref := range recordings {
		recordingRefs = append(recordingRefs, ref)
	}
	sort.Strings(recordingRefs)

	for _, event := range events {
		if event.Sequence <= checkpoint.Sequence {
			continue
		}
		if err := applyHoldLifecycleFromPlan(holdStates, event); err != nil {
			return ReadOnlyPlan{}, err
		}
		switch event.EventType {
		case "account_deleted":
			if _, exists := accounts[event.AccountRef]; exists {
				plan.Actions = append(plan.Actions, PlanAction{
					Sequence: event.Sequence, EventID: event.EventID, Operation: "fence_account",
					Outcome: "apply", AccountRef: event.AccountRef,
				})
				plan.Summary.AccountsToFence++
			} else {
				plan.Actions = append(plan.Actions, PlanAction{
					Sequence: event.Sequence, EventID: event.EventID, Operation: "fence_account",
					Outcome: "already_absent", AccountRef: event.AccountRef,
				})
			}
			for _, ref := range recordingRefs {
				recording := recordings[ref]
				if recording.AccountRef == event.AccountRef {
					appendRecordingPlan(&plan, event, recording, activePlanHold(holdStates, event.AccountRef, ref, evaluatedAt), scheduledCleanup, pendingDeletions, addConflict)
				}
			}
		case "recording_deleted":
			if recording, exists := recordings[event.RecordingRef]; exists {
				appendRecordingPlan(&plan, event, recording, activePlanHold(holdStates, event.AccountRef, event.RecordingRef, evaluatedAt), scheduledCleanup, pendingDeletions, addConflict)
			} else {
				plan.Actions = append(plan.Actions, PlanAction{
					Sequence: event.Sequence, EventID: event.EventID, Operation: "cleanup_recording",
					Outcome: "already_absent", AccountRef: event.AccountRef, RecordingRef: event.RecordingRef,
				})
			}
		case "retention_hold_created":
			if _, exists := recordings[event.RecordingRef]; !exists {
				addConflict(event.Sequence, "hold_target_missing", event.HoldRef)
			}
			if event.SchemaVersion == LegacySchemaVersion && activePlanHold(holdStates, event.AccountRef, event.RecordingRef, evaluatedAt) == event.HoldRef {
				addConflict(event.Sequence, "manual_recovery_required", event.HoldRef)
				plan.Actions = append(plan.Actions, PlanAction{
					Sequence: event.Sequence, EventID: event.EventID, Operation: "restore_hold",
					Outcome: "manual_recovery_required", AccountRef: event.AccountRef,
					RecordingRef: event.RecordingRef, HoldRef: event.HoldRef,
				})
			} else {
				plan.Actions = append(plan.Actions, PlanAction{
					Sequence: event.Sequence, EventID: event.EventID, Operation: "restore_hold",
					Outcome: "apply", AccountRef: event.AccountRef,
					RecordingRef: event.RecordingRef, HoldRef: event.HoldRef,
				})
				plan.Summary.HoldsToRestore++
			}
		case "retention_hold_released":
			if event.SchemaVersion == LegacySchemaVersion {
				reconstructable := false
				if recording, exists := recordings[event.RecordingRef]; exists {
					for _, hold := range recording.Holds {
						if hold.Ref == event.HoldRef && hold.ReleasedAt != nil && hold.ReleasedBy != "" &&
							hold.ReleaseReasonCode == event.ReasonCode {
							reconstructable = true
							break
						}
					}
				}
				if !reconstructable {
					addConflict(event.Sequence, "manual_recovery_required", event.HoldRef)
					plan.Actions = append(plan.Actions, PlanAction{
						Sequence: event.Sequence, EventID: event.EventID, Operation: "release_hold",
						Outcome: "manual_recovery_required", AccountRef: event.AccountRef,
						RecordingRef: event.RecordingRef, HoldRef: event.HoldRef,
					})
					continue
				}
			}
			plan.Actions = append(plan.Actions, PlanAction{
				Sequence: event.Sequence, EventID: event.EventID, Operation: "release_hold",
				Outcome: "apply", AccountRef: event.AccountRef,
				RecordingRef: event.RecordingRef, HoldRef: event.HoldRef,
			})
			if recording, pending := pendingDeletions[event.RecordingRef]; pending && !scheduledCleanup[event.RecordingRef] &&
				activePlanHold(holdStates, event.AccountRef, event.RecordingRef, evaluatedAt) == "" {
				plan.Actions = append(plan.Actions, PlanAction{
					Sequence: event.Sequence, EventID: event.EventID, Operation: "cleanup_recording",
					Outcome: "apply", AccountRef: recording.AccountRef,
					RecordingRef: recording.Ref, ObjectPresent: recording.ObjectPresent,
					ResultRows: recording.ResultRows, ProviderReferences: recording.ProviderReferences,
				})
				scheduledCleanup[event.RecordingRef] = true
				plan.Summary.RecordingsToClean++
			}
		}
	}

	// addConflict appends to the local slice captured before plan construction.
	// Copy its final contents into the plan after all event-time conflicts are collected.
	plan.Conflicts = conflicts

	sort.SliceStable(plan.Actions, func(i, j int) bool {
		return plan.Actions[i].Sequence < plan.Actions[j].Sequence
	})
	sort.SliceStable(plan.Conflicts, func(i, j int) bool {
		if plan.Conflicts[i].Sequence != plan.Conflicts[j].Sequence {
			return plan.Conflicts[i].Sequence < plan.Conflicts[j].Sequence
		}
		if plan.Conflicts[i].Code != plan.Conflicts[j].Code {
			return plan.Conflicts[i].Code < plan.Conflicts[j].Code
		}
		return plan.Conflicts[i].Scope < plan.Conflicts[j].Scope
	})
	plan.Summary.EventsToReplay = len(events) - int(checkpoint.Sequence)
	plan.Summary.Actions = len(plan.Actions)
	plan.Summary.Conflicts = len(plan.Conflicts)
	for _, conflict := range plan.Conflicts {
		if conflict.Code == "active_hold_preserved" || conflict.Code == "manual_recovery_required" {
			plan.Summary.RetentionExceptions++
		}
	}

	payload, err := json.Marshal(planDigest{
		Version: plan.Version, BackupID: plan.BackupID, CheckpointSequence: plan.CheckpointSequence,
		EventFrom: plan.EventFrom, EventThrough: plan.EventThrough, RegisterHeadHash: plan.RegisterHeadHash,
		SourceKeyFingerprint: plan.SourceKeyFingerprint,
		EvaluatedAt:          plan.EvaluatedAt, Summary: plan.Summary, Actions: plan.Actions, Conflicts: plan.Conflicts,
	})
	if err != nil {
		return ReadOnlyPlan{}, fmt.Errorf("%w: encode plan", ErrInvalidRestorePlan)
	}
	digest := sha256.Sum256(payload)
	plan.PlanHash = hex.EncodeToString(digest[:])
	plan.PlanID = "restore-" + hex.EncodeToString(digest[:12])
	return plan, nil
}

func verifyPlanEvents(events []Event, publicKey ed25519.PublicKey) error {
	previous := ""
	seen := make(map[string]struct{}, len(events))
	holds := make(map[string]holdLifecycle)
	for i, event := range events {
		if event.Sequence != uint64(i+1) || event.PreviousHash != previous ||
			event.CreatedAt.IsZero() || !validEvent(event) || !validReferenceHash(event.EventHash) {
			return ErrInvalidRestorePlan
		}
		if _, exists := seen[event.EventID]; exists {
			return ErrInvalidRestorePlan
		}
		unsigned, err := json.Marshal(toUnsigned(event))
		if err != nil {
			return ErrInvalidRestorePlan
		}
		sum := sha256.Sum256(unsigned)
		if hex.EncodeToString(sum[:]) != event.EventHash {
			return ErrInvalidRestorePlan
		}
		signature, err := hex.DecodeString(event.Signature)
		if err != nil || !ed25519.Verify(publicKey, append(unsigned, sum[:]...), signature) {
			return ErrInvalidRestorePlan
		}
		if err = applyHoldLifecycle(holds, event); err != nil {
			return ErrInvalidRestorePlan
		}
		seen[event.EventID] = struct{}{}
		previous = event.EventHash
	}
	return nil
}

func applyHoldLifecycleFromPlan(states map[string]planHold, event Event) error {
	switch event.EventType {
	case "retention_hold_created":
		if _, exists := states[event.HoldRef]; exists {
			return ErrInvalidRestorePlan
		}
		states[event.HoldRef] = planHold{created: event}
	case "retention_hold_released":
		state, exists := states[event.HoldRef]
		if !exists || state.released || state.created.AccountRef != event.AccountRef ||
			state.created.RecordingRef != event.RecordingRef {
			return ErrInvalidRestorePlan
		}
		state.released = true
		states[event.HoldRef] = state
	}
	return nil
}

func activePlanHold(states map[string]planHold, accountRef, recordingRef string, evaluatedAt time.Time) string {
	refs := make([]string, 0, len(states))
	for ref := range states {
		refs = append(refs, ref)
	}
	sort.Strings(refs)
	for _, ref := range refs {
		state := states[ref]
		if state.created.AccountRef != accountRef || state.created.RecordingRef != recordingRef || state.released {
			continue
		}
		if state.created.ExpiresAt == nil || evaluatedAt.Before(*state.created.ExpiresAt) {
			return ref
		}
	}
	return ""
}

func appendRecordingPlan(plan *ReadOnlyPlan, event Event, recording SnapshotRecording, activeHold string, scheduledCleanup map[string]bool, pendingDeletions map[string]SnapshotRecording, addConflict func(uint64, string, string)) {
	pendingDeletions[recording.Ref] = recording
	if activeHold != "" {
		plan.Actions = append(plan.Actions, PlanAction{
			Sequence: event.Sequence, EventID: event.EventID, Operation: "preserve_held_recording",
			Outcome: "retention_exception", AccountRef: recording.AccountRef,
			RecordingRef: recording.Ref, HoldRef: activeHold,
			ObjectPresent: recording.ObjectPresent, ResultRows: recording.ResultRows,
			ProviderReferences: recording.ProviderReferences,
		})
		addConflict(event.Sequence, "active_hold_preserved", activeHold)
		return
	}
	if scheduledCleanup[recording.Ref] {
		return
	}
	plan.Actions = append(plan.Actions, PlanAction{
		Sequence: event.Sequence, EventID: event.EventID, Operation: "cleanup_recording",
		Outcome: "apply", AccountRef: recording.AccountRef, RecordingRef: recording.Ref,
		ObjectPresent: recording.ObjectPresent, ResultRows: recording.ResultRows,
		ProviderReferences: recording.ProviderReferences,
	})
	scheduledCleanup[recording.Ref] = true
	plan.Summary.RecordingsToClean++
}

func validBackupID(value string) bool {
	if value == "" || len(value) > 128 || strings.TrimSpace(value) != value {
		return false
	}
	for _, r := range value {
		if !(r >= 'a' && r <= 'z') && !(r >= 'A' && r <= 'Z') &&
			!(r >= '0' && r <= '9') && !strings.ContainsRune("._:-", r) {
			return false
		}
	}
	return true
}

func samePlanExpiry(a, b *time.Time) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return a.Equal(*b)
}

func validSnapshotHoldReason(value string) bool {
	switch value {
	case "legal_hold", "regulatory_retention", "investigation":
		return true
	default:
		return false
	}
}

func PublicKeyFingerprint(publicKey ed25519.PublicKey) string {
	sum := sha256.Sum256(publicKey)
	return hex.EncodeToString(sum[:])
}
