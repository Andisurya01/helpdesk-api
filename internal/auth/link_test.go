package auth

import (
	"context"
	"errors"
	"testing"
	"time"
)

func loginCode(t *testing.T, err error) string {
	t.Helper()
	var le *LoginError
	if !errors.As(err, &le) {
		t.Fatalf("mau LoginError, dapat %v", err)
	}
	return le.Code
}

// Undangan dan magic link di database tes: token sekali pakai, aturan login sama dengan Google.
func TestUndanganDanMagicLink(t *testing.T) {
	tx := testTx(t)
	ctx := context.Background()
	svc := &Service{Store: PgStore{DB: tx}, SessionTTL: time.Hour}
	meta := LoginMeta{IP: "127.0.0.1", Method: "tes"}

	var orgID, userID string
	if err := tx.QueryRow(ctx, `INSERT INTO organizations (code, name) VALUES ('TML', 'PT Tautan') RETURNING id`).Scan(&orgID); err != nil {
		t.Fatal(err)
	}
	if err := tx.QueryRow(ctx, `
		INSERT INTO users (email, name, user_type, organization_id, client_role, status)
		VALUES ('sari@tautan.id', 'Sari', 'client', $1, 'member', 'invited') RETURNING id`, orgID).Scan(&userID); err != nil {
		t.Fatal(err)
	}
	if err := Invite(ctx, tx, userID, "", 0); err != nil {
		t.Fatal(err)
	}
	var token string
	if err := tx.QueryRow(ctx, `SELECT payload->>'token' FROM jobs WHERE kind = $1 AND payload->>'to' = 'sari@tautan.id'`, JobInvitationEmail).Scan(&token); err != nil {
		t.Fatal(err)
	}

	// Halaman undangan hanya membaca; token salah = tidak ditemukan.
	inv, err := svc.InvitationInfo(ctx, token)
	if err != nil || inv == nil || inv.State != "valid" || inv.Org != "PT Tautan" || inv.Name != "Sari" {
		t.Fatalf("info undangan salah: %+v %v", inv, err)
	}
	if inv, _ := svc.InvitationInfo(ctx, "token-salah"); inv != nil {
		t.Fatal("token salah seharusnya tidak ditemukan")
	}

	// Membuka undangan = masuk; akun jadi aktif dan undangan tidak bisa dipakai lagi.
	res, err := svc.LoginWithInvitation(ctx, token, meta)
	if err != nil {
		t.Fatal(err)
	}
	if res.User.ID != userID {
		t.Fatal("masuk sebagai user yang salah")
	}
	var status string
	_ = tx.QueryRow(ctx, `SELECT status FROM users WHERE id = $1`, userID).Scan(&status)
	if status != "active" {
		t.Fatalf("status setelah menerima undangan: %s", status)
	}
	_, err = svc.LoginWithInvitation(ctx, token, meta)
	if c := loginCode(t, err); c != ErrCodeInviteUsed {
		t.Fatalf("undangan dipakai dua kali: mau %s, dapat %s", ErrCodeInviteUsed, c)
	}

	// Magic link: email tak dikenal tidak membuat apa pun dan tidak error (tidak membocorkan siapa yang terdaftar).
	if err := svc.RequestMagicLink(ctx, "tidak.ada@tautan.id", "", meta); err != nil {
		t.Fatal(err)
	}
	if err := svc.RequestMagicLink(ctx, " Sari@Tautan.ID ", "/tiket/TML-0001", meta); err != nil {
		t.Fatal(err)
	}
	var magic, next string
	if err := tx.QueryRow(ctx, `SELECT payload->>'token', payload->>'next' FROM jobs WHERE kind = $1`, JobMagicLinkEmail).Scan(&magic, &next); err != nil {
		t.Fatal(err)
	}
	if next != "/tiket/TML-0001" {
		t.Fatalf("tujuan setelah masuk hilang: %q", next)
	}
	if _, err := svc.LoginWithMagicLink(ctx, magic, meta); err != nil {
		t.Fatal(err)
	}
	_, err = svc.LoginWithMagicLink(ctx, magic, meta)
	if c := loginCode(t, err); c != ErrCodeLinkInvalid {
		t.Fatalf("magic link dipakai dua kali: mau %s, dapat %s", ErrCodeLinkInvalid, c)
	}

	// Batas 3 permintaan per 15 menit per akun; selebihnya diabaikan diam-diam.
	for range 4 {
		if err := svc.RequestMagicLink(ctx, "sari@tautan.id", "//jahat.test", meta); err != nil {
			t.Fatal(err)
		}
	}
	var n int
	_ = tx.QueryRow(ctx, `SELECT count(*) FROM login_tokens WHERE user_id = $1`, userID).Scan(&n)
	if n != magicLinkMaxPerWindow {
		t.Fatalf("mau %d token, dapat %d", magicLinkMaxPerWindow, n)
	}
	_ = tx.QueryRow(ctx, `SELECT count(*) FROM jobs WHERE kind = $1 AND payload->>'next' = '//jahat.test'`, JobMagicLinkEmail).Scan(&n)
	if n != 0 {
		t.Fatal("tujuan ke situs lain seharusnya dibuang")
	}

	// Token kedaluwarsa ditolak; akun nonaktif tidak bisa masuk walau tokennya sah.
	if _, err := tx.Exec(ctx, `UPDATE login_tokens SET expires_at = now() - interval '1 minute' WHERE used_at IS NULL`); err != nil {
		t.Fatal(err)
	}
	var expired string
	_ = tx.QueryRow(ctx, `SELECT payload->>'token' FROM jobs WHERE kind = $1 ORDER BY id DESC LIMIT 1`, JobMagicLinkEmail).Scan(&expired)
	_, err = svc.LoginWithMagicLink(ctx, expired, meta)
	if c := loginCode(t, err); c != ErrCodeLinkInvalid {
		t.Fatalf("token kedaluwarsa: mau %s, dapat %s", ErrCodeLinkInvalid, c)
	}
	fresh := NewToken()
	if _, err := tx.Exec(ctx, `INSERT INTO login_tokens (user_id, token_hash, expires_at) VALUES ($1, $2, now() + interval '5 minutes')`, userID, HashToken(fresh)); err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(ctx, `UPDATE users SET status = 'inactive' WHERE id = $1`, userID); err != nil {
		t.Fatal(err)
	}
	_, err = svc.LoginWithMagicLink(ctx, fresh, meta)
	if c := loginCode(t, err); c != ErrCodeInactive {
		t.Fatalf("akun nonaktif: mau %s, dapat %s", ErrCodeInactive, c)
	}

}
