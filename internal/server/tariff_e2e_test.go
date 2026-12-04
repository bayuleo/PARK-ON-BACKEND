package server_test

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"io"
	"log/slog"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"github.com/bayuleo/park-on-backend/internal/platform/auth"
	"github.com/bayuleo/park-on-backend/internal/platform/db"
	"github.com/bayuleo/park-on-backend/internal/server"
)

// Alur tarif: katalog berversi, penugasan per lokasi, simulasi biaya, endpoint app jukir.
// Angka tarif di sini contoh, bukan tarif resmi.
func TestTariffEndToEnd(t *testing.T) {
	appURL, ownerURL := os.Getenv("PARKON_TEST_DATABASE_URL"), os.Getenv("PARKON_TEST_OWNER_DATABASE_URL")
	if appURL == "" || ownerURL == "" {
		t.Skip("PARKON_TEST_DATABASE_URL / PARKON_TEST_OWNER_DATABASE_URL kosong")
	}
	ctx := context.Background()
	owner, err := db.Open(ctx, ownerURL)
	if err != nil {
		t.Fatal(err)
	}
	defer owner.Close()
	app, err := db.Open(ctx, appURL)
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	iss, err := auth.NewIssuer(auth.NewSeed(), 15*time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(server.New(slog.New(slog.NewTextHandler(io.Discard, nil)), app, iss, "e2e"))
	defer ts.Close()
	c := client{t: t, base: ts.URL}

	t1 := seedTenant(t, ctx, owner, "W"+randAlnum(4))
	t2 := seedTenant(t, ctx, owner, "X"+randAlnum(4))
	login := func(email string) string {
		return c.must(200, "POST", "/v1/auth/login", "", map[string]any{"identifier": email, "password": adminPassword})["access_token"].(string)
	}
	admin, admin2 := login(t1.adminEmail), login(t2.adminEmail)

	loc := c.must(201, "POST", "/v1/admin/locations", admin, map[string]any{
		"code": "LOC-PASAR", "name": "Pasar Kepanjen", "kind": "tju", "lat": -8.13, "lng": 112.57,
	})
	locID := loc["id"].(string)

	// --- katalog ---
	motor := c.must(201, "POST", "/v1/admin/tariffs", admin, map[string]any{
		"code": "motor-tju", "name": "Motor TJU", "vehicle_type": "motor", "scheme": "flat",
		"base_amount": 2000, "grace_minutes": 5,
	})
	if motor["code"] != "MOTOR-TJU" || motor["version"].(float64) != 1 || motor["charge_moment"] != "tap_in" {
		t.Fatalf("tarif motor: %v", motor)
	}
	c.must(409, "POST", "/v1/admin/tariffs", admin, map[string]any{
		"code": "MOTOR-TJU", "name": "Dobel", "vehicle_type": "motor", "scheme": "flat", "base_amount": 1000,
	})
	c.must(422, "POST", "/v1/admin/tariffs", admin, map[string]any{
		"code": "SALAH-1", "name": "Progresif tap in", "vehicle_type": "mobil", "scheme": "progressive",
		"charge_moment": "tap_in", "base_amount": 5000, "next_hour_amount": 2000,
	})
	c.must(422, "POST", "/v1/admin/tariffs", admin, map[string]any{
		"code": "SALAH-2", "name": "Flat dengan jam berikutnya", "vehicle_type": "motor", "scheme": "flat",
		"base_amount": 2000, "next_hour_amount": 1000,
	})
	c.must(422, "POST", "/v1/admin/tariffs", admin, map[string]any{
		"code": "SALAH-3", "name": "Mundur", "vehicle_type": "motor", "scheme": "flat", "base_amount": 2000,
		"valid_from": time.Now().Add(-24 * time.Hour),
	})
	mobil := c.must(201, "POST", "/v1/admin/tariffs", admin, map[string]any{
		"code": "MOBIL-PROG", "name": "Mobil progresif", "vehicle_type": "mobil", "scheme": "progressive",
		"base_amount": 5000, "next_hour_amount": 2000, "max_daily_amount": 25000, "grace_minutes": 5,
	})
	if mobil["charge_moment"] != "tap_out" {
		t.Fatalf("progresif harus tap_out: %v", mobil)
	}

	// --- penugasan ke lokasi ---
	assign := "/v1/admin/locations/" + locID + "/tariffs"
	c.must(201, "POST", assign, admin, map[string]any{"vehicle_type": "motor", "plan_code": "MOTOR-TJU"})
	c.must(201, "POST", assign, admin, map[string]any{"vehicle_type": "mobil", "plan_code": "MOBIL-PROG"})
	c.must(422, "POST", assign, admin, map[string]any{"vehicle_type": "mobil", "plan_code": "MOTOR-TJU"})
	c.must(422, "POST", assign, admin, map[string]any{"vehicle_type": "motor", "plan_code": "TIDAK-ADA"})
	c.must(404, "POST", assign, admin2, map[string]any{"vehicle_type": "motor", "plan_code": "MOTOR-TJU"})
	if n := len(c.must(200, "GET", assign, admin, nil)["items"].([]any)); n != 2 {
		t.Fatalf("jumlah penugasan %d", n)
	}

	// --- simulasi biaya ---
	quote := func(vt string, in time.Time, dur time.Duration) map[string]any {
		return c.must(200, "POST", "/v1/admin/tariffs/quote", admin, map[string]any{
			"location_id": locID, "vehicle_type": vt, "entered_at": in, "exited_at": in.Add(dur),
		})
	}
	amount := func(res map[string]any) float64 { return res["quote"].(map[string]any)["amount"].(float64) }
	version := func(res map[string]any) float64 { return res["plan"].(map[string]any)["version"].(float64) }

	soon := time.Now().Add(time.Minute)
	if a := amount(quote("motor", soon, 10*time.Hour)); a != 2000 {
		t.Fatalf("motor flat 10 jam: %v", a)
	}
	if a := amount(quote("motor", soon, 3*time.Minute)); a != 0 {
		t.Fatalf("motor putar balik: %v", a)
	}
	if a := amount(quote("mobil", soon, 3*time.Hour)); a != 9000 {
		t.Fatalf("mobil 3 jam: %v", a)
	}
	c.must(422, "POST", "/v1/admin/tariffs/quote", admin, map[string]any{
		"location_id": locID, "vehicle_type": "truk_bus", "entered_at": soon, "exited_at": soon.Add(time.Hour),
	})

	// --- versi baru: berlaku 1 jam lagi, versi lama berhenti tepat saat itu ---
	v2From := time.Now().Add(time.Hour).Truncate(time.Second)
	c.must(422, "POST", "/v1/admin/tariffs/MOBIL-PROG/versions", admin, map[string]any{
		"name": "Ganti jenis", "vehicle_type": "motor", "scheme": "flat", "base_amount": 1000, "valid_from": v2From,
	})
	v2 := c.must(201, "POST", "/v1/admin/tariffs/MOBIL-PROG/versions", admin, map[string]any{
		"name": "Mobil progresif 2027", "vehicle_type": "mobil", "scheme": "progressive",
		"base_amount": 6000, "next_hour_amount": 3000, "max_daily_amount": 30000, "grace_minutes": 5,
		"valid_from": v2From,
	})
	if v2["version"].(float64) != 2 {
		t.Fatalf("versi baru: %v", v2)
	}
	if r := quote("mobil", soon, 3*time.Hour); amount(r) != 9000 || version(r) != 1 {
		t.Fatalf("masuk sebelum versi 2 harus pakai versi 1: %v", r)
	}
	if r := quote("mobil", v2From.Add(time.Hour), 3*time.Hour); amount(r) != 12000 || version(r) != 2 {
		t.Fatalf("masuk setelah versi 2: %v", r)
	}
	versions := c.must(200, "GET", "/v1/admin/tariffs/MOBIL-PROG/versions", admin, nil)["items"].([]any)
	if len(versions) != 2 {
		t.Fatalf("jumlah versi %d", len(versions))
	}
	old := versions[1].(map[string]any)
	oldTo, _ := time.Parse(time.RFC3339Nano, old["valid_to"].(string))
	if !oldTo.Equal(v2From) {
		t.Fatalf("valid_to versi 1 %v, mau %v", oldTo, v2From)
	}
	if n := len(c.must(200, "GET", "/v1/admin/tariffs", admin, nil)["items"].([]any)); n != 2 {
		t.Fatalf("daftar tarif %d, mau 2 kode", n)
	}

	// --- isolasi tenant ---
	if n := len(c.must(200, "GET", "/v1/admin/tariffs", admin2, nil)["items"].([]any)); n != 0 {
		t.Fatalf("tenant lain melihat %d tarif", n)
	}

	// --- app jukir mengunduh tarif lokasi ---
	phone := "+62813" + randDigits(7)
	c.must(201, "POST", "/v1/admin/employees", admin, map[string]any{
		"full_name": "Jukir Tarif", "phone": phone, "initial_password": "jukir-rahasia-123",
	})
	dev := c.must(201, "POST", "/v1/admin/devices", admin, map[string]any{"label": "HP Tarif"})
	pub, _, _ := ed25519.GenerateKey(rand.Reader)
	c.must(200, "POST", "/v1/field/devices/enroll", "", map[string]any{
		"enrollment_code": dev["enrollment_code"], "public_key": base64.StdEncoding.EncodeToString(pub),
	})
	jukir := c.must(200, "POST", "/v1/field/login", "", map[string]any{
		"device_id": dev["id"], "phone": phone, "password": "jukir-rahasia-123",
	})["access_token"].(string)
	field := c.must(200, "GET", "/v1/field/tariffs?location_id="+locID, jukir, nil)["items"].([]any)
	if len(field) != 2 {
		t.Fatalf("tarif untuk app jukir: %v", field)
	}
	c.must(403, "GET", "/v1/field/tariffs?location_id="+locID, admin, nil)
}
