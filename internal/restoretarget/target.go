package restoretarget

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mojtaba-arvin/ghif/internal/identity"
	"github.com/mojtaba-arvin/ghif/internal/objectstore"
	"github.com/mojtaba-arvin/ghif/internal/recordings"
	"github.com/mojtaba-arvin/ghif/internal/tombstones"
)

type recordingTarget struct {
	id, userID, deviceID, objectKey, status, accountRef string
	objectPresent                                       bool
	resultRows, providerReferences                      int
}

type holdTarget struct {
	id, recordingID, ref, registerRef, reasonCode, referenceHash, actorRole string
	expiresAt, releasedAt                                                   *time.Time
	releasedBy, releaseReasonCode                                           string
}

type Target struct {
	pool            *pgxpool.Pool
	store           objectstore.Store
	identifierKey   []byte
	plan            tombstones.ReadOnlyPlan
	events          []tombstones.Event
	identity        *identity.Repository
	recordings      *recordings.Service
	accounts        map[string]string
	recordingsByRef map[string]recordingTarget
	recordingsByID  map[string]recordingTarget
	holds           map[string]holdTarget
}

func New(ctx context.Context, pool *pgxpool.Pool, store objectstore.Store, identifierKey []byte, plan tombstones.ReadOnlyPlan, events []tombstones.Event) (*Target, tombstones.RestoreSnapshot, error) {
	if ctx == nil || pool == nil || store == nil || len(identifierKey) < 32 || plan.BackupID == "" || plan.CheckpointSequence > uint64(len(events)) {
		return nil, tombstones.RestoreSnapshot{}, errors.New("restore target configuration or checkpoint is invalid")
	}
	service, err := recordings.NewService(pool, store, recordings.Limits{
		MaxBytes: 16, PartBytes: 16, MaxParts: 1,
		SessionTTL: time.Hour, Retention: time.Hour, MaxDuration: time.Hour,
	})
	if err != nil {
		return nil, tombstones.RestoreSnapshot{}, fmt.Errorf("initialize scoped recording cleanup: %w", err)
	}
	target := &Target{
		pool: pool, store: store, identifierKey: append([]byte(nil), identifierKey...),
		plan: plan, events: append([]tombstones.Event(nil), events...),
		identity: identity.NewRepository(pool), recordings: service,
		accounts: make(map[string]string), recordingsByRef: make(map[string]recordingTarget),
		recordingsByID: make(map[string]recordingTarget), holds: make(map[string]holdTarget),
	}
	snapshot, err := target.Snapshot(ctx)
	if err != nil {
		return nil, tombstones.RestoreSnapshot{}, err
	}
	return target, snapshot, nil
}

// Snapshot reads a repeatable, read-only PostgreSQL view and checks object
// presence without creating buckets or changing any restored data.
func (t *Target) Snapshot(ctx context.Context) (tombstones.RestoreSnapshot, error) {
	tx, err := t.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return tombstones.RestoreSnapshot{}, fmt.Errorf("begin read-only restore snapshot: %w", err)
	}
	defer tx.Rollback(ctx)

	snapshot := tombstones.RestoreSnapshot{
		BackupID: t.plan.BackupID, RegisterSequence: t.plan.CheckpointSequence,
		Accounts:   make([]tombstones.SnapshotAccount, 0),
		Recordings: make([]tombstones.SnapshotRecording, 0),
	}
	if t.plan.CheckpointSequence > 0 {
		if t.plan.CheckpointSequence > uint64(len(t.events)) {
			return tombstones.RestoreSnapshot{}, errors.New("restore checkpoint exceeds verified register head")
		}
		checkpointEvent := t.events[t.plan.CheckpointSequence-1]
		if checkpointEvent.Sequence != t.plan.CheckpointSequence {
			return tombstones.RestoreSnapshot{}, errors.New("verified register sequence is not contiguous")
		}
		snapshot.RegisterHash = checkpointEvent.EventHash
	}

	accountRows, err := tx.Query(ctx, "SELECT id::text FROM users ORDER BY id")
	if err != nil {
		return tombstones.RestoreSnapshot{}, fmt.Errorf("read restore account references: %w", err)
	}
	for accountRows.Next() {
		var id string
		if err = accountRows.Scan(&id); err != nil {
			accountRows.Close()
			return tombstones.RestoreSnapshot{}, err
		}
		ref, refErr := tombstones.OpaqueRef(t.identifierKey, "account", id)
		if refErr != nil {
			accountRows.Close()
			return tombstones.RestoreSnapshot{}, refErr
		}
		t.accounts[ref] = id
		snapshot.Accounts = append(snapshot.Accounts, tombstones.SnapshotAccount{Ref: ref})
	}
	if err = accountRows.Err(); err != nil {
		accountRows.Close()
		return tombstones.RestoreSnapshot{}, err
	}
	accountRows.Close()

	type row struct {
		id, userID, deviceID, objectKey, status string
		resultRows, providerReferences          int
	}
	recordRows, err := tx.Query(ctx, "SELECT r.id::text,r.user_id::text,r.device_id::text,COALESCE(r.object_key,''),r.status,"+
		"(SELECT count(*) FROM processing_results pr WHERE pr.recording_id=r.id),"+
		"(SELECT count(*) FROM processing_jobs j "+
		"LEFT JOIN recording_provider_erasure_jobs e ON e.processing_job_id=j.id "+
		"LEFT JOIN account_deletion_provider_refs p ON p.processing_job_id=j.id "+
		"WHERE j.recording_id=r.id AND j.provider='voxpipe' "+
		"AND (j.provider_session_id IS NOT NULL OR j.attempts>0) "+
		"AND (e.id IS NULL OR e.state<>'completed' OR (p.id IS NOT NULL AND p.state<>'completed'))) "+
		"FROM recordings r ORDER BY r.id")
	if err != nil {
		return tombstones.RestoreSnapshot{}, fmt.Errorf("read restore recording references: %w", err)
	}
	recordings := make([]row, 0)
	for recordRows.Next() {
		var item row
		if err = recordRows.Scan(&item.id, &item.userID, &item.deviceID, &item.objectKey, &item.status, &item.resultRows, &item.providerReferences); err != nil {
			recordRows.Close()
			return tombstones.RestoreSnapshot{}, err
		}
		recordings = append(recordings, item)
	}
	if err = recordRows.Err(); err != nil {
		recordRows.Close()
		return tombstones.RestoreSnapshot{}, err
	}
	recordRows.Close()

	recordingIndex := make(map[string]int, len(recordings))
	for _, item := range recordings {
		accountRef, ok := t.accountRefForID(item.userID)
		if !ok {
			return tombstones.RestoreSnapshot{}, errors.New("recording owner is missing from restore account snapshot")
		}
		ref, refErr := tombstones.OpaqueRef(t.identifierKey, "recording", item.id)
		if refErr != nil {
			return tombstones.RestoreSnapshot{}, refErr
		}
		objectPresent := false
		if item.objectKey != "" {
			if versioned, ok := t.store.(objectstore.VersionPresence); ok {
				objectPresent, err = versioned.HasAnyVersion(ctx, item.objectKey)
				if err != nil {
					return tombstones.RestoreSnapshot{}, fmt.Errorf("inspect restored object versions: %w", err)
				}
			} else {
				_, headErr := t.store.Head(ctx, item.objectKey)
				switch {
				case headErr == nil:
					objectPresent = true
				case errors.Is(headErr, objectstore.ErrObjectNotFound):
					objectPresent = false
				default:
					return tombstones.RestoreSnapshot{}, fmt.Errorf("inspect restored object presence: %w", headErr)
				}
			}
		}
		mapped := recordingTarget{
			id: item.id, userID: item.userID, deviceID: item.deviceID,
			objectKey: item.objectKey, status: item.status, accountRef: accountRef,
			objectPresent: objectPresent, resultRows: item.resultRows, providerReferences: item.providerReferences,
		}
		t.recordingsByRef[ref] = mapped
		t.recordingsByID[item.id] = mapped
		recordingIndex[item.id] = len(snapshot.Recordings)
		snapshot.Recordings = append(snapshot.Recordings, tombstones.SnapshotRecording{
			Ref: ref, AccountRef: accountRef, ObjectPresent: objectPresent,
			ResultRows: item.resultRows, ProviderReferences: item.providerReferences,
			Holds: make([]tombstones.SnapshotHold, 0),
		})
	}

	holdRows, err := tx.Query(ctx, "SELECT id::text,recording_id::text,reason_code,reference_hash,created_by,"+
		"expires_at,released_at,COALESCE(released_by,''),COALESCE(release_reason_code,''),COALESCE(register_hold_ref,'') "+
		"FROM recording_retention_exceptions ORDER BY id")
	if err != nil {
		return tombstones.RestoreSnapshot{}, fmt.Errorf("read restore retention holds: %w", err)
	}
	for holdRows.Next() {
		var item holdTarget
		if err = holdRows.Scan(&item.id, &item.recordingID, &item.reasonCode, &item.referenceHash,
			&item.actorRole, &item.expiresAt, &item.releasedAt, &item.releasedBy,
			&item.releaseReasonCode, &item.registerRef); err != nil {
			holdRows.Close()
			return tombstones.RestoreSnapshot{}, err
		}
		item.ref = item.registerRef
		if item.ref == "" {
			item.ref, err = tombstones.OpaqueRef(t.identifierKey, "hold", item.recordingID+"\x00"+item.id)
			if err != nil {
				holdRows.Close()
				return tombstones.RestoreSnapshot{}, err
			}
		}
		index, ok := recordingIndex[item.recordingID]
		if !ok {
			holdRows.Close()
			return tombstones.RestoreSnapshot{}, errors.New("retention hold references a recording outside the restore snapshot")
		}
		t.holds[item.ref] = item
		snapshot.Recordings[index].Holds = append(snapshot.Recordings[index].Holds, tombstones.SnapshotHold{
			Ref: item.ref, ReasonCode: item.reasonCode, ReferenceHash: item.referenceHash,
			ActorRole: item.actorRole, ExpiresAt: item.expiresAt, ReleasedAt: item.releasedAt,
			ReleasedBy: item.releasedBy, ReleaseReasonCode: item.releaseReasonCode,
		})
	}
	if err = holdRows.Err(); err != nil {
		holdRows.Close()
		return tombstones.RestoreSnapshot{}, err
	}
	holdRows.Close()
	if err = tx.Commit(ctx); err != nil {
		return tombstones.RestoreSnapshot{}, fmt.Errorf("finish read-only restore snapshot: %w", err)
	}
	return snapshot, nil
}

func (t *Target) ApplyAction(ctx context.Context, action tombstones.PlanAction, event tombstones.Event) (tombstones.ApplyActionResult, error) {
	switch action.Operation {
	case "fence_account":
		return t.fenceAccount(ctx, action, event)
	case "cleanup_recording":
		return t.cleanupRecording(ctx, action, event)
	case "restore_hold":
		return t.restoreHold(ctx, action, event)
	case "release_hold":
		return t.releaseHold(ctx, action, event)
	default:
		return tombstones.ApplyActionResult{}, fmt.Errorf("unsupported restore action %q", action.Operation)
	}
}

func (t *Target) VerifyAction(ctx context.Context, action tombstones.PlanAction, event tombstones.Event) error {
	switch action.Operation {
	case "fence_account":
		if _, ok := t.accounts[action.AccountRef]; !ok && action.Outcome != "already_absent" {
			return errors.New("planned account fence target is missing from the restore snapshot")
		}
		return t.verifyAccountFence(ctx, action.AccountRef)
	case "cleanup_recording":
		if _, ok := t.recordingsByRef[action.RecordingRef]; !ok && action.Outcome != "already_absent" {
			return errors.New("planned recording cleanup target is missing from the restore snapshot")
		}
		return t.verifyRecordingCleanup(ctx, action.RecordingRef)
	case "restore_hold":
		return t.verifyRestoredHold(ctx, event)
	case "release_hold":
		return t.verifyReleasedHold(ctx, event)
	case "preserve_held_recording":
		return t.verifyPreservedRecording(ctx, action)
	default:
		return fmt.Errorf("unsupported restore verification %q", action.Operation)
	}
}

func (t *Target) VerifyEvent(ctx context.Context, event tombstones.Event, plan tombstones.ReadOnlyPlan) (tombstones.ApplyActionResult, error) {
	switch event.EventType {
	case "account_deleted":
		if err := t.verifyAccountFence(ctx, event.AccountRef); err != nil {
			return tombstones.ApplyActionResult{}, err
		}
		return tombstones.ApplyActionResult{Result: "already_applied"}, nil
	case "recording_deleted":
		record, ok := t.recordingsByRef[event.RecordingRef]
		if !ok {
			return tombstones.ApplyActionResult{Result: "already_applied"}, nil
		}
		if holdRef, active := t.activeHoldForRecording(record.id); active {
			action := tombstones.PlanAction{
				RecordingRef: event.RecordingRef, HoldRef: holdRef,
				ObjectPresent: record.objectPresent, ResultRows: record.resultRows,
				ProviderReferences: record.providerReferences,
			}
			if err := t.verifyPreservedRecording(ctx, action); err != nil {
				return tombstones.ApplyActionResult{}, err
			}
			return tombstones.ApplyActionResult{Result: "preserved", ReasonCode: "ACTIVE_HOLD_PRESERVED"}, nil
		}
		if err := t.verifyRecordingCleanup(ctx, event.RecordingRef); err != nil {
			return tombstones.ApplyActionResult{}, err
		}
		return tombstones.ApplyActionResult{Result: "already_applied"}, nil
	case "retention_hold_created":
		if err := t.verifyRestoredHold(ctx, event); err != nil {
			return tombstones.ApplyActionResult{}, err
		}
		return tombstones.ApplyActionResult{Result: "already_applied"}, nil
	case "retention_hold_released":
		if err := t.verifyReleasedHold(ctx, event); err != nil {
			return tombstones.ApplyActionResult{}, err
		}
		return tombstones.ApplyActionResult{Result: "already_applied"}, nil
	default:
		return tombstones.ApplyActionResult{}, errors.New("unsupported deduplicated restore event")
	}
}

func (t *Target) Summary(ctx context.Context, plan tombstones.ReadOnlyPlan) (tombstones.ApplyTargetSummary, error) {
	recordingIDs := make(map[string]struct{})
	accountIDs := make(map[string]struct{})
	for _, event := range t.events {
		if event.Sequence <= plan.CheckpointSequence || event.Sequence > plan.EventThrough {
			continue
		}
		if event.EventType == "account_deleted" && event.AccountRef != "" {
			if id, ok := t.accounts[event.AccountRef]; ok {
				accountIDs[id] = struct{}{}
			}
		}
		if event.EventType == "recording_deleted" && event.RecordingRef != "" {
			if record, ok := t.recordingsByRef[event.RecordingRef]; ok {
				recordingIDs[record.id] = struct{}{}
			}
		}
	}
	for _, record := range t.recordingsByID {
		if _, ok := accountIDs[record.userID]; ok {
			recordingIDs[record.id] = struct{}{}
		}
	}
	pending := 0
	for recordingID := range recordingIDs {
		var count int
		if err := t.pool.QueryRow(ctx, "SELECT count(*) FROM processing_jobs j "+
			"LEFT JOIN recording_provider_erasure_jobs e ON e.processing_job_id=j.id "+
			"LEFT JOIN account_deletion_provider_refs p ON p.processing_job_id=j.id "+
			"WHERE j.recording_id=$1 AND j.provider='voxpipe' "+
			"AND (j.provider_session_id IS NOT NULL OR j.attempts>0) "+
			"AND (e.id IS NULL OR e.state<>'completed' OR (p.id IS NOT NULL AND p.state<>'completed'))", recordingID).Scan(&count); err != nil {
			return tombstones.ApplyTargetSummary{}, err
		}
		pending += count
	}
	for userID := range accountIDs {
		var count int
		if err := t.pool.QueryRow(ctx, "SELECT count(*) FROM account_deletion_provider_refs p "+
			"JOIN account_deletion_requests d ON d.id=p.request_id "+
			"WHERE d.user_id=$1 AND p.processing_job_id IS NULL AND p.state='pending'", userID).Scan(&count); err != nil {
			return tombstones.ApplyTargetSummary{}, err
		}
		pending += count
	}
	return tombstones.ApplyTargetSummary{ProviderReferencesPending: pending}, nil
}

func (t *Target) fenceAccount(ctx context.Context, action tombstones.PlanAction, event tombstones.Event) (tombstones.ApplyActionResult, error) {
	userID, ok := t.accounts[action.AccountRef]
	if !ok {
		if action.Outcome == "already_absent" {
			return tombstones.ApplyActionResult{Result: "already_applied"}, nil
		}
		return tombstones.ApplyActionResult{}, errors.New("planned account fence target is missing from the restore snapshot")
	}
	var deletionState string
	var requestExists bool
	err := t.pool.QueryRow(ctx, "SELECT deletion_state,EXISTS(SELECT 1 FROM account_deletion_requests WHERE user_id=$1) FROM users WHERE id=$1", userID).
		Scan(&deletionState, &requestExists)
	if errors.Is(err, pgx.ErrNoRows) {
		return tombstones.ApplyActionResult{Result: "already_applied"}, nil
	}
	if err != nil {
		return tombstones.ApplyActionResult{}, err
	}
	if requestExists {
		if deletionState == "active" {
			return tombstones.ApplyActionResult{}, errors.New("account has a deletion request but remains active")
		}
		return tombstones.ApplyActionResult{Result: "already_applied"}, nil
	}
	if deletionState != "active" {
		return tombstones.ApplyActionResult{}, errors.New("account deletion state is inconsistent with its request")
	}

	rows, err := t.pool.Query(ctx, "SELECT id::text,device_id::text FROM recordings WHERE user_id=$1 AND status='created' ORDER BY id", userID)
	if err != nil {
		return tombstones.ApplyActionResult{}, err
	}
	type createdRecording struct{ id, deviceID string }
	created := make([]createdRecording, 0)
	for rows.Next() {
		var item createdRecording
		if err = rows.Scan(&item.id, &item.deviceID); err != nil {
			rows.Close()
			return tombstones.ApplyActionResult{}, err
		}
		created = append(created, item)
	}
	if err = rows.Err(); err != nil {
		rows.Close()
		return tombstones.ApplyActionResult{}, err
	}
	rows.Close()
	for _, item := range created {
		if err = t.recordings.DeleteRecording(ctx, userID, item.deviceID, item.id); err != nil {
			return tombstones.ApplyActionResult{}, fmt.Errorf("delete empty pre-upload recording: %w", err)
		}
	}
	receiptHash := sha256.Sum256([]byte("ghif.restore.account-deletion.v1\x00" + event.EventID))
	if err = t.identity.RequestAccountDeletionWithIdempotency(ctx, userID, receiptHash[:], nil); err != nil {
		if errors.Is(err, identity.ErrNotFound) {
			return tombstones.ApplyActionResult{Result: "already_applied"}, nil
		}
		return tombstones.ApplyActionResult{}, fmt.Errorf("fence restored account: %w", err)
	}
	if err = t.identity.RefreshAccountDeletionState(ctx, userID); err != nil {
		return tombstones.ApplyActionResult{}, fmt.Errorf("refresh restored account fence: %w", err)
	}
	return tombstones.ApplyActionResult{Result: "applied"}, nil
}

func (t *Target) cleanupRecording(ctx context.Context, action tombstones.PlanAction, event tombstones.Event) (tombstones.ApplyActionResult, error) {
	record, ok := t.recordingsByRef[action.RecordingRef]
	if !ok {
		if action.Outcome == "already_absent" {
			return tombstones.ApplyActionResult{Result: "already_applied"}, nil
		}
		return tombstones.ApplyActionResult{}, errors.New("planned recording cleanup target is missing from the restore snapshot")
	}
	var status string
	err := t.pool.QueryRow(ctx, "SELECT status FROM recordings WHERE id=$1", record.id).Scan(&status)
	if errors.Is(err, pgx.ErrNoRows) {
		return tombstones.ApplyActionResult{Result: "already_applied"}, nil
	}
	if err != nil {
		return tombstones.ApplyActionResult{}, err
	}
	if status == "deleted" {
		if err = t.verifyRecordingCleanup(ctx, action.RecordingRef); err != nil {
			return tombstones.ApplyActionResult{}, fmt.Errorf("verify existing recording deletion: %w", err)
		}
		return tombstones.ApplyActionResult{Result: "already_applied"}, nil
	}
	if _, active := t.activeHoldForRecording(record.id); active {
		return tombstones.ApplyActionResult{}, errors.New("recording acquired an active retention hold after the plan was evaluated")
	}
	if err = t.recordings.DeleteRecording(ctx, record.userID, record.deviceID, record.id); err != nil {
		return tombstones.ApplyActionResult{}, fmt.Errorf("schedule restored recording cleanup: %w", err)
	}
	if err = t.recordings.ProcessCleanupForRecording(ctx, record.id); err != nil {
		return tombstones.ApplyActionResult{}, fmt.Errorf("drain scoped recording cleanup: %w", err)
	}
	finalizeErr := t.recordings.FinalizeDeletionWithoutObject(ctx, record.userID, record.deviceID, record.id)
	if finalizeErr != nil && !errors.Is(finalizeErr, recordings.ErrCleanupPending) {
		return tombstones.ApplyActionResult{}, fmt.Errorf("finalize restored recording cleanup: %w", finalizeErr)
	}
	if err = t.identity.RefreshAccountDeletionState(ctx, record.userID); err != nil {
		return tombstones.ApplyActionResult{}, fmt.Errorf("refresh restored account deletion state: %w", err)
	}
	return tombstones.ApplyActionResult{Result: "applied"}, nil
}

func (t *Target) restoreHold(ctx context.Context, action tombstones.PlanAction, event tombstones.Event) (tombstones.ApplyActionResult, error) {
	if event.SchemaVersion == tombstones.LegacySchemaVersion {
		if hold, ok := t.holds[event.HoldRef]; ok && t.holdIsActiveNow(hold) {
			return tombstones.ApplyActionResult{}, errors.New("legacy active retention hold has no reconstructable evidence metadata")
		}
		if !t.legacyHoldIsInactive(event) {
			return tombstones.ApplyActionResult{}, errors.New("legacy retention hold has no reconstructable evidence metadata")
		}
		return tombstones.ApplyActionResult{Result: "already_applied"}, nil
	}
	if event.SchemaVersion != tombstones.SchemaVersion || event.ReferenceHash == "" || event.ActorRole == "" {
		return tombstones.ApplyActionResult{}, errors.New("retention hold event lacks reconstructable evidence metadata")
	}
	if existing, ok := t.holds[event.HoldRef]; ok {
		if existing.recordingID != t.recordingIDForRef(event.RecordingRef) ||
			existing.reasonCode != event.ReasonCode || existing.referenceHash != event.ReferenceHash ||
			existing.actorRole != event.ActorRole || !sameTime(existing.expiresAt, event.ExpiresAt) {
			return tombstones.ApplyActionResult{}, errors.New("restored retention hold conflicts with existing evidence")
		}
		if existing.registerRef == "" {
			if _, err := t.pool.Exec(ctx, "UPDATE recording_retention_exceptions SET register_hold_ref=$2 WHERE id=$1 AND register_hold_ref IS NULL", existing.id, event.HoldRef); err != nil {
				return tombstones.ApplyActionResult{}, err
			}
			existing.registerRef = event.HoldRef
			t.holds[event.HoldRef] = existing
		}
		return tombstones.ApplyActionResult{Result: "already_applied"}, nil
	}
	record, ok := t.recordingsByRef[event.RecordingRef]
	if !ok || record.accountRef != event.AccountRef {
		return tombstones.ApplyActionResult{}, errors.New("retention hold recording owner is absent or mismatched in restore snapshot")
	}
	tx, err := t.pool.Begin(ctx)
	if err != nil {
		return tombstones.ApplyActionResult{}, err
	}
	defer tx.Rollback(ctx)
	var lockedUser string
	if err = tx.QueryRow(ctx, "SELECT id::text FROM users WHERE id=$1 FOR UPDATE", record.userID).Scan(&lockedUser); err != nil {
		return tombstones.ApplyActionResult{}, err
	}
	var status, objectKey string
	if err = tx.QueryRow(ctx, "SELECT status,COALESCE(object_key,'') FROM recordings WHERE id=$1 AND user_id=$2 FOR UPDATE",
		record.id, record.userID).Scan(&status, &objectKey); err != nil {
		return tombstones.ApplyActionResult{}, err
	}
	if status != "uploaded" || objectKey == "" {
		return tombstones.ApplyActionResult{}, errors.New("retention hold target is not an uploaded recording")
	}
	var deletionExists, cleanupStarted bool
	if err = tx.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM account_deletion_requests WHERE user_id=$1)", record.userID).Scan(&deletionExists); err != nil {
		return tombstones.ApplyActionResult{}, err
	}
	if err = tx.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM recording_cleanup_jobs WHERE recording_id=$1 AND state IN ('running','succeeded'))", record.id).Scan(&cleanupStarted); err != nil {
		return tombstones.ApplyActionResult{}, err
	}
	if deletionExists || cleanupStarted {
		return tombstones.ApplyActionResult{}, errors.New("retention hold conflicts with deletion or started cleanup")
	}
	holdID, err := newUUID()
	if err != nil {
		return tombstones.ApplyActionResult{}, err
	}
	createdAt := event.CreatedAt.UTC().Truncate(time.Microsecond)
	_, err = tx.Exec(ctx, "INSERT INTO recording_retention_exceptions(id,recording_id,reason_code,reference_hash,created_by,expires_at,created_at,register_hold_ref) "+
		"VALUES($1,$2,$3,$4,$5,$6,$7,$8)", holdID, record.id, event.ReasonCode, event.ReferenceHash,
		event.ActorRole, event.ExpiresAt, createdAt, event.HoldRef)
	if err != nil {
		return tombstones.ApplyActionResult{}, fmt.Errorf("restore retention hold evidence: %w", err)
	}
	if err = tx.Commit(ctx); err != nil {
		return tombstones.ApplyActionResult{}, err
	}
	t.holds[event.HoldRef] = holdTarget{
		id: holdID, recordingID: record.id, ref: event.HoldRef, registerRef: event.HoldRef,
		reasonCode: event.ReasonCode, referenceHash: event.ReferenceHash,
		actorRole: event.ActorRole, expiresAt: event.ExpiresAt,
	}
	return tombstones.ApplyActionResult{Result: "applied"}, nil
}

func (t *Target) releaseHold(ctx context.Context, action tombstones.PlanAction, event tombstones.Event) (tombstones.ApplyActionResult, error) {
	hold, ok := t.holds[event.HoldRef]
	if !ok {
		if event.SchemaVersion == tombstones.LegacySchemaVersion {
			return tombstones.ApplyActionResult{}, errors.New("legacy hold release has no reconstructable actor metadata")
		}
		return tombstones.ApplyActionResult{}, errors.New("retention hold to release is absent")
	}
	if hold.releasedAt != nil {
		if event.SchemaVersion == tombstones.LegacySchemaVersion ||
			(hold.releasedBy == event.ActorRole && hold.releaseReasonCode == event.ReasonCode) {
			return tombstones.ApplyActionResult{Result: "already_applied"}, nil
		}
		return tombstones.ApplyActionResult{}, errors.New("retention hold has a conflicting release")
	}
	if event.SchemaVersion == tombstones.LegacySchemaVersion || event.ActorRole == "" {
		return tombstones.ApplyActionResult{}, errors.New("legacy hold release has no reconstructable actor metadata")
	}
	record, ok := t.recordingsByID[hold.recordingID]
	if !ok || record.accountRef != event.AccountRef || t.recordingIDForRef(event.RecordingRef) != hold.recordingID {
		return tombstones.ApplyActionResult{}, errors.New("retention hold recording owner or reference is mismatched")
	}
	tx, err := t.pool.Begin(ctx)
	if err != nil {
		return tombstones.ApplyActionResult{}, err
	}
	defer tx.Rollback(ctx)
	var lockedUser string
	if err = tx.QueryRow(ctx, "SELECT id::text FROM users WHERE id=$1 FOR UPDATE", record.userID).Scan(&lockedUser); err != nil {
		return tombstones.ApplyActionResult{}, err
	}
	var lockedRecording string
	if err = tx.QueryRow(ctx, "SELECT id::text FROM recordings WHERE id=$1 AND user_id=$2 FOR UPDATE", record.id, record.userID).Scan(&lockedRecording); err != nil {
		return tombstones.ApplyActionResult{}, err
	}
	releasedAt := event.CreatedAt.UTC().Truncate(time.Microsecond)
	tag, err := tx.Exec(ctx, "UPDATE recording_retention_exceptions SET register_hold_ref=COALESCE(register_hold_ref,$2),"+
		"released_at=$3,released_by=$4,release_reason_code=$5 WHERE id=$1 AND released_at IS NULL",
		hold.id, event.HoldRef, releasedAt, event.ActorRole, event.ReasonCode)
	if err != nil {
		return tombstones.ApplyActionResult{}, err
	}
	if tag.RowsAffected() != 1 {
		return tombstones.ApplyActionResult{}, errors.New("retention hold release raced with another mutation")
	}
	if err = tx.Commit(ctx); err != nil {
		return tombstones.ApplyActionResult{}, err
	}
	hold.ref = event.HoldRef
	hold.registerRef = event.HoldRef
	hold.releasedAt = &releasedAt
	hold.releasedBy = event.ActorRole
	hold.releaseReasonCode = event.ReasonCode
	t.holds[event.HoldRef] = hold
	return tombstones.ApplyActionResult{Result: "applied"}, nil
}

func (t *Target) verifyAccountFence(ctx context.Context, accountRef string) error {
	userID, ok := t.accounts[accountRef]
	if !ok {
		return nil
	}
	var deletionState string
	var requestExists bool
	err := t.pool.QueryRow(ctx, "SELECT deletion_state,EXISTS(SELECT 1 FROM account_deletion_requests WHERE user_id=$1) FROM users WHERE id=$1", userID).
		Scan(&deletionState, &requestExists)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if deletionState == "active" || !requestExists {
		return errors.New("account remains active after deletion fence")
	}
	var sessions, activeDevices int
	if err = t.pool.QueryRow(ctx, "SELECT count(*) FROM sessions WHERE user_id=$1", userID).Scan(&sessions); err != nil {
		return err
	}
	if err = t.pool.QueryRow(ctx, "SELECT count(*) FROM devices WHERE user_id=$1 AND revoked_at IS NULL", userID).Scan(&activeDevices); err != nil {
		return err
	}
	if sessions != 0 || activeDevices != 0 {
		return errors.New("account still has live sessions or devices")
	}
	return nil
}

func (t *Target) verifyRecordingCleanup(ctx context.Context, recordingRef string) error {
	record, ok := t.recordingsByRef[recordingRef]
	if !ok {
		return nil
	}
	var status, objectKey string
	err := t.pool.QueryRow(ctx, "SELECT status,COALESCE(object_key,'') FROM recordings WHERE id=$1", record.id).Scan(&status, &objectKey)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if status != "deleted" && status != "deletion_pending" {
		return errors.New("recording is not in a deletion state")
	}
	var results, pendingJobs, pendingParts int
	if err = t.pool.QueryRow(ctx, "SELECT count(*) FROM processing_results WHERE recording_id=$1", record.id).Scan(&results); err != nil {
		return err
	}
	if err = t.pool.QueryRow(ctx, "SELECT count(*) FROM recording_cleanup_jobs WHERE recording_id=$1 AND state<>'succeeded'", record.id).Scan(&pendingJobs); err != nil {
		return err
	}
	if err = t.pool.QueryRow(ctx, "SELECT count(*) FROM upload_parts p JOIN upload_sessions u ON u.id=p.session_id WHERE u.recording_id=$1 AND p.status<>'deleted'", record.id).Scan(&pendingParts); err != nil {
		return err
	}
	var activeHold bool
	if err = t.pool.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM recording_retention_exceptions WHERE recording_id=$1 AND released_at IS NULL AND (expires_at IS NULL OR expires_at>now()))", record.id).Scan(&activeHold); err != nil {
		return err
	}
	if results != 0 || pendingJobs != 0 || pendingParts != 0 || activeHold {
		return errors.New("recording local cleanup is incomplete or protected by a hold")
	}
	if objectKey != "" {
		if versioned, ok := t.store.(objectstore.VersionPresence); ok {
			present, versionErr := versioned.HasAnyVersion(ctx, objectKey)
			if versionErr != nil {
				return fmt.Errorf("verify recording object versions: %w", versionErr)
			}
			if present {
				return errors.New("recording object version remains present after cleanup")
			}
		} else if _, err = t.store.Head(ctx, objectKey); err == nil {
			return errors.New("recording object remains present after cleanup")
		} else if !errors.Is(err, objectstore.ErrObjectNotFound) {
			return fmt.Errorf("verify recording object absence: %w", err)
		}
	}
	partRows, err := t.pool.Query(ctx, "SELECT p.object_key FROM upload_parts p JOIN upload_sessions u ON u.id=p.session_id WHERE u.recording_id=$1", record.id)
	if err != nil {
		return err
	}
	for partRows.Next() {
		var key string
		if err = partRows.Scan(&key); err != nil {
			partRows.Close()
			return err
		}
		if versioned, ok := t.store.(objectstore.VersionPresence); ok {
			present, versionErr := versioned.HasAnyVersion(ctx, key)
			if versionErr != nil {
				partRows.Close()
				return fmt.Errorf("verify upload part versions: %w", versionErr)
			}
			if present {
				partRows.Close()
				return errors.New("upload part object version remains present after cleanup")
			}
		} else if _, headErr := t.store.Head(ctx, key); headErr == nil {
			partRows.Close()
			return errors.New("upload part object remains present after cleanup")
		} else if !errors.Is(headErr, objectstore.ErrObjectNotFound) {
			partRows.Close()
			return fmt.Errorf("verify upload part absence: %w", headErr)
		}
	}
	if err = partRows.Err(); err != nil {
		partRows.Close()
		return err
	}
	partRows.Close()
	var providerPending int
	if err = t.pool.QueryRow(ctx, "SELECT count(*) FROM processing_jobs j "+
		"LEFT JOIN recording_provider_erasure_jobs e ON e.processing_job_id=j.id "+
		"WHERE j.recording_id=$1 AND j.provider='voxpipe' "+
		"AND (j.provider_session_id IS NOT NULL OR j.attempts>0) AND (e.id IS NULL OR e.state<>'completed')", record.id).Scan(&providerPending); err != nil {
		return err
	}
	if status == "deleted" && providerPending > 0 {
		return errors.New("recording was marked deleted before VoxPipe local erasure completed")
	}
	if status == "deletion_pending" && providerPending == 0 {
		return errors.New("recording remains deletion_pending without a local provider erasure dependency")
	}
	return nil
}

func (t *Target) verifyPreservedRecording(ctx context.Context, action tombstones.PlanAction) error {
	record, ok := t.recordingsByRef[action.RecordingRef]
	if !ok || !action.ObjectPresent {
		return errors.New("retention-held recording is missing from the restore target")
	}
	hold, ok := t.holds[action.HoldRef]
	if !ok || hold.recordingID != record.id || !t.holdIsActiveNow(hold) {
		return errors.New("active retention hold is not present on the restored recording")
	}
	var objectKey string
	if err := t.pool.QueryRow(ctx, "SELECT COALESCE(object_key,'') FROM recordings WHERE id=$1", record.id).Scan(&objectKey); err != nil {
		return err
	}
	if objectKey == "" {
		return errors.New("retention-held recording has no object key")
	}
	if _, err := t.store.Head(ctx, objectKey); err != nil {
		return fmt.Errorf("retention-held object is not present: %w", err)
	}
	if versioned, ok := t.store.(objectstore.VersionPresence); ok {
		present, err := versioned.HasAnyVersion(ctx, objectKey)
		if err != nil {
			return fmt.Errorf("inspect retention-held object versions: %w", err)
		}
		if !present {
			return errors.New("retention-held object has no stored version")
		}
	}
	var results int
	if err := t.pool.QueryRow(ctx, "SELECT count(*) FROM processing_results WHERE recording_id=$1", record.id).Scan(&results); err != nil {
		return err
	}
	if results != action.ResultRows {
		return errors.New("retention-held processing results changed during replay")
	}
	return nil
}

func (t *Target) verifyRestoredHold(ctx context.Context, event tombstones.Event) error {
	hold, ok := t.holds[event.HoldRef]
	if !ok {
		if event.SchemaVersion == tombstones.LegacySchemaVersion && t.legacyHoldIsInactive(event) {
			return nil
		}
		return errors.New("retention hold is missing from restore target")
	}
	if event.SchemaVersion == tombstones.LegacySchemaVersion {
		if t.holdIsActiveNow(hold) {
			return errors.New("legacy active retention hold cannot be verified without evidence metadata")
		}
		return nil
	}
	if hold.reasonCode != event.ReasonCode || hold.referenceHash != event.ReferenceHash || hold.actorRole != event.ActorRole ||
		hold.recordingID != t.recordingIDForRef(event.RecordingRef) || !sameTime(hold.expiresAt, event.ExpiresAt) ||
		hold.registerRef != event.HoldRef {
		return errors.New("restored retention hold does not match signed event evidence")
	}
	return nil
}

func (t *Target) verifyReleasedHold(ctx context.Context, event tombstones.Event) error {
	hold, ok := t.holds[event.HoldRef]
	if !ok {
		return errors.New("released retention hold is missing from restore target")
	}
	if hold.releasedAt == nil {
		return errors.New("retention hold remains active after release event")
	}
	if event.SchemaVersion == tombstones.SchemaVersion &&
		(hold.releasedBy != event.ActorRole || hold.releaseReasonCode != event.ReasonCode ||
			hold.registerRef != event.HoldRef || !hold.releasedAt.Equal(event.CreatedAt.UTC().Truncate(time.Microsecond))) {
		return errors.New("retention hold release does not match signed event evidence")
	}
	if event.SchemaVersion == tombstones.LegacySchemaVersion &&
		(hold.releasedBy == "" || hold.releaseReasonCode != event.ReasonCode) {
		return errors.New("legacy retention hold release evidence is incomplete")
	}
	return nil
}

func (t *Target) holdIsActiveNow(hold holdTarget) bool {
	return hold.releasedAt == nil && (hold.expiresAt == nil || hold.expiresAt.After(time.Now().UTC()))
}

func (t *Target) legacyHoldIsInactive(event tombstones.Event) bool {
	if event.ExpiresAt != nil && !event.ExpiresAt.After(t.plan.EvaluatedAt) {
		return true
	}
	for _, candidate := range t.events {
		if candidate.EventType == "retention_hold_released" && candidate.HoldRef == event.HoldRef &&
			candidate.Sequence > event.Sequence {
			return true
		}
	}
	return false
}

func (t *Target) activeHoldForRecording(recordingID string) (string, bool) {
	for ref, hold := range t.holds {
		if hold.recordingID == recordingID && t.holdIsActiveNow(hold) {
			return ref, true
		}
	}
	return "", false
}

func (t *Target) accountRefForID(userID string) (string, bool) {
	for ref, id := range t.accounts {
		if id == userID {
			return ref, true
		}
	}
	return "", false
}

func (t *Target) recordingIDForRef(ref string) string {
	if record, ok := t.recordingsByRef[ref]; ok {
		return record.id
	}
	return ""
}

func sameTime(a, b *time.Time) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return a.Equal(*b)
}

func newUUID() (string, error) {
	var value [16]byte
	if _, err := rand.Read(value[:]); err != nil {
		return "", err
	}
	value[6] = (value[6] & 0x0f) | 0x40
	value[8] = (value[8] & 0x3f) | 0x80
	return fmt.Sprintf("%08x-%04x-%04x-%04x-%012x",
		value[0:4], value[4:6], value[6:8], value[8:10], value[10:16]), nil
}
