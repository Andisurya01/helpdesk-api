// Package jobs: antrean kerja latar di tabel jobs (docs/TEKNOLOGI.md: menggantikan Redis/RabbitMQ).
// Pekerjaan dimasukkan dalam transaksi yang sama dengan perubahan datanya, jadi tidak ada email untuk
// data yang batal tersimpan. Worker mengambil dengan FOR UPDATE SKIP LOCKED dan mengulang dengan jeda.
package jobs

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

type Execer interface {
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
}

type DB interface {
	Execer
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// Enqueue memasukkan pekerjaan. Panggil dengan tx yang sama dengan perubahan datanya.
func Enqueue(ctx context.Context, db Execer, kind string, payload any) error {
	b, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	_, err = db.Exec(ctx, `INSERT INTO jobs (kind, payload) VALUES ($1, $2)`, kind, b)
	return err
}

// EnqueueOnce menjadwalkan pekerjaan delaySeconds dari sekarang, kecuali sudah ada pekerjaan tertunda
// dengan dedupeKey yang sama (dipakai untuk menggabungkan beberapa kejadian jadi satu email).
func EnqueueOnce(ctx context.Context, db Execer, kind string, payload any, dedupeKey string, delaySeconds int) error {
	b, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	_, err = db.Exec(ctx, `
		INSERT INTO jobs (kind, payload, dedupe_key, run_at) VALUES ($1, $2, $3, now() + make_interval(secs => $4))
		ON CONFLICT (dedupe_key) WHERE dedupe_key IS NOT NULL AND done_at IS NULL AND failed_at IS NULL DO NOTHING`,
		kind, b, dedupeKey, delaySeconds)
	return err
}

// Handler mengerjakan satu pekerjaan. Error = dicoba lagi nanti (sampai max_attempts).
type Handler func(ctx context.Context, payload json.RawMessage) error

type Worker struct {
	DB       DB
	Log      *slog.Logger
	Handlers map[string]Handler
	// Secret: jenis pekerjaan yang payload-nya berisi rahasia (mis. email bertautan masuk);
	// payload dikosongkan setelah selesai atau gagal permanen.
	Secret   map[string]bool
	Interval time.Duration
	name     string
}

// Run memproses antrean sampai ctx selesai.
func (w *Worker) Run(ctx context.Context) {
	host, _ := os.Hostname()
	w.name = fmt.Sprintf("%s:%d", host, os.Getpid())
	if w.Interval == 0 {
		w.Interval = 2 * time.Second
	}
	t := time.NewTicker(w.Interval)
	defer t.Stop()
	for {
		for {
			ran, err := w.RunOne(ctx)
			if err != nil {
				w.Log.Error("jobs: gagal mengambil pekerjaan", "err", err)
				break
			}
			if !ran {
				break
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// RunOne mengerjakan satu pekerjaan yang jatuh tempo. false = antrean kosong.
func (w *Worker) RunOne(ctx context.Context) (bool, error) {
	var id, kind string
	var payload json.RawMessage
	var attempts, maxAttempts int
	err := w.DB.QueryRow(ctx, `
		UPDATE jobs SET locked_at = now(), locked_by = $1, attempts = attempts + 1
		WHERE id = (
			SELECT id FROM jobs
			WHERE done_at IS NULL AND failed_at IS NULL AND run_at <= now()
			  AND (locked_at IS NULL OR locked_at < now() - interval '5 minutes')
			ORDER BY run_at
			FOR UPDATE SKIP LOCKED
			LIMIT 1)
		RETURNING id, kind, payload, attempts, max_attempts`, w.name).Scan(&id, &kind, &payload, &attempts, &maxAttempts)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}

	h, ok := w.Handlers[kind]
	var runErr error
	if !ok {
		runErr = fmt.Errorf("jenis pekerjaan tidak dikenal: %s", kind)
		attempts = maxAttempts
	} else {
		jctx, cancel := context.WithTimeout(ctx, time.Minute)
		runErr = h(jctx, payload)
		cancel()
	}

	secret := w.Secret[kind]
	switch {
	case runErr == nil:
		_, err = w.DB.Exec(ctx, `
			UPDATE jobs SET done_at = now(), locked_at = NULL, last_error = NULL,
			       payload = CASE WHEN $2 THEN '{}'::jsonb ELSE payload END
			WHERE id = $1`, id, secret)
	case attempts >= maxAttempts:
		w.Log.Error("jobs: gagal permanen", "kind", kind, "id", id, "err", runErr)
		_, err = w.DB.Exec(ctx, `
			UPDATE jobs SET failed_at = now(), locked_at = NULL, last_error = $2,
			       payload = CASE WHEN $3 THEN '{}'::jsonb ELSE payload END
			WHERE id = $1`, id, runErr.Error(), secret)
	default:
		// Jeda bertambah: 30 dtk, 2 mnt, 8 mnt, ...
		delay := time.Duration(30<<(2*(attempts-1))) * time.Second
		w.Log.Warn("jobs: gagal, dicoba lagi", "kind", kind, "id", id, "attempt", attempts, "retry_in", delay, "err", runErr)
		_, err = w.DB.Exec(ctx, `
			UPDATE jobs SET locked_at = NULL, last_error = $2, run_at = now() + make_interval(secs => $3)
			WHERE id = $1`, id, runErr.Error(), delay.Seconds())
	}
	return true, err
}
