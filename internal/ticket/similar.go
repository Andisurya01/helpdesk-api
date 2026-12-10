package ticket

// Deteksi duplikat, "Saya juga mengalami ini", dan pengumuman aktif
// (PRD: Deteksi duplikat dan "Saya juga mengalami"; Pengumuman dan mode gangguan).

import (
	"context"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/gofiber/fiber/v2"
	"github.com/jackc/pgx/v5"

	"helpdesk-api/internal/i18n"
)

type SimilarTicket struct {
	TicketNo      string `json:"ticketNo"`
	Title         string `json:"title"`
	Status        string `json:"status"`
	AffectedCount int    `json:"affectedCount"`
	Mine          bool   `json:"mine"`     // pelapornya saya
	Affected      bool   `json:"affected"` // saya sudah menandai "Saya juga mengalami"
}

// Similar: hingga 5 tiket terbuka yang judulnya mirip, di Produk Klien yang sama dan terlihat oleh pengguna.
func (s PgStore) Similar(ctx context.Context, a Actor, clientProductID, q string) ([]SimilarTicket, error) {
	q = strings.TrimSpace(q)
	if utf8.RuneCountInString(q) < 4 || !isUUID(clientProductID) {
		return []SimilarTicket{}, nil
	}
	if utf8.RuneCountInString(q) > 200 {
		q = string([]rune(q)[:200])
	}
	rows, err := s.DB.Query(ctx, `
		SELECT t.ticket_no, t.title, t.status, t.affected_count,
		       t.reporter_id IS NOT DISTINCT FROM @actor::uuid,
		       EXISTS (SELECT 1 FROM ticket_watchers w WHERE w.ticket_id = t.id AND w.user_id = @actor AND w.source = 'affected')
		FROM tickets t
		WHERE t.client_product_id = @cp AND t.status NOT IN ('resolved', 'cancelled') AND `+visible+`
		  AND (t.title % @q OR t.title ILIKE '%' || @q || '%')
		ORDER BY similarity(t.title, @q) DESC, t.created_at DESC
		LIMIT 5`, pgx.NamedArgs{"actor": a.UserID, "cp": clientProductID, "q": q})
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[SimilarTicket])
}

// MarkAffected: klien yang juga mengalami masalah ini menjadi pengikut dan jumlah terdampak bertambah.
// Idempoten; pelapor sendiri tidak dihitung dua kali.
func (s PgStore) MarkAffected(ctx context.Context, a Actor, ticketNo string) error {
	if a.Internal || !a.CanWrite() {
		return ErrForbidden
	}
	return pgx.BeginFunc(ctx, s.DB, func(tx pgx.Tx) error {
		t, err := lockTicket(ctx, tx, a, ticketNo)
		if err != nil {
			return err
		}
		if IsClosed(t.Status) {
			return FieldErrors{"ticket": "Tiket ini sudah ditutup"}
		}
		var reporter bool
		var source *string
		err = tx.QueryRow(ctx, `
			SELECT t.reporter_id IS NOT DISTINCT FROM $2::uuid,
			       (SELECT w.source FROM ticket_watchers w WHERE w.ticket_id = t.id AND w.user_id = $2)
			FROM tickets t WHERE t.id = $1`, t.ID, a.UserID).Scan(&reporter, &source)
		if err != nil {
			return err
		}
		if reporter || (source != nil && *source == "affected") {
			return nil
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO ticket_watchers (ticket_id, user_id, source) VALUES ($1, $2, 'affected')
			ON CONFLICT (ticket_id, user_id) DO UPDATE SET source = 'affected'`, t.ID, a.UserID); err != nil {
			return err
		}
		var n int
		if err := tx.QueryRow(ctx, `UPDATE tickets SET affected_count = affected_count + 1, updated_at = now() WHERE id = $1 RETURNING affected_count`, t.ID).Scan(&n); err != nil {
			return err
		}
		return addEvent(ctx, tx, t.ID, a.UserID, "affected", nil, map[string]any{"count": n}, false)
	})
}

// loadAffected mengisi izin "Saya juga mengalami ini" untuk klien yang bukan pelapor.
func loadAffected(ctx context.Context, db DBTX, a Actor, d *Detail) error {
	if a.Internal || IsClosed(d.Status) {
		return nil
	}
	if d.Reporter.ID != nil && *d.Reporter.ID == a.UserID {
		return nil
	}
	err := db.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM ticket_watchers WHERE ticket_id = $1 AND user_id = $2 AND source = 'affected')`,
		d.ID, a.UserID).Scan(&d.MeAffected)
	d.Permissions.Affected = a.CanWrite() && !d.MeAffected
	return err
}

// ---------- pengumuman aktif ----------

type ActiveAnnouncement struct {
	ID              string     `json:"id"`
	Kind            string     `json:"kind"`
	ProductID       string     `json:"productId"`
	ProductName     string     `json:"productName"`
	ClientProductID *string    `json:"clientProductId"`
	TitleID         string     `json:"titleId"`
	TitleEN         string     `json:"titleEn"`
	BodyID          string     `json:"bodyId"`
	BodyEN          string     `json:"bodyEn"`
	StartsAt        time.Time  `json:"startsAt"`
	EndsAt          *time.Time `json:"endsAt"`
	Upcoming        bool       `json:"upcoming"`
}

// activeAnnouncementsSQL: pengumuman yang sedang berjalan, plus maintenance yang mulai dalam 7 hari.
const activeAnnouncementsSQL = `
	a.closed_at IS NULL AND (a.ends_at IS NULL OR a.ends_at > now())
	AND (a.starts_at <= now() OR (a.kind = 'maintenance' AND a.starts_at <= now() + interval '7 days'))`

// ActiveAnnouncements: pengumuman aktif untuk produk yang bisa dilihat pengguna. clientProductID opsional.
func (s PgStore) ActiveAnnouncements(ctx context.Context, a Actor, clientProductID string) ([]ActiveAnnouncement, error) {
	if clientProductID != "" && !isUUID(clientProductID) {
		return []ActiveAnnouncement{}, nil
	}
	rows, err := s.DB.Query(ctx, `
		SELECT a.id, a.kind, p.id, p.name, a.client_product_id, a.title_id, a.title_en, a.body_id, a.body_en,
		       a.starts_at, a.ends_at, a.starts_at > now()
		FROM announcements a
		LEFT JOIN client_products acp ON acp.id = a.client_product_id
		JOIN products p ON p.id = COALESCE(a.product_id, acp.product_id)
		WHERE `+activeAnnouncementsSQL+`
		  AND EXISTS (
		      SELECT 1 FROM client_products cp
		      WHERE cp.id IN (SELECT visible_client_products(@actor)) AND cp.status = 'active'
		        AND (cp.id = a.client_product_id OR cp.product_id = a.product_id)
		        AND (@cp::uuid IS NULL OR cp.id = @cp::uuid))
		ORDER BY (a.kind = 'incident') DESC, a.starts_at DESC
		LIMIT 20`, pgx.NamedArgs{"actor": a.UserID, "cp": nullUUID(clientProductID)})
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[ActiveAnnouncement])
}

func nullUUID(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

// ---------- handler ----------

func (h *Handler) similar(c *fiber.Ctx) error {
	a := h.actor(c)
	res, err := h.Ext.Similar(c.UserContext(), a, c.Query("clientProductId"), c.Query("q"))
	if err != nil {
		return h.fail(c, err)
	}
	// Saran artikel bantuan (≤3) untuk judul yang sama, dengan penyaring pembaca yang sama dengan /bantuan.
	articles, err := h.Ext.SuggestKB(c.UserContext(), a, i18n.FromCtx(c), c.Query("clientProductId"), c.Query("q"))
	if err != nil {
		return h.fail(c, err)
	}
	return noStore(c).JSON(fiber.Map{"items": res, "articles": articles})
}

func (h *Handler) markAffected(c *fiber.Ctx) error {
	if err := h.Ext.MarkAffected(c.UserContext(), h.actor(c), c.Params("no")); err != nil {
		return h.fail(c, err)
	}
	return c.SendStatus(fiber.StatusNoContent)
}

func (h *Handler) activeAnnouncements(c *fiber.Ctx) error {
	res, err := h.Ext.ActiveAnnouncements(c.UserContext(), h.actor(c), c.Query("clientProductId"))
	if err != nil {
		return h.fail(c, err)
	}
	return noStore(c).JSON(fiber.Map{"items": res})
}
