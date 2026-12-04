package geo

import (
	"math"
	"testing"
)

func TestDistance(t *testing.T) {
	// Alun-alun Kepanjen ke titik ~111 m di utaranya (0,001 derajat lintang).
	d := DistanceM(-8.1306, 112.5724, -8.1296, 112.5724)
	if math.Abs(d-111.2) > 1 {
		t.Fatalf("jarak 0,001 derajat lintang: %.1f m", d)
	}
	if DistanceM(-8.13, 112.57, -8.13, 112.57) != 0 {
		t.Fatal("jarak titik sama harus 0")
	}
	// Kepanjen ke Batu, kira-kira 30-40 km.
	if d := DistanceM(-8.1306, 112.5724, -7.8705, 112.5283); d < 25_000 || d > 40_000 {
		t.Fatalf("Kepanjen-Batu: %.0f m", d)
	}
}

func TestValidCoord(t *testing.T) {
	if !ValidCoord(-8.13, 112.57) || ValidCoord(91, 0) || ValidCoord(0, 0) || ValidCoord(0, 181) {
		t.Fatal("validasi koordinat salah")
	}
}
