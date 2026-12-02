package processing

import (
	"context"
	"errors"
	"strings"
	"time"
)

type WorkerConfig struct {
	LeaseDuration time.Duration
	PollInterval  time.Duration
	Retry         RetryPolicy
}

type Worker struct {
	repository *Repository
	provider   Provider
	source     VerifiedMediaSource
	config     WorkerConfig
}

func NewWorker(repository *Repository, provider Provider, source VerifiedMediaSource, config WorkerConfig) (*Worker, error) {
	if repository == nil || provider == nil || source == nil ||
		config.LeaseDuration <= 0 || config.PollInterval <= 0 ||
		config.Retry.BaseDelay <= 0 || config.Retry.MaxDelay < config.Retry.BaseDelay {
		return nil, errors.New("invalid processing worker configuration")
	}
	return &Worker{repository: repository, provider: provider, source: source, config: config}, nil
}

// RunOnce performs one bounded dispatch or status-poll operation. It is not
// mounted into recording finalization; deployments opt into it later.
func (w *Worker) RunOnce(ctx context.Context) error {
	job, err := w.repository.ClaimNext(ctx, w.config.LeaseDuration)
	if errors.Is(err, ErrNoJob) {
		job, err = w.repository.ClaimPollable(ctx, w.config.LeaseDuration)
		if errors.Is(err, ErrNoJob) {
			return ErrNoJob
		}
		if err != nil {
			return err
		}
		return w.poll(ctx, job)
	}
	if err != nil {
		return err
	}
	return w.dispatch(ctx, job)
}

func (w *Worker) dispatch(ctx context.Context, job Job) error {
	if job.ProviderSessionID != "" {
		status, err := w.provider.Status(ctx, job.ProviderSessionID)
		if err != nil {
			return w.fail(ctx, job, err)
		}
		switch status.State {
		case "completed":
			return w.repository.MarkSucceeded(ctx, job.ID, job.LeaseToken)
		case "failed":
			return w.markProviderFailure(ctx, job, status)
		case "cancelled":
			return w.repository.MarkCancelled(ctx, job.ID, job.LeaseToken)
		case "expired":
			_, err = w.repository.MarkFailure(ctx, job.ID, job.LeaseToken, "provider_session_expired", false, 0)
			return err
		case "queued", "processing":
			return w.markProviderProcessing(ctx, job, status)
		case "created", "receiving":
			// Re-open verified bytes and replay create with the same idempotency key.
		case "finalizing":
			_, err = w.repository.MarkFailure(ctx, job.ID, job.LeaseToken, "provider_finalizing", true, w.config.PollInterval)
			return err
		default:
			return w.fail(ctx, job, ErrInvalidProviderResponse)
		}
	}

	media, err := w.source.OpenVerified(ctx, job.RecordingID, job.UserID, job.DeviceID)
	if err != nil {
		return w.fail(ctx, job, err)
	}
	if media.Body == nil || media.Size < 1 || !validDigest(media.SHA256) || media.ContentType != "audio/wav" {
		if media.Body != nil {
			_ = media.Body.Close()
		}
		_, markErr := w.repository.MarkFailure(ctx, job.ID, job.LeaseToken, "verified_media_contract_invalid", false, 0)
		return markErr
	}
	defer media.Body.Close()

	request := CreateRequest{
		ExpectedSizeBytes: media.Size,
		ExpectedSHA256:    strings.ToLower(media.SHA256),
		ContentTypeHint:   media.ContentType,
		SourceKind:        "file_upload",
	}
	session, err := w.provider.Create(ctx, request, job.IdempotencyKey)
	if err != nil {
		return w.fail(ctx, job, err)
	}
	if session.ExpectedSizeBytes != media.Size || !strings.EqualFold(session.ExpectedSHA256, media.SHA256) {
		_, markErr := w.repository.MarkFailure(ctx, job.ID, job.LeaseToken, "provider_session_integrity_mismatch", false, 0)
		return markErr
	}
	switch session.State {
	case "completed":
		return w.repository.MarkSucceeded(ctx, job.ID, job.LeaseToken)
	case "queued", "processing", "failed":
		status, statusErr := w.provider.Status(ctx, session.ID)
		if statusErr != nil {
			return w.fail(ctx, job, statusErr)
		}
		if status.State == "failed" {
			return w.markProviderFailure(ctx, job, status)
		}
		if status.State == "completed" {
			return w.repository.MarkSucceeded(ctx, job.ID, job.LeaseToken)
		}
		return w.markProviderProcessing(ctx, job, status)
	case "cancelled":
		return w.repository.MarkCancelled(ctx, job.ID, job.LeaseToken)
	case "expired":
		_, markErr := w.repository.MarkFailure(ctx, job.ID, job.LeaseToken, "provider_session_expired", false, 0)
		return markErr
	case "finalizing":
		_, markErr := w.repository.MarkFailure(ctx, job.ID, job.LeaseToken, "provider_finalizing", true, w.config.PollInterval)
		return markErr
	case "created", "receiving":
	default:
		return w.fail(ctx, job, ErrInvalidProviderResponse)
	}

	if err = w.repository.SaveProviderSession(ctx, job.ID, job.LeaseToken, session.ID); err != nil {
		return err
	}
	if err = w.provider.Upload(ctx, session, media.Body, media.Size); err != nil {
		if errors.Is(err, ErrVerifiedMediaMismatch) {
			_ = w.provider.Cancel(ctx, session.ID)
		}
		return w.fail(ctx, job, err)
	}
	if verifier, ok := media.Body.(interface{ Verified() bool }); ok && !verifier.Verified() {
		_ = w.provider.Cancel(ctx, session.ID)
		_, markErr := w.repository.MarkFailure(ctx, job.ID, job.LeaseToken, "verified_media_stream_incomplete", false, 0)
		return markErr
	}
	accepted, err := w.provider.Finalize(ctx, session)
	if err != nil {
		return w.fail(ctx, job, err)
	}
	switch accepted.State {
	case "completed":
		return w.repository.MarkSucceeded(ctx, job.ID, job.LeaseToken)
	case "dead":
		_, err = w.repository.MarkFailure(ctx, job.ID, job.LeaseToken, "provider_job_dead", false, 0)
		return err
	case "cancelled":
		return w.repository.MarkCancelled(ctx, job.ID, job.LeaseToken)
	case "pending", "leased":
		return w.repository.MarkProcessing(ctx, job.ID, job.LeaseToken, accepted.SessionID, accepted.JobID, w.config.PollInterval)
	default:
		return w.fail(ctx, job, ErrInvalidProviderResponse)
	}
}

func (w *Worker) poll(ctx context.Context, job Job) error {
	if job.ProviderSessionID == "" {
		_, err := w.repository.MarkFailure(ctx, job.ID, job.LeaseToken, "provider_session_missing", false, 0)
		return err
	}
	status, err := w.provider.Status(ctx, job.ProviderSessionID)
	if err != nil {
		return w.fail(ctx, job, err)
	}
	switch status.State {
	case "completed":
		return w.repository.MarkSucceeded(ctx, job.ID, job.LeaseToken)
	case "failed":
		return w.markProviderFailure(ctx, job, status)
	case "cancelled":
		return w.repository.MarkCancelled(ctx, job.ID, job.LeaseToken)
	case "expired":
		_, err = w.repository.MarkFailure(ctx, job.ID, job.LeaseToken, "provider_session_expired", false, 0)
		return err
	case "queued", "processing":
		if status.Job == nil {
			return w.fail(ctx, job, ErrInvalidProviderResponse)
		}
		switch status.Job.State {
		case "completed":
			return w.repository.MarkSucceeded(ctx, job.ID, job.LeaseToken)
		case "dead":
			_, err = w.repository.MarkFailure(ctx, job.ID, job.LeaseToken, "provider_job_dead", false, 0)
			return err
		case "cancelled":
			return w.repository.MarkCancelled(ctx, job.ID, job.LeaseToken)
		default:
			return w.repository.SchedulePoll(ctx, job.ID, job.LeaseToken, w.config.PollInterval)
		}
	case "created", "receiving", "finalizing":
		_, err = w.repository.MarkFailure(ctx, job.ID, job.LeaseToken, "provider_session_not_processing", true, w.config.PollInterval)
		return err
	default:
		return w.fail(ctx, job, ErrInvalidProviderResponse)
	}
}

func (w *Worker) markProviderProcessing(ctx context.Context, job Job, status Status) error {
	if status.Job == nil {
		return w.fail(ctx, job, ErrInvalidProviderResponse)
	}
	switch status.Job.State {
	case "completed":
		return w.repository.MarkSucceeded(ctx, job.ID, job.LeaseToken)
	case "dead":
		_, err := w.repository.MarkFailure(ctx, job.ID, job.LeaseToken, "provider_job_dead", false, 0)
		return err
	case "cancelled":
		return w.repository.MarkCancelled(ctx, job.ID, job.LeaseToken)
	default:
		return w.repository.MarkProcessing(ctx, job.ID, job.LeaseToken, status.SessionID, status.Job.ID, w.config.PollInterval)
	}
}

func (w *Worker) markProviderFailure(ctx context.Context, job Job, status Status) error {
	retryable := status.Failure != nil && status.Failure.Retryable
	code := "provider_failed"
	if status.Failure != nil {
		code = status.Failure.Code
	}
	_, err := w.repository.MarkFailure(ctx, job.ID, job.LeaseToken, code, retryable, w.retryDelay(job.Attempts, 0))
	return err
}

func (w *Worker) fail(ctx context.Context, job Job, cause error) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	retryable := true
	code := "provider_network_error"
	var providerErr *ProviderError
	if errors.As(cause, &providerErr) {
		retryable = providerErr.Retryable
		if providerErr.Code != "" {
			code = providerErr.Code
		}
	} else if errors.Is(cause, ErrVerifiedMediaMismatch) {
		retryable = false
		code = "verified_media_integrity_failure"
	} else if errors.Is(cause, ErrNotEligible) {
		retryable = false
		code = "media_not_eligible"
	} else if errors.Is(cause, ErrInvalidProviderResponse) || errors.Is(cause, ErrUnsafeUploadURL) ||
		errors.Is(cause, ErrProviderResponseTooLarge) {
		retryable = false
		code = "provider_contract_error"
	}
	delay := w.retryDelay(job.Attempts, 0)
	if errors.As(cause, &providerErr) && providerErr.RetryAfter > delay {
		delay = providerErr.RetryAfter
	}
	if delay > w.config.Retry.MaxDelay {
		delay = w.config.Retry.MaxDelay
	}
	_, err := w.repository.MarkFailure(ctx, job.ID, job.LeaseToken, code, retryable, delay)
	return err
}

func (w *Worker) retryDelay(attempt int, providerDelay time.Duration) time.Duration {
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
