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
	status, err := s.GetAccountDeletionStatus(r.Context(), r.Header.Get("X-Deletion-Receipt"))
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
	DeletionID             string     `json:"deletion_id"`
	State                  string     `json:"state"`
	RequestedAt            time.Time  `json:"requested_at"`
	LocalCleanupRemaining  int        `json:"local_cleanup_remaining"`
	ProviderErasurePending int        `json:"provider_erasure_pending"`
	CompletedAt            *time.Time `json:"completed_at"`
}

func projectRemoteVaultAccountDeletion(status AccountDeletionStatus) remoteVaultAccountDeletionStatus {
	localRemaining := status.LocalRecordingsRemaining + status.PendingStorageCleanup
	state := "provider_pending"
	var completedAt *time.Time
	if localRemaining > 0 {
		state = "local_cleanup_pending"
	} else if status.ProviderErasurePending > 0 {
		state = "provider_pending"
	} else if status.RetentionExceptions > 0 {
		// The draft.4 projection has no separate retention-exception state.
		// A held recording remains in LocalRecordingsRemaining and therefore
		// cannot reach this branch unless the underlying ledger is inconsistent.
		state = "provider_pending"
	} else if status.CompletedAt != nil {
		state = "completed"
		completedAt = status.CompletedAt
	}
	return remoteVaultAccountDeletionStatus{
		DeletionID: status.DeletionID, State: state, RequestedAt: status.RequestedAt,
		LocalCleanupRemaining: localRemaining, ProviderErasurePending: status.ProviderErasurePending,
		CompletedAt: completedAt,
	}
}

func (s *Service) handleRemoteVaultRequestAccountDeletion(w http.ResponseWriter, r *http.Request) {
	var request remoteVaultAccountDeletionRequest
	if err := decodeAuthJSON(w, r, &request); err != nil || !request.Confirm {
		writeRemoteVaultError(w, http.StatusBadRequest, "INVALID_REQUEST", false)
		return
	}
	principal := principalFromRequest(r)
	status, err := s.RequestRemoteVaultAccountDeletion(
		r.Context(), principal.UserID, r.Header.Get("X-Deletion-Receipt"), r.Header.Get("Idempotency-Key"),
	)
	if err != nil {
		switch {
		case errors.Is(err, ErrInvalidInput):
			writeRemoteVaultError(w, http.StatusBadRequest, "INVALID_REQUEST", false)
		case errors.Is(err, ErrDeletionConflict):
			writeRemoteVaultError(w, http.StatusConflict, "IDEMPOTENCY_CONFLICT", false)
		case errors.Is(err, ErrNotFound):
			writeRemoteVaultError(w, http.StatusNotFound, "NOT_FOUND", false)
		default:
			writeRemoteVaultError(w, http.StatusInternalServerError, "INTERNAL_ERROR", true)
		}
		return
	}
	writeAuthJSON(w, http.StatusAccepted, projectRemoteVaultAccountDeletion(status))
}

func (s *Service) handleRemoteVaultGetAccountDeletionStatus(w http.ResponseWriter, r *http.Request) {
	status, err := s.GetAccountDeletionStatus(r.Context(), r.Header.Get("X-Deletion-Receipt"))
	if err != nil {
		if errors.Is(err, ErrDeletionReceiptInvalid) {
			writeRemoteVaultError(w, http.StatusUnauthorized, "UNAUTHENTICATED", false)
		} else {
			writeRemoteVaultError(w, http.StatusInternalServerError, "INTERNAL_ERROR", true)
		}
		return
	}
	writeAuthJSON(w, http.StatusOK, projectRemoteVaultAccountDeletion(status))
}
