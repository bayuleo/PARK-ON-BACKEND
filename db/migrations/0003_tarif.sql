-- Modul tarif: aturan versi, momen potong, dan penugasan tarif per lokasi.
-- +goose Up

-- Momen potong yang masuk akal per skema:
--   progresif dan denda tiket hilang butuh durasi -> tap_out
--   karcis QR dibayar saat diterbitkan -> issue (sudah ada di 0001)
--   flat dan periode -> tap_in atau tap_out (pengaturan per tarif, aturan bisnis belum final)
ALTER TABLE tariff.plan
  ADD CONSTRAINT plan_moment_by_scheme CHECK (
    (scheme IN ('progressive', 'lost_ticket') AND charge_moment = 'tap_out')
    OR (scheme IN ('flat', 'period') AND charge_moment IN ('tap_in', 'tap_out'))
    OR (scheme = 'ticket_qr' AND charge_moment = 'issue')),
  ADD CONSTRAINT plan_valid_range CHECK (valid_to IS NULL OR valid_to > valid_from),
  ADD CONSTRAINT plan_max_daily_ge_base CHECK (max_daily_amount IS NULL OR max_daily_amount >= base_amount),
  -- Versi satu kode tarif tidak boleh berlaku bersamaan.
  ADD CONSTRAINT plan_versions_no_overlap EXCLUDE USING gist (
    tenant_id WITH =, code WITH =, tstzrange(valid_from, valid_to) WITH &&);

-- Penugasan tarif ke lokasi: siapa dan kapan.
ALTER TABLE tariff.location_plan
  ADD COLUMN created_by uuid REFERENCES iam.app_user (id),
  ADD COLUMN created_at timestamptz NOT NULL DEFAULT now();

-- +goose Down
ALTER TABLE tariff.location_plan DROP COLUMN IF EXISTS created_at, DROP COLUMN IF EXISTS created_by;
ALTER TABLE tariff.plan
  DROP CONSTRAINT IF EXISTS plan_versions_no_overlap,
  DROP CONSTRAINT IF EXISTS plan_max_daily_ge_base,
  DROP CONSTRAINT IF EXISTS plan_valid_range,
  DROP CONSTRAINT IF EXISTS plan_moment_by_scheme;
