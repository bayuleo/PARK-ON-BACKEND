package httpx

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
)

// APIError adalah error yang sudah tahu status HTTP dan kode-nya. Modul mengembalikan
// APIError untuk penolakan yang diharapkan (validasi, tidak ditemukan, konflik);
// error lain dianggap kesalahan server.
type APIError struct {
	Status  int
	Code    string
	Message string
}

func (e *APIError) Error() string { return e.Code + ": " + e.Message }

func NewError(status int, code, format string, args ...any) *APIError {
	return &APIError{Status: status, Code: code, Message: fmt.Sprintf(format, args...)}
}

func BadRequest(code, format string, args ...any) *APIError {
	return NewError(http.StatusBadRequest, code, format, args...)
}
func NotFound(code, format string, args ...any) *APIError {
	return NewError(http.StatusNotFound, code, format, args...)
}
func Conflict(code, format string, args ...any) *APIError {
	return NewError(http.StatusConflict, code, format, args...)
}
func Unprocessable(code, format string, args ...any) *APIError {
	return NewError(http.StatusUnprocessableEntity, code, format, args...)
}
func Unauthorized(code, format string, args ...any) *APIError {
	return NewError(http.StatusUnauthorized, code, format, args...)
}
func Forbidden(code, format string, args ...any) *APIError {
	return NewError(http.StatusForbidden, code, format, args...)
}

// HandlerFunc mengembalikan error alih-alih menulis error sendiri.
type HandlerFunc func(w http.ResponseWriter, r *http.Request) error

// Handle membungkus HandlerFunc: APIError ditulis apa adanya, error lain menjadi 500
// dan dicatat di log (detail tidak dikirim ke klien).
func Handle(log *slog.Logger, h HandlerFunc) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		err := h(w, r)
		if err == nil {
			return
		}
		var ae *APIError
		if errors.As(err, &ae) {
			WriteError(w, r, ae.Status, ae.Code, ae.Message)
			return
		}
		log.Error("handler error", "request_id", RequestID(r.Context()), "path", r.URL.Path, "err", err)
		WriteError(w, r, http.StatusInternalServerError, "internal", "terjadi kesalahan di server")
	})
}

const maxBody = 1 << 20 // 1 MiB

// DecodeJSON membaca body JSON (maks 1 MiB), menolak field yang tidak dikenal.
func DecodeJSON(r *http.Request, v any) error {
	dec := json.NewDecoder(io.LimitReader(r.Body, maxBody))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return BadRequest("invalid_json", "body JSON tidak valid: %v", err)
	}
	if dec.More() {
		return BadRequest("invalid_json", "body berisi lebih dari satu objek JSON")
	}
	return nil
}
