# Park-On Backend

Backend in-house sistem parkir digital Park-On: satu binary Go (`parkon`) untuk API, worker, dan migrasi, di atas PostgreSQL 18 dan Redis.

Status: kerangka awal (v0.1). Rancangan lengkap: [Desain Backend Park-On v0.1](https://claude.ai/artifact/QfhoXpjUXdowNz9LaVqY2v). Aturan untuk engineer dan AI agent: [AGENTS.md](AGENTS.md).

## Isi repo

```
cmd/parkon/          binary: api | worker | migrate | version
internal/platform/   config, db (transaksi per tenant), httpx, logx, tenant
internal/<modul>/    org, iam, workforce, registry, tariff, wallet,
                     payment, parking, ticket, sync, integration
db/migrations/       migrasi SQL (goose), tertanam di binary
db/setup_roles.sql   role aplikasi parkon_app (tunduk Row-Level Security)
db/tests/            uji perilaku skema (RLS, idempotensi, append-only)
api/openapi.yaml     kontrak API
deploy/              compose untuk dev server kantor
```

## Mulai di laptop (butuh Go 1.26+)

```
go mod tidy        # sekali, lalu commit go.sum
make test
make build
```

## Dev server kantor (192.168.100.37)

Dev server menjalankan PostgreSQL dan Redis dari `~/parkon-dev`. API dan worker dijalankan dengan Docker dari repo ini, jadi Go tidak perlu dipasang di server.

```
ssh bayuleo@192.168.100.37
git clone https://github.com/bayuleo/park-on-backend.git ~/park-on-backend
cd ~/park-on-backend
cp .env.example deploy/.env.dev      # isi PARKON_APP_PASSWORD dan password user parkon
set -a; . deploy/.env.dev; set +a

make dev-migrate    # buat schema dan tabel
make dev-roles      # buat role parkon_app
make dev-smoke      # uji RLS, idempotensi, append-only
make dev-up         # jalankan api (port 8080) dan worker
curl http://192.168.100.37:8080/readyz
```

Nama service PostgreSQL di `~/parkon-dev/docker-compose.yml` diasumsikan `postgres`. Jika berbeda: `make dev-roles PG_SERVICE=<nama>`.

## CI

Setiap pull request: gofmt, go vet, cek batas modul, build, migrasi up/down/up di PostgreSQL 18, uji skema, go test, dan docker build.
