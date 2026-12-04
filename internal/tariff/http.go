package tariff

import (
	"log/slog"
	"net/http"

	"github.com/bayuleo/park-on-backend/internal/platform/auth"
	"github.com/bayuleo/park-on-backend/internal/platform/httpx"
)

// Routes memasang endpoint modul tarif.
//
//	GET  /v1/admin/tariffs                      versi terbaru setiap tarif (semua peran admin)
//	POST /v1/admin/tariffs                      tarif baru, versi 1 (tenant_admin)
//	GET  /v1/admin/tariffs/{code}/versions      riwayat versi
//	POST /v1/admin/tariffs/{code}/versions      versi baru (tenant_admin)
//	POST /v1/admin/tariffs/quote                simulasi biaya satu sesi
//	GET  /v1/admin/locations/{id}/tariffs       riwayat penugasan tarif di lokasi
//	POST /v1/admin/locations/{id}/tariffs       tetapkan tarif lokasi (tenant_admin)
//	GET  /v1/field/tariffs?location_id=         tarif berlaku di lokasi (app jukir)
func Routes(mux *http.ServeMux, s *Service, log *slog.Logger, authn func(http.Handler) http.Handler) {
	h := func(fn httpx.HandlerFunc) http.Handler { return httpx.Handle(log, fn) }
	read := func(next http.Handler) http.Handler {
		return authn(auth.RequireRole(auth.RoleTenantAdmin, auth.RoleOpsAdmin, auth.RoleSupervisor, auth.RoleFinance)(next))
	}
	write := func(next http.Handler) http.Handler {
		return authn(auth.RequireRole(auth.RoleTenantAdmin)(next))
	}
	field := func(next http.Handler) http.Handler { return authn(auth.RequireDevice(next)) }
	items := func(w http.ResponseWriter, v any) { httpx.WriteJSON(w, http.StatusOK, map[string]any{"items": v}) }

	mux.Handle("GET /v1/admin/tariffs", read(h(func(w http.ResponseWriter, r *http.Request) error {
		list, err := s.ListPlans(r.Context())
		if err != nil {
			return err
		}
		items(w, list)
		return nil
	})))

	mux.Handle("POST /v1/admin/tariffs", write(h(func(w http.ResponseWriter, r *http.Request) error {
		var in PlanInput
		if err := httpx.DecodeJSON(r, &in); err != nil {
			return err
		}
		p, err := s.CreatePlan(r.Context(), in)
		if err != nil {
			return err
		}
		httpx.WriteJSON(w, http.StatusCreated, p)
		return nil
	})))

	mux.Handle("GET /v1/admin/tariffs/{code}/versions", read(h(func(w http.ResponseWriter, r *http.Request) error {
		list, err := s.PlanVersions(r.Context(), r.PathValue("code"))
		if err != nil {
			return err
		}
		items(w, list)
		return nil
	})))

	mux.Handle("POST /v1/admin/tariffs/{code}/versions", write(h(func(w http.ResponseWriter, r *http.Request) error {
		var in PlanInput
		if err := httpx.DecodeJSON(r, &in); err != nil {
			return err
		}
		p, err := s.CreateVersion(r.Context(), r.PathValue("code"), in)
		if err != nil {
			return err
		}
		httpx.WriteJSON(w, http.StatusCreated, p)
		return nil
	})))

	mux.Handle("POST /v1/admin/tariffs/quote", read(h(func(w http.ResponseWriter, r *http.Request) error {
		var in QuoteInput
		if err := httpx.DecodeJSON(r, &in); err != nil {
			return err
		}
		res, err := s.QuoteSession(r.Context(), in)
		if err != nil {
			return err
		}
		httpx.WriteJSON(w, http.StatusOK, res)
		return nil
	})))

	mux.Handle("GET /v1/admin/locations/{id}/tariffs", read(h(func(w http.ResponseWriter, r *http.Request) error {
		list, err := s.Assignments(r.Context(), r.PathValue("id"))
		if err != nil {
			return err
		}
		items(w, list)
		return nil
	})))

	mux.Handle("POST /v1/admin/locations/{id}/tariffs", write(h(func(w http.ResponseWriter, r *http.Request) error {
		var in AssignInput
		if err := httpx.DecodeJSON(r, &in); err != nil {
			return err
		}
		a, err := s.Assign(r.Context(), r.PathValue("id"), in)
		if err != nil {
			return err
		}
		httpx.WriteJSON(w, http.StatusCreated, a)
		return nil
	})))

	mux.Handle("GET /v1/field/tariffs", field(h(func(w http.ResponseWriter, r *http.Request) error {
		list, err := s.EffectiveAt(r.Context(), r.URL.Query().Get("location_id"))
		if err != nil {
			return err
		}
		items(w, list)
		return nil
	})))
}
