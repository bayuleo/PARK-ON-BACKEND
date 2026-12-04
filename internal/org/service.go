package org

import (
	"context"
	"encoding/json"
	"errors"
	"regexp"
	"strings"
	"time"

	"github.com/bayuleo/park-on-backend/internal/platform/dbx"
	"github.com/bayuleo/park-on-backend/internal/platform/geo"
	"github.com/bayuleo/park-on-backend/internal/platform/httpx"
	"github.com/bayuleo/park-on-backend/internal/platform/ids"
)

type Service struct{ db dbx.Runner }

func NewService(db dbx.Runner) *Service { return &Service{db: db} }

// ---------------------------------------------------------------------------
// Tenant (dibuat lewat perintah bootstrap, bukan API, sampai ada portal Super Admin)
// ---------------------------------------------------------------------------

type TenantInput struct {
	Code     string
	Slug     string
	Name     string
	Timezone string
}

var (
	tenantCodeRe = regexp.MustCompile(`^[A-Z0-9]{3,5}$`)
	slugRe       = regexp.MustCompile(`^[a-z0-9-]{3,40}$`)
)

// CreateTenant membuat tenant berstatus active di dalam transaksi pemanggil
// (koneksi pemilik database, karena org.tenant tidak diisi oleh role aplikasi).
func CreateTenant(ctx context.Context, tx dbx.Tx, in TenantInput) (string, error) {
	if !tenantCodeRe.MatchString(in.Code) {
		return "", errors.New("kode tenant harus 3-5 huruf besar/angka, mis. KMLG")
	}
	if !slugRe.MatchString(in.Slug) {
		return "", errors.New("slug harus 3-40 huruf kecil/angka/tanda hubung, mis. kab-malang")
	}
	if strings.TrimSpace(in.Name) == "" {
		return "", errors.New("nama tenant wajib diisi")
	}
	if in.Timezone == "" {
		in.Timezone = "Asia/Jakarta"
	}
	if _, err := time.LoadLocation(in.Timezone); err != nil {
		return "", errors.New("zona waktu tidak dikenal: " + in.Timezone)
	}
	var id string
	err := tx.QueryRow(ctx, `
		INSERT INTO org.tenant (code, slug, name, timezone, status)
		VALUES ($1, $2, $3, $4, 'active') RETURNING id::text`,
		in.Code, in.Slug, strings.TrimSpace(in.Name), in.Timezone).Scan(&id)
	if dbx.IsCode(err, dbx.CodeUniqueViolation) {
		return "", errors.New("kode atau slug tenant sudah dipakai")
	}
	return id, err
}

// TenantPolicy adalah pengaturan tenant yang dipakai modul lain.
type TenantPolicy struct {
	Location                     *time.Location
	AttendanceAllowOutsideRadius bool
}

// Policy membaca pengaturan tenant aktif (dipanggil di dalam transaksi tenant).
func Policy(ctx context.Context, tx dbx.Tx) (TenantPolicy, error) {
	var tz string
	var settings []byte
	err := tx.QueryRow(ctx, `SELECT timezone, settings FROM org.tenant WHERE id = app.current_tenant()`).Scan(&tz, &settings)
	if err != nil {
		return TenantPolicy{}, err
	}
	loc, err := time.LoadLocation(tz)
	if err != nil {
		return TenantPolicy{}, err
	}
	var s struct {
		AttendanceAllowOutsideRadius bool `json:"attendance_allow_outside_radius"`
	}
	if len(settings) > 0 {
		if err := json.Unmarshal(settings, &s); err != nil {
			return TenantPolicy{}, err
		}
	}
	return TenantPolicy{Location: loc, AttendanceAllowOutsideRadius: s.AttendanceAllowOutsideRadius}, nil
}

// ---------------------------------------------------------------------------
// Grup area
// ---------------------------------------------------------------------------

type AreaGroup struct {
	ID   string `json:"id"`
	Code string `json:"code"`
	Name string `json:"name"`
}

var codeRe = regexp.MustCompile(`^[A-Z0-9][A-Z0-9_-]{1,39}$`)

func (s *Service) CreateAreaGroup(ctx context.Context, in AreaGroup) (AreaGroup, error) {
	in.Code = strings.ToUpper(strings.TrimSpace(in.Code))
	in.Name = strings.TrimSpace(in.Name)
	if !codeRe.MatchString(in.Code) {
		return AreaGroup{}, httpx.Unprocessable("invalid_code", "kode 2-40 karakter: huruf besar, angka, _ atau -")
	}
	if in.Name == "" {
		return AreaGroup{}, httpx.Unprocessable("invalid_name", "nama wajib diisi")
	}
	err := s.db.InTenantTx(ctx, func(tx dbx.Tx) error {
		return tx.QueryRow(ctx, `
			INSERT INTO org.area_group (tenant_id, code, name) VALUES (app.current_tenant(), $1, $2)
			RETURNING id::text`, in.Code, in.Name).Scan(&in.ID)
	})
	if dbx.IsCode(err, dbx.CodeUniqueViolation) {
		return AreaGroup{}, httpx.Conflict("code_taken", "kode grup area %q sudah dipakai", in.Code)
	}
	return in, err
}

func (s *Service) ListAreaGroups(ctx context.Context) ([]AreaGroup, error) {
	out := []AreaGroup{}
	err := s.db.InTenantTx(ctx, func(tx dbx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT id::text, code, name FROM org.area_group ORDER BY code`)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var g AreaGroup
			if err := rows.Scan(&g.ID, &g.Code, &g.Name); err != nil {
				return err
			}
			out = append(out, g)
		}
		return rows.Err()
	})
	return out, err
}

// ---------------------------------------------------------------------------
// Lokasi / titik parkir
// ---------------------------------------------------------------------------

type Location struct {
	ID          string   `json:"id"`
	AreaGroupID *string  `json:"area_group_id"`
	Code        string   `json:"code"`
	Name        string   `json:"name"`
	Kind        string   `json:"kind"` // tju | kantong | gedung
	Capacity2W  int      `json:"capacity_2w"`
	Capacity4W  int      `json:"capacity_4w"`
	Status      string   `json:"status"` // active | inactive | maintenance
	Lat         *float64 `json:"lat"`
	Lng         *float64 `json:"lng"`
	GeofenceM   int      `json:"geofence_m"`
}

var (
	validKinds    = map[string]bool{"tju": true, "kantong": true, "gedung": true}
	validStatuses = map[string]bool{"active": true, "inactive": true, "maintenance": true}
)

func (l *Location) normalize() error {
	l.Code = strings.ToUpper(strings.TrimSpace(l.Code))
	l.Name = strings.TrimSpace(l.Name)
	if l.Status == "" {
		l.Status = "active"
	}
	if l.GeofenceM == 0 {
		l.GeofenceM = 100 // Manual V2: radius absensi default 100 m
	}
	switch {
	case !codeRe.MatchString(l.Code):
		return httpx.Unprocessable("invalid_code", "kode 2-40 karakter: huruf besar, angka, _ atau -, mis. LOC-ALUNALUN")
	case l.Name == "":
		return httpx.Unprocessable("invalid_name", "nama lokasi wajib diisi")
	case !validKinds[l.Kind]:
		return httpx.Unprocessable("invalid_kind", "kind harus tju, kantong, atau gedung")
	case !validStatuses[l.Status]:
		return httpx.Unprocessable("invalid_status", "status harus active, inactive, atau maintenance")
	case l.Capacity2W < 0 || l.Capacity4W < 0:
		return httpx.Unprocessable("invalid_capacity", "kapasitas tidak boleh negatif")
	case l.GeofenceM < 10 || l.GeofenceM > 5000:
		return httpx.Unprocessable("invalid_geofence", "geofence_m antara 10 dan 5000 meter")
	case (l.Lat == nil) != (l.Lng == nil):
		return httpx.Unprocessable("invalid_coordinates", "lat dan lng harus diisi bersama")
	case l.Lat != nil && !geo.ValidCoord(*l.Lat, *l.Lng):
		return httpx.Unprocessable("invalid_coordinates", "koordinat tidak valid")
	case l.AreaGroupID != nil && !ids.IsUUID(*l.AreaGroupID):
		return httpx.Unprocessable("invalid_area_group", "area_group_id tidak valid")
	}
	return nil
}

func (s *Service) CreateLocation(ctx context.Context, l Location) (Location, error) {
	if err := l.normalize(); err != nil {
		return Location{}, err
	}
	err := s.db.InTenantTx(ctx, func(tx dbx.Tx) error {
		return tx.QueryRow(ctx, `
			INSERT INTO org.location (tenant_id, area_group_id, code, name, kind, capacity_2w, capacity_4w, status, lat, lng, geofence_m)
			VALUES (app.current_tenant(), $1, $2, $3, $4, $5, $6, $7, $8::float8, $9::float8, $10)
			RETURNING id::text`,
			l.AreaGroupID, l.Code, l.Name, l.Kind, l.Capacity2W, l.Capacity4W, l.Status, l.Lat, l.Lng, l.GeofenceM).Scan(&l.ID)
	})
	return l, locationErr(err, l.Code)
}

// UpdateLocation mengganti seluruh isi lokasi (PUT semantics). Kode boleh diubah.
func (s *Service) UpdateLocation(ctx context.Context, id string, l Location) (Location, error) {
	if !ids.IsUUID(id) {
		return Location{}, errLocationNotFound
	}
	if err := l.normalize(); err != nil {
		return Location{}, err
	}
	l.ID = id
	err := s.db.InTenantTx(ctx, func(tx dbx.Tx) error {
		n, err := tx.Exec(ctx, `
			UPDATE org.location SET area_group_id = $2, code = $3, name = $4, kind = $5, capacity_2w = $6,
			  capacity_4w = $7, status = $8, lat = $9::float8, lng = $10::float8, geofence_m = $11
			WHERE id = $1`,
			id, l.AreaGroupID, l.Code, l.Name, l.Kind, l.Capacity2W, l.Capacity4W, l.Status, l.Lat, l.Lng, l.GeofenceM)
		if err != nil {
			return err
		}
		if n == 0 {
			return errLocationNotFound
		}
		return nil
	})
	return l, locationErr(err, l.Code)
}

var errLocationNotFound = httpx.NotFound("location_not_found", "lokasi tidak ditemukan")

func locationErr(err error, code string) error {
	switch {
	case err == nil:
		return nil
	case dbx.IsCode(err, dbx.CodeUniqueViolation):
		return httpx.Conflict("code_taken", "kode lokasi %q sudah dipakai", code)
	case dbx.IsCode(err, dbx.CodeForeignKeyViolation):
		return httpx.Unprocessable("invalid_area_group", "grup area tidak ditemukan")
	}
	return err
}

const locationCols = `id::text, area_group_id::text, code, name, kind, capacity_2w, capacity_4w, status,
	lat::float8, lng::float8, geofence_m`

func scanLocation(r dbx.Row, l *Location) error {
	return r.Scan(&l.ID, &l.AreaGroupID, &l.Code, &l.Name, &l.Kind, &l.Capacity2W, &l.Capacity4W,
		&l.Status, &l.Lat, &l.Lng, &l.GeofenceM)
}

func (s *Service) ListLocations(ctx context.Context) ([]Location, error) {
	out := []Location{}
	err := s.db.InTenantTx(ctx, func(tx dbx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT `+locationCols+` FROM org.location ORDER BY code`)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var l Location
			if err := scanLocation(rows, &l); err != nil {
				return err
			}
			out = append(out, l)
		}
		return rows.Err()
	})
	return out, err
}

func (s *Service) GetLocation(ctx context.Context, id string) (Location, error) {
	var l Location
	err := s.db.InTenantTx(ctx, func(tx dbx.Tx) error {
		var err error
		l, err = LocationInTx(ctx, tx, id)
		return err
	})
	return l, err
}

// LocationInTx dipakai modul lain (mis. presensi) di dalam transaksinya sendiri.
func LocationInTx(ctx context.Context, tx dbx.Tx, id string) (Location, error) {
	if !ids.IsUUID(id) {
		return Location{}, errLocationNotFound
	}
	var l Location
	err := scanLocation(tx.QueryRow(ctx, `SELECT `+locationCols+` FROM org.location WHERE id = $1`, id), &l)
	if errors.Is(err, dbx.ErrNoRows) {
		return Location{}, errLocationNotFound
	}
	return l, err
}
