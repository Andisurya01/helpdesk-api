// Package sweep menjalankan pemeriksaan berkala (Fase 2): pengingat kontrak, peringatan SLA, dan aturan otomatis
// (pengingat Butuh Info, tutup otomatis). Setiap tugas berjalan di transaksinya sendiri dengan kunci advisory,
// jadi aman bila API dijalankan lebih dari satu instance. Perubahannya ikut memicu notifikasi real-time biasa.
package sweep

import (
	"context"
	"encoding/json"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

type DB interface {
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
	Begin(ctx context.Context) (pgx.Tx, error)
}

// Task: satu pemeriksaan. Dipanggil di dalam transaksi; error membatalkan perubahan tugas itu saja.
type Task struct {
	Name string
	Run  func(ctx context.Context, tx pgx.Tx, now time.Time) error
}

type Runner struct {
	DB       DB
	Log      *slog.Logger
	Tasks    []Task
	Interval time.Duration
}

// Default: semua tugas berkala, berurutan.
func Default() []Task {
	return []Task{
		{"contract_reminders", ContractReminders},
		{"sla", SLAChecks},
		{"need_info_reminders", NeedInfoReminders},
		{"auto_close", AutoClose},
		{"digests", Digests},
	}
}

func (r *Runner) Run(ctx context.Context) {
	if r.Interval == 0 {
		r.Interval = time.Minute
	}
	t := time.NewTicker(r.Interval)
	defer t.Stop()
	for {
		r.RunOnce(ctx)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// RunOnce menjalankan semua tugas sekali.
func (r *Runner) RunOnce(ctx context.Context) {
	for i, task := range r.Tasks {
		err := pgx.BeginFunc(ctx, r.DB, func(tx pgx.Tx) error {
			var got bool
			if err := tx.QueryRow(ctx, `SELECT pg_try_advisory_xact_lock(7300, $1)`, i).Scan(&got); err != nil || !got {
				return err
			}
			return task.Run(ctx, tx, time.Now())
		})
		if err != nil && ctx.Err() == nil && r.Log != nil {
			r.Log.Error("sweep gagal", "task", task.Name, "err", err)
		}
	}
}

// setting membaca app_settings (jsonb) ke dst; nilai bawaan dipakai bila tidak ada atau tidak cocok.
func setting[T any](ctx context.Context, tx pgx.Tx, key string, def T) T {
	var raw []byte
	if err := tx.QueryRow(ctx, `SELECT value FROM app_settings WHERE key = $1`, key).Scan(&raw); err != nil {
		return def
	}
	var v T
	if err := json.Unmarshal(raw, &v); err != nil {
		return def
	}
	return v
}
