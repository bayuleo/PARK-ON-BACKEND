// Package iam mengelola akun, peran per tenant, perangkat jukir, login, dan refresh token.
//
// Schema PostgreSQL milik modul ini: iam
// Mulai dipakai: go-live Kabupaten Malang (S1)
//
// Aturan batas modul (lihat AGENTS.md): modul lain hanya memanggil API publik
// paket ini, tidak pernah membaca tabel schema iam secara langsung.
package iam
