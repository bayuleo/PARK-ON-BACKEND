package db

import (
	"context"
	"errors"
	"os"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/bayuleo/park-on-backend/internal/platform/tenant"
)

func TestInTenantTxRequiresTenant(t *testing.T) {
	err := InTenantTx(context.Background(), nil, func(pgx.Tx) error { return nil })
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
	pool, err := Open(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()

	const id = "0193a1b2-c3d4-7e5f-8a9b-0c1d2e3f4a5b"
	tctx, err := tenant.With(ctx, id)
	if err != nil {
		t.Fatal(err)
	}

	var inside string
	err = InTenantTx(tctx, pool, func(tx pgx.Tx) error {
		return tx.QueryRow(tctx, "SELECT current_setting('app.tenant_id')").Scan(&inside)
	})
	if err != nil || inside != id {
		t.Fatalf("di dalam transaksi: %q, %v", inside, err)
	}

	// Setelah commit, koneksi yang sama dari pool tidak boleh membawa tenant lama.
	var after string
	if err := pool.QueryRow(ctx, "SELECT coalesce(current_setting('app.tenant_id', true), '')").Scan(&after); err != nil {
		t.Fatal(err)
	}
	if after != "" {
		t.Fatalf("tenant bocor ke luar transaksi: %q", after)
	}
}
