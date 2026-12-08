package recordings

import (
	"errors"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/mojtaba-arvin/ghif/internal/identity"
)

type remoteVaultDeletionStatusResponse struct {
	DeletionID             string     `json:"deletion_id"`
	State                  string     `json:"state"`
	RequestedAt            time.Time  `json:"requested_at"`
	CompletedAt            *time.Time `json:"completed_at"`
	LocalCleanupRemaining  int        `json:"local_cleanup_remaining"`
	ProviderErasurePending int        `json:"provider_erasure_pending"`
	RetentionExceptionCode *string    `json:"retention_exception_code"`
}

func (s *Service) remoteVaultDeletionStatus(r *http.Request, deletionID string) (remoteVaultDeletionStatusResponse, error) {
	principal, ok := identity.PrincipalFromContext(r.Context())
	if !ok || principal.DeviceID == "" {
		return remoteVaultDeletionStatusResponse{}, identity.ErrUnauthorized
	}
	if !validUUID(deletionID) {
		return remoteVaultDeletionStatusResponse{}, ErrNotFound
	}

	var status string
	var requestedAt time.Time
	var completedAt *time.Time
	var localCleanupRemaining, providerErasurePending int
	var held bool
	err := s.pool.QueryRow(r.Context(), `SELECT r.status,
		COALESCE((SELECT e.created_at FROM recording_events e
			WHERE e.recording_id=r.id AND e.event_type='deletion_requested'
			ORDER BY e.sequence_no DESC LIMIT 1),r.updated_at),
		(SELECT count(*) FROM recording_cleanup_jobs j WHERE j.recording_id=r.id AND j.state<>'succeeded'),
		(SELECT count(*) FROM processing_jobs p WHERE p.recording_id=r.id
			AND (p.provider_session_id IS NOT NULL OR p.attempts>0)),
		EXISTS (SELECT 1 FROM recording_retention_exceptions h
			WHERE h.recording_id=r.id AND h.released_at IS NULL
				AND (h.expires_at IS NULL OR h.expires_at>now())),
		r.deleted_at
		FROM recordings r WHERE r.id=$1 AND r.user_id=$2 AND r.device_id=$3`,
		deletionID, principal.UserID, principal.DeviceID,
	).Scan(&status, &requestedAt, &localCleanupRemaining, &providerErasurePending, &held, &completedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return remoteVaultDeletionStatusResponse{}, ErrNotFound
	}
	if err != nil {
		return remoteVaultDeletionStatusResponse{}, err
	}
	if status != "deletion_pending" && status != "deleted" {
		return remoteVaultDeletionStatusResponse{}, ErrNotFound
	}
	result := remoteVaultDeletionStatusResponse{
		DeletionID: deletionID, State: "pending", RequestedAt: requestedAt,
		LocalCleanupRemaining: localCleanupRemaining, ProviderErasurePending: providerErasurePending,
	}
	if held {
		result.State = "retention_exception"
		code := "LEGAL_HOLD"
		result.RetentionExceptionCode = &code
	} else if status == "deleted" && localCleanupRemaining == 0 && providerErasurePending == 0 {
		result.State = "completed"
		result.CompletedAt = completedAt
	}
	return result, nil
}

func (s *Service) handleRemoteVaultRecordingDelete(w http.ResponseWriter, r *http.Request) {
	principal, ok := identity.PrincipalFromContext(r.Context())
	if !ok {
		identity.WriteRemoteVaultError(w, http.StatusUnauthorized, "UNAUTHENTICATED", false)
		return
	}
	if principal.DeviceID == "" {
		identity.WriteRemoteVaultError(w, http.StatusForbidden, "FORBIDDEN", false)
		return
	}
	recordingID := r.PathValue("recordingID")
	if err := s.DeleteRecording(r.Context(), principal.UserID, principal.DeviceID, recordingID); err != nil {
		writeRemoteVaultRecordingError(w, err)
		return
	}
	status, err := s.remoteVaultDeletionStatus(r, recordingID)
	if err != nil {
		writeRemoteVaultRecordingError(w, err)
		return
	}
	writeRemoteVaultRecordingJSON(w, http.StatusAccepted, status)
}

func (s *Service) handleRemoteVaultDeletionStatus(w http.ResponseWriter, r *http.Request) {
	status, err := s.remoteVaultDeletionStatus(r, r.PathValue("deletionID"))
	if err != nil {
		if errors.Is(err, identity.ErrUnauthorized) {
			identity.WriteRemoteVaultError(w, http.StatusUnauthorized, "UNAUTHENTICATED", false)
			return
		}
		writeRemoteVaultRecordingError(w, err)
		return
	}
	writeRemoteVaultRecordingJSON(w, http.StatusOK, status)
}
