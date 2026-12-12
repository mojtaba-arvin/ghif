package identity

import (
	"errors"
	"net/http"
	"time"
)

type accountDeletionRequest struct {
	Confirm bool `json:"confirm"`
}

func (s *Service) handleDeleteAccount(w http.ResponseWriter, r *http.Request) {
	var request accountDeletionRequest
	if err := decodeAuthJSON(w, r, &request); err != nil || !request.Confirm {
		writeAuthError(w, ErrInvalidInput)
		return
	}
	principal := principalFromRequest(r)
	status, err := s.RequestAccountDeletion(r.Context(), principal.UserID, r.Header.Get("X-Deletion-Receipt"))
	if err != nil {
		writeAuthError(w, err)
		return
	}
	writeAuthJSON(w, http.StatusAccepted, status)
}

func (s *Service) handleGetAccountDeletionStatus(w http.ResponseWriter, r *http.Request) {
	receipt := r.Header.Get("X-Deletion-Receipt")
	if err := s.CheckRemoteVaultReceiptStatusRateLimit(r.Context(), r.RemoteAddr, receipt); err != nil {
		writeAuthError(w, err)
		return
	}
	status, err := s.GetAccountDeletionStatus(r.Context(), receipt)
	if errors.Is(err, ErrDeletionReceiptInvalid) {
		if rateErr := s.RecordRemoteVaultInvalidReceiptAttempt(r.Context(), r.RemoteAddr); rateErr != nil {
			err = rateErr
		}
	}
	if err != nil {
		writeAuthError(w, err)
		return
	}
	writeAuthJSON(w, http.StatusOK, status)
}

type remoteVaultAccountDeletionRequest struct {
	Confirm bool `json:"confirm"`
}

type remoteVaultAccountDeletionStatus struct {
	DeletionID              string     `json:"deletion_id"`
	State                   string     `json:"state"`
	RequestedAt             time.Time  `json:"requested_at"`
	LocalCleanupRemaining   int        `json:"local_cleanup_remaining"`
	ProviderErasurePending  int        `json:"provider_erasure_pending"`
	BackupRetentionPending  *int       `json:"backup_retention_pending"`
	RetentionExceptionCount int        `json:"retention_exception_count"`
	CompletedAt             *time.Time `json:"completed_at"`
}

func projectRemoteVaultAccountDeletion(status AccountDeletionStatus) remoteVaultAccountDeletionStatus {
	localRemaining := status.LocalRecordingsRemaining + status.PendingStorageCleanup
	state := "backup_retention_pending"
	var completedAt *time.Time
	switch {
	case status.RetentionExceptions > 0:
		state = "retention_exception"
	case status.ProviderErasurePending > 0 && localRemaining == 0:
		state = "provider_pending"
	case localRemaining > 0:
		state = "local_cleanup_pending"
	case status.CompletedAt != nil:
		// No backup-retention ledger exists in Ghif, so a locally completed
		// deletion must not be projected as fully completed.
		state = "backup_retention_pending"
	default:
		// Fail closed while backup-retention inventory is unavailable.
		state = "backup_retention_pending"
	}
	return remoteVaultAccountDeletionStatus{
		DeletionID: status.DeletionID, State: state, RequestedAt: status.RequestedAt,
		LocalCleanupRemaining: localRemaining, ProviderErasurePending: status.ProviderErasurePending,
		BackupRetentionPending: nil, RetentionExceptionCount: status.RetentionExceptions,
		CompletedAt: completedAt,
	}
}

func (s *Service) handleRemoteVaultRequestAccountDeletion(w http.ResponseWriter, r *http.Request) {
	principal, authenticated := PrincipalFromContext(r.Context())
	if !authenticated && len(r.Header.Values("Authorization")) > 0 {
		// A deletion request revokes its own session. A client retrying the same
		// receipt/idempotency pair may therefore present an expired or revoked
		// bearer token; treat failed authentication as receipt-only replay, which
		// cannot create a new deletion. A valid but under-scoped token is still
		// rejected below rather than downgraded.
		if rawToken, ok := parseBearerToken(r.Header); ok {
			var authErr error
			principal, authErr = s.Authenticate(r.Context(), rawToken)
			authenticated = authErr == nil
		}
	}
	if authenticated && !principal.HasScope(ScopeVaultWrite) {
		writeRemoteVaultError(w, http.StatusForbidden, "FORBIDDEN", false)
		return
	}
	var request remoteVaultAccountDeletionRequest
	if err := decodeAuthJSON(w, r, &request); err != nil || !request.Confirm {
		writeRemoteVaultError(w, http.StatusBadRequest, "INVALID_REQUEST", false)
		return
	}
	idempotencyKey := r.Header.Get("Idempotency-Key")
	receipt := r.Header.Get("X-Deletion-Receipt")

	if !authenticated {
		if err := s.CheckRemoteVaultReceiptStatusRateLimit(r.Context(), r.RemoteAddr, receipt); err != nil {
			writeRemoteVaultAccountDeletionError(w, err)
			return
		}
		status, err := s.ReplayRemoteVaultAccountDeletion(r.Context(), receipt, idempotencyKey)
		if errors.Is(err, ErrDeletionReceiptInvalid) {
			if rateErr := s.RecordRemoteVaultInvalidReceiptAttempt(r.Context(), r.RemoteAddr); rateErr != nil {
				err = rateErr
			}
		}
		if err != nil {
			// An unauthenticated retry cannot start a new deletion. Treat an
			// unknown receipt as a conflict rather than exposing whether it
			// belongs to an existing account-deletion operation.
			if errors.Is(err, ErrDeletionReceiptInvalid) {
				err = ErrDeletionConflict
			}
			writeRemoteVaultAccountDeletionError(w, err)
			return
		}
		writeAuthJSON(w, http.StatusAccepted, projectRemoteVaultAccountDeletion(status))
		return
	}

	status, err := s.RequestRemoteVaultAccountDeletion(r.Context(), principal.UserID, receipt, idempotencyKey)
	if errors.Is(err, ErrDeletionReceiptInvalid) {
		if rateErr := s.RecordRemoteVaultInvalidReceiptAttempt(r.Context(), r.RemoteAddr); rateErr != nil {
			err = rateErr
		}
	}
	if err != nil {
		writeRemoteVaultAccountDeletionError(w, err)
		return
	}
	writeAuthJSON(w, http.StatusAccepted, projectRemoteVaultAccountDeletion(status))
}

func writeRemoteVaultAccountDeletionError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, ErrInvalidInput):
		writeRemoteVaultError(w, http.StatusBadRequest, "INVALID_REQUEST", false)
	case errors.Is(err, ErrDeletionConflict):
		writeRemoteVaultError(w, http.StatusConflict, "IDEMPOTENCY_CONFLICT", false)
	case errors.Is(err, ErrRateLimited):
		writeRemoteVaultError(w, http.StatusTooManyRequests, "RATE_LIMITED", true)
	case errors.Is(err, ErrDeletionReceiptInvalid), errors.Is(err, ErrUnauthorized):
		writeRemoteVaultError(w, http.StatusUnauthorized, "UNAUTHENTICATED", false)
	case errors.Is(err, ErrNotFound):
		writeRemoteVaultError(w, http.StatusNotFound, "NOT_FOUND", false)
	default:
		writeRemoteVaultError(w, http.StatusInternalServerError, "INTERNAL_ERROR", true)
	}
}

func (s *Service) handleRemoteVaultGetAccountDeletionStatus(w http.ResponseWriter, r *http.Request) {
	receipt := r.Header.Get("X-Deletion-Receipt")
	if err := s.CheckRemoteVaultReceiptStatusRateLimit(r.Context(), r.RemoteAddr, receipt); err != nil {
		if errors.Is(err, ErrRateLimited) {
			writeRemoteVaultError(w, http.StatusTooManyRequests, "RATE_LIMITED", true)
		} else {
			writeRemoteVaultError(w, http.StatusInternalServerError, "INTERNAL_ERROR", true)
		}
		return
	}
	status, err := s.GetAccountDeletionStatus(r.Context(), receipt)
	if errors.Is(err, ErrDeletionReceiptInvalid) {
		if rateErr := s.RecordRemoteVaultInvalidReceiptAttempt(r.Context(), r.RemoteAddr); rateErr != nil {
			err = rateErr
		}
	}
	if err != nil {
		switch {
		case errors.Is(err, ErrDeletionReceiptInvalid):
			writeRemoteVaultError(w, http.StatusUnauthorized, "UNAUTHENTICATED", false)
		case errors.Is(err, ErrRateLimited):
			writeRemoteVaultError(w, http.StatusTooManyRequests, "RATE_LIMITED", true)
		default:
			writeRemoteVaultError(w, http.StatusInternalServerError, "INTERNAL_ERROR", true)
		}
		return
	}
	writeAuthJSON(w, http.StatusOK, projectRemoteVaultAccountDeletion(status))
}
