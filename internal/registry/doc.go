// Package registry mengelola kendaraan (plat) dan kartu RFID.
// Plat hanya dibuat oleh petugas lewat app jukir, karena di situlah plat divalidasi.
//
// Schema PostgreSQL milik modul ini: registry
// Mulai dipakai: go-live Kabupaten Malang (S2)
//
// Aturan batas modul (lihat AGENTS.md): modul lain hanya memanggil API publik
// paket ini, tidak pernah membaca tabel schema registry secara langsung.
package registry
