# Panduan untuk AI agent dan engineer

Berlaku untuk semua AI coding agent (Claude, Codex, Gemini, Copilot, dll.) dan anggota tim.
Bahasa dokumentasi dan komentar kode: Indonesia. Nama identifier kode: Inggris.

## Konteks produk

- Park-On: sistem parkir digital multi-tenant (pemerintah daerah dan operator parkir).
- Go-live pertama Kabupaten Malang (asumsi akhir Maret 2027), lalu Kota Batu (April 2027, dengan karcis QR cetak tanpa kartu).
- Knowledge base produk: repo `bayuleo/PARK-ON`. Baca dokumen aturan bisnis di sana sebelum mengubah logika tarif, saldo, atau karcis.
- Desain backend v0.1: https://claude.ai/artifact/QfhoXpjUXdowNz9LaVqY2v

## Aturan bisnis yang mengikat kode

- Plat (nomor polisi) hanya dibuat oleh petugas lewat app jukir. Aplikasi pengguna tidak boleh menambah plat.
- Saldo melekat per plat, bukan per akun. Kartu dan karcis QR adalah media yang menunjuk ke plat.
- Nomor HP pemilik opsional.
- Karcis QR (Batu) terikat plat, tidak bisa dicetak ulang; karcis hilang = beli lagi.
- Momen potong saldo (Tap In, Tap Out, atau periode lintas area) adalah pengaturan tarif per lokasi, bukan kode.

## Arsitektur

- Modular monolith Go. Satu binary `parkon` dengan mode `api`, `worker`, `migrate`.
- Setiap modul di `internal/<modul>` memiliki satu schema PostgreSQL dengan nama sama.
- **Batas modul:** modul hanya membaca/menulis schema miliknya. Butuh data modul lain → panggil API publik paket modul itu. Dilarang mengimpor `internal/<modul-lain>/store`. Dicek oleh `scripts/check-module-boundaries.sh` di CI.
- `internal/platform` berisi infrastruktur bersama (auth, config, db, dbx, geo, httpx, ids, logx, tenant), bukan logika bisnis.
- Modul bergantung pada interface `internal/platform/dbx`, bukan driver. Hanya `internal/platform/db` yang boleh mengimpor pgx.
- Fungsi lintas modul yang harus ikut transaksi pemanggil menerima `dbx.Tx` (contoh: `iam.CreateAccount`, `org.LocationInTx`, `org.Policy`).
- Penolakan yang diharapkan dikembalikan sebagai `*httpx.APIError` (`httpx.Unprocessable`, `httpx.Conflict`, ...); error lain menjadi 500 dan dicatat di log.
- Saat scan UUID ke `string`, cast di SQL (`id::text`) supaya tidak bergantung pada perilaku driver.
- Routing memakai `http.ServeMux` standar. Jangan menambah framework HTTP tanpa keputusan tertulis.

## Tarif

- Tarif berversi: versi lama tidak pernah diubah atau dihapus; perubahan = versi baru dengan `valid_from` di masa depan atau sekarang (tidak boleh mundur). Versi sebelumnya otomatis berhenti saat versi baru mulai.
- Sesi memakai versi tarif yang berlaku **saat kendaraan masuk** (`tariff.Resolve(..., enteredAt)`), dan mencatat `tariff_plan_id`.
- Perhitungan biaya hanya lewat `tariff.Calculate` (fungsi murni, diuji). Jangan menghitung biaya di modul lain.
- Angka tarif di test adalah contoh, bukan tarif resmi; tarif resmi dari perda/SK tiap daerah.

## Database

- PostgreSQL 18. Migrasi di `db/migrations`, format goose, tertanam di binary.
- **Jangan pernah mengubah migrasi yang sudah di-merge ke `main`.** Buat file migrasi baru. Perubahan yang merusak kompatibilitas memakai pola expand-contract.
- Semua query data operasional lewat `db.InTenantTx`, yang menyetel `app.tenant_id` untuk Row-Level Security. Aplikasi terhubung sebagai `parkon_app` (tunduk RLS); migrasi sebagai pemilik.
- Tabel baru yang menyimpan data tenant wajib punya `tenant_id`, `UNIQUE (tenant_id, id)`, FK komposit ke tabel lain, dan policy RLS.
- Uang: `bigint` rupiah. Tidak ada float untuk uang.
- `wallet.ledger_entry` dan `audit.log` append-only. Koreksi saldo = entri baru dengan alasan dan penyetuju.
- ID: UUIDv7. Baris yang lahir di HP jukir memakai ID dari HP.
- Setiap perintah dari HP membawa `client_txn_id`; proses harus idempoten (lihat `sync.command_log`).
- Perubahan penting menulis `integration.event` di transaksi yang sama (outbox), untuk ERP di tahap 3.

## API

- Kontrak di `api/openapi.yaml`. Ubah spec dulu, baru handler.
- Format error tunggal: `{"code", "message", "request_id"}`. `code` stabil dan dipakai klien.
- Penolakan bisnis pada perintah lapangan (saldo kurang, kartu diblokir) dibalas 200 dengan `outcome`, supaya app jukir tidak mengulang perintah.

## Perintah

```
make test          # unit test
make vet           # go vet
make boundaries    # cek batas modul
make build         # bin/parkon
PARKON_TEST_DATABASE_URL=... make test-db   # test dengan PostgreSQL asli
```

Dev server kantor: lihat README bagian "Dev server kantor".

## Autentikasi

- Token akses JWT EdDSA 15 menit (`PARKON_JWT_SEED`), refresh token acak 30 hari disimpan sebagai hash dan dirotasi setiap dipakai.
- Password: PBKDF2-SHA256 600.000 iterasi (library standar). Terkunci 15 menit setelah 5 kali salah (Manual V2).
- Web admin login dengan email/nomor HP; app jukir login dengan nomor HP di perangkat terdaftar (`/v1/field/login`). Akun jukir tidak bisa login ke web admin.
- Perangkat jukir: admin membuat perangkat (kode enrollment 24 jam, sekali pakai) -> app mengirim kode + kunci publik Ed25519.
- Pencarian sebelum tenant diketahui memakai fungsi SECURITY DEFINER yang sempit (`iam.device_by_enrollment`, `iam.active_device_tenant`) dan policy `membership_self_read`, bukan role yang melewati RLS.

## Keamanan

- Tidak ada password, token, atau kunci di repo. `.env*` diabaikan git kecuali `.env.example`.
- NIK, foto STNK, dan nomor HP pemilik disimpan terenkripsi di aplikasi sebelum masuk database.
- Kunci privat penandatangan karcis QR hanya di secret manager, tidak di database.
