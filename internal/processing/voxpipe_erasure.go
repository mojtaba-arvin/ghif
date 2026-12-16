package processing

import (
	"context"
	"net/http"
	"strings"
	"time"
)

// ErasureProvider is the versioned VoxPipe Consumer API boundary for local
// ingestion erasure. It deliberately reports local, provider and backup
// states separately; local completion is not an end-to-end deletion claim.
type ErasureProvider interface {
	RequestErasure(context.Context, string, string) (ErasureStatus, error)
	GetErasure(context.Context, string) (ErasureStatus, error)
}

type ErasureStatus struct {
	ErasureID         string                   `json:"erasure_id"`
	SessionID         string                   `json:"session_id"`
	State             string                   `json:"state"`
	LocalState        string                   `json:"local_state"`
	EndToEndState     string                   `json:"end_to_end_state"`
	ProviderState     string                   `json:"provider_state"`
	ProviderRetention []ProviderRetentionEvent `json:"provider_retention"`
	BackupRetention   BackupRetentionStatus    `json:"backup_retention"`
	LegalHold         LegalHoldStatus          `json:"legal_hold"`
	RequestedAt       *time.Time               `json:"requested_at"`
	Attempts          int                      `json:"attempts"`
	CompletedAt       *time.Time               `json:"completed_at"`
	ErrorCode         string                   `json:"error_code,omitempty"`
}

type ProviderRetentionEvent struct {
	Provider         string     `json:"provider"`
	DataCategory     string     `json:"data_category"`
	Status           string     `json:"status"`
	ReasonCode       string     `json:"reason_code"`
	EvidenceSource   string     `json:"evidence_source"`
	RequestReference *string    `json:"request_reference"`
	ReviewAfter      *time.Time `json:"review_after"`
	ExpiresAt        *time.Time `json:"expires_at"`
}

type BackupRetentionStatus struct {
	State          string     `json:"state"`
	ReasonCode     string     `json:"reason_code"`
	EvidenceSource string     `json:"evidence_source"`
	ExpiresAt      *time.Time `json:"expires_at"`
}

type LegalHoldStatus struct {
	State                  string `json:"state"`
	ReasonCode             string `json:"reason_code"`
	EvidenceSource         string `json:"evidence_source"`
	ProviderState          string `json:"provider_state"`
	ProviderReasonCode     string `json:"provider_reason_code"`
	ProviderEvidenceSource string `json:"provider_evidence_source"`
}

func (c *VoxPipeClient) RequestErasure(ctx context.Context, sessionID, idempotencyKey string) (ErasureStatus, error) {
	if !validUUID(sessionID) || !validErasureIdempotencyKey(idempotencyKey) {
		return ErasureStatus{}, ErrInvalidProviderResponse
	}
	response, err := c.do(ctx, http.MethodPost, "/v1/ingestions/"+sessionID+"/erasure", nil, idempotencyKey, "")
	if err != nil {
		return ErasureStatus{}, err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusAccepted && response.StatusCode != http.StatusOK {
		return ErasureStatus{}, ErrInvalidProviderResponse
	}
	var result ErasureStatus
	if err = decodeBounded(response.Body, c.maxResponseBytes, &result); err != nil {
		return ErasureStatus{}, err
	}
	if result.SessionID != sessionID {
		return ErasureStatus{}, &ProviderError{Code: "provider_erasure_contract_session_mismatch"}
	}
	if reason := erasureStatusContractError(result); reason != "" {
		return ErasureStatus{}, &ProviderError{Code: "provider_erasure_contract_" + reason}
	}
	return result, nil
}

func (c *VoxPipeClient) GetErasure(ctx context.Context, erasureID string) (ErasureStatus, error) {
	if !validUUID(erasureID) {
		return ErasureStatus{}, ErrInvalidProviderResponse
	}
	response, err := c.do(ctx, http.MethodGet, "/v1/erasures/"+erasureID, nil, "", "")
	if err != nil {
		return ErasureStatus{}, err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return ErasureStatus{}, ErrInvalidProviderResponse
	}
	var result ErasureStatus
	if err = decodeBounded(response.Body, c.maxResponseBytes, &result); err != nil {
		return ErasureStatus{}, err
	}
	if result.ErasureID != erasureID {
		return ErasureStatus{}, &ProviderError{Code: "provider_erasure_contract_id_mismatch"}
	}
	if reason := erasureStatusContractError(result); reason != "" {
		return ErasureStatus{}, &ProviderError{Code: "provider_erasure_contract_" + reason}
	}
	return result, nil
}

func validErasureIdempotencyKey(value string) bool {
	if len(value) < 16 || len(value) > 128 || strings.TrimSpace(value) != value {
		return false
	}
	for _, r := range value {
		if !(r >= 'a' && r <= 'z') && !(r >= 'A' && r <= 'Z') &&
			!(r >= '0' && r <= '9') && r != '.' && r != '_' && r != ':' && r != '-' {
			return false
		}
	}
	return true
}

func validErasureStatus(value ErasureStatus) bool {
	return erasureStatusContractError(value) == ""
}

func erasureStatusContractError(value ErasureStatus) string {
	if value.ErrorCode != "" && (len(value.ErrorCode) > 64 || !validErasureCode(value.ErrorCode)) {
		return "invalid_error_code"
	}
	if !validUUID(value.ErasureID) {
		return "invalid_erasure_id"
	}
	if !validUUID(value.SessionID) {
		return "invalid_session_id"
	}
	if value.State != value.LocalState {
		return "state_local_state_mismatch"
	}
	if !oneOf(value.LocalState, "accepted", "in_progress", "held", "completed", "failed") {
		return "invalid_local_state"
	}
	if !oneOf(value.EndToEndState, "pending", "completed", "retention_exception", "failed") {
		return "invalid_end_to_end_state"
	}
	if !oneOf(value.ProviderState, "unknown", "pending", "retryable", "not_required", "policy_opt_out_requested", "verified_deleted", "failed", "unsupported", "retained_by_policy") {
		return "invalid_provider_state"
	}
	if value.Attempts < 0 {
		return "invalid_attempt_count"
	}
	if value.ProviderRetention == nil {
		return "missing_provider_retention"
	}
	if !oneOf(value.BackupRetention.State, "unknown", "pending", "expired", "retained_by_policy", "failed", "not_required") {
		return "invalid_backup_retention_state"
	}
	if !validErasureCode(value.BackupRetention.ReasonCode) {
		return "invalid_backup_retention_reason"
	}
	if value.BackupRetention.EvidenceSource == "" {
		return "missing_backup_retention_evidence_source"
	}
	if !oneOf(value.LegalHold.State, "unknown", "active", "released", "expired", "not_required") {
		return "invalid_legal_hold_state"
	}
	if !validErasureCode(value.LegalHold.ReasonCode) {
		return "invalid_legal_hold_reason"
	}
	if !oneOf(value.LegalHold.EvidenceSource, "legal_hold_registry", "registry_unavailable") {
		return "invalid_legal_hold_evidence_source"
	}
	if !oneOf(value.LegalHold.ProviderState, "unknown", "active", "released", "expired", "not_required") {
		return "invalid_provider_legal_hold_state"
	}
	if !validErasureCode(value.LegalHold.ProviderReasonCode) {
		return "invalid_provider_legal_hold_reason"
	}
	if !oneOf(value.LegalHold.ProviderEvidenceSource, "legal_hold_registry", "registry_unavailable") {
		return "invalid_provider_legal_hold_evidence_source"
	}
	if value.LocalState == "completed" && value.CompletedAt == nil {
		return "missing_completed_at"
	}
	for _, event := range value.ProviderRetention {
		if event.Provider == "" {
			return "missing_provider_retention_provider"
		}
		if !oneOf(event.DataCategory, "audio_transcript_content", "request_metadata", "summarized_usage", "external_provider_data", "all_provider_data") {
			return "invalid_provider_retention_category"
		}
		if !oneOf(event.Status, "not_required", "policy_opt_out_requested", "accepted", "pending", "retryable", "verified_deleted", "failed", "unsupported", "retained_by_policy") {
			return "invalid_provider_retention_status"
		}
		if !validErasureCode(event.ReasonCode) {
			return "invalid_provider_retention_reason"
		}
		if event.EvidenceSource == "" {
			return "missing_provider_retention_evidence_source"
		}
	}
	return ""
}

func validErasureCode(value string) bool {
	if len(value) < 1 || len(value) > 96 {
		return false
	}
	for _, r := range value {
		if !(r >= 'A' && r <= 'Z') && !(r >= '0' && r <= '9') && r != '_' {
			return false
		}
	}
	return true
}

func oneOf(value string, allowed ...string) bool {
	for _, candidate := range allowed {
		if value == candidate {
			return true
		}
	}
	return false
}

var _ ErasureProvider = (*VoxPipeClient)(nil)
