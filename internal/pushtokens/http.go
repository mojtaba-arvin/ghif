package pushtokens

import (
    "encoding/json"
    "errors"
    "io"
    "net/http"
    "strings"

    "github.com/mojtaba-arvin/ghif/internal/identity"
)

const maxRequestBytes = 16 * 1024

type registerRequest struct {
    Provider string `json:"provider"`
    Platform string `json:"platform"`
    Token string `json:"token"`
}

type registrationResponse struct {
    RegistrationID string `json:"registration_id"`
    Provider string `json:"provider"`
    Platform string `json:"platform"`
    State string `json:"state"`
    CreatedAt string `json:"created_at"`
    UpdatedAt string `json:"updated_at"`
}

func NewHTTPHandler(service *Service, requireAuth func(http.Handler) http.Handler) http.Handler {
    mux := http.NewServeMux()
    mux.Handle("POST /v1/push-tokens", requireAuth(http.HandlerFunc(service.handleRegister)))
    mux.Handle("GET /v1/push-tokens", requireAuth(http.HandlerFunc(service.handleList)))
    mux.Handle("DELETE /v1/push-tokens/{provider}", requireAuth(http.HandlerFunc(service.handleRevoke)))
    return mux
}

func (s *Service) handleRegister(w http.ResponseWriter, r *http.Request) {
    var request registerRequest
    if err := decodeRequest(w, r, &request); err != nil {
        writeError(w, http.StatusBadRequest, "INVALID_REQUEST", false)
        return
    }
    principal, ok := identity.PrincipalFromContext(r.Context())
    if !ok || principal.DeviceID == "" {
        writeError(w, http.StatusConflict, "DEVICE_SESSION_REQUIRED", false)
        return
    }
    item, err := s.Register(r.Context(), principal.UserID, principal.DeviceID, request.Provider, request.Platform, request.Token)
    if err != nil {
        writeServiceError(w, err)
        return
    }
    writeJSON(w, http.StatusOK, registrationResponse{
        RegistrationID: item.ID, Provider: item.Provider, Platform: item.Platform,
        State: "registered", CreatedAt: item.CreatedAt.UTC().Format("2006-01-02T15:04:05.000Z"),
        UpdatedAt: item.UpdatedAt.UTC().Format("2006-01-02T15:04:05.000Z"),
    })
}

func (s *Service) handleList(w http.ResponseWriter, r *http.Request) {
    principal, ok := identity.PrincipalFromContext(r.Context())
    if !ok || principal.DeviceID == "" {
        writeError(w, http.StatusConflict, "DEVICE_SESSION_REQUIRED", false)
        return
    }
    items, err := s.List(r.Context(), principal.UserID, principal.DeviceID)
    if err != nil {
        writeError(w, http.StatusInternalServerError, "INTERNAL_ERROR", true)
        return
    }
    response := make([]registrationResponse, 0, len(items))
    for _, item := range items {
        state := "registered"
        if item.RevokedAt != nil {
            state = "revoked"
        }
        response = append(response, registrationResponse{
            RegistrationID: item.ID, Provider: item.Provider, Platform: item.Platform,
            State: state, CreatedAt: item.CreatedAt.UTC().Format("2006-01-02T15:04:05.000Z"),
            UpdatedAt: item.UpdatedAt.UTC().Format("2006-01-02T15:04:05.000Z"),
        })
    }
    writeJSON(w, http.StatusOK, struct {
        Registrations []registrationResponse `json:"registrations"`
    }{Registrations: response})
}

func (s *Service) handleRevoke(w http.ResponseWriter, r *http.Request) {
    principal, ok := identity.PrincipalFromContext(r.Context())
    if !ok || principal.DeviceID == "" {
        writeError(w, http.StatusConflict, "DEVICE_SESSION_REQUIRED", false)
        return
    }
    if err := s.Revoke(r.Context(), principal.UserID, principal.DeviceID, r.PathValue("provider")); err != nil {
        writeServiceError(w, err)
        return
    }
    w.WriteHeader(http.StatusNoContent)
}

func decodeRequest(w http.ResponseWriter, r *http.Request, destination any) error {
    r.Body = http.MaxBytesReader(w, r.Body, maxRequestBytes)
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

func writeServiceError(w http.ResponseWriter, err error) {
    switch {
    case errors.Is(err, ErrInvalidInput):
        writeError(w, http.StatusBadRequest, "INVALID_REQUEST", false)
    case errors.Is(err, ErrTokenInUse):
        writeError(w, http.StatusConflict, "TOKEN_ALREADY_REGISTERED", false)
    case errors.Is(err, ErrNotFound):
        writeError(w, http.StatusNotFound, "NOT_FOUND", false)
    default:
        writeError(w, http.StatusInternalServerError, "INTERNAL_ERROR", true)
    }
}

func writeError(w http.ResponseWriter, status int, code string, retryable bool) {
    writeJSON(w, status, struct {
        Error struct {
            Code string `json:"code"`
            Retryable bool `json:"retryable"`
        } `json:"error"`
    }{Error: struct {
        Code string `json:"code"`
        Retryable bool `json:"retryable"`
    }{Code: code, Retryable: retryable}})
}

func writeJSON(w http.ResponseWriter, status int, value any) {
    w.Header().Set("Content-Type", "application/json")
    w.Header().Set("Cache-Control", "no-store")
    w.Header().Set("X-Content-Type-Options", "nosniff")
    w.WriteHeader(status)
    _ = json.NewEncoder(w).Encode(value)
}

var _ = strings.TrimSpace
