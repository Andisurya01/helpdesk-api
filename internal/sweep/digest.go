package sweep

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"

	"helpdesk-api/internal/notify"
)

// Digests mengirim ringkasan email (Fase 3 Tahap 3): harian untuk user internal, mingguan (mulai Senin) untuk
// Admin Klien, pada/ setelah jam kirim menurut zona waktu user. email_digests.last_period dicatat di transaksi
// yang sama dengan antrean email, jadi tiap periode diproses sekali saja. Periode tanpa isi tidak mengirim email.
func Digests(ctx context.Context, tx pgx.Tx, now time.Time) error {
	rows, err := tx.Query(ctx, `
		WITH u AS (
		    SELECT u.id, CASE WHEN u.user_type = 'internal' THEN 'daily' ELSE 'weekly' END AS kind,
		           ($1::timestamptz AT TIME ZONE u.timezone) AS local_now,
		           COALESCE(d.send_hour, $2) AS send_hour, d.last_period
		    FROM users u LEFT JOIN email_digests d ON d.user_id = u.id
		    WHERE u.status = 'active' AND COALESCE(d.enabled, true)
		      AND (u.user_type = 'internal' OR u.client_role = 'admin')),
		p AS (
		    SELECT id, kind, local_now, send_hour, last_period,
		           CASE WHEN kind = 'daily' THEN local_now::date ELSE date_trunc('week', local_now)::date END AS period
		    FROM u)
		SELECT id::text, kind, period FROM p
		WHERE local_now >= period + make_interval(hours => send_hour)
		  AND (last_period IS NULL OR last_period < period)
		ORDER BY id`, now, notify.DigestDefaultHour)
	if err != nil {
		return err
	}
	type due struct {
		UserID, Kind string
		Period       time.Time
	}
	list, err := pgx.CollectRows(rows, pgx.RowToStructByPos[due])
	if err != nil {
		return err
	}
	for _, u := range list {
		d, err := notify.BuildDigest(ctx, tx, u.UserID, u.Kind, now)
		if err != nil {
			return err
		}
		sent := !d.Empty()
		if sent {
			if err := notify.EnqueueDigest(ctx, tx, u.UserID, d); err != nil {
				return err
			}
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO email_digests (user_id, last_period, last_sent_at) VALUES ($1, $2, CASE WHEN $3 THEN $4::timestamptz END)
			ON CONFLICT (user_id) DO UPDATE SET last_period = EXCLUDED.last_period,
			    last_sent_at = COALESCE(EXCLUDED.last_sent_at, email_digests.last_sent_at)`,
			u.UserID, u.Period, sent, now); err != nil {
			return err
		}
	}
	return nil
}
