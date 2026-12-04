// Package dbx berisi interface database yang dipakai modul bisnis.
//
// Modul hanya bergantung pada paket ini, bukan pada driver (pgx). Implementasinya ada di
// internal/platform/db. Dengan begitu kode modul tidak terikat ke satu driver dan bisa
// dikompilasi serta diuji dengan implementasi palsu.
package dbx

import (
	"context"
	"errors"
)

// Tx adalah satu transaksi yang sedang berjalan.
type Tx interface {
	// Exec menjalankan perintah dan mengembalikan jumlah baris yang terpengaruh.
	Exec(ctx context.Context, sql string, args ...any) (int64, error)
	QueryRow(ctx context.Context, sql string, args ...any) Row
	Query(ctx context.Context, sql string, args ...any) (Rows, error)
}

type Row interface {
	Scan(dest ...any) error
}

type Rows interface {
	Next() bool
	Scan(dest ...any) error
	Err() error
	Close()
}

// Runner membuka transaksi.
type Runner interface {
	// InTenantTx: transaksi dengan app.tenant_id dari context (Row-Level Security).
	InTenantTx(ctx context.Context, fn func(Tx) error) error
	// InTx: transaksi dengan setelan lokal tertentu (mis. app.user_id saat login).
	// Untuk koneksi pemilik (bootstrap), settings boleh nil.
	InTx(ctx context.Context, settings map[string]string, fn func(Tx) error) error
	Ping(ctx context.Context) error
}

// ErrNoRows dikembalikan Row.Scan jika query tidak menghasilkan baris.
var ErrNoRows = errors.New("dbx: tidak ada baris")

// PgError membawa kode error PostgreSQL tanpa mengekspos tipe driver.
type PgError struct {
	Code       string // SQLSTATE, mis. 23505
	Constraint string
	Message    string
}

func (e *PgError) Error() string { return "postgres " + e.Code + ": " + e.Message }

// Kode SQLSTATE yang sering dipakai.
const (
	CodeUniqueViolation     = "23505"
	CodeForeignKeyViolation = "23503"
	CodeCheckViolation      = "23514"
	CodeExclusionViolation  = "23P01"
	CodeInsufficientPriv    = "42501"
)

// IsCode memeriksa apakah err (atau penyebabnya) adalah PgError dengan kode tertentu.
func IsCode(err error, code string) bool {
	var pe *PgError
	return errors.As(err, &pe) && pe.Code == code
}

// ConstraintOf mengembalikan nama constraint yang dilanggar, atau "".
func ConstraintOf(err error) string {
	var pe *PgError
	if errors.As(err, &pe) {
		return pe.Constraint
	}
	return ""
}
