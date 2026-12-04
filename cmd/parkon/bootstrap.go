package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"

	"github.com/bayuleo/park-on-backend/internal/iam"
	"github.com/bayuleo/park-on-backend/internal/org"
	"github.com/bayuleo/park-on-backend/internal/platform/auth"
	"github.com/bayuleo/park-on-backend/internal/platform/db"
	"github.com/bayuleo/park-on-backend/internal/platform/dbx"
)

// runBootstrap membuat tenant baru beserta admin pertamanya. Dijalankan dengan koneksi
// pemilik database (PARKON_MIGRATE_DATABASE_URL), karena role aplikasi tidak boleh
// membuat tenant. Password admin dibaca dari PARKON_BOOTSTRAP_ADMIN_PASSWORD supaya
// tidak tercatat di riwayat shell.
//
//	parkon bootstrap-tenant -code KMLG -slug kab-malang -name "Kabupaten Malang" \
//	  -admin-name "Bayu" -admin-email bayu@example.com
func runBootstrap(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("bootstrap-tenant", flag.ContinueOnError)
	code := fs.String("code", "", "kode tenant 3-5 huruf besar/angka, mis. KMLG")
	slug := fs.String("slug", "", "slug URL, mis. kab-malang")
	name := fs.String("name", "", "nama resmi tenant")
	tz := fs.String("timezone", "Asia/Jakarta", "zona waktu tenant")
	adminName := fs.String("admin-name", "", "nama admin pertama")
	adminEmail := fs.String("admin-email", "", "email login admin pertama")
	adminPhone := fs.String("admin-phone", "", "nomor HP admin (opsional, E.164)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	password := os.Getenv("PARKON_BOOTSTRAP_ADMIN_PASSWORD")
	if password == "" {
		return errors.New("PARKON_BOOTSTRAP_ADMIN_PASSWORD wajib diisi")
	}
	if *adminEmail == "" && *adminPhone == "" {
		return errors.New("isi -admin-email atau -admin-phone")
	}
	url := os.Getenv("PARKON_MIGRATE_DATABASE_URL")
	if url == "" {
		return errors.New("PARKON_MIGRATE_DATABASE_URL wajib diisi (koneksi pemilik database)")
	}

	d, err := db.Open(ctx, url)
	if err != nil {
		return err
	}
	defer d.Close()

	var tenantID, userID string
	err = d.InTx(ctx, nil, func(tx dbx.Tx) error {
		var err error
		tenantID, err = org.CreateTenant(ctx, tx, org.TenantInput{Code: *code, Slug: *slug, Name: *name, Timezone: *tz})
		if err != nil {
			return err
		}
		userID, err = iam.CreateAccount(ctx, tx, iam.AccountInput{
			TenantID: tenantID, FullName: *adminName, Email: *adminEmail, Phone: *adminPhone,
			Password: password, Role: auth.RoleTenantAdmin,
		})
		return err
	})
	if err != nil {
		return err
	}
	fmt.Printf("tenant %s (%s) dibuat: %s\nadmin %s dibuat: %s\n", *code, *slug, tenantID, *adminName, userID)
	return nil
}
