package account

import (
	"context"
	"os"
	"testing"

	"github.com/joho/godotenv"

	"helpdesk-api/internal/db"
)

func TestUpdateProfile(t *testing.T) {
	_ = godotenv.Load("../../.env")
	url := os.Getenv("TEST_DATABASE_URL")
	if url == "" {
		t.Skip("TEST_DATABASE_URL kosong, tes integrasi dilewati")
	}
	ctx := context.Background()
	pool, err := db.Open(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var id string
	if err := tx.QueryRow(ctx, `
		INSERT INTO users (email, name, user_type, internal_role, status)
		VALUES ('profil@tes.id', 'Nama Lama', 'internal', 'developer', 'active') RETURNING id`).Scan(&id); err != nil {
		t.Fatal(err)
	}
	if err := UpdateProfile(ctx, tx, id, ProfileInput{Name: "Nama Baru"}); err != nil {
		t.Fatal(err)
	}
	var name string
	var audits int
	_ = tx.QueryRow(ctx, `SELECT name FROM users WHERE id = $1`, id).Scan(&name)
	_ = tx.QueryRow(ctx, `SELECT count(*) FROM audit_logs WHERE actor_id = $1 AND action = 'profile.update'`, id).Scan(&audits)
	if name != "Nama Baru" || audits != 1 {
		t.Fatalf("nama %q, audit %d", name, audits)
	}
	// Nama sama: tidak ada audit baru.
	if err := UpdateProfile(ctx, tx, id, ProfileInput{Name: "Nama Baru"}); err != nil {
		t.Fatal(err)
	}
	_ = tx.QueryRow(ctx, `SELECT count(*) FROM audit_logs WHERE actor_id = $1 AND action = 'profile.update'`, id).Scan(&audits)
	if audits != 1 {
		t.Fatalf("audit mau tetap 1, dapat %d", audits)
	}
}
