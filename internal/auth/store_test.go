package auth

// Tes integrasi query auth di database tes (TEST_DATABASE_URL, sudah dimigrasi). Dilewati bila kosong.
// Semua berjalan dalam satu transaksi yang di-rollback.

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/joho/godotenv"

	"helpdesk-api/internal/db"
)

func testTx(t *testing.T) pgx.Tx {
	t.Helper()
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
	t.Cleanup(pool.Close)
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = tx.Rollback(context.Background()) })
	return tx
}

func TestPgStoreAlurLogin(t *testing.T) {
	tx := testTx(t)
	ctx := context.Background()
	store := PgStore{DB: tx}

	var orgID, userID string
	if err := tx.QueryRow(ctx, `INSERT INTO organizations (code, name) VALUES ('TAU', 'PT Tes Auth') RETURNING id`).Scan(&orgID); err != nil {
		t.Fatal(err)
	}
	if err := tx.QueryRow(ctx, `
		INSERT INTO users (email, name, user_type, organization_id, client_role, status)
		VALUES ('Budi.Tes@Contoh.ID', 'Budi', 'client', $1, 'admin', 'invited') RETURNING id`, orgID).Scan(&userID); err != nil {
		t.Fatal(err)
	}

	// Email dicari tanpa membedakan huruf besar (citext); tanpa undangan = boleh masuk.
	u, err := store.FindLoginUser(ctx, "budi.tes@contoh.id")
	if err != nil || u == nil {
		t.Fatalf("user tidak ditemukan: %v", err)
	}
	if u.Status != "invited" || !u.InviteValid || u.OrgStatus == nil || *u.OrgStatus != "active" {
		t.Fatalf("data login salah: %+v", u)
	}

	// Undangan yang sudah kedaluwarsa membuat InviteValid false.
	if _, err := tx.Exec(ctx, `INSERT INTO invitations (user_id, token_hash, expires_at) VALUES ($1, '\x01', now() - interval '1 day')`, userID); err != nil {
		t.Fatal(err)
	}
	if u, _ = store.FindLoginUser(ctx, "budi.tes@contoh.id"); u.InviteValid {
		t.Fatal("undangan kedaluwarsa seharusnya tidak berlaku")
	}
	if _, err := tx.Exec(ctx, `INSERT INTO invitations (user_id, token_hash, expires_at) VALUES ($1, '\x02', now() + interval '1 day')`, userID); err != nil {
		t.Fatal(err)
	}
	if u, _ = store.FindLoginUser(ctx, "budi.tes@contoh.id"); !u.InviteValid {
		t.Fatal("undangan yang masih berlaku seharusnya diterima")
	}

	token := NewToken()
	if err := store.CompleteLogin(ctx, CompleteLogin{
		UserID: userID, GoogleSub: "google-123", AvatarURL: "https://foto.test/a.png",
		TokenHash: HashToken(token), IP: "127.0.0.1", UserAgent: "tes", ExpiresAt: time.Now().Add(time.Hour),
	}); err != nil {
		t.Fatal(err)
	}
	var status, sub string
	var accepted int
	_ = tx.QueryRow(ctx, `SELECT status, google_sub FROM users WHERE id = $1`, userID).Scan(&status, &sub)
	_ = tx.QueryRow(ctx, `SELECT count(*) FROM invitations WHERE user_id = $1 AND accepted_at IS NOT NULL`, userID).Scan(&accepted)
	if status != "active" || sub != "google-123" || accepted != 1 {
		t.Fatalf("setelah login: status=%s sub=%s undangan diterima=%d", status, sub, accepted)
	}

	su, err := store.SessionByToken(ctx, HashToken(token))
	if err != nil || su == nil {
		t.Fatalf("sesi tidak ditemukan: %v", err)
	}
	if su.UserID != userID || su.OrgCode == nil || *su.OrgCode != "TAU" || su.ClientRole == nil || *su.ClientRole != "admin" {
		t.Fatalf("isi sesi salah: %+v", su)
	}
	if err := store.TouchSession(ctx, su.SessionID); err != nil {
		t.Fatal(err)
	}

	// PT dikunci → sesi yang ada langsung tidak berlaku.
	_, _ = tx.Exec(ctx, `UPDATE organizations SET status = 'locked' WHERE id = $1`, orgID)
	if su, _ = store.SessionByToken(ctx, HashToken(token)); su != nil {
		t.Fatal("sesi user dari PT yang dikunci harus ditolak")
	}
	_, _ = tx.Exec(ctx, `UPDATE organizations SET status = 'active' WHERE id = $1`, orgID)

	revokedFor, err := store.RevokeSession(ctx, HashToken(token))
	if err != nil || revokedFor == nil || *revokedFor != userID {
		t.Fatalf("revoke gagal: %v", err)
	}
	if su, _ = store.SessionByToken(ctx, HashToken(token)); su != nil {
		t.Fatal("sesi yang sudah dicabut masih berlaku")
	}

	if err := store.Audit(ctx, AuditEntry{ActorID: &userID, OrgID: &orgID, Action: "auth.login", IP: "127.0.0.1", Details: map[string]any{"method": "google"}}); err != nil {
		t.Fatal(err)
	}
	if err := store.Audit(ctx, AuditEntry{Action: "auth.login_rejected"}); err != nil {
		t.Fatalf("audit tanpa aktor dan detail harus bisa: %v", err)
	}
}
