package ticket

// Relasi antar tiket (PRD: Relasi antar tiket): Terkait dan Gabung. Hanya internal yang bisa mengubahnya.

import (
	"context"
	"errors"
	"strings"

	"github.com/gofiber/fiber/v2"
	"github.com/jackc/pgx/v5"
)

// TicketRef: tiket lain yang terlihat pembaca (tujuan/asal gabung).
type TicketRef struct {
	TicketNo string `json:"ticketNo"`
	Title    string `json:"title"`
	Status   string `json:"status"`
}

type MergeInput struct {
	Into string `json:"into"`
	Note string `json:"note"`
}

// loadRelations mengisi issue (internal), tujuan gabung, dan tiket yang digabung ke tiket ini.
func loadRelations(ctx context.Context, db DBTX, a Actor, d *Detail) error {
	args := pgx.NamedArgs{"id": d.ID, "actor": a.UserID}
	var into TicketRef
	err := db.QueryRow(ctx, `
		SELECT t.ticket_no, t.title, t.status FROM tickets s JOIN tickets t ON t.id = s.merged_into_id
		WHERE s.id = @id AND `+visible, args).Scan(&into.TicketNo, &into.Title, &into.Status)
	switch {
	case err == nil:
		d.MergedInto = &into
	case !errors.Is(err, pgx.ErrNoRows):
		return err
	}
	rows, err := db.Query(ctx, `
		SELECT t.ticket_no, t.title, t.status FROM tickets t
		WHERE t.merged_into_id = @id AND `+visible+` ORDER BY t.created_at`, args)
	if err != nil {
		return err
	}
	if d.MergedFrom, err = pgx.CollectRows(rows, pgx.RowToStructByPos[TicketRef]); err != nil {
		return err
	}
	if !a.Internal {
		return nil
	}
	open := !IsClosed(d.Status)
	d.Permissions.Relate = true
	d.Permissions.Merge = open
	d.Permissions.Issue = true
	var ref IssueRef
	err = db.QueryRow(ctx, `SELECT i.id, i.title, i.status FROM tickets t JOIN issues i ON i.id = t.issue_id WHERE t.id = $1`, d.ID).
		Scan(&ref.ID, &ref.Title, &ref.Status)
	switch {
	case err == nil:
		d.Issue = &ref
	case !errors.Is(err, pgx.ErrNoRows):
		return err
	}
	return nil
}

// findOther: tiket lain yang terlihat pembaca, dikunci.
func findOther(ctx context.Context, tx pgx.Tx, a Actor, ticketNo, field string) (locked, error) {
	t, err := lockTicket(ctx, tx, a, strings.ToUpper(strings.TrimSpace(ticketNo)))
	if errors.Is(err, ErrNotFound) {
		return t, FieldErrors{field: "Tiket tidak ditemukan"}
	}
	return t, err
}

// AddRelated menautkan dua tiket sebagai Terkait.
func (s PgStore) AddRelated(ctx context.Context, a Actor, ticketNo, otherNo string) error {
	if !a.Internal {
		return ErrForbidden
	}
	return pgx.BeginFunc(ctx, s.DB, func(tx pgx.Tx) error {
		t, err := lockTicket(ctx, tx, a, ticketNo)
		if err != nil {
			return err
		}
		o, err := findOther(ctx, tx, a, otherNo, "ticketNo")
		if err != nil {
			return err
		}
		if o.ID == t.ID {
			return FieldErrors{"ticketNo": "Tidak bisa menautkan tiket ke dirinya sendiri"}
		}
		var exists bool
		if err := tx.QueryRow(ctx, `
			SELECT EXISTS (SELECT 1 FROM ticket_links WHERE link_type = 'related'
				AND ((ticket_id = $1 AND related_ticket_id = $2) OR (ticket_id = $2 AND related_ticket_id = $1)))`,
			t.ID, o.ID).Scan(&exists); err != nil || exists {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO ticket_links (ticket_id, related_ticket_id, link_type, created_by) VALUES ($1, $2, 'related', $3)`,
			t.ID, o.ID, a.UserID); err != nil {
			return err
		}
		return relatedEvents(ctx, tx, a.UserID, t.ID, o.ID, "linked")
	})
}

// RemoveRelated melepas tautan Terkait (ke arah mana pun).
func (s PgStore) RemoveRelated(ctx context.Context, a Actor, ticketNo, otherNo string) error {
	if !a.Internal {
		return ErrForbidden
	}
	return pgx.BeginFunc(ctx, s.DB, func(tx pgx.Tx) error {
		t, err := lockTicket(ctx, tx, a, ticketNo)
		if err != nil {
			return err
		}
		o, err := lockTicket(ctx, tx, a, otherNo)
		if err != nil {
			return err
		}
		tag, err := tx.Exec(ctx, `
			DELETE FROM ticket_links WHERE link_type = 'related'
				AND ((ticket_id = $1 AND related_ticket_id = $2) OR (ticket_id = $2 AND related_ticket_id = $1))`, t.ID, o.ID)
		if err != nil || tag.RowsAffected() == 0 {
			return err
		}
		return relatedEvents(ctx, tx, a.UserID, t.ID, o.ID, "unlinked")
	})
}

// relatedEvents: kejadian internal di kedua tiket.
func relatedEvents(ctx context.Context, tx pgx.Tx, actorID, aID, bID, typ string) error {
	var aNo, bNo string
	if err := tx.QueryRow(ctx, `SELECT (SELECT ticket_no FROM tickets WHERE id = $1), (SELECT ticket_no FROM tickets WHERE id = $2)`,
		aID, bID).Scan(&aNo, &bNo); err != nil {
		return err
	}
	if err := addEvent(ctx, tx, aID, actorID, typ, nil, map[string]any{"ticketNo": bNo}, false); err != nil {
		return err
	}
	return addEvent(ctx, tx, bID, actorID, typ, nil, map[string]any{"ticketNo": aNo}, false)
}

// Merge menggabungkan tiket duplikat ke tiket utama di produk klien yang sama. Tiket sumber menjadi Dibatalkan
// (alasan duplikat), pelapornya menjadi pengikut tiket utama.
func (s PgStore) Merge(ctx context.Context, a Actor, ticketNo string, in MergeInput) error {
	if !a.Internal {
		return ErrForbidden
	}
	note := strings.TrimSpace(in.Note)
	if note != "" {
		var err error
		if note, err = ValidateBody(note); err != nil {
			return FieldErrors{"note": err.(FieldErrors)["body"]}
		}
	}
	return pgx.BeginFunc(ctx, s.DB, func(tx pgx.Tx) error {
		src, err := lockTicket(ctx, tx, a, ticketNo)
		if err != nil {
			return err
		}
		if strings.TrimSpace(in.Into) == "" {
			return FieldErrors{"into": "Isi nomor tiket utama"}
		}
		dst, err := findOther(ctx, tx, a, in.Into, "into")
		if err != nil {
			return err
		}
		switch {
		case dst.ID == src.ID:
			return FieldErrors{"into": "Tidak bisa menggabungkan tiket ke dirinya sendiri"}
		case IsClosed(src.Status):
			return ErrTransition
		case IsClosed(dst.Status):
			return FieldErrors{"into": "Tiket utama sudah ditutup"}
		case dst.ClientProductID != src.ClientProductID:
			return FieldErrors{"into": "Tiket utama harus dari PT dan produk yang sama. Untuk PT lain, pakai Issue Induk."}
		}
		var dstMerged bool
		if err := tx.QueryRow(ctx, `SELECT merged_into_id IS NOT NULL FROM tickets WHERE id = $1`, dst.ID).Scan(&dstMerged); err != nil {
			return err
		}
		if dstMerged {
			return FieldErrors{"into": "Tiket utama sudah digabung ke tiket lain"}
		}

		if err := applyStatus(ctx, tx, a.UserID, src.ID, src.Status, "cancelled", "duplicate", note, true); err != nil {
			return err
		}
		var srcNo, dstNo, orgID string
		var reporter *string
		if err := tx.QueryRow(ctx, `
			UPDATE tickets s SET merged_into_id = $2 FROM tickets d
			WHERE s.id = $1 AND d.id = $2
			RETURNING s.ticket_no, d.ticket_no, s.organization_id, s.reporter_id`, src.ID, dst.ID).
			Scan(&srcNo, &dstNo, &orgID, &reporter); err != nil {
			return err
		}
		// Pelapor dan pengikut tiket sumber ikut mendapat kabar dari tiket utama.
		if _, err := tx.Exec(ctx, `
			INSERT INTO ticket_watchers (ticket_id, user_id, source)
			SELECT $2::uuid, u, 'merged' FROM (
				SELECT reporter_id AS u FROM tickets WHERE id = $1 AND reporter_id IS NOT NULL
				UNION SELECT user_id FROM ticket_watchers WHERE ticket_id = $1
			) x
			WHERE u IS DISTINCT FROM (SELECT reporter_id FROM tickets WHERE id = $2)
			ON CONFLICT (ticket_id, user_id) DO NOTHING`, src.ID, dst.ID); err != nil {
			return err
		}
		if err := addEvent(ctx, tx, src.ID, a.UserID, "merged_into", nil, map[string]any{"ticketNo": dstNo}, true); err != nil {
			return err
		}
		if err := addEvent(ctx, tx, dst.ID, a.UserID, "merged_from", nil, map[string]any{"ticketNo": srcNo}, true); err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `
			INSERT INTO audit_logs (actor_id, organization_id, action, target_type, target_id, details)
			VALUES ($1, $2, 'ticket.merge', 'ticket', $3, jsonb_build_object('from', $4::text, 'into', $5::text))`,
			a.UserID, orgID, src.ID, srcNo, dstNo)
		return err
	})
}

// ---------- handler ----------

func (h *Handler) addRelated(c *fiber.Ctx) error {
	var in struct {
		TicketNo string `json:"ticketNo"`
	}
	if err := c.BodyParser(&in); err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "Format data tidak dikenali")
	}
	if err := h.Ext.AddRelated(c.UserContext(), h.actor(c), c.Params("no"), in.TicketNo); err != nil {
		return h.fail(c, err)
	}
	return c.SendStatus(fiber.StatusNoContent)
}

func (h *Handler) removeRelated(c *fiber.Ctx) error {
	if err := h.Ext.RemoveRelated(c.UserContext(), h.actor(c), c.Params("no"), c.Params("other")); err != nil {
		return h.fail(c, err)
	}
	return c.SendStatus(fiber.StatusNoContent)
}

func (h *Handler) merge(c *fiber.Ctx) error {
	var in MergeInput
	if err := c.BodyParser(&in); err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "Format data tidak dikenali")
	}
	if err := h.Ext.Merge(c.UserContext(), h.actor(c), c.Params("no"), in); err != nil {
		return h.fail(c, err)
	}
	return c.SendStatus(fiber.StatusNoContent)
}
