package server

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http/httptest"
	"testing"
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
