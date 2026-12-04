package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"

	_ "github.com/jackc/pgx/v5/stdlib" // driver database/sql "pgx"
	"github.com/pressly/goose/v3"

	schema "github.com/bayuleo/park-on-backend/db"
)

// runMigrate menjalankan migrasi goose dari file yang tertanam di binary.
// Memakai PARKON_MIGRATE_DATABASE_URL (role pemilik), bukan role aplikasi.
//
//	parkon migrate up | down | status
func runMigrate(ctx context.Context, args []string) error {
	if len(args) != 1 {
		return errors.New("pemakaian: parkon migrate <up|down|status>")
	}
	url := os.Getenv("PARKON_MIGRATE_DATABASE_URL")
	if url == "" {
		return errors.New("PARKON_MIGRATE_DATABASE_URL wajib diisi")
	}

	db, err := sql.Open("pgx", url)
	if err != nil {
		return fmt.Errorf("buka database: %w", err)
	}
	defer db.Close()
	if err := db.PingContext(ctx); err != nil {
		return fmt.Errorf("ping database: %w", err)
	}

	goose.SetBaseFS(schema.Migrations)
	if err := goose.SetDialect("postgres"); err != nil {
		return err
	}

	switch args[0] {
	case "up":
		return goose.UpContext(ctx, db, "migrations")
	case "down":
		return goose.DownContext(ctx, db, "migrations")
	case "status":
		return goose.StatusContext(ctx, db, "migrations")
	default:
		return fmt.Errorf("perintah migrate tidak dikenal: %q", args[0])
	}
}
