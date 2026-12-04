# Perintah harian backend Park-On.
# Di laptop dengan Go terpasang: make test, make run-api.
# Di dev server kantor (tanpa Go, pakai Docker): make dev-migrate, make dev-roles, make dev-up.

COMPOSE      = docker compose -f deploy/compose.dev.yml --env-file deploy/.env.dev
PARKON_DEV   ?= $(HOME)/parkon-dev
PG_SERVICE   ?= postgres
PG_USER      ?= parkon
PG_DB        ?= parkon_dev
VERSION      ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)

.PHONY: tidy fmt vet test test-db boundaries build run-api run-worker \
        dev-migrate dev-roles dev-smoke dev-bootstrap dev-up dev-down dev-logs

## --- pengembangan (butuh Go) ---

tidy:
	go mod tidy

fmt:
	gofmt -w .

vet:
	go vet ./...

test:
	go test ./...

# Test yang butuh PostgreSQL asli: isi PARKON_TEST_DATABASE_URL dengan role parkon_app.
test-db:
	go test -count=1 ./internal/platform/db/...

boundaries:
	./scripts/check-module-boundaries.sh

build:
	CGO_ENABLED=0 go build -trimpath -ldflags "-X main.version=$(VERSION)" -o bin/parkon ./cmd/parkon

run-api: build
	./bin/parkon api

run-worker: build
	./bin/parkon worker

## --- dev server kantor (Docker, PostgreSQL di ~/parkon-dev) ---

dev-migrate:
	$(COMPOSE) run --rm --build migrate

# Membuat role parkon_app dan grant-nya. Jalankan setelah dev-migrate.
# Butuh PARKON_APP_PASSWORD di environment, mis.: set -a; . deploy/.env.dev; set +a; make dev-roles
dev-roles:
	@test -n "$(PARKON_APP_PASSWORD)" || (echo "PARKON_APP_PASSWORD kosong" && exit 1)
	docker compose -f $(PARKON_DEV)/docker-compose.yml exec -T $(PG_SERVICE) \
	  psql -U $(PG_USER) -d $(PG_DB) -v app_password="$(PARKON_APP_PASSWORD)" -f - < db/setup_roles.sql

# Uji RLS, idempotensi, append-only di database dev (di dalam transaksi yang di-rollback).
dev-smoke:
	docker compose -f $(PARKON_DEV)/docker-compose.yml exec -T $(PG_SERVICE) \
	  psql -U $(PG_USER) -d $(PG_DB) -f - < db/tests/rls_smoke.sql

# Membuat tenant + admin pertama. Contoh:
#   PARKON_BOOTSTRAP_ADMIN_PASSWORD='...' make dev-bootstrap \
#     ARGS='-code KMLG -slug kab-malang -name "Kabupaten Malang" -admin-name Bayu -admin-email bayu@contoh.id'
dev-bootstrap:
	@test -n "$$PARKON_BOOTSTRAP_ADMIN_PASSWORD" || (echo "PARKON_BOOTSTRAP_ADMIN_PASSWORD kosong" && exit 1)
	$(COMPOSE) run --rm --build bootstrap $(ARGS)

dev-up:
	$(COMPOSE) up -d --build api worker

dev-down:
	$(COMPOSE) down

dev-logs:
	$(COMPOSE) logs -f --tail=100 api worker
