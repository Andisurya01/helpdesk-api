package ticket

// Buka ulang, laporan lanjutan, dan rating (PRD: Aturan otomatis — batas buka ulang 14 hari; Kerja developer — rating).

import (
	"context"
	"errors"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/gofiber/fiber/v2"
	"github.com/jackc/pgx/v5"
)

// TicketLink: tiket lain yang tertaut. Kind: follow_up_of (tiket ini lanjutan dari X) | follow_up (X lanjutan tiket ini) | related.
type TicketLink struct {
	Kind     string `json:"kind"`
	TicketNo string `json:"ticketNo"`
	Title    string `json:"title"`
	Status   string `json:"status"`
}

type Rating struct {
	Value     string    `json:"value"` // up | down
	Comment   *string   `json:"comment"`
	CreatedAt time.Time `json:"createdAt"`
}

type RatingInput struct {
	Value   string `json:"value"`
	Comment string `json:"comment"`
}

// reopenWindow: batas hari buka ulang tiket Selesai oleh klien (app_settings auto.reopen_window_days, bawaan 14).
func reopenWindow(ctx context.Context, db DBTX) int {
	var n int
	if err := db.QueryRow(ctx, `SELECT COALESCE((SELECT (value #>> '{}')::int FROM app_settings WHERE key = 'auto.reopen_window_days'), 14)`).Scan(&n); err != nil {
		return 14
	}
	return n
}

// withinReopenWindow: tiket Selesai masih boleh dibuka ulang klien.
func withinReopenWindow(ctx context.Context, db DBTX, ticketID string) (bool, error) {
	var ok bool
	err := db.QueryRow(ctx, `
		SELECT status = 'resolved' AND resolved_at IS NOT NULL AND resolved_at > now() - make_interval(days => $2)
		FROM tickets WHERE id = $1`, ticketID, reopenWindow(ctx, db)).Scan(&ok)
	return ok, err
}

// loadFollowUp mengisi tautan, rating, dan izin buka ulang/lanjutan/rating.
func loadFollowUp(ctx context.Context, db DBTX, a Actor, d *Detail) error {
	rows, err := db.Query(ctx, `
		SELECT CASE WHEN l.ticket_id = @id THEN l.link_type ELSE CASE l.link_type WHEN 'follow_up_of' THEN 'follow_up' ELSE l.link_type END END,
		       t.ticket_no, t.title, t.status
		FROM ticket_links l
		JOIN tickets t ON t.id = CASE WHEN l.ticket_id = @id THEN l.related_ticket_id ELSE l.ticket_id END
		WHERE (l.ticket_id = @id OR l.related_ticket_id = @id) AND `+visible+`
		ORDER BY t.created_at`, pgx.NamedArgs{"id": d.ID, "actor": a.UserID})
	if err != nil {
		return err
	}
	if d.Links, err = pgx.CollectRows(rows, pgx.RowToStructByPos[TicketLink]); err != nil {
		return err
	}

	var r Rating
	err = db.QueryRow(ctx, `SELECT value, comment, created_at FROM ticket_ratings WHERE ticket_id = $1`, d.ID).Scan(&r.Value, &r.Comment, &r.CreatedAt)
	switch {
	case err == nil:
		d.Rating = &r
	case !errors.Is(err, pgx.ErrNoRows):
		return err
	}

	if a.Internal || d.Status != "resolved" {
		return nil
	}
	isReporter := d.Reporter.ID != nil && *d.Reporter.ID == a.UserID
	d.Permissions.Rate = isReporter
	within, err := withinReopenWindow(ctx, db, d.ID)
	if err != nil {
		return err
	}
	if !within {
		d.Permissions.Transitions = without(d.Permissions.Transitions, "triage", true)
		d.Permissions.FollowUp = a.CanWrite()
	}
	return nil
}

// Rate: pelapor memberi 👍/👎 dan komentar opsional setelah tiket Selesai. Bisa diubah.
func (s PgStore) Rate(ctx context.Context, a Actor, ticketNo string, in RatingInput) error {
	if a.Internal {
		return ErrForbidden
	}
	comment := strings.TrimSpace(in.Comment)
	if in.Value != "up" && in.Value != "down" {
		return FieldErrors{"value": "Pilih puas atau tidak puas"}
	}
	if utf8.RuneCountInString(comment) > 1000 {
		return FieldErrors{"comment": "Komentar terlalu panjang"}
	}
	return pgx.BeginFunc(ctx, s.DB, func(tx pgx.Tx) error {
		t, err := lockTicket(ctx, tx, a, ticketNo)
		if err != nil {
			return err
		}
		var reporter *string
		if err := tx.QueryRow(ctx, `SELECT reporter_id::text FROM tickets WHERE id = $1`, t.ID).Scan(&reporter); err != nil {
			return err
		}
		if t.Status != "resolved" || reporter == nil || *reporter != a.UserID {
			return ErrForbidden
		}
		_, err = tx.Exec(ctx, `
			INSERT INTO ticket_ratings (ticket_id, user_id, value, comment) VALUES ($1, $2, $3, $4)
			ON CONFLICT (ticket_id) DO UPDATE SET value = EXCLUDED.value, comment = EXCLUDED.comment, user_id = EXCLUDED.user_id, created_at = now()`,
			t.ID, a.UserID, in.Value, nullable(comment))
		if err != nil {
			return err
		}
		return addEvent(ctx, tx, t.ID, a.UserID, "rated", nil, map[string]any{"value": in.Value}, false)
	})
}

// linkFollowUp menautkan tiket baru sebagai lanjutan tiket lama yang sudah ditutup (dan bisa dilihat pelapor).
func linkFollowUp(ctx context.Context, tx pgx.Tx, a Actor, newID, clientProductID, oldNo string) error {
	var oldID string
	err := tx.QueryRow(ctx, `
		SELECT t.id FROM tickets t
		WHERE t.ticket_no = @no AND t.status IN ('resolved', 'cancelled') AND t.client_product_id = @cp AND `+visible,
		pgx.NamedArgs{"no": oldNo, "cp": clientProductID, "actor": a.UserID}).Scan(&oldID)
	if errors.Is(err, pgx.ErrNoRows) {
		return FieldErrors{"followUpOf": "Tiket asal tidak ditemukan atau masih terbuka"}
	}
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `INSERT INTO ticket_links (ticket_id, related_ticket_id, link_type, created_by) VALUES ($1, $2, 'follow_up_of', $3)`,
		newID, oldID, a.UserID)
	return err
}

func (h *Handler) rate(c *fiber.Ctx) error {
	var in RatingInput
	if err := c.BodyParser(&in); err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "Format data tidak dikenali")
	}
	if err := h.Ext.Rate(c.UserContext(), h.actor(c), c.Params("no"), in); err != nil {
		return h.fail(c, err)
	}
	return c.SendStatus(fiber.StatusNoContent)
}
