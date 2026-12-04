// Package sync menerima perintah dari HP jukir secara idempoten dan memproses antrian offline.
//
// Schema PostgreSQL milik modul ini: sync
// Mulai dipakai: go-live Kabupaten Malang (S2-S3)
//
// Aturan batas modul (lihat AGENTS.md): modul lain hanya memanggil API publik
// paket ini, tidak pernah membaca tabel schema sync secara langsung.
package sync
