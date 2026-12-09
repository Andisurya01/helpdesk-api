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
