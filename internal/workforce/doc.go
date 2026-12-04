// Package workforce mengelola data jukir, penempatan dan shift, presensi GPS, dan setoran tunai.
//
// Schema PostgreSQL milik modul ini: workforce
// Mulai dipakai: go-live Kabupaten Malang (S1)
//
// Aturan batas modul (lihat AGENTS.md): modul lain hanya memanggil API publik
// paket ini, tidak pernah membaca tabel schema workforce secara langsung.
package workforce
