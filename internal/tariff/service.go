package tariff

import (
	"context"
	"errors"
	"regexp"
	"strings"
	"time"

	"github.com/bayuleo/park-on-backend/internal/org"
	"github.com/bayuleo/park-on-backend/internal/platform/auth"
	"github.com/bayuleo/park-on-backend/internal/platform/dbx"
	"github.com/bayuleo/park-on-backend/internal/platform/httpx"
	"github.com/bayuleo/park-on-backend/internal/platform/ids"
)

type Service struct {
	db  dbx.Runner
	now func() time.Time
}

func NewService(db dbx.Runner) *Service { return &Service{db: db, now: time.Now} }

// Plan adalah satu versi tarif. Versi lama tidak pernah diubah atau dihapus: setiap sesi
// parkir mencatat versi yang dipakai, sehingga struk lama selalu bisa dijelaskan.
type Plan struct {
	ID             string     `json:"id"`
	Code           string     `json:"code"`
	Version        int        `json:"version"`
	Name           string     `json:"name"`
	VehicleType    string     `json:"vehicle_type"`
	Scheme         string     `json:"scheme"`
	ChargeMoment   string     `json:"charge_moment"`
	BaseAmount     int64      `json:"base_amount"`
	NextHourAmount *int64     `json:"next_hour_amount"`
	MaxDailyAmount *int64     `json:"max_daily_amount"`
	GraceMinutes   int        `json:"grace_minutes"`
	PeriodMinutes  *int       `json:"period_minutes"`
	MaxUses        *int       `json:"max_uses"`
	ValidFrom      time.Time  `json:"valid_from"`
	ValidTo        *time.Time `json:"valid_to"`
}

func (p Plan) Rules() Rules {
	return Rules{Scheme: p.Scheme, BaseAmount: p.BaseAmount, NextHourAmount: p.NextHourAmount,
		MaxDailyAmount: p.MaxDailyAmount, GraceMinutes: p.GraceMinutes}
}

// PlanInput untuk tarif baru atau versi baru. ValidFrom kosong = berlaku sekarang.
type PlanInput struct {
	Code           string     `json:"code"`
	Name           string     `json:"name"`
	VehicleType    string     `json:"vehicle_type"`
	Scheme         string     `json:"scheme"`
	ChargeMoment   string     `json:"charge_moment"`
	BaseAmount     int64      `json:"base_amount"`
	NextHourAmount *int64     `json:"next_hour_amount"`
	MaxDailyAmount *int64     `json:"max_daily_amount"`
	GraceMinutes   int        `json:"grace_minutes"`
	PeriodMinutes  *int       `json:"period_minutes"`
	MaxUses        *int       `json:"max_uses"`
	ValidFrom      *time.Time `json:"valid_from"`
}

var (
	codeRe        = regexp.MustCompile(`^[A-Z0-9][A-Z0-9_-]{1,39}$`)
	vehicleTypes  = map[string]bool{"motor": true, "mobil": true, "truk_bus": true}
	defaultMoment = map[string]string{
		SchemeFlat: MomentTapIn, SchemePeriod: MomentTapIn, SchemeProgressive: MomentTapOut,
		SchemeLostTicket: MomentTapOut, SchemeTicketQR: MomentIssue,
	}
	allowedMoments = map[string]map[string]bool{
		SchemeFlat:        {MomentTapIn: true, MomentTapOut: true},
		SchemePeriod:      {MomentTapIn: true, MomentTapOut: true},
		SchemeProgressive: {MomentTapOut: true},
		SchemeLostTicket:  {MomentTapOut: true},
		SchemeTicketQR:    {MomentIssue: true},
	}
)

const (
	maxGraceMinutes  = 120
	maxPeriodMinutes = 7 * 24 * 60
	backdateSlack    = time.Minute
)

func (s *Service) normalize(in *PlanInput) error {
	in.Code = strings.ToUpper(strings.TrimSpace(in.Code))
	in.Name = strings.TrimSpace(in.Name)
	if in.ChargeMoment == "" {
		in.ChargeMoment = defaultMoment[in.Scheme]
	}
	now := s.now()
	if in.ValidFrom == nil {
		in.ValidFrom = &now
	}
	unprocessable := func(code, msg string) error { return httpx.Unprocessable(code, "%s", msg) }
	switch {
	case !codeRe.MatchString(in.Code):
		return unprocessable("invalid_code", "kode 2-40 karakter: huruf besar, angka, _ atau -, mis. MOTOR-TJU")
	case in.Name == "":
		return unprocessable("invalid_name", "nama tarif wajib diisi")
	case !vehicleTypes[in.VehicleType]:
		return unprocessable("invalid_vehicle_type", "vehicle_type harus motor, mobil, atau truk_bus")
	case allowedMoments[in.Scheme] == nil:
		return unprocessable("invalid_scheme", "scheme harus flat, progressive, period, ticket_qr, atau lost_ticket")
	case !allowedMoments[in.Scheme][in.ChargeMoment]:
		return unprocessable("invalid_charge_moment", "charge_moment tidak cocok dengan skema: progresif dan denda tiket hilang tap_out, karcis QR issue, flat/periode tap_in atau tap_out")
	case in.BaseAmount < 0:
		return unprocessable("invalid_amount", "base_amount tidak boleh negatif")
	case in.GraceMinutes < 0 || in.GraceMinutes > maxGraceMinutes:
		return unprocessable("invalid_grace", "grace_minutes 0-120")
	case in.ValidFrom.Before(now.Add(-backdateSlack)):
		return unprocessable("backdated", "valid_from tidak boleh di masa lalu; tarif lama tetap tercatat pada sesi yang sudah terjadi")
	}

	progressive := in.Scheme == SchemeProgressive
	switch {
	case progressive && (in.NextHourAmount == nil || *in.NextHourAmount < 0):
		return unprocessable("invalid_amount", "tarif progresif wajib next_hour_amount >= 0")
	case progressive && in.MaxDailyAmount != nil && *in.MaxDailyAmount < in.BaseAmount:
		return unprocessable("invalid_amount", "max_daily_amount tidak boleh lebih kecil dari base_amount")
	case !progressive && (in.NextHourAmount != nil || in.MaxDailyAmount != nil):
		return unprocessable("invalid_amount", "next_hour_amount dan max_daily_amount hanya untuk tarif progresif")
	}

	needsPeriod := in.Scheme == SchemePeriod || in.Scheme == SchemeTicketQR
	switch {
	case needsPeriod && (in.PeriodMinutes == nil || *in.PeriodMinutes < 1 || *in.PeriodMinutes > maxPeriodMinutes):
		return unprocessable("invalid_period", "period_minutes wajib 1-10080 (maks 7 hari) untuk periode dan karcis QR")
	case !needsPeriod && in.PeriodMinutes != nil:
		return unprocessable("invalid_period", "period_minutes hanya untuk periode dan karcis QR")
	case in.MaxUses != nil && (in.Scheme != SchemeTicketQR || *in.MaxUses < 1):
		return unprocessable("invalid_max_uses", "max_uses hanya untuk karcis QR, minimal 1")
	}
	return nil
}

const planCols = `id::text, code, version, name, vehicle_type, scheme, charge_moment, base_amount,
	next_hour_amount, max_daily_amount, grace_minutes, period_minutes, max_uses, valid_from, valid_to`

func scanPlan(r dbx.Row, p *Plan) error {
	return r.Scan(&p.ID, &p.Code, &p.Version, &p.Name, &p.VehicleType, &p.Scheme, &p.ChargeMoment, &p.BaseAmount,
		&p.NextHourAmount, &p.MaxDailyAmount, &p.GraceMinutes, &p.PeriodMinutes, &p.MaxUses, &p.ValidFrom, &p.ValidTo)
}

func insertPlan(ctx context.Context, tx dbx.Tx, in PlanInput, version int, createdBy string) (Plan, error) {
	var p Plan
	err := scanPlan(tx.QueryRow(ctx, `
		INSERT INTO tariff.plan (tenant_id, code, version, name, vehicle_type, scheme, charge_moment, base_amount,
		  next_hour_amount, max_daily_amount, grace_minutes, period_minutes, max_uses, valid_from, created_by)
		VALUES (app.current_tenant(), $1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14)
		RETURNING `+planCols,
		in.Code, version, in.Name, in.VehicleType, in.Scheme, in.ChargeMoment, in.BaseAmount,
		in.NextHourAmount, in.MaxDailyAmount, in.GraceMinutes, in.PeriodMinutes, in.MaxUses, *in.ValidFrom, createdBy), &p)
	return p, planErr(err, in.Code)
}

func planErr(err error, code string) error {
	switch {
	case err == nil:
		return nil
	case dbx.IsCode(err, dbx.CodeUniqueViolation), dbx.IsCode(err, dbx.CodeExclusionViolation):
		return httpx.Conflict("tariff_conflict", "tarif %q sudah ada atau versinya bertabrakan; coba lagi", code)
	case dbx.IsCode(err, dbx.CodeCheckViolation):
		return httpx.Unprocessable("invalid_tariff", "isi tarif tidak memenuhi aturan: %s", dbx.ConstraintOf(err))
	}
	return err
}

// CreatePlan membuat kode tarif baru (versi 1).
func (s *Service) CreatePlan(ctx context.Context, in PlanInput) (Plan, error) {
	if err := s.normalize(&in); err != nil {
		return Plan{}, err
	}
	p, _ := auth.PrincipalFrom(ctx)
	var out Plan
	err := s.db.InTenantTx(ctx, func(tx dbx.Tx) error {
		var exists bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM tariff.plan WHERE code = $1)`, in.Code).Scan(&exists); err != nil {
			return err
		}
		if exists {
			return httpx.Conflict("code_taken", "kode tarif %q sudah ada; untuk mengubah, buat versi baru", in.Code)
		}
		var err error
		out, err = insertPlan(ctx, tx, in, 1, p.Subject)
		return err
	})
	return out, err
}

// CreateVersion membuat versi baru dari kode tarif yang ada. Versi sebelumnya berhenti
// berlaku tepat saat versi baru mulai. Jenis kendaraan tidak boleh berubah, karena
// penugasan ke lokasi memakai kode tarif + jenis kendaraan.
func (s *Service) CreateVersion(ctx context.Context, code string, in PlanInput) (Plan, error) {
	in.Code = code
	if err := s.normalize(&in); err != nil {
		return Plan{}, err
	}
	p, _ := auth.PrincipalFrom(ctx)
	var out Plan
	err := s.db.InTenantTx(ctx, func(tx dbx.Tx) error {
		var latest Plan
		err := scanPlan(tx.QueryRow(ctx, `SELECT `+planCols+` FROM tariff.plan WHERE code = $1
			ORDER BY version DESC LIMIT 1 FOR UPDATE`, in.Code), &latest)
		if errors.Is(err, dbx.ErrNoRows) {
			return httpx.NotFound("tariff_not_found", "tarif %q tidak ditemukan", in.Code)
		}
		if err != nil {
			return err
		}
		if in.VehicleType != latest.VehicleType {
			return httpx.Unprocessable("vehicle_type_changed", "versi baru harus jenis kendaraan yang sama (%s); untuk jenis lain buat kode tarif baru", latest.VehicleType)
		}
		if !in.ValidFrom.After(latest.ValidFrom) {
			return httpx.Unprocessable("invalid_valid_from", "valid_from versi baru harus setelah versi %d (%s)", latest.Version, latest.ValidFrom.Format(time.RFC3339))
		}
		if latest.ValidTo == nil || latest.ValidTo.After(*in.ValidFrom) {
			if _, err := tx.Exec(ctx, `UPDATE tariff.plan SET valid_to = $2 WHERE id = $1`, latest.ID, *in.ValidFrom); err != nil {
				return planErr(err, in.Code)
			}
		}
		out, err = insertPlan(ctx, tx, in, latest.Version+1, p.Subject)
		return err
	})
	return out, err
}

// ListPlans: versi terbaru setiap kode tarif.
func (s *Service) ListPlans(ctx context.Context) ([]Plan, error) {
	return s.queryPlans(ctx, `SELECT DISTINCT ON (code) `+planCols+` FROM tariff.plan ORDER BY code, version DESC`)
}

// PlanVersions: semua versi satu kode tarif, terbaru dulu.
func (s *Service) PlanVersions(ctx context.Context, code string) ([]Plan, error) {
	list, err := s.queryPlans(ctx, `SELECT `+planCols+` FROM tariff.plan WHERE code = $1 ORDER BY version DESC`,
		strings.ToUpper(code))
	if err == nil && len(list) == 0 {
		return nil, httpx.NotFound("tariff_not_found", "tarif %q tidak ditemukan", code)
	}
	return list, err
}

func (s *Service) queryPlans(ctx context.Context, sql string, args ...any) ([]Plan, error) {
	out := []Plan{}
	err := s.db.InTenantTx(ctx, func(tx dbx.Tx) error {
		rows, err := tx.Query(ctx, sql, args...)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var p Plan
			if err := scanPlan(rows, &p); err != nil {
				return err
			}
			out = append(out, p)
		}
		return rows.Err()
	})
	return out, err
}

// ---------------------------------------------------------------------------
// Penugasan tarif ke lokasi
// ---------------------------------------------------------------------------

type Assignment struct {
	LocationID  string    `json:"location_id"`
	VehicleType string    `json:"vehicle_type"`
	PlanCode    string    `json:"plan_code"`
	ValidFrom   time.Time `json:"valid_from"`
}

type AssignInput struct {
	VehicleType string     `json:"vehicle_type"`
	PlanCode    string     `json:"plan_code"`
	ValidFrom   *time.Time `json:"valid_from"` // kosong = sekarang
}

// Assign menetapkan kode tarif untuk satu jenis kendaraan di satu lokasi, mulai waktu
// tertentu. Penugasan lama tetap tersimpan sebagai riwayat.
func (s *Service) Assign(ctx context.Context, locationID string, in AssignInput) (Assignment, error) {
	in.PlanCode = strings.ToUpper(strings.TrimSpace(in.PlanCode))
	now := s.now()
	if in.ValidFrom == nil {
		in.ValidFrom = &now
	}
	switch {
	case !vehicleTypes[in.VehicleType]:
		return Assignment{}, httpx.Unprocessable("invalid_vehicle_type", "vehicle_type harus motor, mobil, atau truk_bus")
	case in.ValidFrom.Before(now.Add(-backdateSlack)):
		return Assignment{}, httpx.Unprocessable("backdated", "valid_from tidak boleh di masa lalu")
	}
	p, _ := auth.PrincipalFrom(ctx)
	a := Assignment{LocationID: locationID, VehicleType: in.VehicleType, PlanCode: in.PlanCode, ValidFrom: *in.ValidFrom}
	err := s.db.InTenantTx(ctx, func(tx dbx.Tx) error {
		if _, err := org.LocationInTx(ctx, tx, locationID); err != nil {
			return err
		}
		var planType, scheme string
		err := tx.QueryRow(ctx, `SELECT vehicle_type, scheme FROM tariff.plan WHERE code = $1 ORDER BY version DESC LIMIT 1`,
			in.PlanCode).Scan(&planType, &scheme)
		if errors.Is(err, dbx.ErrNoRows) {
			return httpx.Unprocessable("tariff_not_found", "tarif %q tidak ditemukan", in.PlanCode)
		}
		if err != nil {
			return err
		}
		if planType != in.VehicleType {
			return httpx.Unprocessable("vehicle_type_mismatch", "tarif %q untuk %s, bukan %s", in.PlanCode, planType, in.VehicleType)
		}
		if scheme == SchemeLostTicket {
			return httpx.Unprocessable("invalid_scheme", "denda tiket hilang tidak ditugaskan sebagai tarif lokasi")
		}
		_, err = tx.Exec(ctx, `
			INSERT INTO tariff.location_plan (tenant_id, location_id, vehicle_type, plan_code, valid_from, created_by)
			VALUES (app.current_tenant(), $1, $2, $3, $4, $5)`, locationID, in.VehicleType, in.PlanCode, *in.ValidFrom, p.Subject)
		if dbx.IsCode(err, dbx.CodeUniqueViolation) {
			return httpx.Conflict("assignment_exists", "sudah ada penugasan dengan waktu mulai yang sama")
		}
		return err
	})
	return a, err
}

// Assignments: riwayat penugasan tarif satu lokasi, terbaru dulu.
func (s *Service) Assignments(ctx context.Context, locationID string) ([]Assignment, error) {
	if !ids.IsUUID(locationID) {
		return nil, httpx.NotFound("location_not_found", "lokasi tidak ditemukan")
	}
	out := []Assignment{}
	err := s.db.InTenantTx(ctx, func(tx dbx.Tx) error {
		if _, err := org.LocationInTx(ctx, tx, locationID); err != nil {
			return err
		}
		rows, err := tx.Query(ctx, `
			SELECT location_id::text, vehicle_type, plan_code, valid_from FROM tariff.location_plan
			WHERE location_id = $1 ORDER BY valid_from DESC, vehicle_type`, locationID)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var a Assignment
			if err := rows.Scan(&a.LocationID, &a.VehicleType, &a.PlanCode, &a.ValidFrom); err != nil {
				return err
			}
			out = append(out, a)
		}
		return rows.Err()
	})
	return out, err
}

// ---------------------------------------------------------------------------
// Resolver dan simulasi
// ---------------------------------------------------------------------------

var ErrNotConfigured = httpx.Unprocessable("tariff_not_configured", "belum ada tarif untuk lokasi dan jenis kendaraan ini")

// Resolve mencari versi tarif yang berlaku di lokasi untuk jenis kendaraan pada waktu at.
// Dipakai modul parking (S2) di dalam transaksinya. Sesi memakai tarif yang berlaku
// saat kendaraan masuk.
func Resolve(ctx context.Context, tx dbx.Tx, locationID, vehicleType string, at time.Time) (Plan, error) {
	var code string
	err := tx.QueryRow(ctx, `
		SELECT plan_code FROM tariff.location_plan
		WHERE location_id = $1 AND vehicle_type = $2 AND valid_from <= $3
		ORDER BY valid_from DESC LIMIT 1`, locationID, vehicleType, at).Scan(&code)
	if errors.Is(err, dbx.ErrNoRows) {
		return Plan{}, ErrNotConfigured
	}
	if err != nil {
		return Plan{}, err
	}
	var p Plan
	err = scanPlan(tx.QueryRow(ctx, `SELECT `+planCols+` FROM tariff.plan
		WHERE code = $1 AND valid_from <= $2 AND (valid_to IS NULL OR valid_to > $2)
		ORDER BY version DESC LIMIT 1`, code, at), &p)
	if errors.Is(err, dbx.ErrNoRows) {
		return Plan{}, ErrNotConfigured
	}
	return p, err
}

type QuoteInput struct {
	LocationID  string    `json:"location_id"`
	VehicleType string    `json:"vehicle_type"`
	EnteredAt   time.Time `json:"entered_at"`
	ExitedAt    time.Time `json:"exited_at"`
}

type QuoteResult struct {
	Plan  Plan  `json:"plan"`
	Quote Quote `json:"quote"`
}

// QuoteSession: simulasi biaya untuk satu sesi, untuk admin dan UAT.
func (s *Service) QuoteSession(ctx context.Context, in QuoteInput) (QuoteResult, error) {
	switch {
	case !ids.IsUUID(in.LocationID):
		return QuoteResult{}, httpx.BadRequest("invalid_location", "location_id tidak valid")
	case !vehicleTypes[in.VehicleType]:
		return QuoteResult{}, httpx.BadRequest("invalid_vehicle_type", "vehicle_type harus motor, mobil, atau truk_bus")
	case in.EnteredAt.IsZero() || in.ExitedAt.IsZero():
		return QuoteResult{}, httpx.BadRequest("invalid_time", "entered_at dan exited_at wajib diisi")
	case in.ExitedAt.Before(in.EnteredAt):
		return QuoteResult{}, httpx.BadRequest("invalid_time", "exited_at sebelum entered_at")
	}
	var res QuoteResult
	err := s.db.InTenantTx(ctx, func(tx dbx.Tx) error {
		if _, err := org.LocationInTx(ctx, tx, in.LocationID); err != nil {
			return err
		}
		var err error
		res.Plan, err = Resolve(ctx, tx, in.LocationID, in.VehicleType, in.EnteredAt)
		if err != nil {
			return err
		}
		res.Quote, err = Calculate(res.Plan.Rules(), in.EnteredAt, in.ExitedAt)
		return err
	})
	return res, err
}

// EffectiveAt: tarif yang berlaku di satu lokasi untuk semua jenis kendaraan, untuk
// diunduh app jukir saat awal shift (dipakai juga saat offline).
func (s *Service) EffectiveAt(ctx context.Context, locationID string) ([]Plan, error) {
	if !ids.IsUUID(locationID) {
		return nil, httpx.BadRequest("invalid_location", "location_id tidak valid")
	}
	out := []Plan{}
	now := s.now()
	err := s.db.InTenantTx(ctx, func(tx dbx.Tx) error {
		if _, err := org.LocationInTx(ctx, tx, locationID); err != nil {
			return err
		}
		for _, vt := range []string{"motor", "mobil", "truk_bus"} {
			p, err := Resolve(ctx, tx, locationID, vt, now)
			if errors.Is(err, ErrNotConfigured) {
				continue
			}
			if err != nil {
				return err
			}
			out = append(out, p)
		}
		return nil
	})
	return out, err
}
