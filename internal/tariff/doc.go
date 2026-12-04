// Package tariff mengelola katalog tarif berversi dan memilih aturan tarif yang berlaku per lokasi.
//
// Schema PostgreSQL milik modul ini: tariff
// Mulai dipakai: go-live Kabupaten Malang (S2)
//
// Aturan batas modul (lihat AGENTS.md): modul lain hanya memanggil API publik
// paket ini, tidak pernah membaca tabel schema tariff secara langsung.
package tariff
