#!/usr/bin/env bash
# Menyiapkan dan menjalankan api + worker Park-On di dev server kantor (WSL Ubuntu).
# Aman dijalankan berulang kali:
#   1. membuat deploy/.env.dev jika belum ada (password parkon_app dibuat acak)
#   2. migrasi database
#   3. membuat/memperbarui role parkon_app
#   4. uji skema (RLS, idempotensi, append-only)
#   5. build dan jalankan api (port 8080) + worker
#   6. menunggu /readyz
#
# Pemakaian:  ./scripts/dev-server-up.sh
# Asumsi: PostgreSQL dan Redis berjalan dari ~/parkon-dev/docker-compose.yml,
#         dan ~/parkon-dev/.env berisi POSTGRES_USER, POSTGRES_PASSWORD, POSTGRES_DB.
set -euo pipefail

cd "$(dirname "$0")/.."
PARKON_DEV="${PARKON_DEV:-$HOME/parkon-dev}"
ENV_FILE="deploy/.env.dev"
APP_COMPOSE=(docker compose -f deploy/compose.dev.yml --env-file "$ENV_FILE")
PG_COMPOSE=(docker compose -f "$PARKON_DEV/docker-compose.yml" --project-directory "$PARKON_DEV")

step() { printf '\n==> %s\n' "$*"; }
die()  { printf 'GAGAL: %s\n' "$*" >&2; exit 1; }

command -v docker  >/dev/null || die "docker tidak ditemukan"
command -v python3 >/dev/null || die "python3 tidak ditemukan"
command -v curl    >/dev/null || die "curl tidak ditemukan"
[ -f "$PARKON_DEV/docker-compose.yml" ] || die "$PARKON_DEV/docker-compose.yml tidak ada"
[ -f "$PARKON_DEV/.env" ] || die "$PARKON_DEV/.env tidak ada"

# Kredensial pemilik database dari ~/parkon-dev/.env (tidak dicetak)
set -a; . "$PARKON_DEV/.env"; set +a
PG_USER="${POSTGRES_USER:-parkon}"
PG_DB="${POSTGRES_DB:-parkon_dev}"
[ -n "${POSTGRES_PASSWORD:-}" ] || die "POSTGRES_PASSWORD tidak ada di $PARKON_DEV/.env"

PG_SERVICE="${PG_SERVICE:-$("${PG_COMPOSE[@]}" config --services | grep -m1 -i postgres || true)}"
[ -n "$PG_SERVICE" ] || die "service PostgreSQL tidak ditemukan di $PARKON_DEV/docker-compose.yml; set PG_SERVICE=<nama>"

step "PostgreSQL: service '$PG_SERVICE', database '$PG_DB'"
"${PG_COMPOSE[@]}" exec -T "$PG_SERVICE" pg_isready -U "$PG_USER" -d "$PG_DB" >/dev/null \
  || die "PostgreSQL belum siap. Cek: cd $PARKON_DEV && docker compose ps"

if [ ! -f "$ENV_FILE" ]; then
  step "Membuat $ENV_FILE"
  urlenc() { python3 -c 'import sys,urllib.parse;print(urllib.parse.quote(sys.argv[1],safe=""))' "$1"; }
  app_pw="$(python3 -c 'import secrets;print(secrets.token_hex(24))')"
  umask 077
  cat > "$ENV_FILE" <<EOF
PARKON_LOG_LEVEL=info
PARKON_APP_PASSWORD=$app_pw
PARKON_DATABASE_URL=postgres://parkon_app:$app_pw@127.0.0.1:5432/$PG_DB?sslmode=disable
PARKON_MIGRATE_DATABASE_URL=postgres://$(urlenc "$PG_USER"):$(urlenc "$POSTGRES_PASSWORD")@127.0.0.1:5432/$PG_DB?sslmode=disable
PARKON_REDIS_URL=redis://127.0.0.1:6379/0
EOF
else
  step "Memakai $ENV_FILE yang sudah ada"
fi
# Kunci penandatangan token akses (S1). Ditambahkan sekali; mengganti nilainya
# membuat semua token akses lama tidak berlaku.
if ! grep -q '^PARKON_JWT_SEED=' "$ENV_FILE"; then
  step "Menambahkan PARKON_JWT_SEED ke $ENV_FILE"
  printf 'PARKON_JWT_SEED=%s\n' "$(python3 -c 'import os,base64;print(base64.b64encode(os.urandom(32)).decode())')" >> "$ENV_FILE"
fi
set -a; . "$ENV_FILE"; set +a
PARKON_VERSION="$(git rev-parse --short HEAD 2>/dev/null || echo dev)"
export PARKON_VERSION

step "Migrasi database (build image pertama kali bisa beberapa menit)"
"${APP_COMPOSE[@]}" run --rm --build migrate

step "Role aplikasi parkon_app"
"${PG_COMPOSE[@]}" exec -T "$PG_SERVICE" psql -q -U "$PG_USER" -d "$PG_DB" \
  -v ON_ERROR_STOP=1 -v app_password="$PARKON_APP_PASSWORD" -f - < db/setup_roles.sql

step "Uji skema"
smoke="$("${PG_COMPOSE[@]}" exec -T "$PG_SERVICE" psql -q -U "$PG_USER" -d "$PG_DB" \
  -v ON_ERROR_STOP=1 -f - < db/tests/rls_smoke.sql 2>&1)" || { echo "$smoke"; die "uji skema gagal"; }
echo "$smoke" | grep -E 'OK ditolak|lolos' | sed -E 's/^psql:[^ ]+ NOTICE: +//'

step "Menjalankan api + worker (versi $PARKON_VERSION)"
# Container dari versi script sebelumnya (project "deploy") dihentikan dulu.
docker compose -p deploy -f deploy/compose.dev.yml --env-file "$ENV_FILE" down --remove-orphans >/dev/null 2>&1 || true
"${APP_COMPOSE[@]}" up -d --build --remove-orphans api worker

step "Menunggu /readyz"
for _ in $(seq 1 30); do
  if out="$(curl -fsS http://127.0.0.1:8080/readyz 2>/dev/null)"; then
    echo "$out"
    "${APP_COMPOSE[@]}" ps
    printf '\nSELESAI. API: http://192.168.100.37:8080/healthz\n'
    curl -fsS http://127.0.0.1:8080/healthz; echo
    exit 0
  fi
  sleep 2
done
"${APP_COMPOSE[@]}" logs --tail=50 api
die "API tidak siap dalam 60 detik (log di atas)"
