package server

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http/httptest"
	"testing"

	"github.com/gofiber/fiber/v2"
	"helpdesk-api/internal/auth"
)

type fakeDB struct{ err error }

func (f fakeDB) Ping(context.Context) error { return f.err }

func newTestApp(dbErr error) *Deps {
	return &Deps{DB: fakeDB{err: dbErr}, Log: slog.New(slog.NewTextHandler(io.Discard, nil)), WebOrigin: "http://localhost:3005", Version: "test"}
}

func TestHealth(t *testing.T) {
	cases := []struct {
		name       string
		dbErr      error
		wantStatus int
		wantDB     string
	}{
		{"database sehat", nil, 200, "ok"},
		{"database mati", errors.New("down"), 503, "down"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			app := New(*newTestApp(tc.dbErr))
			resp, err := app.Test(httptest.NewRequest("GET", "/health", nil))
			if err != nil {
				t.Fatal(err)
			}
			if resp.StatusCode != tc.wantStatus {
				t.Fatalf("status = %d, mau %d", resp.StatusCode, tc.wantStatus)
			}
			var body map[string]string
			if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
				t.Fatal(err)
			}
			if body["database"] != tc.wantDB {
				t.Fatalf("database = %q, mau %q", body["database"], tc.wantDB)
			}
		})
	}
}

func TestNotFoundBerbentukErrorStandar(t *testing.T) {
	app := New(*newTestApp(nil))
	resp, err := app.Test(httptest.NewRequest("GET", "/tidak-ada", nil))
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != 404 {
		t.Fatalf("status = %d, mau 404", resp.StatusCode)
	}
	var body ErrorBody
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		t.Fatal(err)
	}
	if body.Error.Code != "not_found" {
		t.Fatalf("code = %q, mau not_found", body.Error.Code)
	}
}

// CORS global (origin helpdesk-web, dengan cookie) tidak boleh menjawab rute widget publik:
// /widget/v1 memeriksa origin sendiri per kunci.
func TestCORSGlobalMelewatiWidget(t *testing.T) {
	app := New(*newTestApp(nil))
	req := httptest.NewRequest("OPTIONS", "/widget/v1/config", nil)
	req.Header.Set("Origin", "http://localhost:3005")
	req.Header.Set("Access-Control-Request-Method", "GET")
	resp, err := app.Test(req)
	if err != nil {
		t.Fatal(err)
	}
	if resp.Header.Get("Access-Control-Allow-Origin") != "" || resp.Header.Get("Access-Control-Allow-Credentials") != "" {
		t.Fatalf("CORS global ikut menjawab /widget: %v", resp.Header)
	}
	// Webhook GitHub dipanggil server ke server: CORS global juga tidak menjawabnya.
	req = httptest.NewRequest("OPTIONS", "/webhooks/github", nil)
	req.Header.Set("Origin", "http://localhost:3005")
	req.Header.Set("Access-Control-Request-Method", "POST")
	if resp, _ = app.Test(req); resp.Header.Get("Access-Control-Allow-Origin") != "" {
		t.Fatalf("CORS global ikut menjawab /webhooks: %v", resp.Header)
	}
	req = httptest.NewRequest("OPTIONS", "/tickets", nil)
	req.Header.Set("Origin", "http://localhost:3005")
	req.Header.Set("Access-Control-Request-Method", "GET")
	if resp, _ = app.Test(req); resp.Header.Get("Access-Control-Allow-Origin") != "http://localhost:3005" {
		t.Fatalf("rute lain tetap memakai CORS global: %v", resp.Header)
	}
}

// publicRoutes meniru rute yang dipasang modul tiket sesudah modul auth.
type publicRoutes struct{}

func (publicRoutes) Mount(app *fiber.App) {
	ok := func(c *fiber.Ctx) error { return c.SendStatus(fiber.StatusOK) }
	app.Post("/widget/v1/reports", ok)
	app.Post("/webhooks/github", ok)
	app.Post("/tickets", ok)
}

// Urutan modul sama dengan cmd/api: penjaga Origin milik auth tidak boleh menolak widget (dipanggil dari situs klien)
// dan webhook (tanpa Origin), tetapi tetap berlaku untuk rute lain.
func TestPenjagaOriginMelewatiRutePublik(t *testing.T) {
	d := newTestApp(nil)
	d.Modules = []Module{&auth.Handler{WebOrigin: d.WebOrigin}, publicRoutes{}}
	app := New(*d)
	cases := []struct {
		path, origin string
		want         int
	}{
		{"/widget/v1/reports", "https://app.klien.test", 200},
		{"/webhooks/github", "", 200},
		{"/tickets", "https://app.klien.test", 403},
		{"/tickets", "", 403},
		{"/tickets", d.WebOrigin, 200},
	}
	for _, tc := range cases {
		req := httptest.NewRequest("POST", tc.path, nil)
		if tc.origin != "" {
			req.Header.Set("Origin", tc.origin)
		}
		resp, err := app.Test(req)
		if err != nil {
			t.Fatal(err)
		}
		if resp.StatusCode != tc.want {
			t.Errorf("POST %s dari %q = %d, mau %d", tc.path, tc.origin, resp.StatusCode, tc.want)
		}
	}
}

// Batas percobaan login tidak boleh menghitung /auth/me: server Next memanggilnya di setiap halaman dari satu IP.
func TestBatasLoginTidakMenghitungAuthMe(t *testing.T) {
	d := newTestApp(nil)
	d.Modules = []Module{&auth.Handler{WebOrigin: d.WebOrigin}}
	app := New(*d)
	hit := func(method, path string) int {
		req := httptest.NewRequest(method, path, nil)
		req.Header.Set("Origin", d.WebOrigin)
		resp, err := app.Test(req)
		if err != nil {
			t.Fatal(err)
		}
		return resp.StatusCode
	}
	for i := range 40 {
		if got := hit("GET", "/auth/me"); got != 401 {
			t.Fatalf("/auth/me ke-%d = %d, mau 401", i+1, got)
		}
	}
	last := 0
	for range 31 {
		last = hit("POST", "/auth/logout")
	}
	if last != 429 {
		t.Fatalf("rute /auth lain tetap dibatasi: %d, mau 429", last)
	}
}
