// Command parkon adalah satu binary backend Park-On dengan beberapa mode:
//
//	parkon api               melayani app jukir, web admin, dan aplikasi pengguna
//	parkon worker            menjalankan job latar (outbox, rekonsiliasi, partisi, ekspor)
//	parkon migrate           menjalankan migrasi database (up | down | status)
//	parkon bootstrap-tenant  membuat tenant + admin pertama
//	parkon version           mencetak versi
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"
	_ "time/tzdata" // image distroless tidak punya data zona waktu

	"github.com/bayuleo/park-on-backend/internal/platform/auth"
	"github.com/bayuleo/park-on-backend/internal/platform/config"
	"github.com/bayuleo/park-on-backend/internal/platform/db"
	"github.com/bayuleo/park-on-backend/internal/platform/logx"
	"github.com/bayuleo/park-on-backend/internal/server"
)

// version diisi saat build: -ldflags "-X main.version=..."
var version = "dev"

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, "pemakaian: parkon <api|worker|migrate|bootstrap-tenant|version>")
		os.Exit(2)
	}
	cmd := os.Args[1]
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	// Perintah yang tidak butuh konfigurasi API.
	switch cmd {
	case "version":
		fmt.Println(version)
		return
	case "migrate":
		exitOnErr("migrate", runMigrate(ctx, os.Args[2:]))
		return
	case "bootstrap-tenant":
		exitOnErr("bootstrap-tenant", runBootstrap(ctx, os.Args[2:]))
		return
	}

	cfg, err := config.Load(nil)
	if err != nil {
		fmt.Fprintln(os.Stderr, "konfigurasi:", err)
		os.Exit(1)
	}
	log := logx.New(os.Stdout, cfg.LogLevel, "parkon-"+cmd).With("env", cfg.Env, "version", version)

	switch cmd {
	case "api":
		err = runAPI(ctx, cfg, log)
	case "worker":
		err = runWorker(ctx, cfg, log)
	default:
		err = fmt.Errorf("mode tidak dikenal: %q", cmd)
	}
	if err != nil {
		log.Error("berhenti dengan error", "err", err)
		os.Exit(1)
	}
}

func exitOnErr(what string, err error) {
	if err != nil {
		fmt.Fprintf(os.Stderr, "%s: %v\n", what, err)
		os.Exit(1)
	}
}

func runAPI(ctx context.Context, cfg config.Config, log *slog.Logger) error {
	if cfg.JWTSeed == "" {
		return errors.New("PARKON_JWT_SEED wajib diisi untuk api (dibuat otomatis oleh scripts/dev-server-up.sh)")
	}
	iss, err := auth.NewIssuer(cfg.JWTSeed, cfg.AccessTokenTTL)
	if err != nil {
		return err
	}
	d, err := db.Open(ctx, cfg.DatabaseURL)
	if err != nil {
		return err
	}
	defer d.Close()

	srv := &http.Server{
		Addr:              cfg.HTTPAddr,
		Handler:           server.New(log, d, iss, version),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       60 * time.Second,
	}

	errCh := make(chan error, 1)
	go func() {
		log.Info("api mendengarkan", "addr", cfg.HTTPAddr)
		errCh <- srv.ListenAndServe()
	}()

	select {
	case err := <-errCh:
		if !errors.Is(err, http.ErrServerClosed) {
			return err
		}
		return nil
	case <-ctx.Done():
	}

	log.Info("api berhenti, menunggu request selesai")
	shutdownCtx, cancel := context.WithTimeout(context.Background(), cfg.ShutdownTimeout)
	defer cancel()
	return srv.Shutdown(shutdownCtx)
}

// runWorker masih kerangka: memeriksa database secara berkala.
// Di S2, worker diganti River (antrian job di PostgreSQL) untuk outbox,
// rekonsiliasi harian, pembuatan partisi bulanan, auto-checkout, dan ekspor.
func runWorker(ctx context.Context, cfg config.Config, log *slog.Logger) error {
	d, err := db.Open(ctx, cfg.DatabaseURL)
	if err != nil {
		return err
	}
	defer d.Close()

	log.Info("worker berjalan")
	t := time.NewTicker(time.Minute)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			log.Info("worker berhenti")
			return nil
		case <-t.C:
			if err := d.Ping(ctx); err != nil {
				log.Warn("database tidak terjangkau", "err", err)
			}
		}
	}
}
