// Command migrate menjalankan migrasi skema (goose) yang ditanam di binary.
//
//	go run ./cmd/migrate up        terapkan semua migrasi
//	go run ./cmd/migrate down      batalkan satu migrasi terakhir
//	go run ./cmd/migrate status    lihat status migrasi
//	go run ./cmd/migrate reset     batalkan semua migrasi (hanya di luar production)
package main

import (
	"context"
	"database/sql"
	"fmt"
	"os"

	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"

	"helpdesk-api/internal/config"
	"helpdesk-api/sql/migrations"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "gagal:", err)
		os.Exit(1)
	}
}

func run() error {
	if len(os.Args) < 2 {
		return fmt.Errorf("pakai: migrate <up|down|status|reset|version>")
	}
	cmd := os.Args[1]

	cfg, err := config.Load()
	if err != nil {
		return fmt.Errorf("konfigurasi:\n%w", err)
	}
	if cmd == "reset" && cfg.IsProduction() {
		return fmt.Errorf("reset tidak diizinkan di production")
	}

	db, err := sql.Open("pgx", cfg.DatabaseURL)
	if err != nil {
		return err
	}
	defer db.Close()

	goose.SetBaseFS(migrations.FS)
	if err := goose.SetDialect("postgres"); err != nil {
		return err
	}
	return goose.RunContext(context.Background(), cmd, db, ".", os.Args[2:]...)
}
