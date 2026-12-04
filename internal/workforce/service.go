package workforce

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"regexp"
	"strings"
	"time"

	"github.com/bayuleo/park-on-backend/internal/iam"
	"github.com/bayuleo/park-on-backend/internal/org"
	"github.com/bayuleo/park-on-backend/internal/platform/auth"
	"github.com/bayuleo/park-on-backend/internal/platform/dbx"
	"github.com/bayuleo/park-on-backend/internal/platform/geo"
	"github.com/bayuleo/park-on-backend/internal/platform/httpx"
	"github.com/bayuleo/park-on-backend/internal/platform/ids"
	"github.com/bayuleo/park-on-backend/internal/platform/tenant"
)

type Service struct {
	db  dbx.Runner
	now func() time.Time
}

func NewService(db dbx.Runner) *Service { return &Service{db: db, now: time.Now} }

// ---------------------------------------------------------------------------
// Pegawai
// ---------------------------------------------------------------------------

type Employee struct {
	ID       string  `json:"id"`
	FullName string  `json:"full_name"`
	Phone    *string `json:"phone"`
	Position string  `json:"position"` // manager_ops | supervisor | jukir | valet
	JoinedOn *string `json:"joined_on"`
	Status   string  `json:"status"`
	HasLogin bool    `json:"has_login"`
}

type EmployeeInput struct {
	FullName string  `json:"full_name"`
	Phone    string  `json:"phone"`
	Position string  `json:"position"`
	JoinedOn *string `json:"joined_on"` // YYYY-MM-DD
	// Jika diisi, dibuat akun login dengan nomor HP di atas dan password awal ini.
	InitialPassword string `json:"initial_password,omitempty"`
}

// Peran login yang sesuai jabatan.
var roleForPosition = map[string]string{
	"jukir":       auth.RoleJukir,
	"valet":       auth.RoleJukir,
	"supervisor":  auth.RoleSupervisor,
	"manager_ops": auth.RoleOpsAdmin,
}

func (s *Service) CreateEmployee(ctx context.Context, in EmployeeInput) (Employee, error) {
	in.FullName = strings.TrimSpace(in.FullName)
	in.Phone = strings.TrimSpace(in.Phone)
	if in.Position == "" {
		in.Position = "jukir"
	}
	switch {
	case in.FullName == "":
		return Employee{}, httpx.Unprocessable("invalid_name", "nama lengkap wajib diisi")
	case roleForPosition[in.Position] == "":
		return Employee{}, httpx.Unprocessable("invalid_position", "position harus jukir, valet, supervisor, atau manager_ops")
	case in.Phone != "" && !iam.ValidPhone(in.Phone):
		return Employee{}, httpx.Unprocessable("invalid_phone", "nomor HP harus format E.164, mis. +6281234567890")
	case in.InitialPassword != "" && in.Phone == "":
		return Employee{}, httpx.Unprocessable("phone_required", "akun login petugas memakai nomor HP; isi phone")
	case in.JoinedOn != nil && !validDate(*in.JoinedOn):
		return Employee{}, httpx.Unprocessable("invalid_date", "joined_on harus YYYY-MM-DD")
	}
	tid, err := tenant.From(ctx)
	if err != nil {
		return Employee{}, err
	}

	e := Employee{FullName: in.FullName, Position: in.Position, JoinedOn: in.JoinedOn, Status: "active"}
	if in.Phone != "" {
		e.Phone = &in.Phone
	}
	err = s.db.InTenantTx(ctx, func(tx dbx.Tx) error {
		var userID any
		if in.InitialPassword != "" {
			id, err := iam.CreateAccount(ctx, tx, iam.AccountInput{
				TenantID: tid, FullName: in.FullName, Phone: in.Phone,
				Password: in.InitialPassword, Role: roleForPosition[in.Position],
			})
			if err != nil {
				return err
			}
			userID, e.HasLogin = id, true
		}
		return tx.QueryRow(ctx, `
			INSERT INTO workforce.employee (tenant_id, user_id, full_name, phone, position, joined_on)
			VALUES (app.current_tenant(), $1, $2, $3, $4, $5::date)
			RETURNING id::text`, userID, in.FullName, e.Phone, in.Position, in.JoinedOn).Scan(&e.ID)
	})
	return e, err
}

func (s *Service) ListEmployees(ctx context.Context) ([]Employee, error) {
	out := []Employee{}
	err := s.db.InTenantTx(ctx, func(tx dbx.Tx) error {
		rows, err := tx.Query(ctx, `
			SELECT id::text, full_name, phone, position, joined_on::text, status, user_id IS NOT NULL
			FROM workforce.employee ORDER BY full_name LIMIT 2000`)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var e Employee
			if err := rows.Scan(&e.ID, &e.FullName, &e.Phone, &e.Position, &e.JoinedOn, &e.Status, &e.HasLogin); err != nil {
				return err
			}
			out = append(out, e)
		}
		return rows.Err()
	})
	return out, err
}

// ---------------------------------------------------------------------------
// Penempatan
// ---------------------------------------------------------------------------

type Placement struct {
	ID         string  `json:"id"`
	EmployeeID string  `json:"employee_id"`
	LocationID string  `json:"location_id"`
	ShiftStart string  `json:"shift_start"` // HH:MM, mis. 06:00
	ShiftEnd   string  `json:"shift_end"`   // HH:MM, mis. 14:00
	ValidFrom  string  `json:"valid_from"`  // YYYY-MM-DD
	ValidTo    *string `json:"valid_to"`    // YYYY-MM-DD, kosong = tanpa batas
}

var hhmm = regexp.MustCompile(`^([01][0-9]|2[0-3]):[0-5][0-9]$`)

func validDate(s string) bool {
	_, err := time.Parse(time.DateOnly, s)
	return err == nil
}

func (s *Service) CreatePlacement(ctx context.Context, p Placement) (Placement, error) {
	switch {
	case !ids.IsUUID(p.EmployeeID):
		return Placement{}, httpx.Unprocessable("invalid_employee", "employee_id tidak valid")
	case !ids.IsUUID(p.LocationID):
		return Placement{}, httpx.Unprocessable("invalid_location", "location_id tidak valid")
	case !hhmm.MatchString(p.ShiftStart) || !hhmm.MatchString(p.ShiftEnd) || p.ShiftStart == p.ShiftEnd:
		return Placement{}, httpx.Unprocessable("invalid_shift", "shift_start dan shift_end format HH:MM dan tidak sama")
	case !validDate(p.ValidFrom):
		return Placement{}, httpx.Unprocessable("invalid_date", "valid_from harus YYYY-MM-DD")
	case p.ValidTo != nil && (!validDate(*p.ValidTo) || *p.ValidTo < p.ValidFrom):
		return Placement{}, httpx.Unprocessable("invalid_date", "valid_to harus YYYY-MM-DD dan tidak sebelum valid_from")
	}
	err := s.db.InTenantTx(ctx, func(tx dbx.Tx) error {
		return tx.QueryRow(ctx, `
			INSERT INTO workforce.placement (tenant_id, employee_id, location_id, shift_start, shift_end, valid_from, valid_to)
			VALUES (app.current_tenant(), $1, $2, $3::time, $4::time, $5::date, $6::date)
			RETURNING id::text`, p.EmployeeID, p.LocationID, p.ShiftStart, p.ShiftEnd, p.ValidFrom, p.ValidTo).Scan(&p.ID)
	})
	if dbx.IsCode(err, dbx.CodeForeignKeyViolation) {
		return Placement{}, httpx.Unprocessable("not_found", "pegawai atau lokasi tidak ditemukan")
	}
	return p, err
}

const placementCols = `id::text, employee_id::text, location_id::text, to_char(shift_start, 'HH24:MI'),
	to_char(shift_end, 'HH24:MI'), valid_from::text, valid_to::text`

func scanPlacement(r dbx.Row, p *Placement) error {
	return r.Scan(&p.ID, &p.EmployeeID, &p.LocationID, &p.ShiftStart, &p.ShiftEnd, &p.ValidFrom, &p.ValidTo)
}

// ListPlacements: semua penempatan, atau milik satu pegawai jika employeeID diisi.
func (s *Service) ListPlacements(ctx context.Context, employeeID string) ([]Placement, error) {
	if employeeID != "" && !ids.IsUUID(employeeID) {
		return nil, httpx.BadRequest("invalid_employee", "employee_id tidak valid")
	}
	out := []Placement{}
	err := s.db.InTenantTx(ctx, func(tx dbx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT `+placementCols+` FROM workforce.placement
			WHERE ($1::uuid IS NULL OR employee_id = $1::uuid)
			ORDER BY valid_from DESC LIMIT 2000`, nullable(employeeID))
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var p Placement
			if err := scanPlacement(rows, &p); err != nil {
				return err
			}
			out = append(out, p)
		}
		return rows.Err()
	})
	return out, err
}

func nullable(s string) any {
	if s == "" {
		return nil
	}
	return s
}

// ---------------------------------------------------------------------------
// App jukir: profil + penempatan hari ini
// ---------------------------------------------------------------------------

type FieldPlacement struct {
	Placement
	Location org.Location `json:"location"`
}

type FieldProfile struct {
	Employee   Employee         `json:"employee"`
	Date       string           `json:"date"` // tanggal hari ini di zona waktu tenant
	Placements []FieldPlacement `json:"placements"`
	OpenShift  *OpenAttendance  `json:"open_attendance"`
}

type OpenAttendance struct {
	ID         string    `json:"id"`
	LocationID string    `json:"location_id"`
	ClockInAt  time.Time `json:"clock_in_at"`
}

func (s *Service) FieldMe(ctx context.Context) (FieldProfile, error) {
	p, _ := auth.PrincipalFrom(ctx)
	var out FieldProfile
	err := s.db.InTenantTx(ctx, func(tx dbx.Tx) error {
		pol, err := org.Policy(ctx, tx)
		if err != nil {
			return err
		}
		out.Date = s.now().In(pol.Location).Format(time.DateOnly)
		e := &out.Employee
		if err := tx.QueryRow(ctx, `
			SELECT id::text, full_name, phone, position, joined_on::text, status, user_id IS NOT NULL
			FROM workforce.employee WHERE id = $1`, p.Employee).
			Scan(&e.ID, &e.FullName, &e.Phone, &e.Position, &e.JoinedOn, &e.Status, &e.HasLogin); err != nil {
			return err
		}

		rows, err := tx.Query(ctx, `SELECT `+placementCols+` FROM workforce.placement
			WHERE employee_id = $1 AND valid_from <= $2::date AND (valid_to IS NULL OR valid_to >= $2::date)
			ORDER BY shift_start`, p.Employee, out.Date)
		if err != nil {
			return err
		}
		var list []Placement
		for rows.Next() {
			var pl Placement
			if err := scanPlacement(rows, &pl); err != nil {
				rows.Close()
				return err
			}
			list = append(list, pl)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
		out.Placements = []FieldPlacement{}
		for _, pl := range list {
			loc, err := org.LocationInTx(ctx, tx, pl.LocationID)
			if err != nil {
				return err
			}
			out.Placements = append(out.Placements, FieldPlacement{Placement: pl, Location: loc})
		}

		var oa OpenAttendance
		err = tx.QueryRow(ctx, `SELECT id::text, location_id::text, clock_in_at FROM workforce.attendance
			WHERE employee_id = $1 AND clock_out_at IS NULL`, p.Employee).Scan(&oa.ID, &oa.LocationID, &oa.ClockInAt)
		if err == nil {
			out.OpenShift = &oa
		} else if !errors.Is(err, dbx.ErrNoRows) {
			return err
		}
		return nil
	})
	return out, err
}

// ---------------------------------------------------------------------------
// Presensi (idempoten lewat sync.command_log)
// ---------------------------------------------------------------------------

type AttendanceInput struct {
	ClientTxnID string    `json:"client_txn_id"`
	Action      string    `json:"action"`      // clock_in | clock_out
	LocationID  string    `json:"location_id"` // wajib untuk clock_in
	Lat         float64   `json:"lat"`
	Lng         float64   `json:"lng"`
	OccurredAt  time.Time `json:"occurred_at"`
}

// Hasil presensi. Penolakan bisnis tetap dibalas 200 dengan outcome, supaya app jukir
// tidak mengulang perintah yang sama.
type AttendanceResult struct {
	Outcome      string `json:"outcome"`
	AttendanceID string `json:"attendance_id,omitempty"`
	DistanceM    *int   `json:"distance_m,omitempty"`
	RadiusM      *int   `json:"radius_m,omitempty"`
	WithinRadius *bool  `json:"within_radius,omitempty"`
	Replayed     bool   `json:"replayed"`
}

const (
	OutcomeAccepted              = "accepted"
	OutcomeOutsideRadius         = "outside_radius"
	OutcomeNoPlacement           = "no_placement"
	OutcomeAlreadyClockedIn      = "already_clocked_in"
	OutcomeNotClockedIn          = "not_clocked_in"
	OutcomeLocationInactive      = "location_inactive"
	OutcomeLocationNoCoordinates = "location_no_coordinates"
)

const (
	maxClockSkew  = 5 * time.Minute    // occurred_at tidak boleh jauh di masa depan
	maxOfflineAge = 7 * 24 * time.Hour // batas umur antrian offline
)

func (s *Service) RecordAttendance(ctx context.Context, in AttendanceInput) (AttendanceResult, error) {
	p, _ := auth.PrincipalFrom(ctx)
	now := s.now()
	switch {
	case !ids.IsUUID(in.ClientTxnID):
		return AttendanceResult{}, httpx.BadRequest("invalid_client_txn_id", "client_txn_id harus UUID")
	case in.Action != "clock_in" && in.Action != "clock_out":
		return AttendanceResult{}, httpx.BadRequest("invalid_action", "action harus clock_in atau clock_out")
	case in.Action == "clock_in" && !ids.IsUUID(in.LocationID):
		return AttendanceResult{}, httpx.BadRequest("invalid_location", "location_id wajib untuk clock_in")
	case !geo.ValidCoord(in.Lat, in.Lng):
		return AttendanceResult{}, httpx.BadRequest("invalid_coordinates", "lat/lng tidak valid")
	case in.OccurredAt.IsZero() || in.OccurredAt.After(now.Add(maxClockSkew)) || in.OccurredAt.Before(now.Add(-maxOfflineAge)):
		return AttendanceResult{}, httpx.BadRequest("invalid_occurred_at", "occurred_at kosong, di masa depan, atau lebih dari 7 hari lalu")
	}

	res, err := s.recordOnce(ctx, p, in)
	if dbx.IsCode(err, dbx.CodeUniqueViolation) && dbx.ConstraintOf(err) == "command_log_pkey" {
		// Perintah yang sama diproses bersamaan; ambil hasil yang sudah tersimpan.
		return s.replay(ctx, in.ClientTxnID)
	}
	return res, err
}

func (s *Service) replay(ctx context.Context, txnID string) (AttendanceResult, error) {
	var res AttendanceResult
	err := s.db.InTenantTx(ctx, func(tx dbx.Tx) error {
		var found bool
		var err error
		res, found, err = storedResult(ctx, tx, txnID)
		if err == nil && !found {
			return httpx.Conflict("client_txn_id_taken", "client_txn_id sudah dipakai")
		}
		return err
	})
	return res, err
}

func storedResult(ctx context.Context, tx dbx.Tx, txnID string) (AttendanceResult, bool, error) {
	var raw []byte
	err := tx.QueryRow(ctx, `SELECT result FROM sync.command_log WHERE client_txn_id = $1`, txnID).Scan(&raw)
	if errors.Is(err, dbx.ErrNoRows) {
		return AttendanceResult{}, false, nil
	}
	if err != nil {
		return AttendanceResult{}, false, err
	}
	var res AttendanceResult
	if err := json.Unmarshal(raw, &res); err != nil {
		return AttendanceResult{}, false, err
	}
	res.Replayed = true
	return res, true, nil
}

func (s *Service) recordOnce(ctx context.Context, p auth.Claims, in AttendanceInput) (AttendanceResult, error) {
	var res AttendanceResult
	err := s.db.InTenantTx(ctx, func(tx dbx.Tx) error {
		prev, found, err := storedResult(ctx, tx, in.ClientTxnID)
		if err != nil {
			return err
		}
		if found {
			res = prev
			return nil
		}
		if in.Action == "clock_in" {
			res, err = clockIn(ctx, tx, p, in)
		} else {
			res, err = clockOut(ctx, tx, p, in)
		}
		if err != nil {
			return err
		}
		status := "applied"
		if res.Outcome != OutcomeAccepted {
			status = "rejected"
		}
		raw, err := json.Marshal(res)
		if err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `
			INSERT INTO sync.command_log (client_txn_id, tenant_id, device_id, command, occurred_at, status, result)
			VALUES ($1, app.current_tenant(), $2, $3, $4, $5, $6::jsonb)`,
			in.ClientTxnID, p.Device, in.Action, in.OccurredAt, status, string(raw))
		return err
	})
	return res, err
}

func intPtr(v int) *int    { return &v }
func boolPtr(v bool) *bool { return &v }

func clockIn(ctx context.Context, tx dbx.Tx, p auth.Claims, in AttendanceInput) (AttendanceResult, error) {
	pol, err := org.Policy(ctx, tx)
	if err != nil {
		return AttendanceResult{}, err
	}
	loc, err := org.LocationInTx(ctx, tx, in.LocationID)
	if err != nil {
		return AttendanceResult{}, err
	}
	if loc.Status != "active" {
		return AttendanceResult{Outcome: OutcomeLocationInactive}, nil
	}
	if loc.Lat == nil || loc.Lng == nil {
		return AttendanceResult{Outcome: OutcomeLocationNoCoordinates}, nil
	}

	day := in.OccurredAt.In(pol.Location).Format(time.DateOnly)
	var placementID string
	err = tx.QueryRow(ctx, `
		SELECT id::text FROM workforce.placement
		WHERE employee_id = $1 AND location_id = $2 AND valid_from <= $3::date
		  AND (valid_to IS NULL OR valid_to >= $3::date)
		ORDER BY valid_from DESC LIMIT 1`, p.Employee, loc.ID, day).Scan(&placementID)
	if errors.Is(err, dbx.ErrNoRows) {
		return AttendanceResult{Outcome: OutcomeNoPlacement}, nil
	}
	if err != nil {
		return AttendanceResult{}, err
	}

	var openID string
	err = tx.QueryRow(ctx, `SELECT id::text FROM workforce.attendance WHERE employee_id = $1 AND clock_out_at IS NULL`,
		p.Employee).Scan(&openID)
	if err == nil {
		return AttendanceResult{Outcome: OutcomeAlreadyClockedIn, AttendanceID: openID}, nil
	}
	if !errors.Is(err, dbx.ErrNoRows) {
		return AttendanceResult{}, err
	}

	dist := int(math.Round(geo.DistanceM(in.Lat, in.Lng, *loc.Lat, *loc.Lng)))
	within := dist <= loc.GeofenceM
	res := AttendanceResult{DistanceM: intPtr(dist), RadiusM: intPtr(loc.GeofenceM), WithinRadius: boolPtr(within)}
	if !within && !pol.AttendanceAllowOutsideRadius {
		res.Outcome = OutcomeOutsideRadius
		return res, nil
	}

	_, err = tx.Exec(ctx, `
		INSERT INTO workforce.attendance (id, tenant_id, employee_id, location_id, device_id, placement_id,
		  clock_in_at, lat, lng, distance_m, within_radius)
		VALUES ($1, app.current_tenant(), $2, $3, $4, $5, $6, $7::float8, $8::float8, $9, $10)`,
		in.ClientTxnID, p.Employee, loc.ID, p.Device, placementID, in.OccurredAt, in.Lat, in.Lng, dist, within)
	if err != nil {
		return AttendanceResult{}, err
	}
	res.Outcome, res.AttendanceID = OutcomeAccepted, in.ClientTxnID
	return res, nil
}

func clockOut(ctx context.Context, tx dbx.Tx, p auth.Claims, in AttendanceInput) (AttendanceResult, error) {
	var id, locID string
	var clockInAt time.Time
	err := tx.QueryRow(ctx, `
		SELECT id::text, location_id::text, clock_in_at FROM workforce.attendance
		WHERE employee_id = $1 AND clock_out_at IS NULL FOR UPDATE`, p.Employee).Scan(&id, &locID, &clockInAt)
	if errors.Is(err, dbx.ErrNoRows) {
		return AttendanceResult{Outcome: OutcomeNotClockedIn}, nil
	}
	if err != nil {
		return AttendanceResult{}, err
	}
	if in.OccurredAt.Before(clockInAt) {
		return AttendanceResult{}, httpx.BadRequest("invalid_occurred_at", "clock_out sebelum clock_in")
	}
	loc, err := org.LocationInTx(ctx, tx, locID)
	if err != nil {
		return AttendanceResult{}, err
	}

	// Clock-out di luar radius tetap diterima (petugas tidak boleh tertahan), tetapi dicatat.
	res := AttendanceResult{Outcome: OutcomeAccepted, AttendanceID: id}
	var dist *int
	var within *bool
	if loc.Lat != nil && loc.Lng != nil {
		d := int(math.Round(geo.DistanceM(in.Lat, in.Lng, *loc.Lat, *loc.Lng)))
		dist, within = intPtr(d), boolPtr(d <= loc.GeofenceM)
		res.DistanceM, res.RadiusM, res.WithinRadius = dist, intPtr(loc.GeofenceM), within
	}
	_, err = tx.Exec(ctx, `
		UPDATE workforce.attendance SET clock_out_at = $2, clock_out_lat = $3::float8, clock_out_lng = $4::float8,
		  clock_out_distance_m = $5, clock_out_within_radius = $6, clock_out_device_id = $7
		WHERE id = $1`, id, in.OccurredAt, in.Lat, in.Lng, dist, within, p.Device)
	return res, err
}

// ---------------------------------------------------------------------------
// Rekap presensi untuk web admin
// ---------------------------------------------------------------------------

type AttendanceRow struct {
	ID           string     `json:"id"`
	EmployeeID   string     `json:"employee_id"`
	EmployeeName string     `json:"employee_name"`
	LocationID   string     `json:"location_id"`
	ClockInAt    time.Time  `json:"clock_in_at"`
	ClockOutAt   *time.Time `json:"clock_out_at"`
	DistanceM    *int       `json:"distance_m"`
	WithinRadius bool       `json:"within_radius"`
	AutoClosed   bool       `json:"auto_closed"`
}

// ListAttendance: presensi pada satu tanggal (zona waktu tenant).
func (s *Service) ListAttendance(ctx context.Context, date string) ([]AttendanceRow, error) {
	if !validDate(date) {
		return nil, httpx.BadRequest("invalid_date", "date harus YYYY-MM-DD")
	}
	out := []AttendanceRow{}
	err := s.db.InTenantTx(ctx, func(tx dbx.Tx) error {
		pol, err := org.Policy(ctx, tx)
		if err != nil {
			return err
		}
		day, _ := time.ParseInLocation(time.DateOnly, date, pol.Location)
		rows, err := tx.Query(ctx, `
			SELECT a.id::text, a.employee_id::text, e.full_name, a.location_id::text, a.clock_in_at, a.clock_out_at,
			  a.distance_m, a.within_radius, a.auto_closed
			FROM workforce.attendance a
			JOIN workforce.employee e ON e.id = a.employee_id
			WHERE a.clock_in_at >= $1 AND a.clock_in_at < $2
			ORDER BY a.clock_in_at`, day, day.AddDate(0, 0, 1))
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var r AttendanceRow
			if err := rows.Scan(&r.ID, &r.EmployeeID, &r.EmployeeName, &r.LocationID, &r.ClockInAt, &r.ClockOutAt,
				&r.DistanceM, &r.WithinRadius, &r.AutoClosed); err != nil {
				return err
			}
			out = append(out, r)
		}
		return rows.Err()
	})
	return out, err
}
