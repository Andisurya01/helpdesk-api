package auth

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/gofiber/fiber/v2"
)

const web = "http://localhost:3005"

func newTestApp(store *fakeStore, prov *fakeProvider, devLogin bool) *fiber.App {
	h := &Handler{
		Service:   &Service{Store: store, SessionTTL: time.Hour},
		Provider:  prov,
		Log:       slog.New(slog.NewTextHandler(io.Discard, nil)),
		WebOrigin: web,
		DevLogin:  devLogin,
	}
	app := fiber.New(fiber.Config{ErrorHandler: func(c *fiber.Ctx, err error) error {
		code := fiber.StatusInternalServerError
		if fe, ok := err.(*fiber.Error); ok {
			code = fe.Code
		}
		return c.SendStatus(code)
	}})
	h.Mount(app)
	return app
}

func do(t *testing.T, app *fiber.App, req *http.Request) *http.Response {
	t.Helper()
	resp, err := app.Test(req, -1)
	if err != nil {
		t.Fatal(err)
	}
	return resp
}

func cookieOf(resp *http.Response, name string) *http.Cookie {
	for _, c := range resp.Cookies() {
		if c.Name == name {
			return c
		}
	}
	return nil
}

func TestMeTanpaSesi401(t *testing.T) {
	app := newTestApp(newFakeStore(), &fakeProvider{}, false)
	resp := do(t, app, httptest.NewRequest("GET", "/auth/me", nil))
	if resp.StatusCode != 401 {
		t.Fatalf("status = %d, mau 401", resp.StatusCode)
	}
}

func TestAlurGoogleLengkap(t *testing.T) {
	store := newFakeStore(clientUser())
	prov := &fakeProvider{identity: Identity{Sub: "google-1", Email: "budi@andalan.co.id", EmailVerified: true}}
	app := newTestApp(store, prov, false)

	// 1. Mulai login: diarahkan ke Google dan cookie state dipasang.
	resp := do(t, app, httptest.NewRequest("GET", "/auth/google/login?next=/tiket/PTA-0012", nil))
	if resp.StatusCode != 302 || !strings.HasPrefix(resp.Header.Get("Location"), "https://accounts.google.test/") {
		t.Fatalf("mau redirect ke Google, dapat %d %s", resp.StatusCode, resp.Header.Get("Location"))
	}
	st := cookieOf(resp, oauthCookie)
	if st == nil || !st.HttpOnly {
		t.Fatal("cookie state OAuth harus dipasang dan httpOnly")
	}

	// 2. Callback dengan state yang salah ditolak.
	bad := httptest.NewRequest("GET", "/auth/google/callback?code=kode-ok&state=palsu", nil)
	bad.AddCookie(&http.Cookie{Name: oauthCookie, Value: st.Value})
	resp = do(t, app, bad)
	if loc := resp.Header.Get("Location"); loc != web+"/masuk?error=state" {
		t.Fatalf("state salah harus ditolak, dapat %s", loc)
	}

	// 3. Callback benar: sesi dibuat, diarahkan ke halaman tujuan.
	ok := httptest.NewRequest("GET", "/auth/google/callback?code=kode-ok&state="+url.QueryEscape(prov.gotState), nil)
	ok.AddCookie(&http.Cookie{Name: oauthCookie, Value: st.Value})
	resp = do(t, app, ok)
	if loc := resp.Header.Get("Location"); loc != web+"/tiket/PTA-0012" {
		t.Fatalf("mau ke halaman tujuan, dapat %s", loc)
	}
	sess := cookieOf(resp, SessionCookie)
	if sess == nil || !sess.HttpOnly || sess.SameSite != http.SameSiteLaxMode {
		t.Fatalf("cookie sesi harus httpOnly + SameSite=Lax, dapat %+v", sess)
	}

	// 4. /auth/me dengan cookie sesi.
	me := httptest.NewRequest("GET", "/auth/me", nil)
	me.AddCookie(&http.Cookie{Name: SessionCookie, Value: sess.Value})
	resp = do(t, app, me)
	if resp.StatusCode != 200 {
		t.Fatalf("/auth/me status = %d", resp.StatusCode)
	}
	var body struct {
		User struct {
			Email    string `json:"email"`
			UserType string `json:"userType"`
		} `json:"user"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&body)
	if body.User.Email != "budi@andalan.co.id" || body.User.UserType != UserClient {
		t.Fatalf("isi /auth/me salah: %+v", body)
	}

	// 5. Logout dari luar aplikasi web ditolak (CSRF), dari web diterima.
	evil := httptest.NewRequest("POST", "/auth/logout", nil)
	evil.Header.Set("Origin", "https://jahat.test")
	evil.AddCookie(&http.Cookie{Name: SessionCookie, Value: sess.Value})
	if resp = do(t, app, evil); resp.StatusCode != 403 {
		t.Fatalf("logout dari origin asing harus 403, dapat %d", resp.StatusCode)
	}
	out := httptest.NewRequest("POST", "/auth/logout", nil)
	out.Header.Set("Origin", web)
	out.AddCookie(&http.Cookie{Name: SessionCookie, Value: sess.Value})
	if resp = do(t, app, out); resp.StatusCode != 204 {
		t.Fatalf("logout status = %d, mau 204", resp.StatusCode)
	}

	// 6. Setelah logout, cookie lama tidak berlaku lagi.
	again := httptest.NewRequest("GET", "/auth/me", nil)
	again.AddCookie(&http.Cookie{Name: SessionCookie, Value: sess.Value})
	if resp = do(t, app, again); resp.StatusCode != 401 {
		t.Fatalf("sesi yang sudah logout harus 401, dapat %d", resp.StatusCode)
	}
}

func TestCallbackEmailTidakTerdaftar(t *testing.T) {
	prov := &fakeProvider{identity: Identity{Sub: "g", Email: "orang@lain.id", EmailVerified: true}}
	app := newTestApp(newFakeStore(clientUser()), prov, false)
	resp := do(t, app, httptest.NewRequest("GET", "/auth/google/login", nil))
	st := cookieOf(resp, oauthCookie)
	req := httptest.NewRequest("GET", "/auth/google/callback?code=kode-ok&state="+url.QueryEscape(prov.gotState), nil)
	req.AddCookie(&http.Cookie{Name: oauthCookie, Value: st.Value})
	resp = do(t, app, req)
	if loc := resp.Header.Get("Location"); loc != web+"/masuk?error=not_registered" {
		t.Fatalf("dapat %s", loc)
	}
	if cookieOf(resp, SessionCookie) != nil {
		t.Fatal("tidak boleh ada cookie sesi")
	}
}

func TestNextTidakBolehKeSitusLain(t *testing.T) {
	prov := &fakeProvider{identity: Identity{Sub: "google-1", Email: "budi@andalan.co.id", EmailVerified: true}}
	app := newTestApp(newFakeStore(clientUser()), prov, false)
	resp := do(t, app, httptest.NewRequest("GET", "/auth/google/login?next=//jahat.test", nil))
	st := cookieOf(resp, oauthCookie)
	req := httptest.NewRequest("GET", "/auth/google/callback?code=kode-ok&state="+url.QueryEscape(prov.gotState), nil)
	req.AddCookie(&http.Cookie{Name: oauthCookie, Value: st.Value})
	resp = do(t, app, req)
	if loc := resp.Header.Get("Location"); loc != web+"/" {
		t.Fatalf("next asing harus diganti halaman awal, dapat %s", loc)
	}
}

func TestDevLoginHanyaBilaAktif(t *testing.T) {
	off := newTestApp(newFakeStore(clientUser()), &fakeProvider{}, false)
	if resp := do(t, off, httptest.NewRequest("GET", "/auth/dev/login?email=budi@andalan.co.id", nil)); resp.StatusCode != 404 {
		t.Fatalf("dev login mati harus 404, dapat %d", resp.StatusCode)
	}
	on := newTestApp(newFakeStore(clientUser()), &fakeProvider{}, true)
	resp := do(t, on, httptest.NewRequest("GET", "/auth/dev/login?email=budi@andalan.co.id", nil))
	if resp.Header.Get("Location") != web+"/" || cookieOf(resp, SessionCookie) == nil {
		t.Fatalf("dev login aktif harus membuat sesi, dapat %d %s", resp.StatusCode, resp.Header.Get("Location"))
	}
}
