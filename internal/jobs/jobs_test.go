package jobs

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"os"
	"testing"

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

func TestWorker(t *testing.T) {
	tx := testTx(t)
	ctx := context.Background()
	var got []string
	w := &Worker{DB: tx, Log: slog.New(slog.NewTextHandler(io.Discard, nil)),
		Secret: map[string]bool{"rahasia": true},
		Handlers: map[string]Handler{
			"rahasia": func(_ context.Context, p json.RawMessage) error {
				var v struct{ Token string }
				_ = json.Unmarshal(p, &v)
				got = append(got, v.Token)
				return nil
			},
			"gagal": func(context.Context, json.RawMessage) error { return errors.New("smtp mati") },
		}}

	for _, j := range []struct {
		kind    string
		payload any
	}{{"rahasia", map[string]string{"token": "abc"}}, {"gagal", map[string]int{"n": 1}}, {"tak-dikenal", nil}} {
		if err := Enqueue(ctx, tx, j.kind, j.payload); err != nil {
			t.Fatal(err)
		}
	}
	for {
		ran, err := w.RunOne(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if !ran {
			break
		}
	}
	if len(got) != 1 || got[0] != "abc" {
		t.Fatalf("pekerjaan rahasia: %v", got)
	}

	type row struct {
		payload            string
		attempts           int
		done, failed, wait bool
		lastErr            *string
	}
	read := func(kind string) row {
		var r row
		if err := tx.QueryRow(ctx, `
			SELECT payload::text, attempts, done_at IS NOT NULL, failed_at IS NOT NULL, run_at > now(), last_error
			FROM jobs WHERE kind = $1`, kind).Scan(&r.payload, &r.attempts, &r.done, &r.failed, &r.wait, &r.lastErr); err != nil {
			t.Fatal(err)
		}
		return r
	}
	if r := read("rahasia"); !r.done || r.payload != "{}" {
		t.Fatalf("pekerjaan selesai harus ditandai dan payload rahasia dikosongkan: %+v", r)
	}
	if r := read("gagal"); r.done || r.failed || !r.wait || r.attempts != 1 || r.lastErr == nil || *r.lastErr != "smtp mati" {
		t.Fatalf("pekerjaan gagal harus dijadwalkan ulang: %+v", r)
	}
	if r := read("tak-dikenal"); !r.failed {
		t.Fatalf("jenis tak dikenal harus langsung gagal permanen: %+v", r)
	}

	// Percobaan terakhir gagal = gagal permanen.
	if _, err := tx.Exec(ctx, `UPDATE jobs SET run_at = now(), max_attempts = 2 WHERE kind = 'gagal'`); err != nil {
		t.Fatal(err)
	}
	if ran, err := w.RunOne(ctx); !ran || err != nil {
		t.Fatalf("mau menjalankan ulang pekerjaan gagal: %v %v", ran, err)
	}
	if r := read("gagal"); !r.failed || r.attempts != 2 {
		t.Fatalf("mau gagal permanen setelah 2 percobaan: %+v", r)
	}
}
