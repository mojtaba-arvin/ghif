package identity

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"strings"
	"time"
)

const (
	maxAuthBody = 16 * 1024
	// Reserve up to two seconds for durable failure marking after a delivery timeout.
	otpChallengeTimeout = 8 * time.Second
)

type principalKey struct{}

type otpRequest struct {
	Phone  string `json:"phone"`
	Region string `json:"region"`
}

type otpVerifyRequest struct {
	ChallengeID    string `json:"challenge_id"`
	Code           string `json:"code"`
	ClientDeviceID string `json:"client_device_id"`
	DisplayName    string `json:"display_name"`
	Platform       string `json:"platform"`
}

type refreshRequest struct {
	RefreshToken string `json:"refresh_token"`
}

type deviceRequest struct {
	ClientDeviceID string `json:"client_device_id"`
	DisplayName    string `json:"display_name"`
	Platform       string `json:"platform"`
}

type remoteVaultDevice struct {
	DeviceID       string    `json:"device_id"`
	ClientDeviceID string    `json:"client_device_id"`
	DisplayName    string    `json:"display_name,omitempty"`
	Platform       string    `json:"platform"`
	CreatedAt      time.Time `json:"created_at"`
	Revoked        bool      `json:"revoked"`
}

func NewHTTPHandler(service *Service) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /.well-known/jwks.json", service.handleJWKS)
	mux.HandleFunc("POST /v1/auth/otp/challenges", service.handleRequestOTP)
	mux.HandleFunc("POST /v1/auth/otp/verify", service.handleVerifyOTP)
	mux.HandleFunc("POST /v1/auth/refresh", service.handleRefresh)
	mux.Handle("GET /v1/auth/session", service.requireAuth(http.HandlerFunc(service.handleGetSession)))
	mux.Handle("POST /v1/auth/logout", service.requireAuth(http.HandlerFunc(service.handleLogout)))
	mux.Handle("DELETE /v1/account", service.requireAuth(http.HandlerFunc(service.handleDeleteAccount)))
	mux.HandleFunc("GET /v1/account/deletion", service.handleGetAccountDeletionStatus)
	mux.Handle("POST /v1/devices", service.requireAuth(http.HandlerFunc(service.handleRegisterDevice)))
	mux.Handle("GET /v1/devices", service.requireAuth(http.HandlerFunc(service.handleListDevices)))
	mux.Handle("DELETE /v1/devices/{deviceID}", service.requireAuth(http.HandlerFunc(service.handleRevokeDevice)))
	return mux
}

// NewRemoteVaultProjectionHandler exposes the implemented optional Remote Vault projections only.
func NewRemoteVaultProjectionHandler(service *Service) http.Handler {
	mux := http.NewServeMux()
	read := func(handler http.Handler) http.Handler {
		return service.requireRemoteVaultScope(ScopeVaultRead, handler)
	}
	write := func(handler http.Handler) http.Handler {
		return service.requireRemoteVaultScope(ScopeVaultWrite, handler)
	}
	mux.Handle("GET /v1/session", read(http.HandlerFunc(service.handleGetSession)))
	mux.Handle("DELETE /v1/session", write(http.HandlerFunc(service.handleRemoteVaultLogout)))
	mux.Handle("GET /v1/devices", read(http.HandlerFunc(service.handleRemoteVaultListDevices)))
	mux.Handle("POST /v1/devices", write(http.HandlerFunc(service.handleRemoteVaultRegisterDevice)))
	mux.Handle("DELETE /v1/devices/{deviceID}", write(http.HandlerFunc(service.handleRemoteVaultRevokeDevice)))
	mux.HandleFunc("POST /v1/account/deletions", service.handleRemoteVaultRequestAccountDeletion)
	mux.HandleFunc("GET /v1/account/deletions/status", service.handleRemoteVaultGetAccountDeletionStatus)
	mux.Handle("/", read(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeRemoteVaultError(w, http.StatusNotFound, "NOT_FOUND", false)
	})))
	return mux
}

func (s *Service) handleRequestOTP(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), otpChallengeTimeout)
	defer cancel()
	r = r.WithContext(ctx)

	decodeStarted := time.Now()
	var request otpRequest
	if err := decodeAuthJSON(w, r, &request); err != nil {
		s.logOTPStage("http_decode_request", decodeStarted, err)
		responseStarted := time.Now()
		if errors.Is(ctx.Err(), context.DeadlineExceeded) || errors.Is(ctx.Err(), context.Canceled) {
			writeAuthJSON(w, http.StatusServiceUnavailable, struct {
				Error string `json:"error"`
			}{Error: "request_timeout"})
			s.logOTPStage("http_response_completed", responseStarted, nil)
			return
		}
		writeAuthError(w, ErrInvalidInput)
		s.logOTPStage("http_response_completed", responseStarted, err)
		return
	}
	s.logOTPStage("http_decode_request", decodeStarted, nil)

	stageStarted := time.Now()
	id, expires, err := s.RequestOTP(ctx, request.Phone, request.Region, remoteIP(r.RemoteAddr))
	if err == nil {
		err = ctx.Err()
	}
	s.logOTPStage("http_request", stageStarted, err)
	responseStarted := time.Now()
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
			writeAuthJSON(w, http.StatusServiceUnavailable, struct {
				Error string `json:"error"`
			}{Error: "request_timeout"})
			s.logOTPStage("http_response_completed", responseStarted, nil)
			return
		}
		writeAuthError(w, err)
		s.logOTPStage("http_response_completed", responseStarted, err)
		return
	}
	writeAuthJSON(w, http.StatusAccepted, struct {
		ChallengeID string `json:"challenge_id"`
		ExpiresAt   string `json:"expires_at"`
	}{ChallengeID: id, ExpiresAt: expires.UTC().Format("2006-01-02T15:04:05Z")})
	s.logOTPStage("http_response_completed", responseStarted, nil)
}
func (s *Service) handleVerifyOTP(w http.ResponseWriter, r *http.Request) {
	var request otpVerifyRequest
	if err := decodeAuthJSON(w, r, &request); err != nil {
		writeAuthError(w, ErrInvalidInput)
		return
	}
	var device *DeviceInput
	if request.ClientDeviceID != "" || request.DisplayName != "" || request.Platform != "" {
		device = &DeviceInput{ClientDeviceID: request.ClientDeviceID, DisplayName: request.DisplayName, Platform: request.Platform}
	}
	tokens, err := s.VerifyOTP(r.Context(), request.ChallengeID, request.Code, remoteIP(r.RemoteAddr), device)
	if err != nil {
		writeAuthError(w, err)
		return
	}
	writeAuthJSON(w, http.StatusOK, tokens)
}

func (s *Service) handleRefresh(w http.ResponseWriter, r *http.Request) {
	var request refreshRequest
	if err := decodeAuthJSON(w, r, &request); err != nil {
		writeAuthError(w, ErrInvalidInput)
		return
	}
	tokens, err := s.Refresh(r.Context(), request.RefreshToken)
	if err != nil {
		writeAuthError(w, err)
		return
	}
	writeAuthJSON(w, http.StatusOK, tokens)
}

func (s *Service) RequireAuth(next http.Handler) http.Handler {
	return s.requireAuth(next)
}

func (s *Service) requireAuth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rawToken, ok := parseBearerToken(r.Header)
		if !ok {
			writeAuthError(w, ErrUnauthorized)
			return
		}
		principal, err := s.Authenticate(r.Context(), rawToken)
		if err != nil {
			writeAuthError(w, ErrUnauthorized)
			return
		}
		ctx := context.WithValue(r.Context(), principalKey{}, principal)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

func PrincipalFromContext(ctx context.Context) (Principal, bool) {
	principal, ok := ctx.Value(principalKey{}).(Principal)
	return principal, ok
}

func principalFromRequest(r *http.Request) Principal {
	principal, _ := PrincipalFromContext(r.Context())
	return principal
}

func (s *Service) handleGetSession(w http.ResponseWriter, r *http.Request) {
	principal := principalFromRequest(r)
	var deviceID *string
	if principal.DeviceID != "" {
		value := principal.DeviceID
		deviceID = &value
	}
	writeAuthJSON(w, http.StatusOK, struct {
		SessionID string    `json:"session_id"`
		DeviceID  *string   `json:"device_id"`
		ExpiresAt time.Time `json:"expires_at"`
		Active    bool      `json:"active"`
	}{
		SessionID: principal.SessionID,
		DeviceID:  deviceID,
		ExpiresAt: principal.ExpiresAt,
		Active:    true,
	})
}

func (s *Service) handleLogout(w http.ResponseWriter, r *http.Request) {
	if err := s.Logout(r.Context(), principalFromRequest(r)); err != nil {
		writeAuthError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Service) handleRegisterDevice(w http.ResponseWriter, r *http.Request) {
	var request deviceRequest
	if err := decodeAuthJSON(w, r, &request); err != nil {
		writeAuthError(w, ErrInvalidInput)
		return
	}
	principal := principalFromRequest(r)
	device, err := s.RegisterDevice(r.Context(), principal.UserID, DeviceInput{
		ClientDeviceID: request.ClientDeviceID, DisplayName: request.DisplayName, Platform: request.Platform,
	})
	if err != nil {
		writeAuthError(w, err)
		return
	}
	writeAuthJSON(w, http.StatusOK, device)
}

func (s *Service) handleRemoteVaultLogout(w http.ResponseWriter, r *http.Request) {
	if err := s.Logout(r.Context(), principalFromRequest(r)); err != nil {
		writeRemoteVaultError(w, http.StatusInternalServerError, "INTERNAL_ERROR", true)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Service) handleRemoteVaultRegisterDevice(w http.ResponseWriter, r *http.Request) {
	var request deviceRequest
	if err := decodeAuthJSON(w, r, &request); err != nil {
		writeRemoteVaultError(w, http.StatusBadRequest, "INVALID_REQUEST", false)
		return
	}
	device, status, err := s.RegisterRemoteVaultDevice(r.Context(), principalFromRequest(r).UserID, DeviceInput{
		ClientDeviceID: request.ClientDeviceID,
		DisplayName:    request.DisplayName,
		Platform:       request.Platform,
	}, r.Header.Get("Idempotency-Key"))
	if err != nil {
		switch {
		case errors.Is(err, ErrInvalidInput):
			writeRemoteVaultError(w, http.StatusBadRequest, "INVALID_REQUEST", false)
		case errors.Is(err, ErrIdempotencyConflict):
			writeRemoteVaultError(w, http.StatusConflict, "IDEMPOTENCY_CONFLICT", false)
		default:
			writeRemoteVaultError(w, http.StatusInternalServerError, "INTERNAL_ERROR", true)
		}
		return
	}
	writeAuthJSON(w, status, remoteVaultDevice{
		DeviceID: device.ID, ClientDeviceID: device.ClientDeviceID,
		DisplayName: device.DisplayName, Platform: device.Platform,
		CreatedAt: device.CreatedAt, Revoked: device.RevokedAt != nil,
	})
}

func (s *Service) handleRemoteVaultRevokeDevice(w http.ResponseWriter, r *http.Request) {
	if err := s.RevokeDevice(r.Context(), principalFromRequest(r).UserID, r.PathValue("deviceID")); err != nil {
		if errors.Is(err, ErrNotFound) {
			writeRemoteVaultError(w, http.StatusNotFound, "NOT_FOUND", false)
		} else {
			writeRemoteVaultError(w, http.StatusInternalServerError, "INTERNAL_ERROR", true)
		}
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// RequireRemoteVaultAuth applies the Remote Vault bearer-session authentication middleware.
func (s *Service) RequireRemoteVaultAuth(next http.Handler) http.Handler {
	return s.requireRemoteVaultAuth(next)
}

// RequireRemoteVaultScope authenticates the bearer token and checks its verified operation scope.
func (s *Service) RequireRemoteVaultScope(scope string, next http.Handler) http.Handler {
	return s.requireRemoteVaultScope(scope, next)
}

func (s *Service) requireRemoteVaultScope(scope string, next http.Handler) http.Handler {
	return s.requireRemoteVaultAuth(requireRemoteVaultPrincipalScope(scope, next))
}

func requireRemoteVaultPrincipalScope(scope string, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		principal, ok := PrincipalFromContext(r.Context())
		if !ok || !principal.HasScope(scope) {
			writeRemoteVaultError(w, http.StatusForbidden, "FORBIDDEN", false)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Service) requireRemoteVaultAuth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rawToken, ok := parseBearerToken(r.Header)
		if !ok {
			writeRemoteVaultError(w, http.StatusUnauthorized, "UNAUTHENTICATED", false)
			return
		}
		principal, err := s.Authenticate(r.Context(), rawToken)
		if err != nil {
			writeRemoteVaultError(w, http.StatusUnauthorized, "UNAUTHENTICATED", false)
			return
		}
		ctx := context.WithValue(r.Context(), principalKey{}, principal)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

func parseBearerToken(header http.Header) (string, bool) {
	values := header.Values("Authorization")
	if len(values) != 1 {
		return "", false
	}
	value := values[0]
	if value == "" || strings.TrimSpace(value) != value || strings.ContainsAny(value, "\t\r\n") {
		return "", false
	}
	parts := strings.Split(value, " ")
	if len(parts) != 2 || parts[0] != "Bearer" || parts[1] == "" {
		return "", false
	}
	return parts[1], true
}

func (s *Service) handleJWKS(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/jwk-set+json")
	w.Header().Set("Cache-Control", "public, max-age=60")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(http.StatusOK)
	_ = json.NewEncoder(w).Encode(s.tokens.JWKS())
}

// WriteRemoteVaultError writes the standard Remote Vault error envelope.
func WriteRemoteVaultError(w http.ResponseWriter, status int, code string, retryable bool) {
	writeRemoteVaultError(w, status, code, retryable)
}

func writeRemoteVaultError(w http.ResponseWriter, status int, code string, retryable bool) {
	requestID, err := newID()
	if err != nil {
		requestID = "request-id-unavailable"
	}
	message := "The request could not be completed."
	switch code {
	case "INVALID_REQUEST":
		message = "The request is invalid."
	case "UNAUTHENTICATED":
		message = "Authentication is required."
	case "NOT_FOUND":
		message = "The resource was not found."
	case "FORBIDDEN":
		message = "The authenticated principal is not permitted to perform this operation."
	case "IDEMPOTENCY_CONFLICT":
		message = "The idempotency key was already used with different request data."
	case "RATE_LIMITED":
		message = "Too many requests; retry after the indicated interval."
	}
	if status == http.StatusTooManyRequests && code == "RATE_LIMITED" {
		w.Header().Set("Retry-After", "60")
	}
	w.Header().Set("X-Request-Id", requestID)
	writeAuthJSON(w, status, struct {
		Error struct {
			Code      string `json:"code"`
			Message   string `json:"message"`
			Retryable bool   `json:"retryable"`
			RequestID string `json:"request_id"`
		} `json:"error"`
	}{Error: struct {
		Code      string `json:"code"`
		Message   string `json:"message"`
		Retryable bool   `json:"retryable"`
		RequestID string `json:"request_id"`
	}{Code: code, Message: message, Retryable: retryable, RequestID: requestID}})
}

func (s *Service) handleRemoteVaultListDevices(w http.ResponseWriter, r *http.Request) {
	devices, err := s.ListDevices(r.Context(), principalFromRequest(r).UserID)
	if err != nil {
		writeRemoteVaultError(w, http.StatusInternalServerError, "INTERNAL_ERROR", true)
		return
	}
	items := make([]remoteVaultDevice, 0, len(devices))
	for _, device := range devices {
		items = append(items, remoteVaultDevice{
			DeviceID: device.ID, ClientDeviceID: device.ClientDeviceID,
			DisplayName: device.DisplayName, Platform: device.Platform,
			CreatedAt: device.CreatedAt, Revoked: device.RevokedAt != nil,
		})
	}
	writeAuthJSON(w, http.StatusOK, struct {
		Items []remoteVaultDevice `json:"items"`
	}{Items: items})
}

func (s *Service) handleListDevices(w http.ResponseWriter, r *http.Request) {
	devices, err := s.ListDevices(r.Context(), principalFromRequest(r).UserID)
	if err != nil {
		writeAuthError(w, err)
		return
	}
	writeAuthJSON(w, http.StatusOK, struct {
		Devices []Device `json:"devices"`
	}{Devices: devices})
}

func (s *Service) handleRevokeDevice(w http.ResponseWriter, r *http.Request) {
	if err := s.RevokeDevice(r.Context(), principalFromRequest(r).UserID, r.PathValue("deviceID")); err != nil {
		writeAuthError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func decodeAuthJSON(w http.ResponseWriter, r *http.Request, destination any) error {
	r.Body = http.MaxBytesReader(w, r.Body, maxAuthBody)
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(destination); err != nil {
		return err
	}
	var extra any
	if err := decoder.Decode(&extra); !errors.Is(err, io.EOF) {
		return ErrInvalidInput
	}
	return nil
}

func writeAuthJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

func writeAuthError(w http.ResponseWriter, err error) {
	status := http.StatusInternalServerError
	code := "internal_error"
	switch {
	case errors.Is(err, ErrInvalidInput), errors.Is(err, ErrInvalidPhone):
		status, code = http.StatusBadRequest, "invalid_request"
	case errors.Is(err, ErrUnauthorized), errors.Is(err, ErrRefreshReuse), errors.Is(err, ErrDeletionReceiptInvalid):
		status, code = http.StatusUnauthorized, "unauthorized"
	case errors.Is(err, ErrDeletionConflict):
		status, code = http.StatusConflict, "deletion_conflict"
	case errors.Is(err, ErrNotFound):
		status, code = http.StatusNotFound, "not_found"
	case errors.Is(err, ErrRateLimited), errors.Is(err, ErrCooldown):
		status, code = http.StatusTooManyRequests, "rate_limited"
		w.Header().Set("Retry-After", "60")
	case errors.Is(err, ErrDeliveryUnavailable):
		status, code = http.StatusServiceUnavailable, "delivery_unavailable"
	}
	writeAuthJSON(w, status, struct {
		Error string `json:"error"`
	}{Error: code})
}

func remoteIP(remoteAddr string) string {
	host, _, err := net.SplitHostPort(remoteAddr)
	if err == nil {
		return host
	}
	if ip := net.ParseIP(remoteAddr); ip != nil {
		return ip.String()
	}
	return "unknown"
}
