package api

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/RGtech-stack/TaskMesh/internal/handlers"
	"github.com/RGtech-stack/TaskMesh/internal/metrics"
	"github.com/RGtech-stack/TaskMesh/internal/store"
)

const (
	maxBodyBytes    = 16 << 10
	maxPayloadBytes = 16 << 10
	maxRunAhead     = 30 * 24 * time.Hour
)

var (
	uuidPattern = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)
	keyPattern  = regexp.MustCompile(`^[A-Za-z0-9._:-]{1,128}$`)
)

type Server struct {
	st        *store.Store
	m         *metrics.Set
	log       *slog.Logger
	tokenHash [sha256.Size]byte
}

// New stores only a hash of the token, so the plaintext is not kept in memory longer than needed.
func New(st *store.Store, m *metrics.Set, log *slog.Logger, token string) *Server {
	return &Server{st: st, m: m, log: log, tokenHash: sha256.Sum256([]byte(token))}
}

func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", s.health)
	mux.HandleFunc("POST /jobs", s.requireToken(s.submit))
	mux.HandleFunc("GET /jobs/{id}", s.requireToken(s.get))
	mux.HandleFunc("POST /jobs/{id}/cancel", s.requireToken(s.cancel))
	return secureHeaders(mux)
}

func (s *Server) requireToken(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		const prefix = "Bearer "
		h := r.Header.Get("Authorization")
		if !strings.HasPrefix(h, prefix) {
			writeErr(w, http.StatusUnauthorized, "unauthorized")
			return
		}
		got := sha256.Sum256([]byte(strings.TrimPrefix(h, prefix)))
		if subtle.ConstantTimeCompare(got[:], s.tokenHash[:]) != 1 {
			writeErr(w, http.StatusUnauthorized, "unauthorized")
			return
		}
		next(w, r)
	}
}

func (s *Server) health(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
	defer cancel()
	if err := s.st.Ping(ctx); err != nil {
		s.log.Error("health check failed", "err", err)
		writeErr(w, http.StatusServiceUnavailable, "database unavailable")
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

type submitRequest struct {
	Type           string          `json:"type"`
	Payload        json.RawMessage `json:"payload"`
	Priority       int             `json:"priority"`
	RunAt          *time.Time      `json:"run_at"`
	MaxAttempts    *int            `json:"max_attempts"`
	TimeoutSeconds *int            `json:"timeout_seconds"`
}

func (s *Server) submit(w http.ResponseWriter, r *http.Request) {
	if !strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
		writeErr(w, http.StatusUnsupportedMediaType, "content type must be application/json")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxBodyBytes)
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()

	var req submitRequest
	if err := dec.Decode(&req); err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			writeErr(w, http.StatusRequestEntityTooLarge, "request body too large")
			return
		}
		writeErr(w, http.StatusBadRequest, "invalid request body")
		return
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		writeErr(w, http.StatusBadRequest, "invalid request body")
		return
	}

	params, msg := validate(req, r.Header.Get("Idempotency-Key"))
	if msg != "" {
		writeErr(w, http.StatusBadRequest, msg)
		return
	}

	id, created, err := s.st.Submit(r.Context(), params)
	if errors.Is(err, store.ErrIdempotencyConflict) {
		writeErr(w, http.StatusConflict, "idempotency key was used for a different request")
		return
	}
	if err != nil {
		s.log.Error("submit failed", "err", err)
		writeErr(w, http.StatusInternalServerError, "internal error")
		return
	}
	status := http.StatusOK
	if created {
		status = http.StatusAccepted
		s.m.Submitted.Inc()
	}
	writeJSON(w, status, map[string]any{"id": id, "created": created})
}

// validate checks every field. Errors name the field but never echo submitted values.
func validate(req submitRequest, idemHeader string) (store.SubmitParams, string) {
	if _, ok := handlers.Lookup(req.Type); !ok {
		return store.SubmitParams{}, "unknown job type"
	}
	payload := req.Payload
	if len(payload) == 0 {
		payload = json.RawMessage(`{}`)
	}
	if len(payload) > maxPayloadBytes {
		return store.SubmitParams{}, "payload is too large"
	}
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(payload, &obj); err != nil || obj == nil {
		return store.SubmitParams{}, "payload must be a JSON object"
	}
	if req.Priority < -10 || req.Priority > 10 {
		return store.SubmitParams{}, "priority must be between -10 and 10"
	}
	maxAttempts := 5
	if req.MaxAttempts != nil {
		maxAttempts = *req.MaxAttempts
	}
	if maxAttempts < 1 || maxAttempts > 20 {
		return store.SubmitParams{}, "max_attempts must be between 1 and 20"
	}
	timeout := 60
	if req.TimeoutSeconds != nil {
		timeout = *req.TimeoutSeconds
	}
	if timeout < 1 || timeout > 3600 {
		return store.SubmitParams{}, "timeout_seconds must be between 1 and 3600"
	}
	if req.RunAt != nil && req.RunAt.After(time.Now().Add(maxRunAhead)) {
		return store.SubmitParams{}, "run_at is more than 30 days ahead"
	}
	p := store.SubmitParams{
		Type:           req.Type,
		Payload:        string(payload),
		Priority:       req.Priority,
		RunAt:          req.RunAt,
		MaxAttempts:    maxAttempts,
		TimeoutSeconds: timeout,
	}
	if idemHeader != "" {
		if !keyPattern.MatchString(idemHeader) {
			return store.SubmitParams{}, "Idempotency-Key has an invalid format"
		}
		p.IdempotencyKey = &idemHeader
	}
	return p, ""
}

func (s *Server) get(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if !uuidPattern.MatchString(id) {
		writeErr(w, http.StatusBadRequest, "invalid job id")
		return
	}
	v, err := s.st.Get(r.Context(), id)
	if errors.Is(err, store.ErrNotFound) {
		writeErr(w, http.StatusNotFound, "not found")
		return
	}
	if err != nil {
		s.log.Error("get failed", "err", err)
		writeErr(w, http.StatusInternalServerError, "internal error")
		return
	}
	writeJSON(w, http.StatusOK, v)
}

func (s *Server) cancel(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if !uuidPattern.MatchString(id) {
		writeErr(w, http.StatusBadRequest, "invalid job id")
		return
	}
	err := s.st.Cancel(r.Context(), id)
	switch {
	case errors.Is(err, store.ErrNotFound):
		writeErr(w, http.StatusNotFound, "not found")
	case errors.Is(err, store.ErrNotCancellable):
		writeErr(w, http.StatusConflict, "job already finished")
	case err != nil:
		s.log.Error("cancel failed", "err", err)
		writeErr(w, http.StatusInternalServerError, "internal error")
	default:
		writeJSON(w, http.StatusAccepted, map[string]string{"id": id, "status": "cancel requested"})
	}
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}

func secureHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Cache-Control", "no-store")
		h.Set("Content-Security-Policy", "default-src 'none'; frame-ancestors 'none'")
		h.Set("Referrer-Policy", "no-referrer")
		next.ServeHTTP(w, r)
	})
}
