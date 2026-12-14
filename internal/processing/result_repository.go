package processing

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

const maxPersistedResultBytes = 15 << 20

var (
	ErrResultNotPersisted      = errors.New("processing job succeeded without a persisted result")
	ErrResultIntegrityMismatch = errors.New("persisted processing result integrity check failed")
	ErrOutboxEntryMissing      = errors.New("processing outbox entry is missing")
)

type StoredTranscriptResult struct {
	SchemaVersion string              `json:"schema_version"`
	TranscriptID  string              `json:"transcript_id"`
	Revision      int                 `json:"revision"`
	AssetID       string              `json:"asset_id"`
	Language      string              `json:"language"`
	Text          string              `json:"text"`
	Provider      string              `json:"provider"`
	Model         string              `json:"model"`
	ModelVersion  string              `json:"model_version,omitempty"`
	AudioSHA256   string              `json:"audio_sha256"`
	GeneratedAt   time.Time           `json:"generated_at"`
	Speakers      []TranscriptSpeaker `json:"speakers"`
	Segments      []TranscriptSegment `json:"segments"`
	TotalSegments int                 `json:"total_segments"`
}

type PublicTranscriptResult struct {
	Language      string                    `json:"language"`
	Text          string                    `json:"text"`
	Speakers      []PublicTranscriptSpeaker `json:"speakers"`
	Segments      []PublicTranscriptSegment `json:"segments"`
	TotalSegments int                       `json:"total_segments"`
}

type PublicTranscriptSpeaker struct {
	Label      string   `json:"label"`
	Confidence *float64 `json:"confidence,omitempty"`
}

type PublicTranscriptSegment struct {
	StartMS      int64                  `json:"start_ms"`
	EndMS        int64                  `json:"end_ms"`
	Text         string                 `json:"text"`
	Confidence   *float64               `json:"confidence,omitempty"`
	SpeakerLabel *string                `json:"speaker_label,omitempty"`
	Words        []PublicTranscriptWord `json:"words"`
}

type PublicTranscriptWord struct {
	StartMS    int64    `json:"start_ms"`
	EndMS      int64    `json:"end_ms"`
	Text       string   `json:"text"`
	Confidence *float64 `json:"confidence,omitempty"`
}

type RecordingResult struct {
	RecordingID string                  `json:"recording_id"`
	State       string                  `json:"state"`
	ErrorCode   string                  `json:"error_code,omitempty"`
	Result      *PublicTranscriptResult `json:"result,omitempty"`
	SHA256      string                  `json:"sha256,omitempty"`
}

func projectTranscriptResult(stored StoredTranscriptResult) (*PublicTranscriptResult, error) {
	labels := make(map[string]string, len(stored.Speakers))
	projected := &PublicTranscriptResult{
		Language: stored.Language, Text: stored.Text,
		Speakers:      make([]PublicTranscriptSpeaker, 0, len(stored.Speakers)),
		Segments:      make([]PublicTranscriptSegment, 0, len(stored.Segments)),
		TotalSegments: stored.TotalSegments,
	}
	for index, speaker := range stored.Speakers {
		label := strings.TrimSpace(speaker.Label)
		if label == "" {
			label = fmt.Sprintf("Speaker %d", index+1)
		}
		if speaker.SpeakerID == "" {
			return nil, ErrInvalidProviderResponse
		}
		if _, exists := labels[speaker.SpeakerID]; exists {
			return nil, ErrInvalidProviderResponse
		}
		labels[speaker.SpeakerID] = label
		projected.Speakers = append(projected.Speakers, PublicTranscriptSpeaker{
			Label: label, Confidence: speaker.Confidence,
		})
	}
	for _, segment := range stored.Segments {
		var speakerLabel *string
		if segment.SpeakerID != nil {
			label, exists := labels[*segment.SpeakerID]
			if !exists {
				return nil, ErrInvalidProviderResponse
			}
			speakerLabel = &label
		}
		words := make([]PublicTranscriptWord, 0, len(segment.Words))
		for _, word := range segment.Words {
			words = append(words, PublicTranscriptWord{
				StartMS: word.StartMS, EndMS: word.EndMS, Text: word.Text, Confidence: word.Confidence,
			})
		}
		projected.Segments = append(projected.Segments, PublicTranscriptSegment{
			StartMS: segment.StartMS, EndMS: segment.EndMS, Text: segment.Text,
			Confidence: segment.Confidence, SpeakerLabel: speakerLabel, Words: words,
		})
	}
	return projected, nil
}

func (r *Repository) SaveResultAndSucceed(
	ctx context.Context,
	jobID, leaseToken, providerSessionID string,
	result TranscriptResult,
) error {
	if !validUUID(jobID) || !validUUID(providerSessionID) || leaseToken == "" ||
		result.SchemaVersion != "1.0.0" || !validUUID(result.TranscriptID) || result.Revision < 1 ||
		!validUUID(result.AssetID) || !validDigest(result.AudioSHA256) ||
		result.TotalSegments != len(result.Segments) || result.NextOffset != nil ||
		result.Offset != 0 || result.Speakers == nil || result.Segments == nil {
		return ErrInvalidProviderResponse
	}
	stored := StoredTranscriptResult{
		SchemaVersion: result.SchemaVersion, TranscriptID: result.TranscriptID,
		Revision: result.Revision, AssetID: result.AssetID, Language: result.Language,
		Text: result.Text, Provider: result.Provider, Model: result.Model,
		ModelVersion: result.ModelVersion, AudioSHA256: result.AudioSHA256,
		GeneratedAt: result.GeneratedAt.UTC(), Speakers: result.Speakers,
		Segments: result.Segments, TotalSegments: result.TotalSegments,
	}
	encoded, err := json.Marshal(stored)
	if err != nil {
		return err
	}
	if len(encoded) > maxPersistedResultBytes {
		return ErrProviderResponseTooLarge
	}
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)

	var recordingID, userID, deviceID, recordingState string
	err = tx.QueryRow(ctx, `SELECT r.id::text,r.user_id::text,r.device_id::text,r.status
		FROM recordings r
		JOIN users u ON u.id=r.user_id AND u.deletion_state='active'
		JOIN devices d ON d.id=r.device_id AND d.revoked_at IS NULL
		JOIN recording_media_validations v ON v.recording_id=r.id AND v.state='accepted'
		WHERE r.id=(SELECT recording_id FROM processing_jobs WHERE id=$1) AND r.status='uploaded'
		FOR UPDATE OF r`, jobID).Scan(&recordingID, &userID, &deviceID, &recordingState)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrLeaseLost
	}
	if err != nil {
		return err
	}
	var currentProviderSession string
	err = tx.QueryRow(ctx, `SELECT COALESCE(provider_session_id::text,'')
		FROM processing_jobs
		WHERE id=$1 AND recording_id=$2 AND lease_token=$3 AND state IN ('dispatching','processing')
		FOR UPDATE`, jobID, recordingID, leaseToken).Scan(&currentProviderSession)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrLeaseLost
	}
	if err != nil {
		return err
	}
	if currentProviderSession != providerSessionID || recordingState != "uploaded" {
		return ErrLeaseLost
	}
	var canonicalJSON string
	if err = tx.QueryRow(ctx, "SELECT $1::jsonb::text", string(encoded)).Scan(&canonicalJSON); err != nil {
		return fmt.Errorf("canonicalize processing result: %w", err)
	}
	if len(canonicalJSON) > maxPersistedResultBytes {
		return ErrProviderResponseTooLarge
	}
	sum := sha256.Sum256([]byte(canonicalJSON))
	resultHash := hex.EncodeToString(sum[:])
	resultID, err := newUUID()
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `INSERT INTO processing_results(
		id,job_id,recording_id,user_id,device_id,provider_session_id,transcript_id,
		transcript_revision,asset_id,schema_version,language,provider,model,model_version,
		audio_sha256,generated_at,segment_count,result_json,result_sha256
	) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,NULLIF($14,''),$15,$16,$17,$18::jsonb,$19)`,
		resultID, jobID, recordingID, userID, deviceID, providerSessionID, result.TranscriptID,
		result.Revision, result.AssetID, result.SchemaVersion, result.Language, result.Provider,
		result.Model, result.ModelVersion, result.AudioSHA256, result.GeneratedAt, result.TotalSegments,
		string(encoded), resultHash,
	)
	if err != nil {
		return fmt.Errorf("persist immutable transcript result: %w", err)
	}
	jobUpdate, err := tx.Exec(ctx, `UPDATE processing_jobs SET state='succeeded',lease_token=NULL,
		lease_until=NULL,completed_at=now(),last_error_code=NULL,updated_at=now()
		WHERE id=$1 AND lease_token=$2`, jobID, leaseToken)
	if err != nil {
		return err
	}
	if jobUpdate.RowsAffected() != 1 {
		return ErrLeaseLost
	}
	outboxUpdate, err := tx.Exec(ctx, `UPDATE processing_outbox SET state='completed',lease_token=NULL,
		lease_until=NULL,updated_at=now() WHERE job_id=$1`, jobID)
	if err != nil {
		return err
	}
	if outboxUpdate.RowsAffected() != 1 {
		return ErrOutboxEntryMissing
	}
	return tx.Commit(ctx)
}

func (r *Repository) GetRecordingResult(ctx context.Context, recordingID, userID, deviceID string) (RecordingResult, error) {
	if !validUUID(recordingID) || !validUUID(userID) || !validUUID(deviceID) {
		return RecordingResult{}, ErrRecordingNotFound
	}
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return RecordingResult{}, err
	}
	defer tx.Rollback(ctx)

	var response RecordingResult
	var jobState, lastErrorCode string
	var resultID *string
	var rawResult []byte
	var resultHash *string
	var allowed bool
	err = tx.QueryRow(ctx, "SELECT true FROM users WHERE id=$1 AND deletion_state='active' FOR SHARE", userID).Scan(&allowed)
	if errors.Is(err, pgx.ErrNoRows) {
		return RecordingResult{}, ErrRecordingNotFound
	}
	if err != nil {
		return RecordingResult{}, err
	}
	err = tx.QueryRow(ctx, "SELECT true FROM devices WHERE id=$1 AND user_id=$2 AND revoked_at IS NULL FOR SHARE", deviceID, userID).Scan(&allowed)
	if errors.Is(err, pgx.ErrNoRows) {
		return RecordingResult{}, ErrRecordingNotFound
	}
	if err != nil {
		return RecordingResult{}, err
	}
	err = tx.QueryRow(ctx, `SELECT r.id::text,COALESCE(j.state,'not_enqueued'),
		COALESCE(j.last_error_code,''),pr.id::text,pr.result_json,pr.result_sha256
		FROM recordings r
		LEFT JOIN processing_jobs j ON j.recording_id=r.id
		LEFT JOIN processing_results pr ON pr.job_id=j.id
		WHERE r.id=$1 AND r.user_id=$2 AND r.device_id=$3
			AND r.status NOT IN ('deletion_pending','deleted')
		ORDER BY j.created_at DESC NULLS LAST LIMIT 1
		FOR SHARE OF r`, recordingID, userID, deviceID).Scan(
		&response.RecordingID, &jobState, &lastErrorCode, &resultID, &rawResult, &resultHash,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return RecordingResult{}, ErrRecordingNotFound
	}
	if err != nil {
		return RecordingResult{}, err
	}
	switch jobState {
	case "not_enqueued":
		response.State = "not_enqueued"
	case "queued", "dispatching", "processing", "retryable_failure":
		response.State = "pending"
	case "terminal_failure":
		response.State = "failed"
		response.ErrorCode = sanitizeCode(lastErrorCode)
	case "cancelled":
		response.State = "cancelled"
	case "succeeded":
		if resultID == nil || len(rawResult) == 0 || resultHash == nil {
			return RecordingResult{}, ErrResultNotPersisted
		}
		actualHash := sha256.Sum256(rawResult)
		if hex.EncodeToString(actualHash[:]) != strings.TrimSpace(*resultHash) {
			return RecordingResult{}, ErrResultIntegrityMismatch
		}
		var stored StoredTranscriptResult
		if err = json.Unmarshal(rawResult, &stored); err != nil {
			return RecordingResult{}, ErrInvalidProviderResponse
		}
		response.Result, err = projectTranscriptResult(stored)
		if err != nil {
			return RecordingResult{}, err
		}
		response.State = "completed"
		response.SHA256 = strings.TrimSpace(*resultHash)
		requestID, idErr := newUUID()
		if idErr != nil {
			return RecordingResult{}, idErr
		}
		eventID, idErr := newUUID()
		if idErr != nil {
			return RecordingResult{}, idErr
		}
		if _, err = tx.Exec(ctx, `INSERT INTO processing_result_access_events(
			id,result_id,recording_id,user_id,device_id,request_id
		) VALUES($1,$2,$3,$4,$5,$6)`, eventID, *resultID, recordingID, userID, deviceID, requestID); err != nil {
			return RecordingResult{}, fmt.Errorf("audit processing result access: %w", err)
		}
	default:
		return RecordingResult{}, ErrInvalidProviderResponse
	}
	if err = tx.Commit(ctx); err != nil {
		return RecordingResult{}, err
	}
	return response, nil
}
