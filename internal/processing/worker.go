package processing

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"reflect"
	"strings"
	"time"
)

type WorkerConfig struct {
	LeaseDuration  time.Duration
	PollInterval   time.Duration
	Retry          RetryPolicy
	ResultMaxBytes int64
}

type leaseCheckingReader struct {
	ctx                context.Context
	repository         *Repository
	jobID              string
	leaseToken         string
	reader             io.Reader
	checked            bool
	bytesSinceCheck    int64
	deletionRequested  bool
	retentionException bool
}

func (r *leaseCheckingReader) Read(buffer []byte) (int, error) {
	if !r.checked || r.bytesSinceCheck >= 256*1024 {
		err := r.repository.CheckDispatchLease(r.ctx, r.jobID, r.leaseToken)
		if errors.Is(err, ErrJobDeletionRequested) {
			r.deletionRequested = true
		}
		if errors.Is(err, ErrJobRetentionException) {
			r.retentionException = true
		}
		if err != nil {
			return 0, err
		}
		r.checked = true
		r.bytesSinceCheck = 0
	}
	n, err := r.reader.Read(buffer)
	r.bytesSinceCheck += int64(n)
	return n, err
}

type Worker struct {
	repository     *Repository
	provider       Provider
	resultProvider ResultProvider
	source         VerifiedMediaSource
	config         WorkerConfig
}

func NewWorker(repository *Repository, provider Provider, source VerifiedMediaSource, config WorkerConfig) (*Worker, error) {
	if repository == nil || provider == nil || source == nil ||
		config.LeaseDuration <= 0 || config.PollInterval <= 0 ||
		config.Retry.BaseDelay <= 0 || config.Retry.MaxDelay < config.Retry.BaseDelay {
		return nil, errors.New("invalid processing worker configuration")
	}
	resultProvider, ok := provider.(ResultProvider)
	if !ok {
		return nil, errors.New("processing provider must support immutable transcript result retrieval")
	}
	if config.ResultMaxBytes == 0 {
		config.ResultMaxBytes = maxPersistedResultBytes
	}
	if config.ResultMaxBytes < 1024 || config.ResultMaxBytes > maxPersistedResultBytes {
		return nil, errors.New("processing result size limit is outside the allowed bounds")
	}
	return &Worker{repository: repository, provider: provider, resultProvider: resultProvider, source: source, config: config}, nil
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
			return w.completeWithResult(ctx, job, job.ProviderSessionID)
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
	if err = w.repository.SaveProviderSession(ctx, job.ID, job.LeaseToken, session.ID); err != nil {
		if errors.Is(err, ErrJobRetentionException) {
			return nil
		}
		if errors.Is(err, ErrJobDeletionRequested) {
			switch session.State {
			case "completed", "failed", "cancelled", "expired":
				return nil
			default:
				if cancelErr := w.provider.Cancel(ctx, session.ID); cancelErr != nil {
					return cancelErr
				}
				return nil
			}
		}
		return err
	}
	job.ProviderSessionID = session.ID
	switch session.State {
	case "completed":
		return w.completeWithResult(ctx, job, session.ID)
	case "queued", "processing", "failed":
		status, statusErr := w.provider.Status(ctx, session.ID)
		if statusErr != nil {
			return w.fail(ctx, job, statusErr)
		}
		if status.State == "failed" {
			return w.markProviderFailure(ctx, job, status)
		}
		if status.State == "completed" {
			return w.completeWithResult(ctx, job, session.ID)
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

	if err = w.repository.CheckDispatchLease(ctx, job.ID, job.LeaseToken); err != nil {
		if errors.Is(err, ErrJobRetentionException) {
			return nil
		}
		if errors.Is(err, ErrJobDeletionRequested) {
			return w.provider.Cancel(ctx, session.ID)
		}
		return err
	}
	leaseBody := &leaseCheckingReader{
		ctx: ctx, repository: w.repository, jobID: job.ID, leaseToken: job.LeaseToken, reader: media.Body,
	}
	if err = w.provider.Upload(ctx, session, leaseBody, media.Size); err != nil {
		if leaseBody.retentionException {
			return nil
		}
		if leaseBody.deletionRequested {
			return w.provider.Cancel(ctx, session.ID)
		}
		if errors.Is(err, ErrVerifiedMediaMismatch) {
			_ = w.provider.Cancel(ctx, session.ID)
		}
		return w.fail(ctx, job, err)
	}
	if err = w.repository.CheckDispatchLease(ctx, job.ID, job.LeaseToken); err != nil {
		if errors.Is(err, ErrJobRetentionException) {
			return nil
		}
		if errors.Is(err, ErrJobDeletionRequested) {
			return w.provider.Cancel(ctx, session.ID)
		}
		return err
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
		return w.completeWithResult(ctx, job, accepted.SessionID)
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
		return w.completeWithResult(ctx, job, job.ProviderSessionID)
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
			return w.completeWithResult(ctx, job, status.SessionID)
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

func (w *Worker) completeWithResult(ctx context.Context, job Job, sessionID string) error {
	if err := w.repository.CheckDispatchLease(ctx, job.ID, job.LeaseToken); err != nil {
		if errors.Is(err, ErrJobRetentionException) {
			return nil
		}
		if errors.Is(err, ErrJobDeletionRequested) {
			return nil
		}
		return err
	}
	if !validUUID(sessionID) {
		return w.fail(ctx, job, ErrInvalidProviderResponse)
	}
	first, err := w.resultProvider.GetResult(ctx, sessionID, "", 0, 100, 0)
	if err != nil {
		return w.fail(ctx, job, err)
	}
	if first.SessionID != sessionID {
		return w.fail(ctx, job, ErrInvalidProviderResponse)
	}
	switch first.State {
	case "not_ready", "pending":
		return w.repository.SchedulePoll(ctx, job.ID, job.LeaseToken, w.config.PollInterval)
	case "failed":
		code := first.ErrorCode
		if code == "" {
			code = "provider_result_failed"
		}
		_, err = w.repository.MarkFailure(ctx, job.ID, job.LeaseToken, code, false, 0)
		return err
	case "completed":
		if first.Result == nil {
			return w.fail(ctx, job, ErrInvalidProviderResponse)
		}
	default:
		return w.fail(ctx, job, ErrInvalidProviderResponse)
	}

	result := *first.Result
	if result.Offset != 0 || result.Limit != 100 || result.TotalSegments > 10000 {
		return w.fail(ctx, job, ErrInvalidProviderResponse)
	}
	for pages := 0; result.NextOffset != nil; pages++ {
		if pages >= 100 {
			_, err = w.repository.MarkFailure(ctx, job.ID, job.LeaseToken, "provider_result_too_large", false, 0)
			return err
		}
		nextOffset := *result.NextOffset
		page, pageErr := w.resultProvider.GetResult(ctx, sessionID, result.TranscriptID, result.Revision, 100, nextOffset)
		if pageErr != nil {
			return w.fail(ctx, job, pageErr)
		}
		if page.State == "not_ready" || page.State == "pending" {
			return w.repository.SchedulePoll(ctx, job.ID, job.LeaseToken, w.config.PollInterval)
		}
		if page.State == "failed" {
			code := page.ErrorCode
			if code == "" {
				code = "provider_result_failed"
			}
			_, err = w.repository.MarkFailure(ctx, job.ID, job.LeaseToken, code, false, 0)
			return err
		}
		if page.SessionID != sessionID || page.State != "completed" || page.Result == nil ||
			!sameTranscriptMetadata(result, *page.Result) || page.Result.Offset != nextOffset || page.Result.Limit != 100 {
			return w.fail(ctx, job, ErrInvalidProviderResponse)
		}
		result.Segments = append(result.Segments, page.Result.Segments...)
		result.NextOffset = page.Result.NextOffset
	}
	if len(result.Segments) != result.TotalSegments {
		return w.fail(ctx, job, ErrInvalidProviderResponse)
	}
	result.Offset = 0
	result.Limit = 100
	result.NextOffset = nil
	if err = validateCompleteTranscriptResult(result); err != nil {
		return w.fail(ctx, job, err)
	}
	encoded, err := json.Marshal(result)
	if err != nil {
		return w.fail(ctx, job, ErrInvalidProviderResponse)
	}
	if int64(len(encoded)) > w.config.ResultMaxBytes {
		_, err = w.repository.MarkFailure(ctx, job.ID, job.LeaseToken, "provider_result_too_large", false, 0)
		return err
	}

	media, err := w.source.OpenVerified(ctx, job.RecordingID, job.UserID, job.DeviceID)
	if err != nil {
		return w.fail(ctx, job, err)
	}
	if media.Body == nil || media.Size < 1 || !strings.EqualFold(media.SHA256, result.AudioSHA256) {
		if media.Body != nil {
			_ = media.Body.Close()
		}
		_, markErr := w.repository.MarkFailure(ctx, job.ID, job.LeaseToken, "provider_result_source_mismatch", false, 0)
		return markErr
	}
	verifier, ok := media.Body.(interface{ Verified() bool })
	if !ok {
		_ = media.Body.Close()
		_, markErr := w.repository.MarkFailure(ctx, job.ID, job.LeaseToken, "verified_media_contract_invalid", false, 0)
		return markErr
	}
	_, readErr := io.Copy(io.Discard, media.Body)
	verified := verifier.Verified()
	closeErr := media.Body.Close()
	if readErr != nil || closeErr != nil || !verified {
		_, markErr := w.repository.MarkFailure(ctx, job.ID, job.LeaseToken, "provider_result_source_mismatch", false, 0)
		return markErr
	}
	return w.repository.SaveResultAndSucceed(ctx, job.ID, job.LeaseToken, sessionID, result)
}

func validateCompleteTranscriptResult(result TranscriptResult) error {
	if result.SchemaVersion != "1.0.0" || !validUUID(result.TranscriptID) || result.Revision < 1 ||
		!validUUID(result.AssetID) || result.Language == "" || result.Provider == "" || result.Model == "" ||
		!validDigest(result.AudioSHA256) || result.AudioSHA256 != strings.ToLower(result.AudioSHA256) ||
		result.GeneratedAt.IsZero() || result.Speakers == nil || result.Segments == nil ||
		result.TotalSegments < 0 || result.TotalSegments > 10000 || len(result.Segments) != result.TotalSegments ||
		result.Offset != 0 || result.NextOffset != nil || len(result.Speakers) > 100 {
		return ErrInvalidProviderResponse
	}
	speakers := make(map[string]struct{}, len(result.Speakers))
	for _, speaker := range result.Speakers {
		if !validUUID(speaker.SpeakerID) {
			return ErrInvalidProviderResponse
		}
		if _, exists := speakers[speaker.SpeakerID]; exists {
			return ErrInvalidProviderResponse
		}
		speakers[speaker.SpeakerID] = struct{}{}
		if speaker.Confidence != nil && (*speaker.Confidence < 0 || *speaker.Confidence > 1) {
			return ErrInvalidProviderResponse
		}
	}
	segments := make(map[string]struct{}, len(result.Segments))
	lastStart := int64(-1)
	for _, segment := range result.Segments {
		if !validUUID(segment.SegmentID) || segment.StartMS < 0 || segment.EndMS <= segment.StartMS ||
			segment.StartMS < lastStart || segment.Words == nil || len(segment.Words) > 1000 {
			return ErrInvalidProviderResponse
		}
		if _, exists := segments[segment.SegmentID]; exists {
			return ErrInvalidProviderResponse
		}
		segments[segment.SegmentID] = struct{}{}
		lastStart = segment.StartMS
		if segment.Confidence != nil && (*segment.Confidence < 0 || *segment.Confidence > 1) {
			return ErrInvalidProviderResponse
		}
		if segment.SpeakerID != nil {
			if _, exists := speakers[*segment.SpeakerID]; !exists {
				return ErrInvalidProviderResponse
			}
		}
		lastWord := -1
		for _, word := range segment.Words {
			if word.WordIndex <= lastWord || word.StartMS < segment.StartMS || word.EndMS > segment.EndMS ||
				word.EndMS <= word.StartMS || strings.TrimSpace(word.Text) == "" {
				return ErrInvalidProviderResponse
			}
			if word.Confidence != nil && (*word.Confidence < 0 || *word.Confidence > 1) {
				return ErrInvalidProviderResponse
			}
			lastWord = word.WordIndex
		}
	}
	return nil
}

func sameTranscriptMetadata(a, b TranscriptResult) bool {
	return a.SchemaVersion == b.SchemaVersion && a.TranscriptID == b.TranscriptID &&
		a.Revision == b.Revision && a.AssetID == b.AssetID && a.Language == b.Language &&
		(b.Offset != 0 || a.Text == b.Text) && a.Provider == b.Provider && a.Model == b.Model &&
		a.ModelVersion == b.ModelVersion && a.AudioSHA256 == b.AudioSHA256 &&
		a.GeneratedAt.Equal(b.GeneratedAt) && a.TotalSegments == b.TotalSegments &&
		reflect.DeepEqual(a.Speakers, b.Speakers)
}

func (w *Worker) markProviderProcessing(ctx context.Context, job Job, status Status) error {
	if status.Job == nil {
		return w.fail(ctx, job, ErrInvalidProviderResponse)
	}
	switch status.Job.State {
	case "completed":
		return w.completeWithResult(ctx, job, status.SessionID)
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
		if errors.Is(cause, ErrInvalidProviderResponse) {
			stage := strings.TrimPrefix(cause.Error(), ErrInvalidProviderResponse.Error()+": ")
			if stage != cause.Error() && len(stage) > 0 && len(stage) <= 40 {
				validStage := true
				for _, character := range stage {
					if (character < 'a' || character > 'z') && character != '_' {
						validStage = false
						break
					}
				}
				if validStage {
					code = "provider_contract_" + stage
				}
			}
		}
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
