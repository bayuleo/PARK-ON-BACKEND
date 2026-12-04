package tariff

import (
	"testing"
	"time"
)

func i64(v int64) *int64 { return &v }

var t0 = time.Date(2027, 3, 29, 7, 0, 0, 0, time.FixedZone("WIB", 7*3600))

func at(d time.Duration) time.Time { return t0.Add(d) }

func TestCalculate(t *testing.T) {
	// Angka contoh, bukan tarif resmi (tarif resmi dari perda/SK tiap daerah).
	flat := Rules{Scheme: SchemeFlat, BaseAmount: 2000, GraceMinutes: 5}
	prog := Rules{Scheme: SchemeProgressive, BaseAmount: 5000, NextHourAmount: i64(2000), MaxDailyAmount: i64(25000), GraceMinutes: 5}
	progNoCap := Rules{Scheme: SchemeProgressive, BaseAmount: 3000, NextHourAmount: i64(1000)}
	period := Rules{Scheme: SchemePeriod, BaseAmount: 3000}
	lost := Rules{Scheme: SchemeLostTicket, BaseAmount: 20000, GraceMinutes: 5}

	cases := []struct {
		name   string
		r      Rules
		dur    time.Duration
		amount int64
		hours  int
		days   int
		grace  bool
		capped bool
	}{
		{"flat: putar balik dalam toleransi", flat, 4 * time.Minute, 0, 0, 0, true, false},
		{"flat: tepat batas toleransi masih gratis", flat, 5 * time.Minute, 0, 0, 0, true, false},
		{"flat: lewat toleransi", flat, 5*time.Minute + time.Second, 2000, 0, 0, false, false},
		{"flat: 10 jam tetap sekali bayar", flat, 10 * time.Hour, 2000, 0, 0, false, false},

		{"progresif: dalam toleransi", prog, 3 * time.Minute, 0, 0, 0, true, false},
		{"progresif: 30 menit = jam pertama", prog, 30 * time.Minute, 5000, 1, 0, false, false},
		{"progresif: tepat 1 jam", prog, time.Hour, 5000, 1, 0, false, false},
		{"progresif: 1 jam 1 menit = 2 jam", prog, time.Hour + time.Minute, 7000, 2, 0, false, false},
		{"progresif: 3 jam", prog, 3 * time.Hour, 9000, 3, 0, false, false},
		{"progresif: 12 jam kena batas harian", prog, 12 * time.Hour, 25000, 12, 0, false, true},
		{"progresif: 24 jam", prog, 24 * time.Hour, 25000, 24, 1, false, true},
		{"progresif: 25 jam = 1 hari + jam pertama", prog, 25 * time.Hour, 30000, 25, 1, false, true},
		{"progresif: 2 hari 3 jam", prog, 51 * time.Hour, 25000*2 + 9000, 51, 2, false, true},
		{"progresif tanpa toleransi: 0 menit tetap jam pertama", progNoCap, 0, 3000, 1, 0, false, false},
		{"progresif tanpa batas: 30 jam", progNoCap, 30 * time.Hour, (3000 + 23*1000) + (3000 + 5*1000), 30, 1, false, false},

		{"periode: sekali bayar", period, 8 * time.Hour, 3000, 0, 0, false, false},
		{"denda tiket hilang tidak kena toleransi", lost, time.Minute, 20000, 0, 0, false, false},
	}
	for _, tc := range cases {
		q, err := Calculate(tc.r, t0, at(tc.dur))
		if err != nil {
			t.Errorf("%s: %v", tc.name, err)
			continue
		}
		if q.Amount != tc.amount || q.BillableHours != tc.hours || q.FullDays != tc.days ||
			q.GraceApplied != tc.grace || q.Capped != tc.capped {
			t.Errorf("%s: dapat %+v; mau amount=%d hours=%d days=%d grace=%v capped=%v",
				tc.name, q, tc.amount, tc.hours, tc.days, tc.grace, tc.capped)
		}
	}
}

func TestCalculateErrors(t *testing.T) {
	if _, err := Calculate(Rules{Scheme: SchemeFlat, BaseAmount: 1}, at(time.Hour), t0); err != ErrEndBeforeStart {
		t.Fatalf("keluar sebelum masuk: %v", err)
	}
	if _, err := Calculate(Rules{Scheme: SchemeProgressive, BaseAmount: 1}, t0, at(time.Hour)); err == nil {
		t.Fatal("progresif tanpa next_hour_amount seharusnya error")
	}
	if _, err := Calculate(Rules{Scheme: "harian"}, t0, at(time.Hour)); err == nil {
		t.Fatal("skema asing seharusnya error")
	}
}
