package sweep

import (
	"context"
	"encoding/json"
	"time"

	"github.com/jackc/pgx/v5"

	"helpdesk-api/internal/notify"
	"helpdesk-api/internal/sla"
)

// NeedInfoReminders: pengingat ke pelapor bila Butuh Info belum dijawab setelah N hari kerja (bawaan 2), sekali per masa tunggu.
func NeedInfoReminders(ctx context.Context, tx pgx.Tx, now time.Time) error {
	days := setting(ctx, tx, "auto.need_info_reminder_days", 2)
	closeDays := setting(ctx, tx, "auto.need_info_close_days", 7)
	if days <= 0 {
		return nil
	}
	rows, err := tx.Query(ctx, `
		SELECT t.id::text, t.waiting_since, t.reporter_id::text
		FROM tickets t
		WHERE t.status = 'need_info' AND t.waiting_since IS NOT NULL AND t.reporter_id IS NOT NULL
		  AND t.waiting_since <= $1::timestamptz - make_interval(days => $2)
		  AND (t.reminded_at IS NULL OR t.reminded_at < t.waiting_since)
		LIMIT 200 FOR UPDATE OF t SKIP LOCKED`, now, days)
	if err != nil {
		return err
	}
	type due struct {
		ID         string
		Since      time.Time
		ReporterID string
	}
	list, err := pgx.CollectRows(rows, pgx.RowToStructByPos[due])
	if err != nil || len(list) == 0 {
		return err
	}
	cal, err := sla.Load(ctx, tx, "")
	if err != nil {
		return err
	}
	for _, t := range list {
		if cal.AddBusinessDays(t.Since, days).After(now) {
			continue
		}
		if _, err := tx.Exec(ctx, `UPDATE tickets SET reminded_at = $2 WHERE id = $1`, t.ID, now); err != nil {
			return err
		}
		if err := notify.Direct(ctx, tx, notify.Reminder, t.ID, []string{t.ReporterID},
			notify.Payload{Kind: "need_info", Days: closeDays}); err != nil {
			return err
		}
	}
	return nil
}

// AutoClose menutup tiket yang terlalu lama menunggu klien: Butuh Info (bawaan 7 hari) dan Siap UAT (bawaan 5 hari).
// Keduanya berstatus Selesai dengan alasan auto_need_info / auto_uat, jadi klien masih bisa membuka ulang.
func AutoClose(ctx context.Context, tx pgx.Tx, now time.Time) error {
	for _, rule := range []struct {
		status, key, reason string
		def                 int
	}{
		{"need_info", "auto.need_info_close_days", "auto_need_info", 7},
		{"ready_for_uat", "auto.uat_close_days", "auto_uat", 5},
	} {
		days := setting(ctx, tx, rule.key, rule.def)
		if days <= 0 {
			continue
		}
		rows, err := tx.Query(ctx, `
			UPDATE tickets t SET status = 'resolved', close_reason = $3, resolved_at = $1, closed_by = NULL,
			       waiting_since = NULL, updated_at = $1, last_public_activity_at = $1
			WHERE t.id IN (SELECT id FROM tickets WHERE status = $2 AND waiting_since <= $1::timestamptz - make_interval(days => $4)
			               LIMIT 200 FOR UPDATE SKIP LOCKED)
			RETURNING t.id::text, t.reporter_id::text`, now, rule.status, rule.reason, days)
		if err != nil {
			return err
		}
		type closed struct {
			ID         string
			ReporterID *string
		}
		list, err := pgx.CollectRows(rows, pgx.RowToStructByPos[closed])
		if err != nil {
			return err
		}
		for _, t := range list {
			oldVal, _ := json.Marshal(map[string]any{"status": rule.status})
			newVal, _ := json.Marshal(map[string]any{"status": "resolved", "reason": rule.reason})
			if _, err := tx.Exec(ctx, `
				INSERT INTO ticket_events (ticket_id, event_type, old_value, new_value, visible_to_client)
				VALUES ($1, 'status_changed', $2, $3, true)`, t.ID, oldVal, newVal); err != nil {
				return err
			}
			if err := sla.Transition(ctx, tx, t.ID, rule.status, "resolved", now); err != nil {
				return err
			}
			users, err := watchersOf(ctx, tx, t.ID)
			if err != nil {
				return err
			}
			if t.ReporterID != nil {
				users = append([]string{*t.ReporterID}, users...)
			}
			if err := notify.Direct(ctx, tx, notify.AutoClosed, t.ID, users, notify.Payload{Kind: rule.reason, Days: days}); err != nil {
				return err
			}
		}
	}
	return nil
}

func watchersOf(ctx context.Context, tx pgx.Tx, ticketID string) ([]string, error) {
	rows, err := tx.Query(ctx, `
		SELECT w.user_id::text FROM ticket_watchers w JOIN users u ON u.id = w.user_id
		WHERE w.ticket_id = $1 ORDER BY w.created_at`, ticketID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}
