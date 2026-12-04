// Package ticket menerbitkan dan memvalidasi karcis QR cetak bertanda tangan Ed25519.
//
// Schema PostgreSQL milik modul ini: ticket
// Mulai dipakai: go-live Batu (tahap 2)
//
// Aturan batas modul (lihat AGENTS.md): modul lain hanya memanggil API publik
// paket ini, tidak pernah membaca tabel schema ticket secara langsung.
package ticket
