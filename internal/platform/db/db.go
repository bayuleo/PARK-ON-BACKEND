// Package db adalah implementasi dbx.Runner di atas pgx (PostgreSQL).
//
// Aturan: semua query data operasional lewat InTenantTx, yang menyetel app.tenant_id
// khusus untuk transaksi itu (set_config ..., true = SET LOCAL), sehingga Row-Level
// Security membatasi baris ke tenant tersebut. Aplikasi terhubung sebagai parkon_app.
// Hanya paket ini yang boleh mengimpor pgx.
package db

import (
	"context"
	"errors"
	"fmt"
	"sort"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/bayuleo/park-on-backend/internal/platform/dbx"
	"github.com/bayuleo/park-on-backend/internal/platform/tenant"
)

type DB struct {
	pool *pgxpool.Pool
}

var _ dbx.Runner = (*DB)(nil)

// Open membuat pool dan memastikan database terjangkau.
func Open(ctx context.Context, url string) (*DB, error) {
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
	return &DB{pool: pool}, nil
}

func (d *DB) Close() { d.pool.Close() }

func (d *DB) Ping(ctx context.Context) error { return d.pool.Ping(ctx) }

// InTenantTx menjalankan fn dalam satu transaksi dengan tenant dari context.
// Commit jika fn mengembalikan nil, rollback jika error atau panic.
func (d *DB) InTenantTx(ctx context.Context, fn func(dbx.Tx) error) error {
	tid, err := tenant.From(ctx)
	if err != nil {
		return err
	}
	return d.InTx(ctx, map[string]string{"app.tenant_id": tid}, fn)
}

// InTx menjalankan fn dalam transaksi dengan setelan lokal (SET LOCAL) yang diberikan.
func (d *DB) InTx(ctx context.Context, settings map[string]string, fn func(dbx.Tx) error) error {
	keys := make([]string, 0, len(settings))
	for k := range settings {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return pgx.BeginFunc(ctx, d.pool, func(tx pgx.Tx) error {
		for _, k := range keys {
			if _, err := tx.Exec(ctx, "SELECT set_config($1, $2, true)", k, settings[k]); err != nil {
				return fmt.Errorf("set %s: %w", k, err)
			}
		}
		return fn(txAdapter{tx})
	})
}

type txAdapter struct{ tx pgx.Tx }

func (a txAdapter) Exec(ctx context.Context, sql string, args ...any) (int64, error) {
	tag, err := a.tx.Exec(ctx, sql, args...)
	if err != nil {
		return 0, mapErr(err)
	}
	return tag.RowsAffected(), nil
}

func (a txAdapter) QueryRow(ctx context.Context, sql string, args ...any) dbx.Row {
	return rowAdapter{a.tx.QueryRow(ctx, sql, args...)}
}

func (a txAdapter) Query(ctx context.Context, sql string, args ...any) (dbx.Rows, error) {
	rows, err := a.tx.Query(ctx, sql, args...)
	if err != nil {
		return nil, mapErr(err)
	}
	return rowsAdapter{rows}, nil
}

type rowAdapter struct{ row pgx.Row }

func (r rowAdapter) Scan(dest ...any) error { return mapErr(r.row.Scan(dest...)) }

type rowsAdapter struct{ rows pgx.Rows }

func (r rowsAdapter) Next() bool             { return r.rows.Next() }
func (r rowsAdapter) Scan(dest ...any) error { return mapErr(r.rows.Scan(dest...)) }
func (r rowsAdapter) Err() error             { return mapErr(r.rows.Err()) }
func (r rowsAdapter) Close()                 { r.rows.Close() }

// mapErr menerjemahkan error pgx ke tipe dbx supaya modul tidak bergantung pada driver.
func mapErr(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return dbx.ErrNoRows
	}
	var pe *pgconn.PgError
	if errors.As(err, &pe) {
		return &dbx.PgError{Code: pe.Code, Constraint: pe.ConstraintName, Message: pe.Message}
	}
	return err
}
