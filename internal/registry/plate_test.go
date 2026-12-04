package registry

import "testing"

func TestParsePlate(t *testing.T) {
	ok := map[string]string{
		"n 1234 ab":  "N1234AB",
		"N-1234-AB":  "N1234AB",
		"L 1 A":      "L1A",
		"b1234xyz":   "B1234XYZ",
		" ag 7 ":     "AG7",
		"DK 4321 ZZ": "DK4321ZZ",
		"N 12é4":     "N124", // karakter non-ASCII dibuang, sama dengan app.normalize_plate
	}
	for in, want := range ok {
		got, err := ParsePlate(in)
		if err != nil || got != want {
			t.Errorf("ParsePlate(%q) = %q, %v; mau %q", in, got, err, want)
		}
	}

	bad := []string{"", "1234", "N12345AB", "NAB", "ABC123", "N1234ABCD"}
	for _, in := range bad {
		if _, err := ParsePlate(in); err == nil {
			t.Errorf("ParsePlate(%q) seharusnya ditolak", in)
		}
	}
}
