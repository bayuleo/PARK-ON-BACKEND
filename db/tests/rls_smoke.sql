-- Uji perilaku skema: RLS, idempotensi, append-only, exclusion, normalisasi plat.
-- Dijalankan oleh pemilik database setelah migrasi + setup_roles.sql.
-- Semua di dalam satu transaksi yang di-rollback, jadi aman diulang.
\set ON_ERROR_STOP 1
BEGIN;

INSERT INTO org.tenant (id, code, slug, name, status) VALUES
  ('00000000-0000-7000-8000-000000000001', 'KMLG', 'kab-malang', 'Kabupaten Malang', 'active'),
  ('00000000-0000-7000-8000-000000000002', 'BATU', 'kota-batu',  'Kota Batu',        'active');
INSERT INTO org.area_group (id, tenant_id, code, name) VALUES
  ('00000000-0000-7000-8000-0000000000a1', '00000000-0000-7000-8000-000000000001', 'KEPANJEN', 'Kepanjen');
INSERT INTO org.location (id, tenant_id, area_group_id, code, name, kind) VALUES
  ('00000000-0000-7000-8000-0000000000b1', '00000000-0000-7000-8000-000000000001',
   '00000000-0000-7000-8000-0000000000a1', 'LOC-A', 'Area A', 'tju');
INSERT INTO org.location (tenant_id, code, name, kind) VALUES
  ('00000000-0000-7000-8000-000000000002', 'LOC-BATU', 'Alun-alun Batu', 'tju');
INSERT INTO iam.device (id, tenant_id, label) VALUES
  ('00000000-0000-7000-8000-0000000000d1', '00000000-0000-7000-8000-000000000001', 'HP Jukir 1');
INSERT INTO workforce.employee (id, tenant_id, full_name) VALUES
  ('00000000-0000-7000-8000-0000000000e1', '00000000-0000-7000-8000-000000000001', 'Jukir Satu');

SET LOCAL ROLE parkon_app;

-- 1. Tanpa tenant: tidak ada baris terlihat (fail-closed)
DO $$ BEGIN
  IF (SELECT count(*) FROM org.location) <> 0 THEN
    RAISE EXCEPTION 'GAGAL: data terlihat tanpa tenant';
  END IF;
END $$;

SELECT set_config('app.tenant_id', '00000000-0000-7000-8000-000000000001', true);

-- 2. Dengan tenant: hanya lokasi tenant sendiri
DO $$ BEGIN
  IF (SELECT count(*) FROM org.location) <> 1 THEN
    RAISE EXCEPTION 'GAGAL: jumlah lokasi tenant 1 bukan 1';
  END IF;
END $$;

-- 3. Normalisasi plat oleh database
INSERT INTO registry.vehicle (id, tenant_id, plate_raw, vehicle_type, photo_key,
  registered_by_employee, registered_at_location, registered_device)
VALUES ('00000000-0000-7000-8000-0000000000c1', '00000000-0000-7000-8000-000000000001',
  'n 1234 ab', 'motor', 'photos/x.jpg', '00000000-0000-7000-8000-0000000000e1',
  '00000000-0000-7000-8000-0000000000b1', '00000000-0000-7000-8000-0000000000d1');
DO $$ BEGIN
  IF (SELECT plate_no FROM registry.vehicle) <> 'N1234AB' THEN
    RAISE EXCEPTION 'GAGAL: normalisasi plat';
  END IF;
END $$;

INSERT INTO wallet.account (id, tenant_id, vehicle_id) VALUES
  ('00000000-0000-7000-8000-0000000000f1', '00000000-0000-7000-8000-000000000001',
   '00000000-0000-7000-8000-0000000000c1');
INSERT INTO wallet.ledger_entry (tenant_id, account_id, entry_type, amount, balance_after, idempotency_key)
VALUES ('00000000-0000-7000-8000-000000000001', '00000000-0000-7000-8000-0000000000f1',
  'topup', 50000, 50000, 'topup-1');

-- 4. UUIDv7 bawaan PostgreSQL 18
DO $$ BEGIN
  IF (SELECT substr(id::text, 15, 1) FROM wallet.ledger_entry LIMIT 1) <> '7' THEN
    RAISE EXCEPTION 'GAGAL: id bukan UUIDv7';
  END IF;
END $$;

INSERT INTO parking.entitlement (tenant_id, vehicle_id, area_group_id, source, source_session_id, valid_from, valid_until)
VALUES ('00000000-0000-7000-8000-000000000001', '00000000-0000-7000-8000-0000000000c1',
  '00000000-0000-7000-8000-0000000000a1', 'session', uuidv7(),
  '2026-12-04 07:00+07', '2026-12-05 07:00+07');

-- 5. Hal-hal yang HARUS ditolak database
CREATE FUNCTION pg_temp.must_fail(label text, stmt text) RETURNS void LANGUAGE plpgsql AS $f$
BEGIN
  BEGIN
    EXECUTE stmt;
  EXCEPTION WHEN OTHERS THEN
    RAISE NOTICE 'OK ditolak: % (%)', label, SQLERRM;
    RETURN;
  END;
  RAISE EXCEPTION 'GAGAL: % seharusnya ditolak', label;
END $f$;

SELECT pg_temp.must_fail('top up ganda (idempotency_key sama)', $s$
  INSERT INTO wallet.ledger_entry (tenant_id, account_id, entry_type, amount, balance_after, idempotency_key)
  VALUES ('00000000-0000-7000-8000-000000000001', '00000000-0000-7000-8000-0000000000f1',
    'topup', 50000, 100000, 'topup-1') $s$);

SELECT pg_temp.must_fail('UPDATE ledger', $s$ UPDATE wallet.ledger_entry SET amount = 1 $s$);

SELECT pg_temp.must_fail('periode tumpang tindih', $s$
  INSERT INTO parking.entitlement (tenant_id, vehicle_id, area_group_id, source, source_session_id, valid_from, valid_until)
  VALUES ('00000000-0000-7000-8000-000000000001', '00000000-0000-7000-8000-0000000000c1',
    '00000000-0000-7000-8000-0000000000a1', 'session', uuidv7(),
    '2026-12-04 12:00+07', '2026-12-05 12:00+07') $s$);

SELECT pg_temp.must_fail('tulis ke tenant lain', $s$
  INSERT INTO org.location (tenant_id, code, name, kind)
  VALUES ('00000000-0000-7000-8000-000000000002', 'HACK', 'x', 'tju') $s$);

SELECT pg_temp.must_fail('plat ganda beda format', $s$
  INSERT INTO registry.vehicle (id, tenant_id, plate_raw, vehicle_type, photo_key,
    registered_by_employee, registered_at_location, registered_device)
  VALUES (uuidv7(), '00000000-0000-7000-8000-000000000001', 'N-1234-AB', 'mobil', 'p',
    '00000000-0000-7000-8000-0000000000e1', '00000000-0000-7000-8000-0000000000b1',
    '00000000-0000-7000-8000-0000000000d1') $s$);

SELECT pg_temp.must_fail('format plat salah', $s$
  INSERT INTO registry.vehicle (id, tenant_id, plate_raw, vehicle_type, photo_key,
    registered_by_employee, registered_at_location, registered_device)
  VALUES (uuidv7(), '00000000-0000-7000-8000-000000000001', '1234', 'motor', 'p',
    '00000000-0000-7000-8000-0000000000e1', '00000000-0000-7000-8000-0000000000b1',
    '00000000-0000-7000-8000-0000000000d1') $s$);

ROLLBACK;
\echo 'rls_smoke: semua uji lolos'
