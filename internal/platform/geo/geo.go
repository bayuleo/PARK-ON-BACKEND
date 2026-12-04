// Package geo: perhitungan jarak untuk validasi radius presensi.
package geo

import "math"

const earthRadiusM = 6_371_000.0

// DistanceM menghitung jarak dua titik (derajat) dalam meter dengan rumus haversine.
// Cukup akurat untuk radius presensi (puluhan sampai ratusan meter).
func DistanceM(lat1, lng1, lat2, lng2 float64) float64 {
	rad := math.Pi / 180
	dLat := (lat2 - lat1) * rad
	dLng := (lng2 - lng1) * rad
	a := math.Sin(dLat/2)*math.Sin(dLat/2) +
		math.Cos(lat1*rad)*math.Cos(lat2*rad)*math.Sin(dLng/2)*math.Sin(dLng/2)
	return 2 * earthRadiusM * math.Asin(math.Min(1, math.Sqrt(a)))
}

// ValidCoord memeriksa rentang lintang/bujur.
func ValidCoord(lat, lng float64) bool {
	return lat >= -90 && lat <= 90 && lng >= -180 && lng <= 180 && !(lat == 0 && lng == 0)
}
