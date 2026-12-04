-- Park-On backend in-house: migrasi awal (v0.1, usulan)
-- Target: PostgreSQL 18 (memakai uuidv7() bawaan). Format: goose.
--
-- Prinsip:
--   * Satu schema PostgreSQL per modul backend. Modul hanya membaca tabelnya sendiri;
--     FK lintas modul hanya ke master data (org, registry) yang stabil.
--   * Semua tabel operasional punya tenant_id + Row-Level Security (fail-closed:
--     jika app.tenant_id tidak di-set, tidak ada baris yang terlihat).
--   * FK komposit (tenant_id, id) supaya data tidak bisa menunjuk ke tenant lain.
--   * Uang = bigint rupiah. Ledger append-only. Idempotensi lewat client_txn_id / idempotency_key.
--   * ID = UUIDv7 (bisa dibuat di HP jukir saat offline).
--
-- Peran database (dibuat terpisah oleh DBA, lihat bagian akhir):
--   parkon_app      : dipakai API dan worker, tunduk pada RLS
--   parkon_platform : Super Admin / job lintas tenant, BYPASSRLS

-- +goose Up

CREATE EXTENSION IF NOT EXISTS btree_gist;   -- exclusion constraint entitlement
CREATE EXTENSION IF NOT EXISTS pgcrypto;     -- digest/hmac jika dibutuhkan di SQL

CREATE SCHEMA app;          -- fungsi bantu
CREATE SCHEMA org;          -- tenant, grup area, lokasi
CREATE SCHEMA iam;          -- pengguna, peran, perangkat
CREATE SCHEMA workforce;    -- jukir, penempatan, presensi, setoran
CREATE SCHEMA registry;     -- kendaraan (plat) dan kartu
CREATE SCHEMA tariff;       -- katalog tarif berversi
CREATE SCHEMA wallet;       -- akun saldo per plat + ledger
CREATE SCHEMA payment;      -- pembayaran tunai/QRIS/VA + webhook
CREATE SCHEMA parking;      -- sesi parkir + entitlement periode
CREATE SCHEMA ticket;       -- karcis QR cetak (Batu, tahap 2)
CREATE SCHEMA sync;         -- idempotensi perintah dari perangkat
CREATE SCHEMA integration;  -- event untuk ERP / webhook keluar
CREATE SCHEMA audit;        -- jejak audit

-- ---------------------------------------------------------------------------
-- app: fungsi bantu
-- ---------------------------------------------------------------------------

-- +goose StatementBegin
CREATE FUNCTION app.current_tenant() RETURNS uuid
LANGUAGE sql STABLE AS $$
  SELECT nullif(current_setting('app.tenant_id', true), '')::uuid
$$;
-- +goose StatementEnd

-- Normalisasi plat: huruf besar, tanpa spasi/tanda baca. "n 1234 ab" -> "N1234AB"
-- +goose StatementBegin
CREATE FUNCTION app.normalize_plate(raw text) RETURNS text
LANGUAGE sql IMMUTABLE PARALLEL SAFE AS $$
  SELECT upper(regexp_replace(raw, '[^A-Za-z0-9]', '', 'g'))
$$;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE FUNCTION app.forbid_mutation() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
  RAISE EXCEPTION '% pada %.% tidak diizinkan (append-only)', TG_OP, TG_TABLE_SCHEMA, TG_TABLE_NAME;
END
$$;
-- +goose StatementEnd

-- ---------------------------------------------------------------------------
-- org
-- ---------------------------------------------------------------------------

CREATE TABLE org.tenant (
  id          uuid PRIMARY KEY DEFAULT uuidv7(),
  code        varchar(5)  NOT NULL UNIQUE CHECK (code ~ '^[A-Z0-9]{3,5}$'),  -- prefiks nomor tiket
  slug        text        NOT NULL UNIQUE CHECK (slug ~ '^[a-z0-9-]{3,40}$'),
  name        text        NOT NULL,
  timezone    text        NOT NULL DEFAULT 'Asia/Jakarta',
  status      text        NOT NULL DEFAULT 'onboarding'
              CHECK (status IN ('onboarding', 'active', 'suspended')),
  settings    jsonb       NOT NULL DEFAULT '{}',   -- radius absensi, auto-checkout, grace hours, fitur
  created_at  timestamptz NOT NULL DEFAULT now()
);

-- Grup area = cakupan periode lintas area dan cakupan karcis QR
CREATE TABLE org.area_group (
  id          uuid PRIMARY KEY DEFAULT uuidv7(),
  tenant_id   uuid NOT NULL REFERENCES org.tenant (id),
  code        text NOT NULL,
  name        text NOT NULL,
  created_at  timestamptz NOT NULL DEFAULT now(),
  UNIQUE (tenant_id, code),
  UNIQUE (tenant_id, id)
);

CREATE TABLE org.location (
  id             uuid PRIMARY KEY DEFAULT uuidv7(),
  tenant_id      uuid NOT NULL REFERENCES org.tenant (id),
  area_group_id  uuid,
  code           text NOT NULL,                    -- mis. LOC-ALUNALUN
  name           text NOT NULL,
  kind           text NOT NULL CHECK (kind IN ('tju', 'kantong', 'gedung')),
  capacity_2w    integer NOT NULL DEFAULT 0 CHECK (capacity_2w >= 0),
  capacity_4w    integer NOT NULL DEFAULT 0 CHECK (capacity_4w >= 0),
  status         text NOT NULL DEFAULT 'active' CHECK (status IN ('active', 'inactive', 'maintenance')),
  lat            numeric(9, 6),
  lng            numeric(9, 6),
  geofence_m     integer NOT NULL DEFAULT 100 CHECK (geofence_m > 0),
  created_at     timestamptz NOT NULL DEFAULT now(),
  UNIQUE (tenant_id, code),
  UNIQUE (tenant_id, id),
  FOREIGN KEY (tenant_id, area_group_id) REFERENCES org.area_group (tenant_id, id)
);

-- ---------------------------------------------------------------------------
-- iam
-- ---------------------------------------------------------------------------

-- Pengguna web admin dan jukir. Global karena satu akun bisa memegang beberapa tenant.
CREATE TABLE iam.app_user (
  id               uuid PRIMARY KEY DEFAULT uuidv7(),
  email            text UNIQUE,
  phone            text UNIQUE,                       -- E.164, mis. +6281234567890
  full_name        text NOT NULL,
  password_hash    text,                              -- argon2id
  is_platform_admin boolean NOT NULL DEFAULT false,
  failed_attempts  integer NOT NULL DEFAULT 0,
  locked_until     timestamptz,
  status           text NOT NULL DEFAULT 'active' CHECK (status IN ('active', 'disabled')),
  created_at       timestamptz NOT NULL DEFAULT now(),
  CHECK (email IS NOT NULL OR phone IS NOT NULL)
);

CREATE TABLE iam.membership (
  user_id     uuid NOT NULL REFERENCES iam.app_user (id),
  tenant_id   uuid NOT NULL REFERENCES org.tenant (id),
  role        text NOT NULL CHECK (role IN ('tenant_admin', 'ops_admin', 'supervisor', 'finance', 'jukir')),
  created_at  timestamptz NOT NULL DEFAULT now(),
  PRIMARY KEY (user_id, tenant_id, role)
);

-- HP jukir terdaftar. public_key Ed25519 dipakai untuk menandatangani karcis saat offline.
CREATE TABLE iam.device (
  id             uuid PRIMARY KEY DEFAULT uuidv7(),
  tenant_id      uuid NOT NULL REFERENCES org.tenant (id),
  label          text NOT NULL,
  platform       text NOT NULL DEFAULT 'android',
  public_key     bytea CHECK (public_key IS NULL OR length(public_key) = 32),
  status         text NOT NULL DEFAULT 'active' CHECK (status IN ('active', 'revoked')),
  last_seen_at   timestamptz,
  last_sync_at   timestamptz,
  registered_at  timestamptz NOT NULL DEFAULT now(),
  revoked_at     timestamptz,
  UNIQUE (tenant_id, id)
);

CREATE TABLE iam.refresh_token (
  id          uuid PRIMARY KEY DEFAULT uuidv7(),
  user_id     uuid NOT NULL REFERENCES iam.app_user (id),
  device_id   uuid REFERENCES iam.device (id),
  token_hash  bytea NOT NULL UNIQUE,
  expires_at  timestamptz NOT NULL,
  revoked_at  timestamptz,
  created_at  timestamptz NOT NULL DEFAULT now()
);

-- ---------------------------------------------------------------------------
-- workforce
-- ---------------------------------------------------------------------------

CREATE TABLE workforce.employee (
  id          uuid PRIMARY KEY DEFAULT uuidv7(),
  tenant_id   uuid NOT NULL REFERENCES org.tenant (id),
  user_id     uuid UNIQUE REFERENCES iam.app_user (id),   -- akun login app jukir
  full_name   text NOT NULL,
  nik_enc     bytea,                                      -- NIK terenkripsi di aplikasi
  phone       text,
  photo_key   text,
  position    text NOT NULL DEFAULT 'jukir' CHECK (position IN ('manager_ops', 'supervisor', 'jukir', 'valet')),
  joined_on   date,
  status      text NOT NULL DEFAULT 'active' CHECK (status IN ('active', 'leave', 'inactive')),
  erp_ref     text,                                       -- ID karyawan di ERP (tahap 3)
  created_at  timestamptz NOT NULL DEFAULT now(),
  UNIQUE (tenant_id, id)
);

CREATE TABLE workforce.placement (
  id           uuid PRIMARY KEY DEFAULT uuidv7(),
  tenant_id    uuid NOT NULL,
  employee_id  uuid NOT NULL,
  location_id  uuid NOT NULL,
  shift_start  time NOT NULL,          -- Pagi 06:00, Sore 14:00 (Manual V2)
  shift_end    time NOT NULL,
  valid_from   date NOT NULL,
  valid_to     date,
  created_at   timestamptz NOT NULL DEFAULT now(),
  FOREIGN KEY (tenant_id, employee_id) REFERENCES workforce.employee (tenant_id, id),
  FOREIGN KEY (tenant_id, location_id) REFERENCES org.location (tenant_id, id),
  CHECK (valid_to IS NULL OR valid_to >= valid_from)
);
CREATE INDEX ON workforce.placement (tenant_id, employee_id, valid_from);

CREATE TABLE workforce.attendance (
  id             uuid PRIMARY KEY,          -- dibuat di HP (UUIDv7)
  tenant_id      uuid NOT NULL,
  employee_id    uuid NOT NULL,
  location_id    uuid NOT NULL,
  device_id      uuid NOT NULL,
  clock_in_at    timestamptz NOT NULL,
  clock_out_at   timestamptz,
  lat            numeric(9, 6),
  lng            numeric(9, 6),
  distance_m     integer,
  within_radius  boolean NOT NULL,
  auto_closed    boolean NOT NULL DEFAULT false,
  created_at     timestamptz NOT NULL DEFAULT now(),
  FOREIGN KEY (tenant_id, employee_id) REFERENCES workforce.employee (tenant_id, id),
  FOREIGN KEY (tenant_id, location_id) REFERENCES org.location (tenant_id, id),
  FOREIGN KEY (tenant_id, device_id) REFERENCES iam.device (tenant_id, id)
);
CREATE INDEX ON workforce.attendance (tenant_id, employee_id, clock_in_at DESC);

-- Setoran tunai per petugas per hari kerja
CREATE TABLE workforce.cash_deposit (
  id               uuid PRIMARY KEY DEFAULT uuidv7(),
  tenant_id        uuid NOT NULL,
  employee_id      uuid NOT NULL,
  location_id      uuid NOT NULL,
  business_date    date NOT NULL,
  expected_amount  bigint NOT NULL CHECK (expected_amount >= 0),  -- dihitung dari payment tunai
  received_amount  bigint NOT NULL CHECK (received_amount >= 0),
  received_by      uuid REFERENCES iam.app_user (id),
  status           text NOT NULL DEFAULT 'submitted' CHECK (status IN ('submitted', 'verified', 'disputed')),
  note             text,
  created_at       timestamptz NOT NULL DEFAULT now(),
  FOREIGN KEY (tenant_id, employee_id) REFERENCES workforce.employee (tenant_id, id),
  FOREIGN KEY (tenant_id, location_id) REFERENCES org.location (tenant_id, id),
  UNIQUE (tenant_id, employee_id, location_id, business_date)
);

-- ---------------------------------------------------------------------------
-- registry: kendaraan (plat) dan kartu
-- ---------------------------------------------------------------------------

-- Plat hanya dibuat oleh petugas lewat app jukir (validasi di lapangan).
CREATE TABLE registry.vehicle (
  id                       uuid PRIMARY KEY,          -- dibuat di HP (UUIDv7)
  tenant_id                uuid NOT NULL,
  plate_raw                text NOT NULL,             -- seperti diketik petugas
  plate_no                 text NOT NULL GENERATED ALWAYS AS (app.normalize_plate(plate_raw)) STORED,
  vehicle_type             text NOT NULL CHECK (vehicle_type IN ('motor', 'mobil', 'truk_bus')),
  owner_phone_enc          bytea,                     -- nomor HP pemilik, opsional, terenkripsi
  owner_phone_hmac         bytea,                     -- HMAC nomor HP untuk login OTP aplikasi pengguna
  photo_key                text NOT NULL,             -- foto kendaraan + plat saat validasi
  registered_by_employee   uuid NOT NULL,
  registered_at_location   uuid NOT NULL,
  registered_device        uuid NOT NULL,
  status                   text NOT NULL DEFAULT 'active' CHECK (status IN ('active', 'disputed', 'inactive')),
  created_at               timestamptz NOT NULL DEFAULT now(),
  UNIQUE (tenant_id, id),
  CHECK (plate_no ~ '^[A-Z]{1,2}[0-9]{1,4}[A-Z]{0,3}$'),
  FOREIGN KEY (tenant_id, registered_by_employee) REFERENCES workforce.employee (tenant_id, id),
  FOREIGN KEY (tenant_id, registered_at_location) REFERENCES org.location (tenant_id, id),
  FOREIGN KEY (tenant_id, registered_device) REFERENCES iam.device (tenant_id, id)
);
-- Satu plat aktif per tenant. Sengketa plat ditangani admin (status 'disputed').
CREATE UNIQUE INDEX vehicle_plate_active_uq ON registry.vehicle (tenant_id, plate_no) WHERE status <> 'inactive';
CREATE INDEX ON registry.vehicle (owner_phone_hmac) WHERE owner_phone_hmac IS NOT NULL;

CREATE TABLE registry.card (
  id            uuid PRIMARY KEY DEFAULT uuidv7(),
  tenant_id     uuid NOT NULL REFERENCES org.tenant (id),
  uid_hex       text NOT NULL CHECK (uid_hex ~ '^[0-9A-F]{8,20}$'),
  card_type     text NOT NULL DEFAULT 'customer' CHECK (card_type IN ('customer', 'jukir', 'supervisor')),
  status        text NOT NULL DEFAULT 'ready' CHECK (status IN ('ready', 'assigned', 'blocked', 'lost')),
  vehicle_id    uuid,
  batch_code    text,
  assigned_at   timestamptz,
  assigned_by   uuid,                 -- employee
  blocked_at    timestamptz,
  block_reason  text,
  created_at    timestamptz NOT NULL DEFAULT now(),
  UNIQUE (tenant_id, uid_hex),
  UNIQUE (tenant_id, id),
  FOREIGN KEY (tenant_id, vehicle_id) REFERENCES registry.vehicle (tenant_id, id),
  FOREIGN KEY (tenant_id, assigned_by) REFERENCES workforce.employee (tenant_id, id),
  CHECK (card_type <> 'customer' OR status <> 'assigned' OR vehicle_id IS NOT NULL)
);
-- Aturan saat ini: satu kartu pelanggan aktif per plat. Hapus index ini jika
-- nanti satu plat boleh punya beberapa kartu (kendaraan keluarga/dinas, masih TODO).
CREATE UNIQUE INDEX card_one_active_per_vehicle_uq
  ON registry.card (vehicle_id) WHERE status = 'assigned' AND card_type = 'customer';

-- ---------------------------------------------------------------------------
-- tariff: katalog berversi. Versi lama tidak pernah dihapus atau diubah.
-- ---------------------------------------------------------------------------

CREATE TABLE tariff.plan (
  id                 uuid PRIMARY KEY DEFAULT uuidv7(),
  tenant_id          uuid NOT NULL REFERENCES org.tenant (id),
  code               text NOT NULL,                -- mis. MOTOR-FLAT
  version            integer NOT NULL CHECK (version > 0),
  name               text NOT NULL,
  vehicle_type       text NOT NULL CHECK (vehicle_type IN ('motor', 'mobil', 'truk_bus')),
  scheme             text NOT NULL CHECK (scheme IN ('flat', 'progressive', 'period', 'ticket_qr', 'lost_ticket')),
  charge_moment      text NOT NULL DEFAULT 'tap_in' CHECK (charge_moment IN ('tap_in', 'tap_out', 'issue')),
  base_amount        bigint NOT NULL CHECK (base_amount >= 0),
  next_hour_amount   bigint CHECK (next_hour_amount >= 0),       -- progresif
  max_daily_amount   bigint CHECK (max_daily_amount >= 0),
  grace_minutes      integer NOT NULL DEFAULT 0 CHECK (grace_minutes >= 0),
  period_minutes     integer CHECK (period_minutes > 0),          -- periode lintas area / masa berlaku karcis
  max_uses           integer CHECK (max_uses > 0),                -- karcis QR: batas pemakaian (TODO aturan Batu)
  params             jsonb NOT NULL DEFAULT '{}',
  valid_from         timestamptz NOT NULL DEFAULT now(),
  valid_to           timestamptz,
  created_by         uuid REFERENCES iam.app_user (id),
  created_at         timestamptz NOT NULL DEFAULT now(),
  UNIQUE (tenant_id, code, version),
  UNIQUE (tenant_id, id),
  CHECK (scheme NOT IN ('period', 'ticket_qr') OR period_minutes IS NOT NULL),
  CHECK (scheme <> 'progressive' OR next_hour_amount IS NOT NULL),
  CHECK (scheme <> 'ticket_qr' OR charge_moment = 'issue')
);

-- Tarif yang berlaku per lokasi per jenis kendaraan (menunjuk kode; versi dipilih menurut waktu)
CREATE TABLE tariff.location_plan (
  tenant_id     uuid NOT NULL,
  location_id   uuid NOT NULL,
  vehicle_type  text NOT NULL CHECK (vehicle_type IN ('motor', 'mobil', 'truk_bus')),
  plan_code     text NOT NULL,
  valid_from    timestamptz NOT NULL DEFAULT now(),
  PRIMARY KEY (tenant_id, location_id, vehicle_type, valid_from),
  FOREIGN KEY (tenant_id, location_id) REFERENCES org.location (tenant_id, id)
);

-- ---------------------------------------------------------------------------
-- payment
-- ---------------------------------------------------------------------------

CREATE TABLE payment.payment (
  id                   uuid PRIMARY KEY,         -- dibuat di HP untuk tunai, di server untuk QRIS/VA
  tenant_id            uuid NOT NULL,
  purpose              text NOT NULL CHECK (purpose IN ('topup', 'card_sale', 'ticket_sale', 'parking')),
  method               text NOT NULL CHECK (method IN ('cash', 'qris', 'va', 'ewallet')),
  amount               bigint NOT NULL CHECK (amount > 0),
  status               text NOT NULL DEFAULT 'pending'
                       CHECK (status IN ('pending', 'paid', 'failed', 'expired', 'refunded')),
  provider             text,                     -- payment gateway, belum dipilih
  provider_ref         text,
  vehicle_id           uuid,
  location_id          uuid,
  collected_by         uuid,                     -- employee, untuk tunai
  idempotency_key      text NOT NULL,
  paid_at              timestamptz,
  created_at           timestamptz NOT NULL DEFAULT now(),
  UNIQUE (tenant_id, idempotency_key),
  UNIQUE (tenant_id, id),
  FOREIGN KEY (tenant_id, vehicle_id) REFERENCES registry.vehicle (tenant_id, id),
  FOREIGN KEY (tenant_id, location_id) REFERENCES org.location (tenant_id, id),
  FOREIGN KEY (tenant_id, collected_by) REFERENCES workforce.employee (tenant_id, id),
  CHECK (method <> 'cash' OR collected_by IS NOT NULL),
  CHECK (status <> 'paid' OR paid_at IS NOT NULL)
);
CREATE UNIQUE INDEX payment_provider_ref_uq ON payment.payment (provider, provider_ref) WHERE provider_ref IS NOT NULL;
CREATE INDEX ON payment.payment (tenant_id, collected_by, created_at) WHERE method = 'cash';

-- Webhook mentah dari payment gateway, disimpan sebelum diproses (audit)
CREATE TABLE payment.webhook_event (
  id               uuid PRIMARY KEY DEFAULT uuidv7(),
  provider         text NOT NULL,
  received_at      timestamptz NOT NULL DEFAULT now(),
  headers          jsonb NOT NULL,
  body             jsonb NOT NULL,
  signature_valid  boolean NOT NULL,
  payment_id       uuid REFERENCES payment.payment (id),
  processed_at     timestamptz,
  error            text
);

-- ---------------------------------------------------------------------------
-- wallet: saldo per plat
-- ---------------------------------------------------------------------------

CREATE TABLE wallet.account (
  id          uuid PRIMARY KEY DEFAULT uuidv7(),
  tenant_id   uuid NOT NULL,
  vehicle_id  uuid NOT NULL UNIQUE,
  balance     bigint NOT NULL DEFAULT 0,   -- boleh negatif hanya akibat transaksi offline; masuk daftar pengecualian
  version     bigint NOT NULL DEFAULT 0,
  updated_at  timestamptz NOT NULL DEFAULT now(),
  UNIQUE (tenant_id, id),
  FOREIGN KEY (tenant_id, vehicle_id) REFERENCES registry.vehicle (tenant_id, id)
);

-- Sumber kebenaran saldo. Koreksi = entri baru, bukan UPDATE.
CREATE TABLE wallet.ledger_entry (
  id               uuid PRIMARY KEY DEFAULT uuidv7(),
  tenant_id        uuid NOT NULL,
  account_id       uuid NOT NULL,
  entry_type       text NOT NULL CHECK (entry_type IN ('topup', 'parking_charge', 'refund', 'correction', 'migration')),
  amount           bigint NOT NULL CHECK (amount <> 0),   -- + kredit, - debit
  balance_after    bigint NOT NULL,
  ref_type         text,                                  -- 'payment' | 'session' | ...
  ref_id           uuid,
  idempotency_key  text NOT NULL,
  reason           text,
  created_by       uuid,                                  -- app_user, untuk koreksi
  approved_by      uuid,
  created_at       timestamptz NOT NULL DEFAULT now(),
  UNIQUE (tenant_id, idempotency_key),
  FOREIGN KEY (tenant_id, account_id) REFERENCES wallet.account (tenant_id, id),
  CHECK (entry_type <> 'correction' OR (reason IS NOT NULL AND approved_by IS NOT NULL)),
  CHECK ((entry_type IN ('parking_charge') AND amount < 0) OR (entry_type IN ('topup', 'refund', 'migration') AND amount > 0) OR entry_type = 'correction')
);
CREATE INDEX ON wallet.ledger_entry (tenant_id, account_id, created_at DESC);
CREATE TRIGGER ledger_entry_append_only BEFORE UPDATE OR DELETE ON wallet.ledger_entry
  FOR EACH ROW EXECUTE FUNCTION app.forbid_mutation();

-- ---------------------------------------------------------------------------
-- ticket: karcis QR cetak (Batu). Tabel dibuat sekarang, API di tahap 2.
-- ---------------------------------------------------------------------------

-- Kunci publik untuk verifikasi tanda tangan karcis. Kunci privat server ada di secret manager.
CREATE TABLE ticket.signing_key (
  kid          text PRIMARY KEY,                  -- key id yang ikut tercetak di karcis
  tenant_id    uuid NOT NULL REFERENCES org.tenant (id),
  kind         text NOT NULL CHECK (kind IN ('server', 'device')),
  device_id    uuid,
  public_key   bytea NOT NULL CHECK (length(public_key) = 32),
  status       text NOT NULL DEFAULT 'active' CHECK (status IN ('active', 'retired', 'revoked')),
  created_at   timestamptz NOT NULL DEFAULT now(),
  retired_at   timestamptz,
  FOREIGN KEY (tenant_id, device_id) REFERENCES iam.device (tenant_id, id),
  CHECK (kind <> 'device' OR device_id IS NOT NULL)
);

CREATE TABLE ticket.ticket (
  id                  uuid PRIMARY KEY,          -- dibuat di HP (UUIDv7), tercetak di QR
  tenant_id           uuid NOT NULL,
  vehicle_id          uuid NOT NULL,
  plate_no            text NOT NULL,             -- snapshot, juga ada di payload QR
  vehicle_type        text NOT NULL,
  area_group_id       uuid NOT NULL,
  tariff_plan_id      uuid NOT NULL,
  price               bigint NOT NULL CHECK (price >= 0),
  valid_from          timestamptz NOT NULL,
  valid_until         timestamptz NOT NULL,
  max_uses            integer,
  use_count           integer NOT NULL DEFAULT 0,
  issued_location_id  uuid NOT NULL,
  issued_by           uuid NOT NULL,             -- employee
  issued_device_id    uuid NOT NULL,
  signing_kid         text NOT NULL REFERENCES ticket.signing_key (kid),
  signature           bytea NOT NULL,
  payment_id          uuid NOT NULL,
  status              text NOT NULL DEFAULT 'active' CHECK (status IN ('active', 'expired', 'void')),
  issued_at           timestamptz NOT NULL,
  synced_at           timestamptz NOT NULL DEFAULT now(),
  UNIQUE (tenant_id, id),
  FOREIGN KEY (tenant_id, vehicle_id) REFERENCES registry.vehicle (tenant_id, id),
  FOREIGN KEY (tenant_id, area_group_id) REFERENCES org.area_group (tenant_id, id),
  FOREIGN KEY (tenant_id, tariff_plan_id) REFERENCES tariff.plan (tenant_id, id),
  FOREIGN KEY (tenant_id, issued_location_id) REFERENCES org.location (tenant_id, id),
  FOREIGN KEY (tenant_id, issued_by) REFERENCES workforce.employee (tenant_id, id),
  FOREIGN KEY (tenant_id, issued_device_id) REFERENCES iam.device (tenant_id, id),
  FOREIGN KEY (tenant_id, payment_id) REFERENCES payment.payment (tenant_id, id),
  CHECK (valid_until > valid_from),
  CHECK (max_uses IS NULL OR use_count <= max_uses)
);
-- Satu plat boleh punya beberapa karcis aktif (karcis hilang -> beli lagi)
CREATE INDEX ON ticket.ticket (tenant_id, vehicle_id) WHERE status = 'active';

-- ---------------------------------------------------------------------------
-- parking: entitlement periode + sesi
-- ---------------------------------------------------------------------------

-- Hak parkir periode lintas area (status periode di server, bukan di chip)
CREATE TABLE parking.entitlement (
  id                 uuid PRIMARY KEY DEFAULT uuidv7(),
  tenant_id          uuid NOT NULL,
  vehicle_id         uuid NOT NULL,
  area_group_id      uuid NOT NULL,
  source             text NOT NULL CHECK (source IN ('session', 'ticket')),
  source_session_id  uuid,
  source_ticket_id   uuid,
  valid_from         timestamptz NOT NULL,
  valid_until        timestamptz NOT NULL,
  created_at         timestamptz NOT NULL DEFAULT now(),
  UNIQUE (tenant_id, id),
  FOREIGN KEY (tenant_id, vehicle_id) REFERENCES registry.vehicle (tenant_id, id),
  FOREIGN KEY (tenant_id, area_group_id) REFERENCES org.area_group (tenant_id, id),
  FOREIGN KEY (tenant_id, source_ticket_id) REFERENCES ticket.ticket (tenant_id, id),
  CHECK (valid_until > valid_from),
  CHECK ((source = 'session') = (source_session_id IS NOT NULL)),
  CHECK ((source = 'ticket') = (source_ticket_id IS NOT NULL)),
  -- Periode kartu tidak boleh tumpang tindih untuk plat + grup area yang sama.
  -- Karcis QR dikecualikan: satu plat boleh punya beberapa karcis aktif.
  EXCLUDE USING gist (vehicle_id WITH =, area_group_id WITH =, tstzrange(valid_from, valid_until) WITH &&)
    WHERE (source = 'session')
);

-- Sesi parkir: tabel terpanas, dipartisi per bulan menurut started_at.
CREATE TABLE parking.session (
  id                  uuid NOT NULL,            -- dibuat di HP (UUIDv7)
  tenant_id           uuid NOT NULL,
  location_id         uuid NOT NULL,
  media               text NOT NULL CHECK (media IN ('card', 'ticket', 'cash')),
  vehicle_id          uuid,                     -- null untuk tunai tanpa plat terdaftar
  plate_no            text,                     -- snapshot
  vehicle_type        text NOT NULL CHECK (vehicle_type IN ('motor', 'mobil', 'truk_bus')),
  card_id             uuid,
  ticket_id           uuid,
  entitlement_id      uuid,                     -- jika gratis karena periode / karcis
  tariff_plan_id      uuid NOT NULL,
  charge_moment       text NOT NULL CHECK (charge_moment IN ('tap_in', 'tap_out', 'issue')),
  charged_amount      bigint NOT NULL DEFAULT 0 CHECK (charged_amount >= 0),
  ledger_entry_id     uuid,                     -- jika dipotong dari saldo
  payment_id          uuid,                     -- jika tunai / QRIS
  status              text NOT NULL DEFAULT 'active'
                      CHECK (status IN ('active', 'closed', 'auto_closed', 'corrected')),
  started_at          timestamptz NOT NULL,
  ended_at            timestamptz,
  opened_by           uuid NOT NULL,            -- employee
  closed_by           uuid,
  opened_device       uuid NOT NULL,
  closed_device       uuid,
  offline             boolean NOT NULL DEFAULT false,  -- diputuskan di HP saat offline
  exception           text,                     -- mis. 'insufficient_balance_offline'
  synced_at           timestamptz NOT NULL DEFAULT now(),
  PRIMARY KEY (id, started_at),
  FOREIGN KEY (tenant_id, location_id) REFERENCES org.location (tenant_id, id),
  FOREIGN KEY (tenant_id, vehicle_id) REFERENCES registry.vehicle (tenant_id, id),
  FOREIGN KEY (tenant_id, card_id) REFERENCES registry.card (tenant_id, id),
  FOREIGN KEY (tenant_id, ticket_id) REFERENCES ticket.ticket (tenant_id, id),
  FOREIGN KEY (tenant_id, entitlement_id) REFERENCES parking.entitlement (tenant_id, id),
  FOREIGN KEY (tenant_id, tariff_plan_id) REFERENCES tariff.plan (tenant_id, id),
  CHECK (media <> 'card' OR (card_id IS NOT NULL AND vehicle_id IS NOT NULL)),
  CHECK (media <> 'ticket' OR ticket_id IS NOT NULL),
  CHECK (ended_at IS NULL OR ended_at >= started_at)
) PARTITION BY RANGE (started_at);

CREATE INDEX ON parking.session (tenant_id, location_id, started_at DESC);
CREATE INDEX ON parking.session (tenant_id, vehicle_id, started_at DESC) WHERE vehicle_id IS NOT NULL;
CREATE INDEX ON parking.session (tenant_id, location_id) WHERE status = 'active';

-- Buat partisi bulanan. Dipanggil di sini dan oleh job worker setiap bulan.
-- +goose StatementBegin
CREATE FUNCTION parking.ensure_session_partitions(from_month date, months integer) RETURNS void
LANGUAGE plpgsql AS $$
DECLARE
  m date := date_trunc('month', from_month)::date;
  part text;
BEGIN
  FOR i IN 0 .. months - 1 LOOP
    part := format('session_%s', to_char(m, 'YYYYMM'));
    IF to_regclass('parking.' || part) IS NULL THEN
      EXECUTE format(
        'CREATE TABLE parking.%I PARTITION OF parking.session FOR VALUES FROM (%L) TO (%L)',
        part, m::timestamptz, (m + interval '1 month')::timestamptz);
    END IF;
    m := (m + interval '1 month')::date;
  END LOOP;
END
$$;
-- +goose StatementEnd

SELECT parking.ensure_session_partitions(date '2026-12-01', 13);   -- Des 2026 s.d. Des 2027
CREATE TABLE parking.session_default PARTITION OF parking.session DEFAULT;

-- ---------------------------------------------------------------------------
-- sync: idempotensi semua perintah dari perangkat (tap, scan, daftar, terbit karcis, tunai)
-- ---------------------------------------------------------------------------

CREATE TABLE sync.command_log (
  client_txn_id  uuid PRIMARY KEY,
  tenant_id      uuid NOT NULL,
  device_id      uuid NOT NULL,
  command        text NOT NULL CHECK (command IN (
                   'register_vehicle', 'assign_card', 'topup_cash', 'tap_in', 'tap_out',
                   'issue_ticket', 'scan_ticket', 'clock_in', 'clock_out', 'cash_sale')),
  occurred_at    timestamptz NOT NULL,          -- waktu di HP
  received_at    timestamptz NOT NULL DEFAULT now(),
  status         text NOT NULL CHECK (status IN ('applied', 'rejected', 'exception')),
  result         jsonb NOT NULL,                -- balasan yang dikirim ulang jika perintah dikirim dua kali
  FOREIGN KEY (tenant_id, device_id) REFERENCES iam.device (tenant_id, id)
);
CREATE INDEX ON sync.command_log (tenant_id, device_id, received_at DESC);

-- ---------------------------------------------------------------------------
-- integration: event untuk ERP (outbox). Ditulis dalam transaksi yang sama dengan datanya.
-- ---------------------------------------------------------------------------

CREATE TABLE integration.event (
  id              uuid PRIMARY KEY DEFAULT uuidv7(),
  tenant_id       uuid NOT NULL REFERENCES org.tenant (id),
  event_type      text NOT NULL,      -- mis. parking.session.closed
  event_version   integer NOT NULL DEFAULT 1,
  aggregate_type  text NOT NULL,
  aggregate_id    uuid NOT NULL,
  payload         jsonb NOT NULL,
  occurred_at     timestamptz NOT NULL DEFAULT now(),
  published_at    timestamptz
);
CREATE INDEX event_unpublished_idx ON integration.event (id) WHERE published_at IS NULL;

-- ---------------------------------------------------------------------------
-- audit
-- ---------------------------------------------------------------------------

CREATE TABLE audit.log (
  id               uuid PRIMARY KEY DEFAULT uuidv7(),
  tenant_id        uuid REFERENCES org.tenant (id),
  actor_user_id    uuid REFERENCES iam.app_user (id),
  actor_device_id  uuid REFERENCES iam.device (id),
  support_session  boolean NOT NULL DEFAULT false,
  action           text NOT NULL,
  entity_type      text NOT NULL,
  entity_id        uuid,
  before           jsonb,
  after            jsonb,
  ip               inet,
  at               timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX ON audit.log (tenant_id, entity_type, entity_id);
CREATE TRIGGER audit_log_append_only BEFORE UPDATE OR DELETE ON audit.log
  FOR EACH ROW EXECUTE FUNCTION app.forbid_mutation();

-- ---------------------------------------------------------------------------
-- Row-Level Security: setiap tabel ber-tenant_id hanya menampilkan baris tenant aktif.
-- API menjalankan `SET LOCAL app.tenant_id = '<uuid>'` di awal setiap transaksi.
-- ---------------------------------------------------------------------------

-- +goose StatementBegin
DO $$
DECLARE r record;
BEGIN
  FOR r IN
    SELECT c.table_schema, c.table_name
    FROM information_schema.columns c
    JOIN pg_class pc ON pc.relname = c.table_name
    JOIN pg_namespace pn ON pn.oid = pc.relnamespace AND pn.nspname = c.table_schema
    WHERE c.column_name = 'tenant_id'
      AND c.table_schema IN ('org', 'iam', 'workforce', 'registry', 'tariff', 'wallet',
                             'payment', 'parking', 'ticket', 'sync', 'integration', 'audit')
      AND pc.relkind IN ('r', 'p')
      AND NOT pc.relispartition
  LOOP
    EXECUTE format('ALTER TABLE %I.%I ENABLE ROW LEVEL SECURITY', r.table_schema, r.table_name);
    EXECUTE format(
      'CREATE POLICY tenant_isolation ON %I.%I USING (tenant_id = app.current_tenant()) WITH CHECK (tenant_id = app.current_tenant())',
      r.table_schema, r.table_name);
  END LOOP;
END
$$;
-- +goose StatementEnd

-- +goose Down
DROP SCHEMA IF EXISTS audit, integration, sync, ticket, parking, payment, wallet, tariff,
  registry, workforce, iam, org, app CASCADE;

-- ---------------------------------------------------------------------------
-- Dijalankan sekali oleh DBA (bukan bagian migrasi otomatis):
--
--   CREATE ROLE parkon_app LOGIN PASSWORD '...';
--   CREATE ROLE parkon_platform LOGIN BYPASSRLS PASSWORD '...';
--   GRANT USAGE ON SCHEMA app, org, iam, workforce, registry, tariff, wallet, payment,
--         parking, ticket, sync, integration, audit TO parkon_app, parkon_platform;
--   GRANT SELECT, INSERT, UPDATE ON ALL TABLES IN SCHEMA <schema di atas> TO parkon_app;
--   REVOKE UPDATE ON wallet.ledger_entry, audit.log FROM parkon_app;
--   -- Pemilik tabel (role migrasi) tidak dipakai aplikasi, supaya RLS selalu berlaku.
-- ---------------------------------------------------------------------------
