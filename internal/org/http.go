package org

import (
	"log/slog"
	"net/http"

	"github.com/bayuleo/park-on-backend/internal/platform/auth"
	"github.com/bayuleo/park-on-backend/internal/platform/httpx"
)

// Routes memasang endpoint modul org.
//
//	GET  /v1/admin/area-groups      semua peran admin
//	POST /v1/admin/area-groups      tenant_admin
//	GET  /v1/admin/locations        semua peran admin
//	POST /v1/admin/locations        tenant_admin
//	GET  /v1/admin/locations/{id}   semua peran admin
//	PUT  /v1/admin/locations/{id}   tenant_admin
func Routes(mux *http.ServeMux, s *Service, log *slog.Logger, authn func(http.Handler) http.Handler) {
	h := func(fn httpx.HandlerFunc) http.Handler { return httpx.Handle(log, fn) }
	read := func(next http.Handler) http.Handler {
		return authn(auth.RequireRole(auth.RoleTenantAdmin, auth.RoleOpsAdmin, auth.RoleSupervisor, auth.RoleFinance)(next))
	}
	write := func(next http.Handler) http.Handler {
		return authn(auth.RequireRole(auth.RoleTenantAdmin)(next))
	}

	mux.Handle("GET /v1/admin/area-groups", read(h(func(w http.ResponseWriter, r *http.Request) error {
		list, err := s.ListAreaGroups(r.Context())
		if err != nil {
			return err
		}
		httpx.WriteJSON(w, http.StatusOK, map[string]any{"items": list})
		return nil
	})))

	mux.Handle("POST /v1/admin/area-groups", write(h(func(w http.ResponseWriter, r *http.Request) error {
		var in AreaGroup
		if err := httpx.DecodeJSON(r, &in); err != nil {
			return err
		}
		g, err := s.CreateAreaGroup(r.Context(), in)
		if err != nil {
			return err
		}
		httpx.WriteJSON(w, http.StatusCreated, g)
		return nil
	})))

	mux.Handle("GET /v1/admin/locations", read(h(func(w http.ResponseWriter, r *http.Request) error {
		list, err := s.ListLocations(r.Context())
		if err != nil {
			return err
		}
		httpx.WriteJSON(w, http.StatusOK, map[string]any{"items": list})
		return nil
	})))

	mux.Handle("POST /v1/admin/locations", write(h(func(w http.ResponseWriter, r *http.Request) error {
		var in Location
		if err := httpx.DecodeJSON(r, &in); err != nil {
			return err
		}
		l, err := s.CreateLocation(r.Context(), in)
		if err != nil {
			return err
		}
		httpx.WriteJSON(w, http.StatusCreated, l)
		return nil
	})))

	mux.Handle("GET /v1/admin/locations/{id}", read(h(func(w http.ResponseWriter, r *http.Request) error {
		l, err := s.GetLocation(r.Context(), r.PathValue("id"))
		if err != nil {
			return err
		}
		httpx.WriteJSON(w, http.StatusOK, l)
		return nil
	})))

	mux.Handle("PUT /v1/admin/locations/{id}", write(h(func(w http.ResponseWriter, r *http.Request) error {
		var in Location
		if err := httpx.DecodeJSON(r, &in); err != nil {
			return err
		}
		l, err := s.UpdateLocation(r.Context(), r.PathValue("id"), in)
		if err != nil {
			return err
		}
		httpx.WriteJSON(w, http.StatusOK, l)
		return nil
	})))
}
