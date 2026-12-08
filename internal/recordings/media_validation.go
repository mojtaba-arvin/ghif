package recordings

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/mojtaba-arvin/ghif/internal/media"
)

const mediaValidationTimeout = 15 * time.Second
const maxMediaMetadataBytes = 1 << 20

func mediaHintMismatches(declaredType, verifiedType string, declaredDurationMS, verifiedDurationMS int64) (bool, bool) {
	normalizedDeclared := normalizeContentType(declaredType)
	normalizedVerified := normalizeContentType(verifiedType)
	typeMismatch := normalizedDeclared != "" && normalizedDeclared != normalizedVerified
	durationMismatch := false
	if declaredDurationMS > 0 {
		delta := declaredDurationMS - verifiedDurationMS
		durationMismatch = delta > 250 || delta < -250
	}
	return typeMismatch, durationMismatch
}

func (s *Service) validateFinalObject(ctx context.Context, work finalizationWork) error {
	var declaredDuration *int64
	if err := s.pool.QueryRow(ctx, "SELECT duration_ms FROM recordings WHERE id=$1", work.Session.RecordingID).Scan(&declaredDuration); err != nil {
		return err
	}
	var declaredDurationMS int64
	if declaredDuration != nil {
		declaredDurationMS = *declaredDuration
	}
	validationCtx, cancel := context.WithTimeout(ctx, mediaValidationTimeout)
	defer cancel()
	object, err := s.store.Get(validationCtx, work.FinalObjectKey)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return ErrStorageUnavailable
	}
	metadata, parseErr := media.ValidateWAV(validationCtx, object, work.Session.ExpectedSize, media.Limits{
		MaxBytes: s.limits.MaxBytes, MaxDuration: s.limits.MaxDuration, MaxMetadataBytes: maxMediaMetadataBytes,
	})
	closeErr := object.Close()
	if parseErr != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		code := mediaValidationErrorCode(parseErr)
		if err = s.persistRejectedMediaValidation(ctx, work, declaredDuration, code); err != nil {
			return err
		}
		return ErrInvalidMedia
	}
	if closeErr != nil {
		return ErrStorageUnavailable
	}
	declaredType := normalizeContentType(work.Session.ContentType)
	verifiedMS := int64((metadata.Duration + time.Millisecond - 1) / time.Millisecond)
	typeMismatch, durationMismatch := mediaHintMismatches(declaredType, metadata.MIMEType, declaredDurationMS, verifiedMS)
	_, err = s.pool.Exec(ctx, `INSERT INTO recording_media_validations(
		recording_id,state,declared_content_type,declared_duration_ms,verified_content_type,container_format,codec,
		sample_rate,channels,bits_per_sample,verified_duration_ms,data_bytes,metadata_bytes,
		content_type_mismatch,duration_mismatch,error_code,validated_at)
		VALUES($1,'accepted',$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,NULL,now())
		ON CONFLICT(recording_id) DO UPDATE SET state='accepted',declared_content_type=EXCLUDED.declared_content_type,
		declared_duration_ms=EXCLUDED.declared_duration_ms,verified_content_type=EXCLUDED.verified_content_type,
		container_format=EXCLUDED.container_format,codec=EXCLUDED.codec,sample_rate=EXCLUDED.sample_rate,
		channels=EXCLUDED.channels,bits_per_sample=EXCLUDED.bits_per_sample,verified_duration_ms=EXCLUDED.verified_duration_ms,
		data_bytes=EXCLUDED.data_bytes,metadata_bytes=EXCLUDED.metadata_bytes,content_type_mismatch=EXCLUDED.content_type_mismatch,
		duration_mismatch=EXCLUDED.duration_mismatch,error_code=NULL,validated_at=now()`,
		work.Session.RecordingID, work.Session.ContentType, declaredDuration, metadata.MIMEType, metadata.Container,
		metadata.Codec, metadata.SampleRate, metadata.Channels, metadata.BitsPerSample, verifiedMS,
		metadata.DataBytes, metadata.MetadataBytes, typeMismatch, durationMismatch)
	return err
}

func (s *Service) persistRejectedMediaValidation(ctx context.Context, work finalizationWork, declaredDuration *int64, code string) error {
	_, err := s.pool.Exec(ctx, `INSERT INTO recording_media_validations(
		recording_id,state,declared_content_type,declared_duration_ms,error_code,validated_at)
		VALUES($1,'rejected',$2,$3,$4,now())
		ON CONFLICT(recording_id) DO UPDATE SET state='rejected',declared_content_type=EXCLUDED.declared_content_type,
		declared_duration_ms=EXCLUDED.declared_duration_ms,verified_content_type=NULL,container_format=NULL,codec=NULL,
		sample_rate=NULL,channels=NULL,bits_per_sample=NULL,verified_duration_ms=NULL,data_bytes=NULL,metadata_bytes=NULL,
		content_type_mismatch=false,duration_mismatch=false,error_code=EXCLUDED.error_code,validated_at=now()`,
		work.Session.RecordingID, work.Session.ContentType, declaredDuration, code)
	return err
}

func mediaValidationErrorCode(err error) string {
	switch {
	case errors.Is(err, media.ErrUnsupported):
		return "unsupported_media"
	case errors.Is(err, media.ErrTooLarge):
		return "media_too_large"
	case errors.Is(err, media.ErrMetadataTooLarge):
		return "metadata_too_large"
	case errors.Is(err, media.ErrDurationExceeded):
		return "duration_exceeded"
	case errors.Is(err, context.DeadlineExceeded):
		return "validation_timeout"
	default:
		return "malformed_media"
	}
}

func (s *Service) GetMediaValidation(ctx context.Context, recordingID, userID, deviceID string) (MediaValidation, error) {
	if !validUUID(recordingID) {
		return MediaValidation{}, ErrNotFound
	}
	var result MediaValidation
	err := s.pool.QueryRow(ctx, `SELECT v.recording_id::text,v.state,v.declared_content_type,v.declared_duration_ms,
		COALESCE(v.verified_content_type,''),COALESCE(v.container_format,''),COALESCE(v.codec,''),
		COALESCE(v.sample_rate,0),COALESCE(v.channels,0),COALESCE(v.bits_per_sample,0),
		COALESCE(v.verified_duration_ms,0),COALESCE(v.data_bytes,0),COALESCE(v.metadata_bytes,0),
		v.content_type_mismatch,v.duration_mismatch,COALESCE(v.error_code,''),v.validated_at
		FROM recording_media_validations v JOIN recordings r ON r.id=v.recording_id
		WHERE v.recording_id=$1 AND r.user_id=$2 AND r.device_id=$3 AND r.deleted_at IS NULL`,
		recordingID, userID, deviceID).Scan(&result.RecordingID, &result.State, &result.DeclaredContentType,
		&result.DeclaredDurationMS, &result.VerifiedContentType, &result.ContainerFormat, &result.Codec,
		&result.SampleRate, &result.Channels, &result.BitsPerSample, &result.VerifiedDurationMS,
		&result.DataBytes, &result.MetadataBytes, &result.ContentTypeMismatch, &result.DurationMismatch,
		&result.ErrorCode, &result.ValidatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return MediaValidation{}, ErrNotFound
	}
	if err != nil {
		return MediaValidation{}, err
	}
	return result, nil
}
