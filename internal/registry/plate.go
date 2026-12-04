package registry

import (
	"errors"
	"regexp"
	"strings"
)

// NormalizePlate menyamakan ketikan plat: huruf besar, tanpa spasi dan tanda baca.
// Harus identik dengan fungsi SQL app.normalize_plate di migrasi 0001.
//
//	"n 1234 ab" -> "N1234AB"
func NormalizePlate(raw string) string {
	var b strings.Builder
	b.Grow(len(raw))
	for _, r := range raw {
		switch {
		case r >= 'a' && r <= 'z':
			b.WriteRune(r - 'a' + 'A')
		case r >= 'A' && r <= 'Z', r >= '0' && r <= '9':
			b.WriteRune(r)
		}
	}
	return b.String()
}

// Format plat Indonesia: kode wilayah 1-2 huruf, nomor 1-4 angka, akhiran 0-3 huruf.
// Sama dengan CHECK pada registry.vehicle.plate_no.
var plateRe = regexp.MustCompile(`^[A-Z]{1,2}[0-9]{1,4}[A-Z]{0,3}$`)

var ErrInvalidPlate = errors.New("format plat tidak valid")

// ParsePlate menormalkan lalu memvalidasi plat. Dipakai app jukir (lewat API)
// supaya petugas langsung tahu jika plat salah ketik, sebelum ditolak database.
func ParsePlate(raw string) (string, error) {
	p := NormalizePlate(raw)
	if !plateRe.MatchString(p) {
		return "", ErrInvalidPlate
	}
	return p, nil
}
