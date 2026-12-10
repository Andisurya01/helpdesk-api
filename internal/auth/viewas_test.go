package auth

import (
	"context"
	"encoding/hex"
	"net/http/httptest"
	"testing"
	"time"
)

// Lihat sebagai klien: sesi Super Admin memakai data klien, jatuh kembali ke Super Admin bila klien
// dinonaktifkan, dan diabaikan untuk peran lain.
func TestLihatSebagaiKlien(t *testing.T) {
	tx := testTx(t)
	ctx := context.Background()
	store := PgStore{DB: tx}
	id := func(q string, args ...any) string {
		t.Helper()
		var v string
		if err := tx.QueryRow(ctx, q, args...).Scan(&v); err != nil {
			t.Fatal(err)
		}
		return v
	}
	orgID := id(`INSERT INTO organizations (code, name) VALUES ('TVA', 'PT View As') RETURNING id`)
	client := id(`INSERT INTO users (email, name, user_type, organization_id, client_role, status)
		VALUES ('klien@va.test', 'Klien VA', 'client', $1, 'member', 'active') RETURNING id`, orgID)
	super := id(`INSERT INTO users (email, name, user_type, internal_role, status)
		VALUES ('super@va.test', 'Super VA', 'internal', 'super_admin', 'active') RETURNING id`)
	dev := id(`INSERT INTO users (email, name, user_type, internal_role, status)
		VALUES ('dev@va.test', 'Dev VA', 'internal', 'developer', 'active') RETURNING id`)
	session := func(userID, token string) string {
		return id(`INSERT INTO sessions (user_id, token_hash, expires_at) VALUES ($1, $2, $3) RETURNING id`,
			userID, HashToken(token), time.Now().Add(time.Hour))
	}
	sSuper := session(super, "tok-super")
	sDev := session(dev, "tok-dev")

	if _, ok, err := store.StartViewAs(ctx, sSuper, super); err != nil || ok {
		t.Fatalf("target internal harus ditolak: ok=%v err=%v", ok, err)
	}
	org, ok, err := store.StartViewAs(ctx, sSuper, client)
	if err != nil || !ok || org == nil || *org != orgID {
		t.Fatalf("mulai: %v %v %v", org, ok, err)
	}
	su, err := store.SessionByToken(ctx, HashToken("tok-super"))
	if err != nil || su == nil {
		t.Fatal(err)
	}
	if su.UserID != client || su.UserType != "client" || su.OrgID == nil || *su.OrgID != orgID ||
		su.ViewAs == nil || su.ViewAs.ByID != super || su.ViewAs.ByName != "Super VA" || su.SessionID != sSuper {
		t.Fatalf("sesi lihat sebagai: %+v %+v", su, su.ViewAs)
	}

	// Peran selain Super Admin: kolom view_as diabaikan.
	if _, err := tx.Exec(ctx, `UPDATE sessions SET view_as_user_id = $1 WHERE id = $2`, client, sDev); err != nil {
		t.Fatal(err)
	}
	if su, _ := store.SessionByToken(ctx, HashToken("tok-dev")); su == nil || su.UserID != dev || su.ViewAs != nil {
		t.Fatalf("developer tidak boleh lihat sebagai: %+v", su)
	}

	// Klien dinonaktifkan: Super Admin kembali ke dirinya sendiri, tidak keluar.
	if _, err := tx.Exec(ctx, `UPDATE users SET status = 'inactive', deactivated_at = now() WHERE id = $1`, client); err != nil {
		t.Fatal(err)
	}
	if su, _ := store.SessionByToken(ctx, HashToken("tok-super")); su == nil || su.UserID != super || su.ViewAs != nil {
		t.Fatalf("klien nonaktif: %+v", su)
	}
	if err := store.StopViewAs(ctx, sSuper); err != nil {
		t.Fatal(err)
	}
	if err := store.Audit(ctx, AuditEntry{ActorID: &super, ViewAsID: &client, OrgID: &orgID, Action: "user.view_as"}); err != nil {
		t.Fatal(err)
	}
}

// Mode lihat sebagai klien hanya-baca: semua request ubah data ditolak kecuali keluar dari mode.
func TestLihatSebagaiHanyaBaca(t *testing.T) {
	store := newFakeStore()
	store.sessions[hex.EncodeToString(HashToken("tok"))] = &SessionUser{SessionID: "s1", UserID: "c1", UserType: "client",
		ViewAs: &ViewAs{ByID: "a1", ByName: "Admin"}}
	app := newTestApp(store, &fakeProvider{}, false)
	req := func(method, path string) int {
		r := httptest.NewRequest(method, path, nil)
		r.Header.Set("Origin", web)
		r.Header.Set("Cookie", SessionCookie+"=tok")
		return do(t, app, r).StatusCode
	}
	if got := req("GET", "/auth/me"); got != 200 {
		t.Fatalf("GET me = %d", got)
	}
	if got := req("POST", "/auth/view-as"); got != 403 {
		t.Fatalf("POST saat lihat sebagai = %d, mau 403", got)
	}
	if got := req("DELETE", "/auth/view-as"); got != 204 {
		t.Fatalf("keluar = %d, mau 204", got)
	}
}
