// Package server merakit semua modul menjadi satu http.Handler.
// Dipakai oleh `parkon api` dan oleh test end-to-end.
package server

import (
	"log/slog"
	"net/http"

	"github.com/bayuleo/park-on-backend/internal/iam"
	"github.com/bayuleo/park-on-backend/internal/org"
	"github.com/bayuleo/park-on-backend/internal/platform/auth"
	"github.com/bayuleo/park-on-backend/internal/platform/dbx"
	"github.com/bayuleo/park-on-backend/internal/platform/httpx"
	"github.com/bayuleo/park-on-backend/internal/tariff"
	"github.com/bayuleo/park-on-backend/internal/workforce"
)

func New(log *slog.Logger, db dbx.Runner, iss *auth.Issuer, version string) http.Handler {
	mux := http.NewServeMux()
	httpx.RegisterHealth(mux, db, version)

	authn := auth.Authenticate(iss)
	iam.Routes(mux, iam.NewService(db, iss), log, authn)
	org.Routes(mux, org.NewService(db), log, authn)
	workforce.Routes(mux, workforce.NewService(db), log, authn)
	tariff.Routes(mux, tariff.NewService(db), log, authn)

	return httpx.Chain(mux, httpx.WithRequestID, httpx.Recover(log), httpx.AccessLog(log))
}
