package workforce

import (
	"log/slog"
	"net/http"

	"github.com/bayuleo/park-on-backend/internal/platform/auth"
	"github.com/bayuleo/park-on-backend/internal/platform/httpx"
)

// Routes memasang endpoint modul workforce.
//
//	GET  /v1/admin/employees             admin, ops, supervisor
//	POST /v1/admin/employees             admin, ops
//	GET  /v1/admin/placements            admin, ops, supervisor (?employee_id=)
//	POST /v1/admin/placements            admin, ops
//	GET  /v1/admin/attendance?date=      admin, ops, supervisor, finance
//	GET  /v1/field/me                    app jukir: profil + penempatan hari ini
//	POST /v1/field/attendance            app jukir: clock_in / clock_out
func Routes(mux *http.ServeMux, s *Service, log *slog.Logger, authn func(http.Handler) http.Handler) {
	h := func(fn httpx.HandlerFunc) http.Handler { return httpx.Handle(log, fn) }
	with := func(roles ...string) func(http.Handler) http.Handler {
		return func(next http.Handler) http.Handler { return authn(auth.RequireRole(roles...)(next)) }
	}
	read := with(auth.RoleTenantAdmin, auth.RoleOpsAdmin, auth.RoleSupervisor)
	write := with(auth.RoleTenantAdmin, auth.RoleOpsAdmin)
	report := with(auth.RoleTenantAdmin, auth.RoleOpsAdmin, auth.RoleSupervisor, auth.RoleFinance)
	field := func(next http.Handler) http.Handler { return authn(auth.RequireDevice(next)) }

	mux.Handle("GET /v1/admin/employees", read(h(func(w http.ResponseWriter, r *http.Request) error {
		list, err := s.ListEmployees(r.Context())
		if err != nil {
			return err
		}
		httpx.WriteJSON(w, http.StatusOK, map[string]any{"items": list})
		return nil
	})))

	mux.Handle("POST /v1/admin/employees", write(h(func(w http.ResponseWriter, r *http.Request) error {
		var in EmployeeInput
		if err := httpx.DecodeJSON(r, &in); err != nil {
			return err
		}
		e, err := s.CreateEmployee(r.Context(), in)
		if err != nil {
			return err
		}
		httpx.WriteJSON(w, http.StatusCreated, e)
		return nil
	})))

	mux.Handle("GET /v1/admin/placements", read(h(func(w http.ResponseWriter, r *http.Request) error {
		list, err := s.ListPlacements(r.Context(), r.URL.Query().Get("employee_id"))
		if err != nil {
			return err
		}
		httpx.WriteJSON(w, http.StatusOK, map[string]any{"items": list})
		return nil
	})))

	mux.Handle("POST /v1/admin/placements", write(h(func(w http.ResponseWriter, r *http.Request) error {
		var in Placement
		if err := httpx.DecodeJSON(r, &in); err != nil {
			return err
		}
		p, err := s.CreatePlacement(r.Context(), in)
		if err != nil {
			return err
		}
		httpx.WriteJSON(w, http.StatusCreated, p)
		return nil
	})))

	mux.Handle("GET /v1/admin/attendance", report(h(func(w http.ResponseWriter, r *http.Request) error {
		list, err := s.ListAttendance(r.Context(), r.URL.Query().Get("date"))
		if err != nil {
			return err
		}
		httpx.WriteJSON(w, http.StatusOK, map[string]any{"items": list})
		return nil
	})))

	mux.Handle("GET /v1/field/me", field(h(func(w http.ResponseWriter, r *http.Request) error {
		p, err := s.FieldMe(r.Context())
		if err != nil {
			return err
		}
		httpx.WriteJSON(w, http.StatusOK, p)
		return nil
	})))

	mux.Handle("POST /v1/field/attendance", field(h(func(w http.ResponseWriter, r *http.Request) error {
		var in AttendanceInput
		if err := httpx.DecodeJSON(r, &in); err != nil {
			return err
		}
		res, err := s.RecordAttendance(r.Context(), in)
		if err != nil {
			return err
		}
		httpx.WriteJSON(w, http.StatusOK, res)
		return nil
	})))
}
