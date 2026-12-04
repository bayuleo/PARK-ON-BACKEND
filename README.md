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
go mod download
make test
make build
```

## Dev server kantor (192.168.100.37)

Dev server menjalankan PostgreSQL dan Redis dari `~/parkon-dev`. API dan worker dijalankan dengan Docker dari repo ini, jadi Go tidak perlu dipasang di server. Dari terminal WSL di laptop server:

```
cd ~/park-on-backend
./scripts/dev-server-up.sh
```

Script itu membuat `deploy/.env.dev` (password `parkon_app` acak, kredensial pemilik dari `~/parkon-dev/.env`), menjalankan migrasi, membuat role aplikasi, uji skema, lalu menyalakan api (port 8080) dan worker. Aman dijalankan ulang setelah `git pull`.

**Tenant dan admin pertama** (sekali per tenant). Password diberikan lewat variabel lingkungan supaya tidak masuk riwayat perintah:

```
read -rs PARKON_BOOTSTRAP_ADMIN_PASSWORD; export PARKON_BOOTSTRAP_ADMIN_PASSWORD
make dev-bootstrap ARGS='-code KMLG -slug kab-malang -name "Kabupaten Malang" -admin-name Bayu -admin-email bayu@contoh.id'
unset PARKON_BOOTSTRAP_ADMIN_PASSWORD
```

Perintah lain: `make dev-logs`, `make dev-down`. Cek dari jaringan kantor: `curl http://192.168.100.37:8080/readyz`.

## CI

Setiap pull request: gofmt, go vet, cek batas modul, build, migrasi up/down/up di PostgreSQL 18, uji skema, go test, dan docker build.
