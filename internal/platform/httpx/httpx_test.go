package httpx

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
)

type fakeDB struct{ err error }

func (f fakeDB) Ping(context.Context) error { return f.err }

func newServer(db Pinger) http.Handler {
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	mux := http.NewServeMux()
	RegisterHealth(mux, db, "test")
	mux.HandleFunc("GET /boom", func(http.ResponseWriter, *http.Request) { panic("boom") })
	return Chain(mux, WithRequestID, Recover(log), AccessLog(log))
}

func TestHealthAndReady(t *testing.T) {
	h := newServer(fakeDB{})
	for _, path := range []string{"/healthz", "/readyz"} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		if rec.Code != http.StatusOK {
			t.Errorf("%s: status %d", path, rec.Code)
		}
		if rec.Header().Get("X-Request-Id") == "" {
			t.Errorf("%s: tanpa X-Request-Id", path)
		}
	}
}

func TestReadyWhenDBDown(t *testing.T) {
	rec := httptest.NewRecorder()
	newServer(fakeDB{err: errors.New("down")}).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/readyz", nil))
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status %d", rec.Code)
	}
	var e Error
	if err := json.NewDecoder(rec.Body).Decode(&e); err != nil || e.Code != "db_unavailable" || e.RequestID == "" {
		t.Fatalf("body error tidak sesuai: %+v %v", e, err)
	}
}

func TestPanicBecomes500(t *testing.T) {
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/boom", nil)
	req.Header.Set("X-Request-Id", "abc123")
	newServer(fakeDB{}).ServeHTTP(rec, req)
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status %d", rec.Code)
	}
	if rec.Header().Get("X-Request-Id") != "abc123" {
		t.Fatal("request id dari klien tidak dipakai ulang")
	}
}
