package processing

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

type VoxPipeConfig struct {
	BaseURL           string
	BearerToken       string // Local-only ephemeral token or test compatibility; production uses TokenSource.
	TokenSource       BearerTokenSource
	AllowInsecureHTTP bool
	RequestTimeout    time.Duration
	MaxResponseBytes  int64
}

type VoxPipeClient struct {
	base             *url.URL
	tokenSource      BearerTokenSource
	client           *http.Client
	maxResponseBytes int64
}

type providerErrorBody struct {
	Code string `json:"code"`
}

func NewVoxPipeClient(cfg VoxPipeConfig) (*VoxPipeClient, error) {
	base, err := url.Parse(strings.TrimSpace(cfg.BaseURL))
	if err != nil || (base.Scheme != "http" && base.Scheme != "https") || base.Host == "" ||
		base.User != nil || base.RawQuery != "" || base.Fragment != "" ||
		(base.Path != "" && base.Path != "/") ||
		(base.Scheme == "http" && !isLoopbackHost(base.Hostname()) &&
			!(cfg.AllowInsecureHTTP && (base.Hostname() == "voxpipe-api" || base.Hostname() == "voxpipe-fault-proxy"))) ||
		cfg.RequestTimeout <= 0 || cfg.MaxResponseBytes < 256 || cfg.MaxResponseBytes > 1<<20 {
		return nil, errors.New("invalid VoxPipe client configuration")
	}
	tokenSource := cfg.TokenSource
	if tokenSource != nil && strings.TrimSpace(cfg.BearerToken) != "" {
		return nil, errors.New("configure either a VoxPipe token source or a static test token, not both")
	}
	if tokenSource == nil && strings.TrimSpace(cfg.BearerToken) != "" {
		tokenSource = staticBearerTokenSource(strings.TrimSpace(cfg.BearerToken))
	}
	if tokenSource == nil {
		return nil, errors.New("VoxPipe client requires a service token source")
	}
	base.Path = ""
	client := &http.Client{
		Timeout:       cfg.RequestTimeout,
		CheckRedirect: func(_ *http.Request, _ []*http.Request) error { return http.ErrUseLastResponse },
	}
	return &VoxPipeClient{
		base:             base,
		tokenSource:      tokenSource,
		client:           client,
		maxResponseBytes: cfg.MaxResponseBytes,
	}, nil
}

func (c *VoxPipeClient) Create(ctx context.Context, request CreateRequest, idempotencyKey string) (Session, error) {
	if request.ExpectedSizeBytes < 1 || !validDigest(request.ExpectedSHA256) ||
		request.ExpectedSHA256 != strings.ToLower(request.ExpectedSHA256) ||
		request.SourceKind != "file_upload" || len(idempotencyKey) < 8 || len(idempotencyKey) > 128 {
		return Session{}, ErrInvalidProviderResponse
	}
	payload := struct {
		ExpectedSizeBytes int64  `json:"expected_size_bytes"`
		ExpectedSHA256    string `json:"expected_sha256"`
		ContentTypeHint   string `json:"content_type_hint,omitempty"`
		Source            struct {
			Kind string `json:"kind"`
		} `json:"source"`
	}{
		ExpectedSizeBytes: request.ExpectedSizeBytes,
		ExpectedSHA256:    request.ExpectedSHA256,
		ContentTypeHint:   request.ContentTypeHint,
	}
	payload.Source.Kind = request.SourceKind
	body, err := json.Marshal(payload)
	if err != nil {
		return Session{}, err
	}
	response, err := c.do(ctx, http.MethodPost, "/v1/ingestions", body, idempotencyKey, "application/json")
	if err != nil {
		return Session{}, err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK && response.StatusCode != http.StatusCreated {
		return Session{}, ErrInvalidProviderResponse
	}

	var result struct {
		SessionID         string `json:"session_id"`
		State             string `json:"state"`
		ExpectedSizeBytes int64  `json:"expected_size_bytes"`
		ExpectedSHA256    string `json:"expected_sha256"`
		UploadURL         string `json:"upload_url"`
	}
	if err = decodeBounded(response.Body, c.maxResponseBytes, &result); err != nil {
		return Session{}, err
	}
	if !validUUID(result.SessionID) || !validSessionState(result.State) ||
		result.ExpectedSizeBytes != request.ExpectedSizeBytes ||
		!strings.EqualFold(result.ExpectedSHA256, request.ExpectedSHA256) {
		return Session{}, ErrInvalidProviderResponse
	}
	uploadURL, err := c.resolveUploadURL(result.UploadURL, result.SessionID)
	if err != nil {
		return Session{}, err
	}
	return Session{
		ID:                result.SessionID,
		State:             result.State,
		UploadURL:         uploadURL,
		ExpectedSizeBytes: result.ExpectedSizeBytes,
		ExpectedSHA256:    result.ExpectedSHA256,
	}, nil
}

func (c *VoxPipeClient) Upload(ctx context.Context, session Session, body io.Reader, size int64) error {
	if body == nil || size < 1 || !validUUID(session.ID) ||
		session.UploadURL == "" || size != session.ExpectedSizeBytes {
		return ErrInvalidProviderResponse
	}
	uploadURL, err := c.resolveUploadURL(session.UploadURL, session.ID)
	if err != nil {
		return err
	}
	token, err := c.tokenSource.Token(ctx)
	if err != nil {
		return err
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPut, uploadURL, body)
	if err != nil {
		return err
	}
	request.Header.Set("Authorization", "Bearer "+token)
	request.Header.Set("Content-Type", "application/octet-stream")
	request.ContentLength = size
	response, err := c.client.Do(request)
	if err != nil {
		return &ProviderError{Retryable: true, Code: "provider_network_error"}
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusNoContent {
		return c.responseError(response)
	}
	return nil
}

func (c *VoxPipeClient) Finalize(ctx context.Context, session Session) (AcceptedJob, error) {
	if !validUUID(session.ID) {
		return AcceptedJob{}, ErrInvalidProviderResponse
	}
	response, err := c.do(ctx, http.MethodPost, "/v1/ingestions/"+session.ID+"/finalize", nil, "", "")
	if err != nil {
		return AcceptedJob{}, err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusAccepted {
		return AcceptedJob{}, ErrInvalidProviderResponse
	}
	var result struct {
		SessionID string `json:"session_id"`
		JobID     string `json:"job_id"`
		State     string `json:"state"`
	}
	if err = decodeBounded(response.Body, c.maxResponseBytes, &result); err != nil {
		return AcceptedJob{}, err
	}
	if result.SessionID != session.ID || !validUUID(result.JobID) || !validJobState(result.State) {
		return AcceptedJob{}, ErrInvalidProviderResponse
	}
	return AcceptedJob{SessionID: result.SessionID, JobID: result.JobID, State: result.State}, nil
}

func (c *VoxPipeClient) Status(ctx context.Context, sessionID string) (Status, error) {
	if !validUUID(sessionID) {
		return Status{}, ErrInvalidProviderResponse
	}
	response, err := c.do(ctx, http.MethodGet, "/v1/ingestions/"+sessionID, nil, "", "")
	if err != nil {
		return Status{}, err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return Status{}, ErrInvalidProviderResponse
	}
	var result struct {
		SessionID string    `json:"session_id"`
		State     string    `json:"state"`
		AssetID   string    `json:"asset_id"`
		CreatedAt time.Time `json:"created_at"`
		UpdatedAt time.Time `json:"updated_at"`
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
	if err = decodeBounded(response.Body, c.maxResponseBytes, &result); err != nil {
		return Status{}, err
	}
	if result.SessionID != sessionID || !validSessionState(result.State) ||
		result.CreatedAt.IsZero() || result.UpdatedAt.IsZero() || result.UpdatedAt.Before(result.CreatedAt) ||
		(result.State == "completed" && result.AssetID == "") || (result.State != "completed" && result.AssetID != "") {
		return Status{}, ErrInvalidProviderResponse
	}
	status := Status{SessionID: result.SessionID, State: result.State}
	if result.Job != nil {
		if !validUUID(result.Job.JobID) || !validJobState(result.Job.State) ||
			result.Job.Attempts < 0 || result.Job.MaxAttempts < 1 ||
			result.Job.Attempts > result.Job.MaxAttempts {
			return Status{}, ErrInvalidProviderResponse
		}
		job := &JobStatus{
			ID: result.Job.JobID, State: result.Job.State,
			Attempts: result.Job.Attempts, MaxAttempts: result.Job.MaxAttempts,
		}
		if result.Job.LastErrorCode != nil {
			job.LastErrorCode = sanitizeCode(*result.Job.LastErrorCode)
		}
		status.Job = job
	}
	if result.Failure != nil {
		status.Failure = &Failure{
			Code: sanitizeCode(result.Failure.Code), Retryable: result.Failure.Retryable,
		}
	}
	return status, nil
}

// Check validates the configured service token mapping and probes the
// unauthenticated VoxPipe readiness endpoint. It does not expose provider
// availability through Ghif API readiness.
func (c *VoxPipeClient) Check(ctx context.Context) error {
	if _, err := c.tokenSource.Token(ctx); err != nil {
		return err
	}
	target := c.base.ResolveReference(&url.URL{Path: "/health/ready"})
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, target.String(), nil)
	if err != nil {
		return err
	}
	request.Header.Set("Accept", "application/json")
	response, err := c.client.Do(request)
	if err != nil {
		return &ProviderError{Retryable: true, Code: "provider_network_error"}
	}
	defer response.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, 4096))
	if response.StatusCode != http.StatusOK {
		return &ProviderError{
			StatusCode: response.StatusCode,
			Retryable:  response.StatusCode == 408 || response.StatusCode == 429 || response.StatusCode >= 500,
			Code:       "provider_not_ready",
		}
	}
	return nil
}

func (c *VoxPipeClient) Cancel(ctx context.Context, sessionID string) error {
	if !validUUID(sessionID) {
		return ErrInvalidProviderResponse
	}
	response, err := c.do(ctx, http.MethodDelete, "/v1/ingestions/"+sessionID, nil, "", "")
	if err != nil {
		return err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusAccepted {
		return c.responseError(response)
	}
	return nil
}

type ProviderError struct {
	StatusCode int
	RetryAfter time.Duration
	Retryable  bool
	Code       string
}

func (e *ProviderError) Error() string {
	return "VoxPipe Consumer API request failed"
}

func (c *VoxPipeClient) do(ctx context.Context, method, path string, body []byte, idempotencyKey, contentType string) (*http.Response, error) {
	reference, err := url.ParseRequestURI(path)
	if err != nil || reference.IsAbs() || reference.Host != "" || reference.Fragment != "" ||
		!strings.HasPrefix(reference.Path, "/") {
		return nil, ErrInvalidProviderResponse
	}
	target := c.base.ResolveReference(reference)
	var source io.Reader
	if body != nil {
		source = bytes.NewReader(body)
	}
	token, err := c.tokenSource.Token(ctx)
	if err != nil {
		return nil, err
	}
	request, err := http.NewRequestWithContext(ctx, method, target.String(), source)
	if err != nil {
		return nil, err
	}
	request.Header.Set("Authorization", "Bearer "+token)
	request.Header.Set("Accept", "application/json")
	if contentType != "" {
		request.Header.Set("Content-Type", contentType)
	}
	if idempotencyKey != "" {
		request.Header.Set("Idempotency-Key", idempotencyKey)
	}
	response, err := c.client.Do(request)
	if err != nil {
		return nil, &ProviderError{Retryable: true, Code: "provider_network_error"}
	}
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		providerErr := c.responseError(response)
		_ = response.Body.Close()
		return nil, providerErr
	}
	return response, nil
}

func (c *VoxPipeClient) responseError(response *http.Response) error {
	defer io.Copy(io.Discard, io.LimitReader(response.Body, 4096))
	var code providerErrorBody
	data, _ := io.ReadAll(io.LimitReader(response.Body, 4096))
	_ = json.Unmarshal(data, &code)
	return &ProviderError{
		StatusCode: response.StatusCode,
		RetryAfter: parseRetryAfter(response.Header.Get("Retry-After")),
		Retryable:  response.StatusCode == 408 || response.StatusCode == 429 || response.StatusCode >= 500,
		Code:       sanitizeCode(code.Code),
	}
}

func decodeBounded(reader io.Reader, max int64, destination any) error {
	data, err := io.ReadAll(io.LimitReader(reader, max+1))
	if err != nil {
		return err
	}
	if int64(len(data)) > max {
		return ErrProviderResponseTooLarge
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err = decoder.Decode(destination); err != nil {
		return ErrInvalidProviderResponse
	}
	var extra any
	if err = decoder.Decode(&extra); err != io.EOF {
		return ErrInvalidProviderResponse
	}
	return nil
}

func (c *VoxPipeClient) resolveUploadURL(raw, sessionID string) (string, error) {
	reference, err := url.Parse(raw)
	if err != nil {
		return "", ErrUnsafeUploadURL
	}
	resolved := c.base.ResolveReference(reference)
	if !sameOrigin(c.base, resolved) || resolved.User != nil || resolved.Fragment != "" ||
		resolved.RawQuery != "" || (resolved.Scheme != "http" && resolved.Scheme != "https") ||
		resolved.Host == "" || resolved.Path != "/v1/ingestions/"+sessionID+"/content" {
		return "", ErrUnsafeUploadURL
	}
	return resolved.String(), nil
}

func sameOrigin(a, b *url.URL) bool {
	return strings.EqualFold(a.Scheme, b.Scheme) && strings.EqualFold(a.Host, b.Host)
}

func validDigest(value string) bool {
	if len(value) != 64 {
		return false
	}
	decoded, err := hex.DecodeString(value)
	return err == nil && len(decoded) == 32
}

func validSessionState(value string) bool {
	switch value {
	case "created", "receiving", "finalizing", "queued", "processing", "completed", "failed", "cancelled", "expired":
		return true
	}
	return false
}

func validJobState(value string) bool {
	switch value {
	case "pending", "leased", "completed", "dead", "cancelled":
		return true
	}
	return false
}

func sanitizeCode(value string) string {
	value = strings.ToLower(strings.TrimSpace(value))
	if len(value) == 0 || len(value) > 64 {
		return "provider_error"
	}
	for _, r := range value {
		if !(r >= 'a' && r <= 'z') && !(r >= '0' && r <= '9') && r != '_' && r != '-' {
			return "provider_error"
		}
	}
	return value
}

func parseRetryAfter(value string) time.Duration {
	if seconds, err := strconv.Atoi(strings.TrimSpace(value)); err == nil && seconds >= 0 {
		if seconds > int((24*time.Hour)/time.Second) {
			return 24 * time.Hour
		}
		return time.Duration(seconds) * time.Second
	}
	if at, err := http.ParseTime(value); err == nil {
		delay := time.Until(at)
		if delay > 0 {
			return delay
		}
	}
	return 0
}

var _ Provider = (*VoxPipeClient)(nil)
