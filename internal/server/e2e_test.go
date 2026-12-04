package server_test

// Test end-to-end S1 terhadap PostgreSQL asli (dijalankan di CI):
// bootstrap tenant -> login admin -> lokasi -> pegawai + akun -> perangkat + enrollment
// -> login jukir -> penempatan -> presensi (radius, idempotensi) -> isolasi tenant -> refresh/cabut.

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"math/big"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"github.com/bayuleo/park-on-backend/internal/iam"
	"github.com/bayuleo/park-on-backend/internal/org"
	"github.com/bayuleo/park-on-backend/internal/platform/auth"
	"github.com/bayuleo/park-on-backend/internal/platform/db"
	"github.com/bayuleo/park-on-backend/internal/platform/dbx"
	"github.com/bayuleo/park-on-backend/internal/server"
)

type client struct {
	t    *testing.T
	base string
}

func (c client) do(method, path, token string, body any) (int, map[string]any) {
	c.t.Helper()
	var rd io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			c.t.Fatal(err)
		}
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequest(method, c.base+path, rd)
	if err != nil {
		c.t.Fatal(err)
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		c.t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	out := map[string]any{}
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &out); err != nil {
			c.t.Fatalf("%s %s: body bukan JSON objek: %s", method, path, raw)
		}
	}
	return resp.StatusCode, out
}

// must memeriksa status dan mengembalikan body.
func (c client) must(want int, method, path, token string, body any) map[string]any {
	c.t.Helper()
	got, out := c.do(method, path, token, body)
	if got != want {
		c.t.Fatalf("%s %s: status %d, mau %d; body %v", method, path, got, want, out)
	}
	return out
}

func randAlnum(n int) string {
	const a = "ABCDEFGHJKLMNPQRSTUVWXYZ23456789"
	b := make([]byte, n)
	for i := range b {
		v, _ := rand.Int(rand.Reader, big.NewInt(int64(len(a))))
		b[i] = a[v.Int64()]
	}
	return string(b)
}

func randDigits(n int) string {
	b := make([]byte, n)
	for i := range b {
		v, _ := rand.Int(rand.Reader, big.NewInt(10))
		b[i] = byte('0' + v.Int64())
	}
	return string(b)
}

func randHex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

type seeded struct {
	tenantID, adminEmail string
}

const adminPassword = "admin-rahasia-123"

func seedTenant(t *testing.T, ctx context.Context, owner *db.DB, code string) seeded {
	t.Helper()
	s := seeded{adminEmail: "admin-" + randHex(4) + "@e2e.test"}
	err := owner.InTx(ctx, nil, func(tx dbx.Tx) error {
		var err error
		s.tenantID, err = org.CreateTenant(ctx, tx, org.TenantInput{
			Code: code, Slug: "e2e-" + randHex(4), Name: "Tenant E2E " + code,
		})
		if err != nil {
			return err
		}
		_, err = iam.CreateAccount(ctx, tx, iam.AccountInput{
			TenantID: s.tenantID, FullName: "Admin " + code, Email: s.adminEmail,
			Password: adminPassword, Role: auth.RoleTenantAdmin,
		})
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestS1EndToEnd(t *testing.T) {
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
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	ts := httptest.NewServer(server.New(log, app, iss, "e2e"))
	defer ts.Close()
	c := client{t: t, base: ts.URL}

	t1 := seedTenant(t, ctx, owner, "T"+randAlnum(4))
	t2 := seedTenant(t, ctx, owner, "U"+randAlnum(4))

	// --- login admin ---
	c.must(401, "POST", "/v1/auth/login", "", map[string]any{"identifier": t1.adminEmail, "password": "salah-password"})
	login := c.must(200, "POST", "/v1/auth/login", "", map[string]any{"identifier": t1.adminEmail, "password": adminPassword})
	admin := login["access_token"].(string)
	if login["tenant_id"] != t1.tenantID {
		t.Fatalf("tenant token %v, mau %s", login["tenant_id"], t1.tenantID)
	}
	me := c.must(200, "GET", "/v1/auth/me", admin, nil)
	if me["tid"] != t1.tenantID {
		t.Fatalf("/auth/me tenant %v", me["tid"])
	}

	// --- lockout: 5 kali salah lalu password benar tetap ditolak (423) ---
	for i := 0; i < 5; i++ {
		c.must(401, "POST", "/v1/auth/login", "", map[string]any{"identifier": t2.adminEmail, "password": "salah-password"})
	}
	c.must(423, "POST", "/v1/auth/login", "", map[string]any{"identifier": t2.adminEmail, "password": adminPassword})

	// --- master lokasi ---
	ag := c.must(201, "POST", "/v1/admin/area-groups", admin, map[string]any{"code": "kepanjen", "name": "Kepanjen"})
	if ag["code"] != "KEPANJEN" {
		t.Fatalf("kode grup area tidak dinormalkan: %v", ag["code"])
	}
	lat, lng := -8.1306, 112.5724
	loc := c.must(201, "POST", "/v1/admin/locations", admin, map[string]any{
		"area_group_id": ag["id"], "code": "LOC-ALUN", "name": "Alun-alun Kepanjen", "kind": "tju",
		"capacity_2w": 40, "capacity_4w": 10, "lat": lat, "lng": lng,
	})
	locID := loc["id"].(string)
	if loc["geofence_m"].(float64) != 100 {
		t.Fatalf("geofence default %v", loc["geofence_m"])
	}
	c.must(409, "POST", "/v1/admin/locations", admin, map[string]any{"code": "LOC-ALUN", "name": "Duplikat", "kind": "tju"})
	c.must(422, "POST", "/v1/admin/locations", admin, map[string]any{"code": "LOC-X", "name": "X", "kind": "pasar"})
	list := c.must(200, "GET", "/v1/admin/locations", admin, nil)
	if n := len(list["items"].([]any)); n != 1 {
		t.Fatalf("jumlah lokasi %d", n)
	}

	// Isolasi tenant: admin tenant 2 tidak melihat lokasi tenant 1.
	// (tenant 2 terkunci, jadi pakai admin baru di tenant 2)
	t3 := seedTenant(t, ctx, owner, "V"+randAlnum(4))
	admin3 := c.must(200, "POST", "/v1/auth/login", "", map[string]any{"identifier": t3.adminEmail, "password": adminPassword})["access_token"].(string)
	c.must(404, "GET", "/v1/admin/locations/"+locID, admin3, nil)
	if n := len(c.must(200, "GET", "/v1/admin/locations", admin3, nil)["items"].([]any)); n != 0 {
		t.Fatalf("tenant lain melihat %d lokasi", n)
	}

	// --- pegawai + akun jukir ---
	phone := "+62812" + randDigits(7)
	const jukirPassword = "jukir-rahasia-123"
	emp := c.must(201, "POST", "/v1/admin/employees", admin, map[string]any{
		"full_name": "Jukir Satu", "phone": phone, "position": "jukir", "initial_password": jukirPassword,
	})
	empID := emp["id"].(string)
	if emp["has_login"] != true {
		t.Fatal("akun login tidak dibuat")
	}
	c.must(409, "POST", "/v1/admin/employees", admin, map[string]any{
		"full_name": "Jukir Kembar", "phone": phone, "initial_password": jukirPassword,
	})
	// Akun jukir tidak bisa login ke web admin.
	c.must(403, "POST", "/v1/auth/login", "", map[string]any{"identifier": phone, "password": jukirPassword})

	// --- perangkat + enrollment ---
	dev := c.must(201, "POST", "/v1/admin/devices", admin, map[string]any{"label": "HP Jukir 01"})
	deviceID, code := dev["id"].(string), dev["enrollment_code"].(string)
	// Sebelum enrollment, login jukir ditolak.
	c.must(401, "POST", "/v1/field/login", "", map[string]any{"device_id": deviceID, "phone": phone, "password": jukirPassword})
	pub, _, _ := ed25519.GenerateKey(rand.Reader)
	enroll := c.must(200, "POST", "/v1/field/devices/enroll", "", map[string]any{
		"enrollment_code": code, "public_key": base64.StdEncoding.EncodeToString(pub),
	})
	if enroll["device_id"] != deviceID {
		t.Fatalf("enroll device %v", enroll["device_id"])
	}
	c.must(422, "POST", "/v1/field/devices/enroll", "", map[string]any{
		"enrollment_code": code, "public_key": base64.StdEncoding.EncodeToString(pub),
	})

	// --- login jukir ---
	fl := c.must(200, "POST", "/v1/field/login", "", map[string]any{"device_id": deviceID, "phone": phone, "password": jukirPassword})
	jukir := fl["access_token"].(string)
	if fl["employee_id"] != empID {
		t.Fatalf("employee pada token %v, mau %s", fl["employee_id"], empID)
	}
	c.must(403, "GET", "/v1/admin/locations", jukir, nil)
	c.must(403, "GET", "/v1/field/me", admin, nil)

	jakarta, _ := time.LoadLocation("Asia/Jakarta")
	now := time.Now()
	today := now.In(jakarta).Format(time.DateOnly)
	attend := func(txn, action string, la, ln float64) map[string]any {
		return c.must(200, "POST", "/v1/field/attendance", jukir, map[string]any{
			"client_txn_id": txn, "action": action, "location_id": locID,
			"lat": la, "lng": ln, "occurred_at": time.Now().UTC().Format(time.RFC3339),
		})
	}
	uuid7 := func() string {
		var id string
		if err := app.InTx(ctx, nil, func(tx dbx.Tx) error {
			return tx.QueryRow(ctx, "SELECT uuidv7()::text").Scan(&id)
		}); err != nil {
			t.Fatal(err)
		}
		return id
	}

	// Tanpa penempatan.
	if r := attend(uuid7(), "clock_in", lat, lng); r["outcome"] != "no_placement" {
		t.Fatalf("tanpa penempatan: %v", r)
	}
	c.must(201, "POST", "/v1/admin/placements", admin, map[string]any{
		"employee_id": empID, "location_id": locID, "shift_start": "06:00", "shift_end": "14:00", "valid_from": today,
	})
	profile := c.must(200, "GET", "/v1/field/me", jukir, nil)
	if n := len(profile["placements"].([]any)); n != 1 || profile["date"] != today {
		t.Fatalf("profil jukir: %v", profile)
	}

	// Di luar radius (Batu, puluhan km).
	if r := attend(uuid7(), "clock_in", -7.8705, 112.5283); r["outcome"] != "outside_radius" || r["within_radius"] != false {
		t.Fatalf("di luar radius: %v", r)
	}
	// Di dalam radius (~55 m), lalu kirim ulang dengan client_txn_id yang sama.
	txn := uuid7()
	r1 := attend(txn, "clock_in", lat+0.0005, lng)
	if r1["outcome"] != "accepted" || r1["replayed"] != false {
		t.Fatalf("clock_in: %v", r1)
	}
	r2 := attend(txn, "clock_in", lat+0.0005, lng)
	if r2["outcome"] != "accepted" || r2["replayed"] != true || r2["attendance_id"] != r1["attendance_id"] {
		t.Fatalf("kirim ulang tidak idempoten: %v", r2)
	}
	if r := attend(uuid7(), "clock_in", lat, lng); r["outcome"] != "already_clocked_in" {
		t.Fatalf("clock_in kedua: %v", r)
	}
	if open := c.must(200, "GET", "/v1/field/me", jukir, nil)["open_attendance"]; open == nil {
		t.Fatal("presensi terbuka tidak muncul di profil")
	}
	if r := attend(uuid7(), "clock_out", lat, lng); r["outcome"] != "accepted" {
		t.Fatalf("clock_out: %v", r)
	}
	if r := attend(uuid7(), "clock_out", lat, lng); r["outcome"] != "not_clocked_in" {
		t.Fatalf("clock_out kedua: %v", r)
	}
	rows := c.must(200, "GET", "/v1/admin/attendance?date="+today, admin, nil)["items"].([]any)
	if len(rows) != 1 || rows[0].(map[string]any)["clock_out_at"] == nil {
		t.Fatalf("rekap presensi: %v", rows)
	}
	if n := len(c.must(200, "GET", "/v1/admin/attendance?date="+today, admin3, nil)["items"].([]any)); n != 0 {
		t.Fatalf("tenant lain melihat %d presensi", n)
	}

	// --- refresh: rotasi, token lama tidak bisa dipakai ulang ---
	rt := fl["refresh_token"].(string)
	fl2 := c.must(200, "POST", "/v1/auth/refresh", "", map[string]any{"refresh_token": rt})
	if fl2["employee_id"] != empID || fl2["device_id"] != deviceID {
		t.Fatalf("refresh jukir: %v", fl2)
	}
	c.must(401, "POST", "/v1/auth/refresh", "", map[string]any{"refresh_token": rt})

	// --- cabut perangkat: refresh berikutnya ditolak ---
	c.must(204, "POST", "/v1/admin/devices/"+deviceID+"/revoke", admin, nil)
	c.must(401, "POST", "/v1/auth/refresh", "", map[string]any{"refresh_token": fl2["refresh_token"]})
	c.must(401, "POST", "/v1/field/login", "", map[string]any{"device_id": deviceID, "phone": phone, "password": jukirPassword})

	// --- logout admin ---
	c.must(204, "POST", "/v1/auth/logout", "", map[string]any{"refresh_token": login["refresh_token"]})
	c.must(401, "POST", "/v1/auth/refresh", "", map[string]any{"refresh_token": login["refresh_token"]})

	fmt.Println("e2e S1: semua langkah lolos")
}
