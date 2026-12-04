package iam

import (
	"log/slog"
	"net/http"

	"github.com/bayuleo/park-on-backend/internal/platform/auth"
	"github.com/bayuleo/park-on-backend/internal/platform/httpx"
)

// Routes memasang endpoint modul iam.
//
//	POST /v1/auth/login              login web admin
//	POST /v1/auth/refresh            tukar refresh token
//	POST /v1/auth/logout             cabut refresh token
//	GET  /v1/auth/me                 isi token saat ini
//	POST /v1/field/login             login jukir di perangkat terdaftar
//	POST /v1/field/devices/enroll    aktivasi perangkat dengan kode enrollment
//	GET  /v1/admin/devices           daftar perangkat
//	POST /v1/admin/devices           daftarkan perangkat baru (dapat kode enrollment)
//	POST /v1/admin/devices/{id}/revoke
func Routes(mux *http.ServeMux, s *Service, log *slog.Logger, authn func(http.Handler) http.Handler) {
	h := func(fn httpx.HandlerFunc) http.Handler { return httpx.Handle(log, fn) }
	admin := func(next http.Handler) http.Handler {
		return authn(auth.RequireRole(auth.RoleTenantAdmin, auth.RoleOpsAdmin)(next))
	}

	mux.Handle("POST /v1/auth/login", h(func(w http.ResponseWriter, r *http.Request) error {
		var in LoginInput
		if err := httpx.DecodeJSON(r, &in); err != nil {
			return err
		}
		tp, err := s.Login(r.Context(), in)
		if err != nil {
			return err
		}
		httpx.WriteJSON(w, http.StatusOK, tp)
		return nil
	}))

	mux.Handle("POST /v1/auth/refresh", h(func(w http.ResponseWriter, r *http.Request) error {
		var in struct {
			RefreshToken string `json:"refresh_token"`
		}
		if err := httpx.DecodeJSON(r, &in); err != nil {
			return err
		}
		tp, err := s.Refresh(r.Context(), in.RefreshToken)
		if err != nil {
			return err
		}
		httpx.WriteJSON(w, http.StatusOK, tp)
		return nil
	}))

	mux.Handle("POST /v1/auth/logout", h(func(w http.ResponseWriter, r *http.Request) error {
		var in struct {
			RefreshToken string `json:"refresh_token"`
		}
		if err := httpx.DecodeJSON(r, &in); err != nil {
			return err
		}
		if err := s.Logout(r.Context(), in.RefreshToken); err != nil {
			return err
		}
		w.WriteHeader(http.StatusNoContent)
		return nil
	}))

	mux.Handle("GET /v1/auth/me", authn(h(func(w http.ResponseWriter, r *http.Request) error {
		c, _ := auth.PrincipalFrom(r.Context())
		httpx.WriteJSON(w, http.StatusOK, c)
		return nil
	})))

	mux.Handle("POST /v1/field/login", h(func(w http.ResponseWriter, r *http.Request) error {
		var in FieldLoginInput
		if err := httpx.DecodeJSON(r, &in); err != nil {
			return err
		}
		tp, err := s.FieldLogin(r.Context(), in)
		if err != nil {
			return err
		}
		httpx.WriteJSON(w, http.StatusOK, tp)
		return nil
	}))

	mux.Handle("POST /v1/field/devices/enroll", h(func(w http.ResponseWriter, r *http.Request) error {
		var in EnrollInput
		if err := httpx.DecodeJSON(r, &in); err != nil {
			return err
		}
		res, err := s.EnrollDevice(r.Context(), in)
		if err != nil {
			return err
		}
		httpx.WriteJSON(w, http.StatusOK, res)
		return nil
	}))

	mux.Handle("GET /v1/admin/devices", admin(h(func(w http.ResponseWriter, r *http.Request) error {
		list, err := s.ListDevices(r.Context())
		if err != nil {
			return err
		}
		httpx.WriteJSON(w, http.StatusOK, map[string]any{"items": list})
		return nil
	})))

	mux.Handle("POST /v1/admin/devices", admin(h(func(w http.ResponseWriter, r *http.Request) error {
		var in struct {
			Label string `json:"label"`
		}
		if err := httpx.DecodeJSON(r, &in); err != nil {
			return err
		}
		d, err := s.CreateDevice(r.Context(), in.Label)
		if err != nil {
			return err
		}
		httpx.WriteJSON(w, http.StatusCreated, d)
		return nil
	})))

	mux.Handle("POST /v1/admin/devices/{id}/revoke", admin(h(func(w http.ResponseWriter, r *http.Request) error {
		if err := s.RevokeDevice(r.Context(), r.PathValue("id")); err != nil {
			return err
		}
		w.WriteHeader(http.StatusNoContent)
		return nil
	})))
}
