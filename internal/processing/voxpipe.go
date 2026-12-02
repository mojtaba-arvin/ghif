package processing

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const maxProviderResponseBytes = 1 << 20

type VoxPipeProvider struct {
	baseURL *url.URL
	token   string
	client  *http.Client
}

func NewVoxPipeProvider(baseURL, token string, timeout time.Duration) (*VoxPipeProvider, error) {
	parsed, err := url.Parse(strings.TrimSpace(baseURL))
	if err != nil || parsed.Scheme == "" || parsed.Host == "" || parsed.User != nil ||
		parsed.RawQuery != "" || parsed.Fragment != "" || (parsed.Path != "" && parsed.Path != "/") {
		return nil, errors.New("invalid VoxPipe base URL")
	}
	if parsed.Scheme != "https" && parsed.Scheme != "http" {
		return nil, errors.New("VoxPipe base URL must use HTTP or HTTPS")
	}
	if strings.TrimSpace(token) == "" || timeout <= 0 {
		return nil, errors.New("VoxPipe token and positive HTTP timeout are required")
	}
	parsed.Path = ""
	return &VoxPipeProvider{
		baseURL: parsed,
		token:   token,
		client: &http.Client{
			Timeout: timeout,
			CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
				return http.ErrUseLastResponse
			},
		},
	}, nil
}

func (p *VoxPipeProvider) Create(ctx context.Context, request CreateRequest, idempotencyKey string) (ProviderSession, error) {
	payload := struct {
		ExpectedSizeBytes int64  `json:"expected_size_bytes"`
		ExpectedSHA256    string `json:"expected_sha256"`
		ContentTypeHint   string `json:"content_type_hint,omitempty"`
		Source            struct {
			Kind string `json:"kind"`
		} `json:"source"`
	}{
		ExpectedSizeBytes: request.ExpectedSize,
		ExpectedSHA256:    request.ExpectedSHA256,
		ContentTypeHint:   request.ContentType,
	}
	payload.Source.Kind = "file_upload"
	body, err := json.Marshal(payload)
	if err != nil {
		return ProviderSession{}, &ProviderError{Code: "provider_request_invalid"}
	}
	response, err := p.request(ctx, http.MethodPost, "/v1/ingestions", bytes.NewReader(body), int64(len(body)), "application/json", idempotencyKey, true)
	if err != nil {
		return ProviderSession{}, err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusCreated && response.StatusCode != http.StatusOK {
		return ProviderSession{}, providerHTTPError(response.StatusCode)
	}
	var result struct {
		SessionID        string `json:"session_id"`
		State            string `json:"state"`
		ExpectedSizeBytes int64 `json:"expected_size_bytes"`
		ExpectedSHA256   string `json:"expected_sha256"`
		UploadURL        string `json:"upload_url"`
	}
	if err = decodeProviderJSON(response.Body, &result); err != nil {
		return ProviderSession{}, err
	}
	if !validUUID(result.SessionID) || !validSessionState(result.State) || result.UploadURL == "" ||
		result.ExpectedSizeBytes != request.ExpectedSize || !strings.EqualFold(result.ExpectedSHA256, request.ExpectedSHA256) {
		return ProviderSession{}, &ProviderError{Code: "provider_protocol_error"}
	}
	uploadURL, err := p.resolveUploadURL(result.UploadURL)
	if err != nil {
		return ProviderSession{}, &ProviderError{Code: "provider_upload_url_invalid"}
	}
	return ProviderSession{SessionID: result.SessionID, State: result.State, UploadURL: uploadURL}, nil
}

func (p *VoxPipeProvider) Upload(ctx context.Context, uploadURL string, body io.Reader, size int64) error {
	resolved, err := p.resolveUploadURL(uploadURL)
	if err != nil {
		return &ProviderError{Code: "provider_upload_url_invalid"}
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPut, resolved, body)
	if err != nil {
		return &ProviderError{Code: "provider_request_invalid"}
	}
	request.ContentLength = size
	request.Header.Set("Authorization", "Bearer "+p.token)
	request.Header.Set("Content-Type", "application/octet-stream")
	response, err := p.client.Do(request)
	if err != nil {
		return &ProviderError{Code: "provider_network_error", Retryable: true}
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusNoContent {
		return providerHTTPError(response.StatusCode)
	}
	return nil
}

func (p *VoxPipeProvider) Finalize(ctx context.Context, sessionID string) (ProviderJob, error) {
	response, err := p.request(ctx, http.MethodPost, "/v1/ingestions/"+url.PathEscape(sessionID)+"/finalize", nil, 0, "", "", true)
	if err != nil {
		return ProviderJob{}, err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusAccepted {
		return ProviderJob{}, providerHTTPError(response.StatusCode)
	}
	var result struct {
		SessionID string `json:"session_id"`
		JobID     string `json:"job_id"`
		State     string `json:"state"`
	}
	if err = decodeProviderJSON(response.Body, &result); err != nil {
		return ProviderJob{}, err
	}
	if result.SessionID != sessionID || !validUUID(result.JobID) || !validJobState(result.State) {
		return ProviderJob{}, &ProviderError{Code: "provider_protocol_error"}
	}
	return ProviderJob{SessionID: result.SessionID, JobID: result.JobID, State: result.State}, nil
}

func (p *VoxPipeProvider) Status(ctx context.Context, sessionID string) (ProviderStatus, error) {
	response, err := p.request(ctx, http.MethodGet, "/v1/ingestions/"+url.PathEscape(sessionID), nil, 0, "", "", true)
	if err != nil {
		return ProviderStatus{}, err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return ProviderStatus{}, providerHTTPError(response.StatusCode)
	}
	var result struct {
		SessionID string `json:"session_id"`
		State     string `json:"state"`
		Job       *struct {
			JobID         string  `json:"job_id"`
			State         string  `json:"state"`
			Attempts      int     `json:"attempts"`
			MaxAttempts   int     `json:"max_attempts"`
			LastErrorCode *string `json:"last_error_code"`
		} `json:"job"`
		Failure *struct {
			Code      string `json:"code"`
			Retryable bool   `json:"retryable"`
		} `json:"failure"`
	}
	if err = decodeProviderJSON(response.Body, &result); err != nil {
		return ProviderStatus{}, err
	}
	if result.SessionID != sessionID || !validSessionState(result.State) {
		return ProviderStatus{}, &ProviderError{Code: "provider_protocol_error"}
	}
	status := ProviderStatus{SessionID: result.SessionID, State: result.State}
	if result.Job != nil {
		if !validUUID(result.Job.JobID) || !validJobState(result.Job.State) || result.Job.Attempts < 0 ||
			result.Job.MaxAttempts < 1 || result.Job.Attempts > result.Job.MaxAttempts {
			return ProviderStatus{}, &ProviderError{Code: "provider_protocol_error"}
		}
		lastError := ""
		if result.Job.LastErrorCode != nil {
			lastError = safeProviderCode(*result.Job.LastErrorCode)
		}
		status.Job = &ProviderJobStatus{
			JobID: result.Job.JobID, State: result.Job.State, Attempts: result.Job.Attempts,
			MaxAttempts: result.Job.MaxAttempts, LastErrorCode: lastError,
		}
	}
	if result.Failure != nil {
		status.Failure = &ProviderFailure{Code: safeProviderCode(result.Failure.Code), Retryable: result.Failure.Retryable}
	}
	return status, nil
}

func (p *VoxPipeProvider) Cancel(ctx context.Context, sessionID string) error {
	response, err := p.request(ctx, http.MethodDelete, "/v1/ingestions/"+url.PathEscape(sessionID), nil, 0, "", "", true)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusAccepted && response.StatusCode != http.StatusNotFound {
		return providerHTTPError(response.StatusCode)
	}
	return nil
}

func (p *VoxPipeProvider) request(ctx context.Context, method, path string, body io.Reader, size int64, contentType, idempotencyKey string, authenticated bool) (*http.Response, error) {
	target := p.baseURL.ResolveReference(&url.URL{Path: path})
	request, err := http.NewRequestWithContext(ctx, method, target.String(), body)
	if err != nil {
		return nil, &ProviderError{Code: "provider_request_invalid"}
	}
	if authenticated {
		request.Header.Set("Authorization", "Bearer "+p.token)
	}
	if contentType != "" {
		request.Header.Set("Content-Type", contentType)
	}
	if idempotencyKey != "" {
		request.Header.Set("Idempotency-Key", idempotencyKey)
	}
	if body != nil {
		request.ContentLength = size
	}
	response, err := p.client.Do(request)
	if err != nil {
		return nil, &ProviderError{Code: "provider_network_error", Retryable: true}
	}
	return response, nil
}

func (p *VoxPipeProvider) resolveUploadURL(reference string) (string, error) {
	parsed, err := url.Parse(reference)
	if err != nil || parsed.User != nil || parsed.Fragment != "" {
		return "", errors.New("invalid upload URL")
	}
	resolved := p.baseURL.ResolveReference(parsed)
	if !strings.EqualFold(resolved.Scheme, p.baseURL.Scheme) ||
		!strings.EqualFold(resolved.Host, p.baseURL.Host) || resolved.User != nil ||
		(resolved.Scheme != "http" && resolved.Scheme != "https") {
		return "", errors.New("cross-origin upload URL")
	}
	return resolved.String(), nil
}

func decodeProviderJSON(reader io.Reader, destination any) error {
	data, err := io.ReadAll(io.LimitReader(reader, maxProviderResponseBytes+1))
	if err != nil || len(data) > maxProviderResponseBytes {
		return &ProviderError{Code: "provider_response_invalid"}
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err = decoder.Decode(destination); err != nil {
		return &ProviderError{Code: "provider_response_invalid"}
	}
	var extra any
	if err = decoder.Decode(&extra); err != io.EOF {
		return &ProviderError{Code: "provider_response_invalid"}
	}
	return nil
}

func providerHTTPError(status int) error {
	switch {
	case status == http.StatusUnauthorized || status == http.StatusForbidden:
		return &ProviderError{Code: "provider_auth_failed", StatusCode: status}
	case status == http.StatusRequestTimeout:
		return &ProviderError{Code: "provider_timeout", Retryable: true, StatusCode: status}
	case status == http.StatusTooManyRequests:
		return &ProviderError{Code: "provider_rate_limited", Retryable: true, StatusCode: status}
	case status >= 500:
		return &ProviderError{Code: "provider_unavailable", Retryable: true, StatusCode: status}
	case status == http.StatusNotFound:
		return &ProviderError{Code: "provider_session_missing", StatusCode: status}
	case status == http.StatusConflict:
		return &ProviderError{Code: "provider_conflict", StatusCode: status}
	default:
		return &ProviderError{Code: "provider_request_rejected", StatusCode: status}
	}
}

func validSessionState(state string) bool {
	switch state {
	case "created", "receiving", "finalizing", "queued", "processing", "completed", "failed", "cancelled", "expired":
		return true
	default:
		return false
	}
}

func validJobState(state string) bool {
	switch state {
	case "pending", "leased", "completed", "dead", "cancelled":
		return true
	default:
		return false
	}
}

func safeProviderCode(value string) string {
	value = strings.ToLower(strings.TrimSpace(value))
	if value == "" || len(value) > 64 {
		return "provider_failure"
	}
	for _, r := range value {
		if !(r >= 'a' && r <= 'z') && !(r >= '0' && r <= '9') && r != '_' && r != '-' {
			return "provider_failure"
		}
	}
	return value
}

func (p *VoxPipeProvider) String() string { return fmt.Sprintf("VoxPipeProvider(%s)", p.baseURL.Host) }
