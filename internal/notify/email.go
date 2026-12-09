package notify

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/jackc/pgx/v5"

	"helpdesk-api/internal/jobs"
	"helpdesk-api/internal/mail"
)

// EmailJob mengirim satu email berisi semua notifikasi email yang tertunda untuk satu user di satu tiket.
// Bila user sudah nonaktif atau tidak lagi boleh melihat tiketnya, notifikasi ditandai selesai tanpa email.
func EmailJob(db DB, m mail.Mailer, webOrigin string) jobs.Handler {
	return func(ctx context.Context, raw json.RawMessage) error {
		var j emailJob
		if err := json.Unmarshal(raw, &j); err != nil {
			return err
		}
		return pgx.BeginFunc(ctx, db, func(tx pgx.Tx) error {
			var email, name, userType, status, ticketNo, title, lang string
			var reporter, visible bool
			err := tx.QueryRow(ctx, `
				SELECT u.email::text, u.name, u.user_type, u.status, u.locale, t.ticket_no, t.title, t.reporter_id = u.id,
				       t.client_product_id IN (SELECT visible_client_products(u.id))
				FROM users u, tickets t WHERE u.id = $1 AND t.id = $2`, j.UserID, j.TicketID).
				Scan(&email, &name, &userType, &status, &lang, &ticketNo, &title, &reporter, &visible)
			if errors.Is(err, pgx.ErrNoRows) {
				return nil
			}
			if err != nil {
				return err
			}
			rows, err := tx.Query(ctx, `
				SELECT id::text, event_type, payload FROM notifications
				WHERE user_id = $1 AND ticket_id = $2 AND email_pending
				ORDER BY id FOR UPDATE`, j.UserID, j.TicketID)
			if err != nil {
				return err
			}
			var ids, lines []string
			internal := userType == "internal"
			for rows.Next() {
				var id, ev string
				var b []byte
				if err := rows.Scan(&id, &ev, &b); err != nil {
					rows.Close()
					return err
				}
				var p Payload
				_ = json.Unmarshal(b, &p)
				ids = append(ids, id)
				lines = append(lines, Describe(lang, ev, p, internal, reporter))
			}
			rows.Close()
			if err := rows.Err(); err != nil {
				return err
			}
			if len(ids) == 0 {
				return nil
			}
			if status == "active" && visible {
				msg := mail.TicketDigest(lang, email, name, ticketNo, title, lines, webOrigin+TicketPath(internal, ticketNo))
				if err := m.Send(ctx, msg); err != nil {
					return err
				}
			}
			_, err = tx.Exec(ctx, `UPDATE notifications SET email_pending = false WHERE id = ANY($1::uuid[])`, ids)
			return err
		})
	}
}
