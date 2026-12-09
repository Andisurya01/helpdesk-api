// Command admin berisi perintah pemeliharaan yang dijalankan pemilik dari terminal.
//
//	go run ./cmd/admin create-super-admin -email andi@contoh.id -name "Andi"
//	go run ./cmd/admin create-client-admin -org PTA -org-name "PT Andalan Abadi" -email budi@andalan.co.id -name "Budi Santoso"
//
// User yang dibuat berstatus "invited" dan menjadi "active" saat pertama kali masuk dengan Google
// memakai email yang sama. Perintah ini tidak mengirim email.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"regexp"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"helpdesk-api/internal/config"
	"helpdesk-api/internal/db"
)

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "gagal:", err)
		os.Exit(1)
	}
}

const usage = `pakai:
  admin create-super-admin  -email EMAIL -name NAMA
  admin create-client-admin -org KODE [-org-name "NAMA PT"] -email EMAIL -name NAMA`

func run(args []string) error {
	if len(args) < 1 {
		return errors.New(usage)
	}
	cfg, err := config.Load()
	if err != nil {
		return fmt.Errorf("konfigurasi:\n%w", err)
	}
	ctx := context.Background()
	pool, err := db.Open(ctx, cfg.DatabaseURL)
	if err != nil {
		return err
	}
	defer pool.Close()

	switch args[0] {
	case "create-super-admin":
		fs := flag.NewFlagSet(args[0], flag.ContinueOnError)
		email := fs.String("email", "", "email Google")
		name := fs.String("name", "", "nama tampilan")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		if err := validEmailName(*email, *name); err != nil {
			return err
		}
		var id string
		err := pool.QueryRow(ctx, `
			INSERT INTO users (email, name, user_type, internal_role, status)
			VALUES (($1::text)::citext, $2, 'internal', 'super_admin', 'invited')
			RETURNING id`, strings.ToLower(*email), *name).Scan(&id)
		if err != nil {
			return friendly(err)
		}
		fmt.Printf("Super Admin dibuat (%s). Masuk dengan akun Google %s.\n", id, *email)
		return nil

	case "create-client-admin":
		fs := flag.NewFlagSet(args[0], flag.ContinueOnError)
		code := fs.String("org", "", "kode PT, 2–6 huruf/angka kapital (mis. PTA)")
		orgName := fs.String("org-name", "", "nama PT; wajib bila PT belum ada")
		email := fs.String("email", "", "email Google Admin Klien")
		name := fs.String("name", "", "nama tampilan")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		if err := validEmailName(*email, *name); err != nil {
			return err
		}
		if !regexp.MustCompile(`^[A-Z0-9]{2,6}$`).MatchString(*code) {
			return errors.New("-org harus 2–6 huruf kapital/angka, mis. PTA")
		}
		return pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
			var orgID string
			err := tx.QueryRow(ctx, `SELECT id FROM organizations WHERE code = $1`, *code).Scan(&orgID)
			if errors.Is(err, pgx.ErrNoRows) {
				if *orgName == "" {
					return fmt.Errorf("PT %s belum ada; tambahkan -org-name untuk membuatnya", *code)
				}
				if err := tx.QueryRow(ctx, `INSERT INTO organizations (code, name) VALUES ($1, $2) RETURNING id`, *code, *orgName).Scan(&orgID); err != nil {
					return friendly(err)
				}
				fmt.Printf("PT %s (%s) dibuat.\n", *orgName, *code)
			} else if err != nil {
				return err
			}
			var admins int
			if err := tx.QueryRow(ctx, `
				SELECT count(*) FROM users
				WHERE organization_id = $1 AND client_role = 'admin' AND status <> 'inactive'`, orgID).Scan(&admins); err != nil {
				return err
			}
			if admins >= 2 {
				return fmt.Errorf("PT %s sudah punya 2 Admin Klien (batas maksimal)", *code)
			}
			var id string
			if err := tx.QueryRow(ctx, `
				INSERT INTO users (email, name, user_type, organization_id, client_role, status)
				VALUES (($1::text)::citext, $2, 'client', $3, 'admin', 'invited')
				RETURNING id`, strings.ToLower(*email), *name, orgID).Scan(&id); err != nil {
				return friendly(err)
			}
			fmt.Printf("Admin Klien dibuat (%s). Masuk dengan akun Google %s.\n", id, *email)
			return nil
		})

	default:
		return errors.New(usage)
	}
}

func validEmailName(email, name string) error {
	if !strings.Contains(email, "@") || strings.ContainsAny(email, " \t") {
		return errors.New("-email tidak valid")
	}
	if strings.TrimSpace(name) == "" {
		return errors.New("-name wajib diisi")
	}
	return nil
}

func friendly(err error) error {
	var pe *pgconn.PgError
	if errors.As(err, &pe) && pe.Code == "23505" {
		return fmt.Errorf("sudah terdaftar (%s)", pe.ConstraintName)
	}
	return err
}
