-- Membuat role aplikasi untuk CI dan dev server. Dijalankan oleh pemilik database
-- SETELAH migrasi. Password diambil dari variabel psql: -v app_password=...
--
--   psql "$OWNER_URL" -v app_password="$PARKON_APP_PASSWORD" -f db/setup_roles.sql
\set ON_ERROR_STOP 1

SELECT NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'parkon_app') AS need_role \gset
\if :need_role
CREATE ROLE parkon_app LOGIN PASSWORD :'app_password';
\endif
-- Selalu samakan password dengan file env saat ini (aman diulang).
ALTER ROLE parkon_app WITH LOGIN PASSWORD :'app_password';

GRANT USAGE ON SCHEMA app, org, iam, workforce, registry, tariff, wallet, payment,
  parking, ticket, sync, integration, audit TO parkon_app;

DO $$
DECLARE s text;
BEGIN
  FOREACH s IN ARRAY ARRAY['org','iam','workforce','registry','tariff','wallet','payment',
                           'parking','ticket','sync','integration','audit'] LOOP
    EXECUTE format('GRANT SELECT, INSERT, UPDATE ON ALL TABLES IN SCHEMA %I TO parkon_app', s);
    EXECUTE format('ALTER DEFAULT PRIVILEGES IN SCHEMA %I GRANT SELECT, INSERT, UPDATE ON TABLES TO parkon_app', s);
  END LOOP;
END $$;

-- Fungsi bantu dan fungsi SECURITY DEFINER login/enrollment.
GRANT EXECUTE ON ALL FUNCTIONS IN SCHEMA app, iam TO parkon_app;

-- Ledger dan audit log append-only: tidak ada UPDATE untuk aplikasi.
REVOKE UPDATE ON wallet.ledger_entry, audit.log FROM parkon_app;
