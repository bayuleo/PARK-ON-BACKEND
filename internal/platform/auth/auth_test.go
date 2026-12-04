package auth

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestPasswordRoundTrip(t *testing.T) {
	h, err := HashPassword("rahasia-123")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(h, "pbkdf2-sha256$600000$") {
		t.Fatalf("format hash: %s", h)
	}
	if ok, err := VerifyPassword("rahasia-123", h); !ok || err != nil {
		t.Fatalf("password benar ditolak: %v", err)
	}
	if ok, _ := VerifyPassword("rahasia-124", h); ok {
		t.Fatal("password salah diterima")
	}
	if _, err := HashPassword("pendek"); err == nil {
		t.Fatal("password pendek seharusnya ditolak")
	}
	if _, err := VerifyPassword("x", "bcrypt$..."); err == nil {
		t.Fatal("format hash asing seharusnya error")
	}
}

func newIssuer(t *testing.T) *Issuer {
	t.Helper()
	iss, err := NewIssuer(NewSeed(), 15*time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	return iss
}

const tid = "0193a1b2-c3d4-7e5f-8a9b-0c1d2e3f4a5b"

func TestTokenRoundTripAndTamper(t *testing.T) {
	iss := newIssuer(t)
	tok, exp, err := iss.Issue(Claims{Subject: "u1", Tenant: tid, Roles: []string{RoleTenantAdmin}})
	if err != nil {
		t.Fatal(err)
	}
	if time.Until(exp) <= 14*time.Minute {
		t.Fatalf("exp terlalu cepat: %v", exp)
	}
	c, err := iss.Parse(tok)
	if err != nil || c.Subject != "u1" || !c.HasRole(RoleTenantAdmin) {
		t.Fatalf("parse: %+v %v", c, err)
	}

	// Ubah isi token: tanda tangan tidak cocok lagi.
	parts := strings.Split(tok, ".")
	parts[1] = parts[1][:len(parts[1])-2] + "AA"
	if _, err := iss.Parse(strings.Join(parts, ".")); err == nil {
		t.Fatal("token yang diubah diterima")
	}
	// Token dari kunci lain ditolak.
	other := newIssuer(t)
	if _, err := other.Parse(tok); err == nil {
		t.Fatal("token kunci lain diterima")
	}
}

func TestTokenExpired(t *testing.T) {
	iss := newIssuer(t)
	tok, _, _ := iss.Issue(Claims{Subject: "u1", Tenant: tid})
	iss.now = func() time.Time { return time.Now().Add(16 * time.Minute) }
	if _, err := iss.Parse(tok); err != ErrTokenExpired {
		t.Fatalf("seharusnya kedaluwarsa, dapat %v", err)
	}
}

func TestMiddleware(t *testing.T) {
	iss := newIssuer(t)
	ok := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(204) })
	admin := Authenticate(iss)(RequireRole(RoleTenantAdmin)(ok))
	field := Authenticate(iss)(RequireDevice(ok))

	adminTok, _, _ := iss.Issue(Claims{Subject: "u1", Tenant: tid, Roles: []string{RoleTenantAdmin}})
	jukirTok, _, _ := iss.Issue(Claims{Subject: "u2", Tenant: tid, Roles: []string{RoleJukir}, Device: "d1", Employee: "e1"})

	cases := []struct {
		name string
		h    http.Handler
		tok  string
		want int
	}{
		{"tanpa token", admin, "", 401},
		{"token rusak", admin, "abc.def.ghi", 401},
		{"admin ke admin", admin, adminTok, 204},
		{"jukir ke admin", admin, jukirTok, 403},
		{"jukir ke field", field, jukirTok, 204},
		{"admin ke field", field, adminTok, 403},
	}
	for _, tc := range cases {
		req := httptest.NewRequest("GET", "/", nil)
		if tc.tok != "" {
			req.Header.Set("Authorization", "Bearer "+tc.tok)
		}
		rec := httptest.NewRecorder()
		tc.h.ServeHTTP(rec, req)
		if rec.Code != tc.want {
			t.Errorf("%s: status %d, mau %d", tc.name, rec.Code, tc.want)
		}
	}
}

func TestEnrollmentCode(t *testing.T) {
	code, hash := NewEnrollmentCode()
	if len(code) != 12 || code[4] != '-' || code[9] != '-' {
		t.Fatalf("format kode: %q", code)
	}
	typed := strings.ToLower(strings.ReplaceAll(code, "-", " "))
	if string(HashOpaque(NormalizeEnrollmentCode(typed))) != string(hash) {
		t.Fatal("kode yang diketik dengan huruf kecil/spasi tidak cocok")
	}
}
