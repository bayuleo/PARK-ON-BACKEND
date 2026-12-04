// Package org mengelola tenant, grup area, dan lokasi/titik parkir.
//
// Schema PostgreSQL milik modul ini: org
// Mulai dipakai: go-live Kabupaten Malang (S1)
//
// Aturan batas modul (lihat AGENTS.md): modul lain hanya memanggil API publik
// paket ini, tidak pernah membaca tabel schema org secara langsung.
package org
