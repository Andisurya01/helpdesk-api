// Package migrations menanam file migrasi SQL (format goose) ke dalam binary.
// File yang sama dibaca sqlc sebagai skema (lihat sqlc.yaml).
package migrations

import "embed"

//go:embed *.sql
var FS embed.FS
