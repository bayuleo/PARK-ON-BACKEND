// Package parking menjalankan sesi parkir (Tap In/Tap Out) dan entitlement periode lintas area.
//
// Schema PostgreSQL milik modul ini: parking
// Mulai dipakai: go-live Kabupaten Malang (S2)
//
// Aturan batas modul (lihat AGENTS.md): modul lain hanya memanggil API publik
// paket ini, tidak pernah membaca tabel schema parking secara langsung.
package parking
