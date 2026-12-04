// Package db membuka pool PostgreSQL dan menjalankan transaksi per tenant.
//
// Aturan: semua query data operasional lewat InTenantTx. Fungsi ini menyetel
// app.tenant_id khusus untuk transaksi itu (set_config ..., true = SET LOCAL),
// sehingga Row-Level Security di database membatasi baris ke tenant tersebut.
// Koneksi aplikasi memakai role parkon_app yang tidak bisa melewati RLS.
package db

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/bayuleo/park-on-backend/internal/platform/tenant"
)

// Open membuat pool dan memastikan database terjangkau.
func Open(ctx context.Context, url string) (*pgxpool.Pool, error) {
	cfg, err := pgxpool.ParseConfig(url)
	if err != nil {
		return nil, fmt.Errorf("parse database url: %w", err)
	}
	cfg.ConnConfig.RuntimeParams["application_name"] = "parkon"
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, fmt.Errorf("buka pool: %w", err)
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, fmt.Errorf("ping database: %w", err)
	}
	return pool, nil
}

// InTenantTx menjalankan fn dalam satu transaksi dengan tenant dari context.
// Commit jika fn mengembalikan nil, rollback jika error atau panic.
func InTenantTx(ctx context.Context, pool *pgxpool.Pool, fn func(pgx.Tx) error) error {
	tid, err := tenant.From(ctx)
	if err != nil {
		return err
	}
	return pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, "SELECT set_config('app.tenant_id', $1, true)", tid); err != nil {
			return fmt.Errorf("set tenant: %w", err)
		}
		return fn(tx)
	})
}
