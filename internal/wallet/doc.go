// Package wallet mengelola akun saldo per plat dan ledger append-only.
//
// Schema PostgreSQL milik modul ini: wallet
// Mulai dipakai: go-live Kabupaten Malang (S2)
//
// Aturan batas modul (lihat AGENTS.md): modul lain hanya memanggil API publik
// paket ini, tidak pernah membaca tabel schema wallet secara langsung.
package wallet
