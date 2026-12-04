// Package schema menyematkan file migrasi SQL ke dalam binary parkon,
// sehingga `parkon migrate up` bisa dijalankan di server tanpa menyalin folder migrasi.
package schema

import "embed"

//go:embed migrations/*.sql
var Migrations embed.FS
