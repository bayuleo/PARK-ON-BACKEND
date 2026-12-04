// Package integration menulis dan meneruskan event outbox untuk ERP dan notifikasi.
//
// Schema PostgreSQL milik modul ini: integration
// Mulai dipakai: go-live Kabupaten Malang (outbox), tahap 3 (konektor ERP)
//
// Aturan batas modul (lihat AGENTS.md): modul lain hanya memanggil API publik
// paket ini, tidak pernah membaca tabel schema integration secara langsung.
package integration
