// Package payment mengelola pembayaran tunai, QRIS, VA, e-wallet, dan webhook payment gateway.
//
// Schema PostgreSQL milik modul ini: payment
// Mulai dipakai: go-live Kabupaten Malang (S3)
//
// Aturan batas modul (lihat AGENTS.md): modul lain hanya memanggil API publik
// paket ini, tidak pernah membaca tabel schema payment secara langsung.
package payment
