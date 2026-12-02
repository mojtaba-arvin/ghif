package processing

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"hash"
	"io"
	"log/slog"
	"strings"
	"time"

	"github.com/mojtaba-arvin/ghif/internal/objectstore"
)

type Service struct {
	repository *Repository
	store      objectstore.Store
	provider   Provider
	options    Options
}

func NewService(repository *Repository, store objectstore.Store, provider Provider, options Options) (*Service, error) {
	if repository == nil || store == nil || provider == nil || options.Lease <= 0 ||
		options.PollInterval <= 0 || options.JobTimeout <= 0 || options.HTTPTimeout <= 0 ||
		options.MaxAttempts < 1 || options.MaxAttempts > 20 {
		return nil, errors.New("invalid processing service dependencies or options")
	}
	return &Service{repository: repository, store: store, provider: provider, options: options}, nil
}

type digestReader struct {
	source io.Reader
	hash   hash.Hash
	size   int64
}

func newDigestReader(source io.Reader) *digestReader {
	return &digestReader{source: source, hash: sha256.New()}
}

func (r *digestReader) Read(buffer []byte) (int, error) {
	n, err := r.source.Read(buffer)
	if n > 0 {
		_, _ = r.hash.Write(buffer[:n])
		r.size += int64(n)
	}
	return n, err
}

func (r *digestReader) SHA256() string {
	return hex.EncodeToString(r.hash.Sum(nil))
}

func (s *Service) ProcessOne(ctx context.Context) error {
	job, err := s.repository.Claim(ctx, s.options)
	if err != nil {
		return err
	}
	if job.CancelRequested || job.State == "cancel_requested" {
		return s.processCancellation(ctx, job)
	}
	if job.DeadlineAt != nil && time.Now().After(*job.DeadlineAt) {
		if job.ProviderSessionID != "" {
			_ = s.provider.Cancel(ctx, job.ProviderSessionID)
		}
		return s.repository.Terminal(ctx, job, "processing_timeout")
	}

	if job.ProviderSessionID != "" {
		status, statusErr := s.provider.Status(ctx, job.ProviderSessionID)
		if statusErr != nil {
			return s.handleProviderError(ctx, job, statusErr)
		}
		done, statusErr := s.handleStatus(ctx, job, status)
		if done || statusErr != nil {
			return statusErr
		}
	}

	session, err := s.provider.Create(ctx, CreateRequest{
		ExpectedSize: job.Size, ExpectedSHA256: job.SHA256,
		ContentType: job.ContentType, SourceKind: "file_upload",
	}, job.IdempotencyKey)
	if err != nil {
		return s.handleProviderError(ctx, job, err)
	}
	if job.ProviderSessionID != "" && session.SessionID != job.ProviderSessionID {
		return s.repository.Terminal(ctx, job, "provider_idempotency_conflict")
	}
	if job.ProviderSessionID == "" {
		if err = s.repository.SaveProviderSession(ctx, job, session.SessionID); err != nil {
			return err
		}
		job.ProviderSessionID = session.SessionID
	}

	if session.State != "created" && session.State != "receiving" {
		status, statusErr := s.provider.Status(ctx, session.SessionID)
		if statusErr != nil {
			return s.handleProviderError(ctx, job, statusErr)
		}
		done, statusErr := s.handleStatus(ctx, job, status)
		if done || statusErr != nil {
			return statusErr
		}
	}

	if err = s.uploadVerifiedObject(ctx, job, session.UploadURL); err != nil {
		return s.handleProviderError(ctx, job, err)
	}
	accepted, err := s.provider.Finalize(ctx, session.SessionID)
	if err != nil {
		status, statusErr := s.provider.Status(ctx, session.SessionID)
		if statusErr == nil {
			done, reconcileErr := s.handleStatus(ctx, job, status)
			if done || reconcileErr != nil {
				return reconcileErr
			}
		}
		return s.handleProviderError(ctx, job, err)
	}
	if accepted.SessionID != session.SessionID || !validUUID(accepted.JobID) {
		return s.repository.Terminal(ctx, job, "provider_protocol_error")
	}
	return s.repository.SaveProcessing(ctx, job, session.SessionID, accepted.JobID, s.options.PollInterval)
}

func (s *Service) uploadVerifiedObject(ctx context.Context, job Job, uploadURL string) error {
	info, err := s.store.Head(ctx, job.ObjectKey)
	if err != nil {
		if errors.Is(err, objectstore.ErrObjectNotFound) {
			return &ProviderError{Code: "recording_object_missing"}
		}
		return &ProviderError{Code: "recording_storage_unavailable", Retryable: true}
	}
	if info.Size != job.Size || !storageHashMatches(info, job.SHA256) {
		return &ProviderError{Code: "recording_integrity_mismatch"}
	}
	body, err := s.store.Get(ctx, job.ObjectKey)
	if err != nil {
		if errors.Is(err, objectstore.ErrObjectNotFound) {
			return &ProviderError{Code: "recording_object_missing"}
		}
		return &ProviderError{Code: "recording_storage_unavailable", Retryable: true}
	}
	defer body.Close()
	reader := newDigestReader(io.LimitReader(body, job.Size))
	if err = s.provider.Upload(ctx, uploadURL, reader, job.Size); err != nil {
		return err
	}
	if reader.size != job.Size || !strings.EqualFold(reader.SHA256(), job.SHA256) {
		return &ProviderError{Code: "recording_integrity_mismatch"}
	}
	return nil
}

func storageHashMatches(info objectstore.ObjectInfo, expected string) bool {
	for key, value := range info.Metadata {
		normalized := strings.ToLower(strings.TrimPrefix(strings.ToLower(key), "x-amz-meta-"))
		if normalized == "sha256" && strings.EqualFold(value, expected) {
			return true
		}
	}
	return false
}

func (s *Service) handleStatus(ctx context.Context, job Job, status ProviderStatus) (bool, error) {
	if status.SessionID != job.ProviderSessionID {
		return true, s.repository.Terminal(ctx, job, "provider_protocol_error")
	}
	switch status.State {
	case "created", "receiving":
		return false, nil
	case "finalizing", "queued", "processing":
		providerJobID := ""
		if status.Job != nil {
			if status.Job.State == "dead" || status.Job.State == "cancelled" {
				return true, s.repository.Terminal(ctx, job, "provider_state_conflict")
			}
			providerJobID = status.Job.JobID
		}
		return true, s.repository.SaveProcessing(ctx, job, status.SessionID, providerJobID, s.options.PollInterval)
	case "completed":
		if status.Job == nil || status.Job.State != "completed" {
			return true, s.repository.Terminal(ctx, job, "provider_protocol_error")
		}
		return true, s.repository.Succeed(ctx, job)
	case "failed":
		code := "provider_processing_failed"
		reset := false
		if status.Failure != nil {
			code = safeProviderCode(status.Failure.Code)
			reset = status.Failure.Retryable
		}
		if reset {
			return true, s.repository.Retry(ctx, job, code, retryDelay(job.Attempts), true)
		}
		return true, s.repository.Terminal(ctx, job, code)
	case "cancelled":
		return true, s.repository.Cancelled(ctx, job)
	case "expired":
		return true, s.repository.Retry(ctx, job, "provider_session_expired", retryDelay(job.Attempts), true)
	default:
		return true, s.repository.Terminal(ctx, job, "provider_protocol_error")
	}
}

func (s *Service) handleProviderError(ctx context.Context, job Job, err error) error {
	var providerErr *ProviderError
	if errors.As(err, &providerErr) {
		if providerErr.Retryable {
			return s.repository.Retry(ctx, job, providerErr.Code, retryDelay(job.Attempts), false)
		}
		return s.repository.Terminal(ctx, job, providerErr.Code)
	}
	return s.repository.Retry(ctx, job, "provider_unavailable", retryDelay(job.Attempts), false)
}

func (s *Service) processCancellation(ctx context.Context, job Job) error {
	if job.ProviderSessionID != "" {
		if err := s.provider.Cancel(ctx, job.ProviderSessionID); err != nil {
			var providerErr *ProviderError
			if errors.As(err, &providerErr) && providerErr.Retryable && job.Attempts < job.MaxAttempts {
				return s.repository.RetryCancellation(ctx, job, providerErr.Code, retryDelay(job.Attempts))
			}
			return s.repository.Terminal(ctx, job, "provider_cancel_failed")
		}
	}
	return s.repository.Cancelled(ctx, job)
}

func retryDelay(attempt int) time.Duration {
	if attempt < 1 {
		attempt = 1
	}
	if attempt > 6 {
		attempt = 6
	}
	return time.Duration(1<<(attempt-1)) * time.Minute
}

func (s *Service) RunWorkers(ctx context.Context, logger *slog.Logger) {
	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()
	for {
		for i := 0; i < 10; i++ {
			if err := s.ProcessOne(ctx); errors.Is(err, ErrNotFound) {
				break
			} else if err != nil {
				if logger != nil {
					logger.Warn("processing worker cycle failed")
				}
				break
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}
