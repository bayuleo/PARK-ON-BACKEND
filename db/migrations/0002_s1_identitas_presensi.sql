-- S1: login, pendaftaran (enrollment) HP jukir, presensi.
-- +goose Up

-- ID pengguna aktif untuk transaksi login (dibaca policy RLS di bawah).
-- +goose StatementBegin
CREATE FUNCTION app.current_user_id() RETURNS uuid
LANGUAGE sql STABLE AS $$
  SELECT nullif(current_setting('app.user_id', true), '')::uuid
$$;
-- +goose StatementEnd

-- Saat login, tenant belum diketahui. Pengguna boleh membaca keanggotaannya sendiri
-- di semua tenant, supaya API bisa memilih tenant. Policy RLS bersifat OR (permissive).
CREATE POLICY membership_self_read ON iam.membership
  FOR SELECT USING (user_id = app.current_user_id());

-- ---------------------------------------------------------------------------
-- Perangkat: admin mendaftarkan HP -> dapat kode enrollment -> app jukir mengirim kode
-- + kunci publik Ed25519 -> perangkat aktif.
-- ---------------------------------------------------------------------------
ALTER TABLE iam.device DROP CONSTRAINT device_status_check;
ALTER TABLE iam.device ADD CONSTRAINT device_status_check CHECK (status IN ('pending', 'active', 'revoked'));
ALTER TABLE iam.device ALTER COLUMN status SET DEFAULT 'pending';
ALTER TABLE iam.device
  ADD COLUMN enrollment_code_hash   bytea UNIQUE,
  ADD COLUMN enrollment_expires_at  timestamptz,
  ADD COLUMN enrolled_at            timestamptz,
  ADD COLUMN created_by             uuid REFERENCES iam.app_user (id),
  ADD CONSTRAINT device_active_has_key CHECK (status <> 'active' OR public_key IS NOT NULL),
  ADD CONSTRAINT device_pending_has_code CHECK (status <> 'pending' OR enrollment_code_hash IS NOT NULL);

-- Refresh token membawa tenant tempat token dikeluarkan.
-- Tabel ini sengaja tanpa RLS: dicari berdasarkan hash token, sebelum tenant diketahui.
ALTER TABLE iam.refresh_token ADD COLUMN tenant_id uuid REFERENCES org.tenant (id);
CREATE INDEX ON iam.refresh_token (device_id) WHERE revoked_at IS NULL;

-- Fungsi sempit yang melewati RLS (SECURITY DEFINER) untuk dua pencarian sebelum
-- tenant diketahui. Hanya mengembalikan kolom yang dibutuhkan.
-- +goose StatementBegin
CREATE FUNCTION iam.device_by_enrollment(code_hash bytea)
RETURNS TABLE (device_id uuid, tenant_id uuid, status text, expires_at timestamptz)
LANGUAGE sql STABLE SECURITY DEFINER SET search_path = pg_catalog AS $$
  SELECT d.id, d.tenant_id, d.status, d.enrollment_expires_at
  FROM iam.device d
  WHERE d.enrollment_code_hash = code_hash
$$;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE FUNCTION iam.active_device_tenant(p_device uuid) RETURNS uuid
LANGUAGE sql STABLE SECURITY DEFINER SET search_path = pg_catalog AS $$
  SELECT d.tenant_id FROM iam.device d WHERE d.id = p_device AND d.status = 'active'
$$;
-- +goose StatementEnd

REVOKE ALL ON FUNCTION iam.device_by_enrollment(bytea), iam.active_device_tenant(uuid) FROM PUBLIC;

-- ---------------------------------------------------------------------------
-- Presensi: satu presensi terbuka per petugas, data clock-out terpisah.
-- ---------------------------------------------------------------------------
ALTER TABLE workforce.attendance
  ADD COLUMN placement_id             uuid REFERENCES workforce.placement (id),
  ADD COLUMN clock_out_lat            numeric(9, 6),
  ADD COLUMN clock_out_lng            numeric(9, 6),
  ADD COLUMN clock_out_distance_m     integer,
  ADD COLUMN clock_out_within_radius  boolean,
  ADD COLUMN clock_out_device_id      uuid REFERENCES iam.device (id),
  ADD CONSTRAINT attendance_clock_out_after_in CHECK (clock_out_at IS NULL OR clock_out_at >= clock_in_at);
CREATE UNIQUE INDEX attendance_one_open_per_employee
  ON workforce.attendance (tenant_id, employee_id) WHERE clock_out_at IS NULL;

-- Penempatan: jam shift tidak boleh sama.
ALTER TABLE workforce.placement ADD CONSTRAINT placement_shift_valid CHECK (shift_end <> shift_start);

-- Akun login unik tanpa beda huruf besar/kecil pada email.
CREATE UNIQUE INDEX app_user_email_lower_uq ON iam.app_user (lower(email)) WHERE email IS NOT NULL;

-- +goose Down
DROP INDEX IF EXISTS iam.app_user_email_lower_uq;
ALTER TABLE workforce.placement DROP CONSTRAINT IF EXISTS placement_shift_valid;
DROP INDEX IF EXISTS workforce.attendance_one_open_per_employee;
ALTER TABLE workforce.attendance
  DROP CONSTRAINT IF EXISTS attendance_clock_out_after_in,
  DROP COLUMN IF EXISTS clock_out_device_id,
  DROP COLUMN IF EXISTS clock_out_within_radius,
  DROP COLUMN IF EXISTS clock_out_distance_m,
  DROP COLUMN IF EXISTS clock_out_lng,
  DROP COLUMN IF EXISTS clock_out_lat,
  DROP COLUMN IF EXISTS placement_id;
DROP FUNCTION IF EXISTS iam.active_device_tenant(uuid);
DROP FUNCTION IF EXISTS iam.device_by_enrollment(bytea);
ALTER TABLE iam.refresh_token DROP COLUMN IF EXISTS tenant_id;
ALTER TABLE iam.device
  DROP CONSTRAINT IF EXISTS device_pending_has_code,
  DROP CONSTRAINT IF EXISTS device_active_has_key,
  DROP COLUMN IF EXISTS created_by,
  DROP COLUMN IF EXISTS enrolled_at,
  DROP COLUMN IF EXISTS enrollment_expires_at,
  DROP COLUMN IF EXISTS enrollment_code_hash;
UPDATE iam.device SET status = 'revoked' WHERE status = 'pending';
ALTER TABLE iam.device ALTER COLUMN status SET DEFAULT 'active';
ALTER TABLE iam.device DROP CONSTRAINT device_status_check;
ALTER TABLE iam.device ADD CONSTRAINT device_status_check CHECK (status IN ('active', 'revoked'));
DROP POLICY IF EXISTS membership_self_read ON iam.membership;
DROP FUNCTION IF EXISTS app.current_user_id();
