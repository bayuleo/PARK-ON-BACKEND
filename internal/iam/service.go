package iam

import (
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/bayuleo/park-on-backend/internal/platform/auth"
	"github.com/bayuleo/park-on-backend/internal/platform/dbx"
	"github.com/bayuleo/park-on-backend/internal/platform/httpx"
	"github.com/bayuleo/park-on-backend/internal/platform/ids"
	"github.com/bayuleo/park-on-backend/internal/platform/tenant"
)

const (
	maxFailedAttempts = 5                // Manual V2: terkunci setelah 5 kali salah
	lockDuration      = 15 * time.Minute // Manual V2: terbuka otomatis setelah 15 menit
	refreshTTL        = 30 * 24 * time.Hour
	enrollmentTTL     = 24 * time.Hour
)

type Service struct {
	db  dbx.Runner
	iss *auth.Issuer
	now func() time.Time
}

func NewService(db dbx.Runner, iss *auth.Issuer) *Service {
	return &Service{db: db, iss: iss, now: time.Now}
}

// TokenPair dikembalikan setelah login atau refresh.
type TokenPair struct {
	AccessToken      string    `json:"access_token"`
	AccessExpiresAt  time.Time `json:"access_expires_at"`
	RefreshToken     string    `json:"refresh_token"`
	RefreshExpiresAt time.Time `json:"refresh_expires_at"`
	TenantID         string    `json:"tenant_id"`
	Roles            []string  `json:"roles"`
	DeviceID         string    `json:"device_id,omitempty"`
	EmployeeID       string    `json:"employee_id,omitempty"`
}

var (
	errInvalidCredentials = httpx.Unauthorized("invalid_credentials", "email/nomor HP atau password salah")
	errAccountDisabled    = httpx.Forbidden("account_disabled", "akun dinonaktifkan")
)

type userRow struct {
	id           string
	passwordHash *string
	status       string
	lockedUntil  *time.Time
}

// ---------------------------------------------------------------------------
// Login web admin
// ---------------------------------------------------------------------------

type LoginInput struct {
	Identifier string `json:"identifier"` // email atau nomor HP (E.164)
	Password   string `json:"password"`
	TenantSlug string `json:"tenant_slug,omitempty"` // wajib jika akun memegang beberapa tenant
}

func (s *Service) Login(ctx context.Context, in LoginInput) (TokenPair, error) {
	u, err := s.authenticate(ctx, strings.TrimSpace(in.Identifier), in.Password)
	if err != nil {
		return TokenPair{}, err
	}

	type tenantRoles struct {
		id, slug, status string
		roles            []string
	}
	byTenant := map[string]*tenantRoles{}
	err = s.db.InTx(ctx, map[string]string{"app.user_id": u.id}, func(tx dbx.Tx) error {
		rows, err := tx.Query(ctx, `
			SELECT m.tenant_id::text, t.slug, t.status, m.role
			FROM iam.membership m JOIN org.tenant t ON t.id = m.tenant_id
			WHERE m.user_id = $1 AND m.role <> 'jukir'`, u.id)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var tid, slug, status, role string
			if err := rows.Scan(&tid, &slug, &status, &role); err != nil {
				return err
			}
			tr := byTenant[tid]
			if tr == nil {
				tr = &tenantRoles{id: tid, slug: slug, status: status}
				byTenant[tid] = tr
			}
			tr.roles = append(tr.roles, role)
		}
		return rows.Err()
	})
	if err != nil {
		return TokenPair{}, err
	}

	var chosen *tenantRoles
	switch {
	case len(byTenant) == 0:
		return TokenPair{}, httpx.Forbidden("no_admin_access", "akun ini tidak punya akses web admin")
	case in.TenantSlug != "":
		for _, tr := range byTenant {
			if tr.slug == in.TenantSlug {
				chosen = tr
			}
		}
		if chosen == nil {
			return TokenPair{}, httpx.Forbidden("tenant_forbidden", "akun ini tidak punya akses ke tenant %q", in.TenantSlug)
		}
	case len(byTenant) == 1:
		for _, tr := range byTenant {
			chosen = tr
		}
	default:
		slugs := make([]string, 0, len(byTenant))
		for _, tr := range byTenant {
			slugs = append(slugs, tr.slug)
		}
		sort.Strings(slugs)
		return TokenPair{}, httpx.Conflict("tenant_required", "pilih tenant_slug: %s", strings.Join(slugs, ", "))
	}
	if chosen.status == "suspended" {
		return TokenPair{}, httpx.Forbidden("tenant_suspended", "tenant ditangguhkan")
	}
	sort.Strings(chosen.roles)
	return s.issue(ctx, auth.Claims{Subject: u.id, Tenant: chosen.id, Roles: chosen.roles})
}

// authenticate memeriksa password + lockout. Pencarian pengguna berjalan tanpa tenant
// (tabel iam.app_user global), verifikasi password di luar transaksi karena lambat.
func (s *Service) authenticate(ctx context.Context, identifier, password string) (userRow, error) {
	if identifier == "" || password == "" {
		return userRow{}, httpx.BadRequest("missing_credentials", "identifier dan password wajib diisi")
	}
	var u userRow
	err := s.db.InTx(ctx, nil, func(tx dbx.Tx) error {
		return tx.QueryRow(ctx, `
			SELECT id::text, password_hash, status, locked_until
			FROM iam.app_user
			WHERE lower(email) = lower($1) OR phone = $1
			LIMIT 1`, identifier).Scan(&u.id, &u.passwordHash, &u.status, &u.lockedUntil)
	})
	if errors.Is(err, dbx.ErrNoRows) {
		auth.DummyVerify(password)
		return userRow{}, errInvalidCredentials
	}
	if err != nil {
		return userRow{}, err
	}
	now := s.now()
	if u.lockedUntil != nil && u.lockedUntil.After(now) {
		mins := int(u.lockedUntil.Sub(now).Minutes()) + 1
		return userRow{}, httpx.NewError(http.StatusLocked, "account_locked", "akun terkunci, coba lagi dalam %d menit", mins)
	}
	if u.passwordHash == nil {
		auth.DummyVerify(password)
		return userRow{}, errInvalidCredentials
	}
	ok, err := auth.VerifyPassword(password, *u.passwordHash)
	if err != nil {
		return userRow{}, err
	}
	if !ok {
		err := s.db.InTx(ctx, nil, func(tx dbx.Tx) error {
			_, err := tx.Exec(ctx, `
				UPDATE iam.app_user SET
				  failed_attempts = CASE WHEN failed_attempts + 1 >= $2 THEN 0 ELSE failed_attempts + 1 END,
				  locked_until    = CASE WHEN failed_attempts + 1 >= $2 THEN $3 ELSE locked_until END
				WHERE id = $1`, u.id, maxFailedAttempts, now.Add(lockDuration))
			return err
		})
		if err != nil {
			return userRow{}, err
		}
		return userRow{}, errInvalidCredentials
	}
	if u.status != "active" {
		return userRow{}, errAccountDisabled
	}
	err = s.db.InTx(ctx, nil, func(tx dbx.Tx) error {
		_, err := tx.Exec(ctx, `UPDATE iam.app_user SET failed_attempts = 0, locked_until = NULL WHERE id = $1`, u.id)
		return err
	})
	return u, err
}

// ---------------------------------------------------------------------------
// Login app jukir (perangkat terdaftar)
// ---------------------------------------------------------------------------

type FieldLoginInput struct {
	DeviceID string `json:"device_id"`
	Phone    string `json:"phone"`
	Password string `json:"password"`
}

var errDeviceNotActive = httpx.Unauthorized("device_not_active", "perangkat belum terdaftar atau sudah dicabut")

func (s *Service) FieldLogin(ctx context.Context, in FieldLoginInput) (TokenPair, error) {
	if !ids.IsUUID(in.DeviceID) {
		return TokenPair{}, httpx.BadRequest("invalid_device_id", "device_id tidak valid")
	}
	var tenantID *string
	err := s.db.InTx(ctx, nil, func(tx dbx.Tx) error {
		return tx.QueryRow(ctx, `SELECT iam.active_device_tenant($1)::text`, in.DeviceID).Scan(&tenantID)
	})
	if err != nil {
		return TokenPair{}, err
	}
	if tenantID == nil {
		return TokenPair{}, errDeviceNotActive
	}

	u, err := s.authenticate(ctx, strings.TrimSpace(in.Phone), in.Password)
	if err != nil {
		return TokenPair{}, err
	}

	tctx, err := tenant.With(ctx, *tenantID)
	if err != nil {
		return TokenPair{}, err
	}
	var employeeID string
	err = s.db.InTenantTx(tctx, func(tx dbx.Tx) error {
		var isJukir bool
		if err := tx.QueryRow(tctx, `
			SELECT EXISTS (SELECT 1 FROM iam.membership WHERE user_id = $1 AND role = 'jukir')`, u.id).Scan(&isJukir); err != nil {
			return err
		}
		if !isJukir {
			return httpx.Forbidden("not_field_staff", "akun ini bukan petugas lapangan di tenant perangkat ini")
		}
		err := tx.QueryRow(tctx, `
			SELECT id::text FROM workforce.employee WHERE user_id = $1 AND status = 'active'`, u.id).Scan(&employeeID)
		if errors.Is(err, dbx.ErrNoRows) {
			return httpx.Forbidden("employee_inactive", "data pegawai tidak aktif")
		}
		if err != nil {
			return err
		}
		_, err = tx.Exec(tctx, `UPDATE iam.device SET last_seen_at = now() WHERE id = $1`, in.DeviceID)
		return err
	})
	if err != nil {
		return TokenPair{}, err
	}
	return s.issue(tctx, auth.Claims{
		Subject: u.id, Tenant: *tenantID, Roles: []string{auth.RoleJukir},
		Device: in.DeviceID, Employee: employeeID,
	})
}

// ---------------------------------------------------------------------------
// Token: terbit, refresh (rotasi), logout
// ---------------------------------------------------------------------------

func (s *Service) issue(ctx context.Context, c auth.Claims) (TokenPair, error) {
	access, accessExp, err := s.iss.Issue(c)
	if err != nil {
		return TokenPair{}, err
	}
	refresh, hash := auth.NewOpaqueToken(32)
	refreshExp := s.now().Add(refreshTTL)
	var device any
	if c.Device != "" {
		device = c.Device
	}
	err = s.db.InTx(ctx, nil, func(tx dbx.Tx) error {
		_, err := tx.Exec(ctx, `
			INSERT INTO iam.refresh_token (user_id, device_id, tenant_id, token_hash, expires_at)
			VALUES ($1, $2, $3, $4, $5)`, c.Subject, device, c.Tenant, hash, refreshExp)
		return err
	})
	if err != nil {
		return TokenPair{}, err
	}
	return TokenPair{
		AccessToken: access, AccessExpiresAt: accessExp,
		RefreshToken: refresh, RefreshExpiresAt: refreshExp,
		TenantID: c.Tenant, Roles: c.Roles, DeviceID: c.Device, EmployeeID: c.Employee,
	}, nil
}

var errRefreshInvalid = httpx.Unauthorized("refresh_invalid", "refresh token tidak valid atau kedaluwarsa")

// Refresh menukar refresh token dengan pasangan token baru. Token lama langsung dicabut
// (rotasi). Peran dibaca ulang, jadi peran yang dicabut admin berlaku saat refresh.
func (s *Service) Refresh(ctx context.Context, refreshToken string) (TokenPair, error) {
	if refreshToken == "" {
		return TokenPair{}, errRefreshInvalid
	}
	var userID string
	var tenantID, deviceID *string
	err := s.db.InTx(ctx, nil, func(tx dbx.Tx) error {
		return tx.QueryRow(ctx, `
			UPDATE iam.refresh_token SET revoked_at = now()
			WHERE token_hash = $1 AND revoked_at IS NULL AND expires_at > now()
			RETURNING user_id::text, tenant_id::text, device_id::text`, auth.HashOpaque(refreshToken)).Scan(&userID, &tenantID, &deviceID)
	})
	if errors.Is(err, dbx.ErrNoRows) {
		return TokenPair{}, errRefreshInvalid
	}
	if err != nil {
		return TokenPair{}, err
	}
	if tenantID == nil {
		return TokenPair{}, errRefreshInvalid
	}
	tctx, err := tenant.With(ctx, *tenantID)
	if err != nil {
		return TokenPair{}, err
	}

	c := auth.Claims{Subject: userID, Tenant: *tenantID}
	err = s.db.InTenantTx(tctx, func(tx dbx.Tx) error {
		var status string
		if err := tx.QueryRow(tctx, `SELECT status FROM iam.app_user WHERE id = $1`, userID).Scan(&status); err != nil {
			return err
		}
		if status != "active" {
			return errAccountDisabled
		}
		if deviceID != nil {
			var devStatus string
			err := tx.QueryRow(tctx, `SELECT status FROM iam.device WHERE id = $1`, *deviceID).Scan(&devStatus)
			if errors.Is(err, dbx.ErrNoRows) {
				return errDeviceNotActive
			}
			if err != nil {
				return err
			}
			if devStatus != "active" {
				return errDeviceNotActive
			}
			err = tx.QueryRow(tctx, `
				SELECT e.id::text FROM workforce.employee e
				JOIN iam.membership m ON m.user_id = e.user_id AND m.role = 'jukir'
				WHERE e.user_id = $1 AND e.status = 'active'`, userID).Scan(&c.Employee)
			if errors.Is(err, dbx.ErrNoRows) {
				return httpx.Forbidden("employee_inactive", "data pegawai tidak aktif")
			}
			if err != nil {
				return err
			}
			c.Device, c.Roles = *deviceID, []string{auth.RoleJukir}
			return nil
		}
		rows, err := tx.Query(tctx, `SELECT role FROM iam.membership WHERE user_id = $1 AND role <> 'jukir' ORDER BY role`, userID)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var r string
			if err := rows.Scan(&r); err != nil {
				return err
			}
			c.Roles = append(c.Roles, r)
		}
		if err := rows.Err(); err != nil {
			return err
		}
		if len(c.Roles) == 0 {
			return httpx.Forbidden("no_admin_access", "akun ini tidak punya akses web admin lagi")
		}
		return nil
	})
	if err != nil {
		return TokenPair{}, err
	}
	return s.issue(tctx, c)
}

func (s *Service) Logout(ctx context.Context, refreshToken string) error {
	return s.db.InTx(ctx, nil, func(tx dbx.Tx) error {
		_, err := tx.Exec(ctx, `UPDATE iam.refresh_token SET revoked_at = now()
			WHERE token_hash = $1 AND revoked_at IS NULL`, auth.HashOpaque(refreshToken))
		return err
	})
}

// ---------------------------------------------------------------------------
// Perangkat jukir
// ---------------------------------------------------------------------------

type Device struct {
	ID                  string     `json:"id"`
	Label               string     `json:"label"`
	Status              string     `json:"status"`
	EnrollmentCode      string     `json:"enrollment_code,omitempty"` // hanya saat dibuat
	EnrollmentExpiresAt *time.Time `json:"enrollment_expires_at,omitempty"`
	EnrolledAt          *time.Time `json:"enrolled_at,omitempty"`
	LastSeenAt          *time.Time `json:"last_seen_at,omitempty"`
}

// CreateDevice mendaftarkan HP baru (status pending) dan mengembalikan kode enrollment
// sekali pakai yang berlaku 24 jam. Kode hanya ditampilkan sekali.
func (s *Service) CreateDevice(ctx context.Context, label string) (Device, error) {
	label = strings.TrimSpace(label)
	if label == "" || len(label) > 80 {
		return Device{}, httpx.Unprocessable("invalid_label", "label perangkat wajib, maksimal 80 karakter")
	}
	p, _ := auth.PrincipalFrom(ctx)
	code, hash := auth.NewEnrollmentCode()
	exp := s.now().Add(enrollmentTTL)
	d := Device{Label: label, Status: "pending", EnrollmentCode: code, EnrollmentExpiresAt: &exp}
	err := s.db.InTenantTx(ctx, func(tx dbx.Tx) error {
		return tx.QueryRow(ctx, `
			INSERT INTO iam.device (tenant_id, label, status, enrollment_code_hash, enrollment_expires_at, created_by)
			VALUES (app.current_tenant(), $1, 'pending', $2, $3, $4)
			RETURNING id::text`, label, hash, exp, p.Subject).Scan(&d.ID)
	})
	return d, err
}

func (s *Service) ListDevices(ctx context.Context) ([]Device, error) {
	out := []Device{}
	err := s.db.InTenantTx(ctx, func(tx dbx.Tx) error {
		rows, err := tx.Query(ctx, `
			SELECT id::text, label, status, enrollment_expires_at, enrolled_at, last_seen_at
			FROM iam.device ORDER BY registered_at DESC LIMIT 500`)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var d Device
			if err := rows.Scan(&d.ID, &d.Label, &d.Status, &d.EnrollmentExpiresAt, &d.EnrolledAt, &d.LastSeenAt); err != nil {
				return err
			}
			if d.Status != "pending" {
				d.EnrollmentExpiresAt = nil
			}
			out = append(out, d)
		}
		return rows.Err()
	})
	return out, err
}

// RevokeDevice mencabut perangkat dan semua refresh token-nya.
func (s *Service) RevokeDevice(ctx context.Context, id string) error {
	if !ids.IsUUID(id) {
		return httpx.NotFound("device_not_found", "perangkat tidak ditemukan")
	}
	return s.db.InTenantTx(ctx, func(tx dbx.Tx) error {
		n, err := tx.Exec(ctx, `
			UPDATE iam.device SET status = 'revoked', revoked_at = now(), enrollment_code_hash = NULL
			WHERE id = $1 AND status <> 'revoked'`, id)
		if err != nil {
			return err
		}
		if n == 0 {
			return httpx.NotFound("device_not_found", "perangkat tidak ditemukan atau sudah dicabut")
		}
		_, err = tx.Exec(ctx, `UPDATE iam.refresh_token SET revoked_at = now() WHERE device_id = $1 AND revoked_at IS NULL`, id)
		return err
	})
}

type EnrollInput struct {
	EnrollmentCode string `json:"enrollment_code"`
	PublicKey      string `json:"public_key"` // Ed25519, 32 byte, base64 standar
}

type EnrollResult struct {
	DeviceID string `json:"device_id"`
	TenantID string `json:"tenant_id"`
}

var errEnrollInvalid = httpx.Unprocessable("enrollment_invalid", "kode enrollment salah, sudah dipakai, atau kedaluwarsa")

// EnrollDevice dipanggil app jukir sekali saat pertama dipasang di HP.
func (s *Service) EnrollDevice(ctx context.Context, in EnrollInput) (EnrollResult, error) {
	pub, err := base64.StdEncoding.DecodeString(in.PublicKey)
	if err != nil || len(pub) != ed25519.PublicKeySize {
		return EnrollResult{}, httpx.Unprocessable("invalid_public_key", "public_key harus Ed25519 32 byte dalam base64")
	}
	hash := auth.HashOpaque(auth.NormalizeEnrollmentCode(in.EnrollmentCode))

	var r EnrollResult
	var status string
	var exp *time.Time
	err = s.db.InTx(ctx, nil, func(tx dbx.Tx) error {
		return tx.QueryRow(ctx, `SELECT device_id::text, tenant_id::text, status, expires_at FROM iam.device_by_enrollment($1)`, hash).
			Scan(&r.DeviceID, &r.TenantID, &status, &exp)
	})
	if errors.Is(err, dbx.ErrNoRows) {
		return EnrollResult{}, errEnrollInvalid
	}
	if err != nil {
		return EnrollResult{}, err
	}
	if status != "pending" || exp == nil || !exp.After(s.now()) {
		return EnrollResult{}, errEnrollInvalid
	}
	tctx, err := tenant.With(ctx, r.TenantID)
	if err != nil {
		return EnrollResult{}, err
	}
	err = s.db.InTenantTx(tctx, func(tx dbx.Tx) error {
		n, err := tx.Exec(tctx, `
			UPDATE iam.device SET status = 'active', public_key = $2, enrolled_at = now(),
			  enrollment_code_hash = NULL, enrollment_expires_at = NULL
			WHERE id = $1 AND status = 'pending'`, r.DeviceID, pub)
		if err != nil {
			return err
		}
		if n == 0 {
			return errEnrollInvalid
		}
		return nil
	})
	return r, err
}

// ---------------------------------------------------------------------------
// Akun (dipakai modul workforce dan perintah bootstrap)
// ---------------------------------------------------------------------------

type AccountInput struct {
	TenantID string
	FullName string
	Email    string // opsional
	Phone    string // opsional, E.164; wajib untuk petugas lapangan
	Password string
	Role     string
}

var validRoles = map[string]bool{
	auth.RoleTenantAdmin: true, auth.RoleOpsAdmin: true, auth.RoleSupervisor: true,
	auth.RoleFinance: true, auth.RoleJukir: true,
}

// CreateAccount membuat pengguna + keanggotaan di dalam transaksi pemanggil.
func CreateAccount(ctx context.Context, tx dbx.Tx, in AccountInput) (string, error) {
	in.FullName = strings.TrimSpace(in.FullName)
	in.Email = strings.TrimSpace(in.Email)
	in.Phone = strings.TrimSpace(in.Phone)
	if in.FullName == "" {
		return "", httpx.Unprocessable("invalid_name", "nama wajib diisi")
	}
	if in.Email == "" && in.Phone == "" {
		return "", httpx.Unprocessable("missing_login", "email atau nomor HP wajib diisi untuk akun login")
	}
	if in.Phone != "" && !ValidPhone(in.Phone) {
		return "", httpx.Unprocessable("invalid_phone", "nomor HP harus format E.164, mis. +6281234567890")
	}
	if !validRoles[in.Role] {
		return "", httpx.Unprocessable("invalid_role", "peran tidak dikenal: %q", in.Role)
	}
	hash, err := auth.HashPassword(in.Password)
	if err != nil {
		return "", httpx.Unprocessable("weak_password", "%v", err)
	}
	var email, phone any
	if in.Email != "" {
		email = in.Email
	}
	if in.Phone != "" {
		phone = in.Phone
	}
	var id string
	err = tx.QueryRow(ctx, `
		INSERT INTO iam.app_user (email, phone, full_name, password_hash)
		VALUES ($1, $2, $3, $4) RETURNING id::text`, email, phone, in.FullName, hash).Scan(&id)
	if dbx.IsCode(err, dbx.CodeUniqueViolation) {
		return "", httpx.Conflict("account_exists", "email atau nomor HP sudah dipakai akun lain")
	}
	if err != nil {
		return "", err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO iam.membership (user_id, tenant_id, role) VALUES ($1, $2, $3)`,
		id, in.TenantID, in.Role); err != nil {
		return "", fmt.Errorf("buat keanggotaan: %w", err)
	}
	return id, nil
}

// ValidPhone: format E.164 (+, kode negara, 8-15 digit).
func ValidPhone(p string) bool {
	if len(p) < 9 || len(p) > 16 || p[0] != '+' || p[1] == '0' {
		return false
	}
	for _, r := range p[1:] {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}
