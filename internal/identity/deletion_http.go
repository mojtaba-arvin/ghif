package identity

import (
	"net/http"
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
