package db

import (
	"context"
	"errors"
	"os"
	"testing"

	"github.com/bayuleo/park-on-backend/internal/platform/dbx"
	"github.com/bayuleo/park-on-backend/internal/platform/tenant"
)

func TestInTenantTxRequiresTenant(t *testing.T) {
	d := &DB{}
	err := d.InTenantTx(context.Background(), func(dbx.Tx) error { return nil })
	if !errors.Is(err, tenant.ErrMissing) {
		t.Fatalf("seharusnya ErrMissing, dapat %v", err)
	}
}

// Test berikut butuh PostgreSQL asli. CI mengisi PARKON_TEST_DATABASE_URL.
func TestTenantSettingIsTransactionLocal(t *testing.T) {
	url := os.Getenv("PARKON_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("PARKON_TEST_DATABASE_URL kosong")
	}
	ctx := context.Background()
	d, err := Open(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()

	const id = "0193a1b2-c3d4-7e5f-8a9b-0c1d2e3f4a5b"
	tctx, err := tenant.With(ctx, id)
	if err != nil {
		t.Fatal(err)
	}

	var inside string
	err = d.InTenantTx(tctx, func(tx dbx.Tx) error {
		return tx.QueryRow(tctx, "SELECT current_setting('app.tenant_id')").Scan(&inside)
	})
	if err != nil || inside != id {
		t.Fatalf("di dalam transaksi: %q, %v", inside, err)
	}

	// Setelah commit, koneksi dari pool tidak boleh membawa tenant lama.
	var after string
	err = d.InTx(ctx, nil, func(tx dbx.Tx) error {
		return tx.QueryRow(ctx, "SELECT coalesce(current_setting('app.tenant_id', true), '')").Scan(&after)
	})
	if err != nil {
		t.Fatal(err)
	}
	if after != "" {
		t.Fatalf("tenant bocor ke luar transaksi: %q", after)
	}

	// ErrNoRows dan PgError diterjemahkan ke tipe dbx.
	err = d.InTx(ctx, nil, func(tx dbx.Tx) error {
		var x int
		return tx.QueryRow(ctx, "SELECT 1 WHERE false").Scan(&x)
	})
	if !errors.Is(err, dbx.ErrNoRows) {
		t.Fatalf("seharusnya dbx.ErrNoRows, dapat %v", err)
	}
	err = d.InTx(ctx, nil, func(tx dbx.Tx) error {
		_, err := tx.Exec(ctx, "SELECT 1/0")
		return err
	})
	var pe *dbx.PgError
	if !errors.As(err, &pe) || pe.Code != "22012" {
		t.Fatalf("seharusnya PgError 22012, dapat %v", err)
	}
}
