package tariff

import (
	"errors"
	"time"
)

// Skema tarif (sama dengan CHECK pada tariff.plan.scheme).
const (
	SchemeFlat        = "flat"        // sekali bayar per masuk, tanpa durasi
	SchemeProgressive = "progressive" // jam pertama + per jam berikutnya, batas per 24 jam
	SchemePeriod      = "period"      // sekali bayar untuk periode lintas area
	SchemeTicketQR    = "ticket_qr"   // karcis QR cetak (Batu)
	SchemeLostTicket  = "lost_ticket" // denda karcis hilang
)

// Momen potong (sama dengan CHECK pada tariff.plan.charge_moment).
const (
	MomentTapIn  = "tap_in"
	MomentTapOut = "tap_out"
	MomentIssue  = "issue"
)

// Rules adalah bagian tarif yang menentukan biaya. Uang dalam rupiah (int64).
type Rules struct {
	Scheme         string
	BaseAmount     int64  // flat/periode/karcis/denda: nominal; progresif: jam pertama
	NextHourAmount *int64 // progresif: setiap jam berikutnya (jam yang baru dimulai dihitung penuh)
	MaxDailyAmount *int64 // progresif: batas biaya per 24 jam (opsional)
	GraceMinutes   int    // toleransi: durasi <= toleransi tidak dikenai biaya
}

// Quote adalah hasil perhitungan beserta rinciannya, untuk struk dan audit.
type Quote struct {
	Amount        int64  `json:"amount"`
	Scheme        string `json:"scheme"`
	DurationMin   int    `json:"duration_minutes"`
	GraceApplied  bool   `json:"grace_applied"`
	BillableHours int    `json:"billable_hours,omitempty"` // progresif: jam yang ditagih
	FullDays      int    `json:"full_days,omitempty"`      // progresif: blok 24 jam penuh
	Capped        bool   `json:"capped,omitempty"`         // progresif: kena batas harian
}

var ErrEndBeforeStart = errors.New("waktu keluar sebelum waktu masuk")

// Calculate menghitung biaya satu sesi dari masuk sampai keluar.
//
// Aturan:
//   - Durasi <= toleransi: gratis (putar balik), kecuali denda tiket hilang.
//   - flat, period, ticket_qr, lost_ticket: BaseAmount sekali, tanpa melihat durasi.
//   - progressive: durasi dipecah per blok 24 jam. Setiap blok dihitung
//     jam pertama + (jam berikutnya × jumlah jam yang sudah dimulai), lalu dibatasi
//     MaxDailyAmount jika ada. Toleransi hanya berlaku di awal sesi.
func Calculate(r Rules, start, end time.Time) (Quote, error) {
	if end.Before(start) {
		return Quote{}, ErrEndBeforeStart
	}
	d := end.Sub(start)
	q := Quote{Scheme: r.Scheme, DurationMin: int(d / time.Minute)}

	if r.Scheme != SchemeLostTicket && d <= time.Duration(r.GraceMinutes)*time.Minute && r.GraceMinutes > 0 {
		q.GraceApplied = true
		return q, nil
	}

	switch r.Scheme {
	case SchemeFlat, SchemePeriod, SchemeTicketQR, SchemeLostTicket:
		q.Amount = r.BaseAmount
		return q, nil
	case SchemeProgressive:
		if r.NextHourAmount == nil {
			return Quote{}, errors.New("tarif progresif tanpa next_hour_amount")
		}
	default:
		return Quote{}, errors.New("skema tarif tidak dikenal: " + r.Scheme)
	}

	const day = 24 * time.Hour
	q.FullDays = int(d / day)
	rem := d - time.Duration(q.FullDays)*day

	if q.FullDays > 0 {
		full, capped := r.blockFee(24)
		q.Amount += int64(q.FullDays) * full
		q.Capped = q.Capped || capped
		q.BillableHours += 24 * q.FullDays
	}
	if rem > 0 || q.FullDays == 0 {
		hours := int((rem + time.Hour - 1) / time.Hour) // jam yang sudah dimulai dihitung penuh
		if hours == 0 {
			hours = 1 // sesi 0 menit tanpa toleransi tetap kena jam pertama
		}
		fee, capped := r.blockFee(hours)
		q.Amount += fee
		q.Capped = q.Capped || capped
		q.BillableHours += hours
	}
	return q, nil
}

// blockFee: biaya untuk h jam (1..24) dalam satu blok 24 jam.
func (r Rules) blockFee(h int) (fee int64, capped bool) {
	fee = r.BaseAmount + int64(h-1)*(*r.NextHourAmount)
	if r.MaxDailyAmount != nil && fee > *r.MaxDailyAmount {
		return *r.MaxDailyAmount, true
	}
	return fee, false
}
