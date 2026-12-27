package api

import (
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

const testToken = "0123456789abcdef0123456789abcdef" // 32 characters, test only

// These tests stop before any database call, so the store can be nil.
func newHandler() http.Handler {
	return New(nil, nil, slog.New(slog.NewTextHandler(io.Discard, nil)), testToken).Handler()
}

func post(h http.Handler, auth, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, "/jobs", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	if auth != "" {
		req.Header.Set("Authorization", auth)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestSubmitRequiresToken(t *testing.T) {
	rec := post(newHandler(), "", `{"type":"echo"}`)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("want 401, got %d", rec.Code)
	}
}

func TestWrongTokenRejected(t *testing.T) {
	rec := post(newHandler(), "Bearer wrong", `{"type":"echo"}`)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("want 401, got %d", rec.Code)
	}
}

func TestUnknownTypeRejectedBeforeDatabase(t *testing.T) {
	rec := post(newHandler(), "Bearer "+testToken, `{"type":"run_shell"}`)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("want 400, got %d", rec.Code)
	}
}

func TestUnknownFieldRejected(t *testing.T) {
	rec := post(newHandler(), "Bearer "+testToken, `{"type":"echo","admin":true}`)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("want 400, got %d", rec.Code)
	}
}

func TestSecurityHeadersPresent(t *testing.T) {
	rec := post(newHandler(), "", `{}`)
	if rec.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Fatal("missing nosniff header")
	}
	if rec.Header().Get("Server") != "" {
		t.Fatal("unexpected Server header")
	}
}
