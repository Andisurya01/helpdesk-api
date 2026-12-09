package auth

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestSafeNext(t *testing.T) {
	cases := map[string]string{
		"":                      "",
		"/tiket/PTA-0012":       "/tiket/PTA-0012",
		"/internal?view=mine":   "/internal?view=mine",
		"https://jahat.test":    "",
		"//jahat.test/x":        "",
		"/\\jahat.test":         "",
		"tiket":                 "",
		"/masuk?error=failed":   "",
		"/a\r\nSet-Cookie: x=1": "",
	}
	for in, want := range cases {
		if got := SafeNext(in); got != want {
			t.Errorf("SafeNext(%q) = %q, mau %q", in, got, want)
		}
	}
}

func TestTokenUnikDanHashTetap(t *testing.T) {
	a, b := NewToken(), NewToken()
	if a == b || len(a) != 43 {
		t.Fatalf("token tidak acak atau panjang salah: %q %q", a, b)
	}
	if string(HashToken(a)) != string(HashToken(a)) || string(HashToken(a)) == string(HashToken(b)) {
		t.Fatal("hash token harus deterministik dan berbeda per token")
	}
}

func clientUser() *LoginUser {
	return &LoginUser{ID: "u-budi", Email: "budi@andalan.co.id", Name: "Budi", UserType: UserClient,
		Status: "active", OrgID: ptr("org-a"), OrgStatus: ptr("active"), InviteValid: true}
}

func TestLoginAturan(t *testing.T) {
	verified := Identity{Sub: "google-1", Email: "Budi@Andalan.co.id", EmailVerified: true}

	cases := []struct {
		name     string
		user     *LoginUser
		identity Identity
		wantCode string // kosong = berhasil
	}{
		{"berhasil, email beda huruf besar tetap cocok", clientUser(), verified, ""},
		{"email belum terverifikasi", clientUser(), Identity{Sub: "google-1", Email: "budi@andalan.co.id"}, ErrCodeEmailUnverified},
		{"email tidak terdaftar", nil, verified, ErrCodeNotRegistered},
		{"akun dinonaktifkan", func() *LoginUser { u := clientUser(); u.Status = "inactive"; return u }(), verified, ErrCodeInactive},
		{"undangan kedaluwarsa", func() *LoginUser { u := clientUser(); u.Status = "invited"; u.InviteValid = false; return u }(), verified, ErrCodeInviteExpired},
		{"undangan berlaku", func() *LoginUser { u := clientUser(); u.Status = "invited"; return u }(), verified, ""},
		{"PT dikunci", func() *LoginUser { u := clientUser(); u.OrgStatus = ptr("locked"); return u }(), verified, ErrCodeOrgLocked},
		{"akun Google lain dengan email sama", func() *LoginUser { u := clientUser(); u.GoogleSub = ptr("google-lain"); return u }(), verified, ErrCodeGoogleMismatch},
		{"akun Google yang sama", func() *LoginUser { u := clientUser(); u.GoogleSub = ptr("google-1"); return u }(), verified, ""},
		{"internal tanpa organisasi", &LoginUser{ID: "u-andi", Email: "budi@andalan.co.id", UserType: UserInternal, Status: "invited", InviteValid: true}, verified, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var store *fakeStore
			if tc.user != nil {
				store = newFakeStore(tc.user)
			} else {
				store = newFakeStore()
			}
			now := time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)
			svc := &Service{Store: store, SessionTTL: 14 * 24 * time.Hour, Now: func() time.Time { return now }}
			res, err := svc.Login(context.Background(), tc.identity, LoginMeta{IP: "127.0.0.1", Method: "google"})

			if tc.wantCode != "" {
				var le *LoginError
				if !errors.As(err, &le) || le.Code != tc.wantCode {
					t.Fatalf("mau ditolak %q, dapat %v", tc.wantCode, err)
				}
				if len(store.logins) != 0 {
					t.Fatal("login ditolak tapi sesi tetap dibuat")
				}
				if a := store.lastAudit(); a.Action != "auth.login_rejected" || a.Details["reason"] != tc.wantCode {
					t.Fatalf("penolakan harus tercatat di audit log, dapat %+v", a)
				}
				return
			}
			if err != nil {
				t.Fatalf("mau berhasil, dapat %v", err)
			}
			if res.Token == "" || len(store.logins) != 1 {
				t.Fatal("sesi tidak dibuat")
			}
			p := store.logins[0]
			if string(p.TokenHash) != string(HashToken(res.Token)) {
				t.Fatal("database harus menyimpan hash token, bukan token")
			}
			if !p.ExpiresAt.Equal(now.Add(14 * 24 * time.Hour)) {
				t.Fatalf("kedaluwarsa sesi salah: %v", p.ExpiresAt)
			}
			if store.lastAudit().Action != "auth.login" {
				t.Fatal("login harus tercatat di audit log")
			}
		})
	}
}
