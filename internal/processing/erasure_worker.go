package processing

import (
	"context"
	"errors"
	"strings"
	"time"
)

type ErasureWorkerConfig struct {
	LeaseDuration time.Duration
	PollInterval  time.Duration
	Retry         RetryPolicy
}

type ErasureWorker struct {
	repository *Repository
	provider   Provider
	eraser     ErasureProvider
	config     ErasureWorkerConfig
}

func NewErasureWorker(repository *Repository, provider Provider, config ErasureWorkerConfig) (*ErasureWorker, error) {
	if repository == nil || provider == nil ||
		config.LeaseDuration <= 0 || config.PollInterval <= 0 ||
		config.Retry.BaseDelay <= 0 || config.Retry.MaxDelay < config.Retry.BaseDelay {
		return nil, errors.New("invalid provider erasure worker configuration")
	}
	eraser, ok := provider.(ErasureProvider)
	if !ok {
		return nil, errors.New("processing provider must support versioned local erasure")
	}
	return &ErasureWorker{repository: repository, provider: provider, eraser: eraser, config: config}, nil
}

// RunOnce reconciles one durable GHif deletion operation with VoxPipe. It
// replays ingestion creation with the original idempotency key when the
// original create outcome was ambiguous and the session ID was never saved.
func (w *ErasureWorker) RunOnce(ctx context.Context) error {
	job, err := w.repository.ClaimNextErasure(ctx, w.config.LeaseDuration)
	if err != nil {
		return err
	}
	activeHold, err := w.repository.HasActiveRetentionHold(ctx, job.RecordingID)
	if err != nil {
		return err
	}
	if activeHold {
		return w.repository.RetryErasure(ctx, job.ID, job.LeaseToken, "recording_retention_hold", w.config.Retry.MaxDelay)
	}
	if job.ProviderSessionID == "" {
		if job.ExpectedSizeBytes < 1 || !validDigest(job.ExpectedSHA256) || job.ContentTypeHint == "" {
			return w.repository.FailErasure(ctx, job.ID, job.LeaseToken, "recording_metadata_invalid")
		}
		session, createErr := w.provider.Create(ctx, CreateRequest{
			ExpectedSizeBytes: job.ExpectedSizeBytes,
			ExpectedSHA256:    strings.ToLower(job.ExpectedSHA256),
			ContentTypeHint:   job.ContentTypeHint,
			SourceKind:        "file_upload",
		}, job.IngestionIdempotencyKey)
		if createErr != nil {
			return w.fail(ctx, job, createErr)
		}
		if !validUUID(session.ID) || session.ExpectedSizeBytes != job.ExpectedSizeBytes ||
			!strings.EqualFold(session.ExpectedSHA256, job.ExpectedSHA256) {
			return w.repository.FailErasure(ctx, job.ID, job.LeaseToken, "provider_session_integrity_mismatch")
		}
		job.ProviderSessionID = session.ID
	}
	if err = w.repository.SaveErasureSession(ctx, job.ID, job.LeaseToken, job.ProviderSessionID); err != nil {
		return err
	}

	var status ErasureStatus
	if job.ProviderErasureID == "" {
		status, err = w.eraser.RequestErasure(ctx, job.ProviderSessionID, job.ErasureIdempotencyKey)
	} else {
		status, err = w.eraser.GetErasure(ctx, job.ProviderErasureID)
	}
	if err != nil {
		return w.fail(ctx, job, err)
	}
	pollAfter := w.config.PollInterval
	if status.LocalState == "held" {
		pollAfter = 5 * time.Minute
	}
	return w.repository.ApplyErasureStatus(ctx, job, status, pollAfter)
}

func (w *ErasureWorker) fail(ctx context.Context, job ErasureJob, cause error) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	retryable := true
	code := "provider_erasure_error"
	var providerErr *ProviderError
	if errors.As(cause, &providerErr) {
		retryable = providerErr.Retryable
		if providerErr.Code != "" {
			code = sanitizeCode(providerErr.Code)
		}
		// Missing or stale operator-managed credentials/scopes must fail closed
		// but remain recoverable after configuration is corrected.
		if providerErr.StatusCode == 401 || providerErr.StatusCode == 403 {
			retryable = true
		}
	} else if errors.Is(cause, ErrInvalidProviderResponse) ||
		errors.Is(cause, ErrProviderResponseTooLarge) {
		retryable = false
		code = "provider_erasure_contract_error"
	}
	if !retryable {
		return w.repository.FailErasure(ctx, job.ID, job.LeaseToken, code)
	}
	delay := w.retryDelay(job.Attempts, 0)
	if errors.As(cause, &providerErr) && (providerErr.StatusCode == 401 || providerErr.StatusCode == 403) {
		delay = 5 * time.Minute
	}
	if errors.As(cause, &providerErr) && providerErr.RetryAfter > delay {
		delay = providerErr.RetryAfter
	}
	if delay > w.config.Retry.MaxDelay {
		delay = w.config.Retry.MaxDelay
	}
	return w.repository.RetryErasure(ctx, job.ID, job.LeaseToken, code, delay)
}

func (w *ErasureWorker) retryDelay(attempt int, providerDelay time.Duration) time.Duration {
	if providerDelay > 0 {
		if providerDelay > w.config.Retry.MaxDelay {
			return w.config.Retry.MaxDelay
		}
		return providerDelay
	}
	delay := w.config.Retry.BaseDelay
	for i := 1; i < attempt && delay < w.config.Retry.MaxDelay; i++ {
		if delay > w.config.Retry.MaxDelay/2 {
			return w.config.Retry.MaxDelay
		}
		delay *= 2
	}
	if delay > w.config.Retry.MaxDelay {
		return w.config.Retry.MaxDelay
	}
	return delay
}
