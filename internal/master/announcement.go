package master

// Pengumuman dan mode gangguan (PRD: Pengumuman dan mode gangguan). Dikelola Super Admin.

import (
	"context"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/gofiber/fiber/v2"
	"github.com/jackc/pgx/v5"

	"helpdesk-api/internal/notify"
)

type Announcement struct {
	ID              string     `json:"id"`
	Kind            string     `json:"kind"` // incident | maintenance | info
	ProductID       *string    `json:"productId"`
	ClientProductID *string    `json:"clientProductId"`
	ScopeName       string     `json:"scopeName"` // "Produk" atau "PT · Produk"
	TitleID         string     `json:"titleId"`
	TitleEN         string     `json:"titleEn"`
	BodyID          string     `json:"bodyId"`
	BodyEN          string     `json:"bodyEn"`
	StartsAt        time.Time  `json:"startsAt"`
	EndsAt          *time.Time `json:"endsAt"`
	ClosedAt        *time.Time `json:"closedAt"`
	State           string     `json:"state"` // active | upcoming | ended
	CreatedAt       time.Time  `json:"createdAt"`
}

type AnnouncementInput struct {
	Kind            string     `json:"kind"`
	ProductID       string     `json:"productId"`
	ClientProductID string     `json:"clientProductId"`
	TitleID         string     `json:"titleId"`
	TitleEN         string     `json:"titleEn"`
	BodyID          string     `json:"bodyId"`
	BodyEN          string     `json:"bodyEn"`
	StartsAt        *time.Time `json:"startsAt"`
	EndsAt          *time.Time `json:"endsAt"`
}

func (in *AnnouncementInput) Normalize() {
	for _, s := range []*string{&in.Kind, &in.ProductID, &in.ClientProductID, &in.TitleID, &in.TitleEN, &in.BodyID, &in.BodyEN} {
		*s = strings.TrimSpace(*s)
	}
}

func (in AnnouncementInput) Validate() error {
	e := FieldErrors{}
	if !oneOf(in.Kind, "incident", "maintenance", "info") {
		e["kind"] = "Pilih jenis pengumuman"
	}
	switch {
	case in.ProductID == "" && in.ClientProductID == "":
		e["scope"] = "Pilih produk atau Produk Klien"
	case in.ProductID != "" && in.ClientProductID != "":
		e["scope"] = "Pilih salah satu: produk atau Produk Klien"
	case in.ProductID != "" && !isUUID(in.ProductID), in.ClientProductID != "" && !isUUID(in.ClientProductID):
		e["scope"] = "Produk tidak ditemukan"
	}
	for k, v := range map[string]string{"titleId": in.TitleID, "titleEn": in.TitleEN} {
		if v == "" {
			e[k] = "Judul wajib diisi"
		} else if utf8.RuneCountInString(v) > 200 {
			e[k] = "Judul maksimal 200 karakter"
		}
	}
	for k, v := range map[string]string{"bodyId": in.BodyID, "bodyEn": in.BodyEN} {
		if utf8.RuneCountInString(v) > 5000 {
			e[k] = "Isi maksimal 5000 karakter"
		}
	}
	if in.EndsAt != nil && in.StartsAt != nil && !in.EndsAt.After(*in.StartsAt) {
		e["endsAt"] = "Waktu selesai harus setelah waktu mulai"
	}
	return e.orNil()
}

const announcementCols = `
	a.id, a.kind, a.product_id, a.client_product_id,
	CASE WHEN a.product_id IS NOT NULL THEN p.name ELSE o.code || ' · ' || cpp.name END,
	a.title_id, a.title_en, a.body_id, a.body_en, a.starts_at, a.ends_at, a.closed_at,
	CASE WHEN a.closed_at IS NOT NULL OR a.ends_at <= now() THEN 'ended' WHEN a.starts_at > now() THEN 'upcoming' ELSE 'active' END,
	a.created_at
	FROM announcements a
	LEFT JOIN products p ON p.id = a.product_id
	LEFT JOIN client_products cp ON cp.id = a.client_product_id
	LEFT JOIN products cpp ON cpp.id = cp.product_id
	LEFT JOIN organizations o ON o.id = cp.organization_id`

func scanAnnouncement(r pgx.CollectableRow) (Announcement, error) {
	var a Announcement
	err := r.Scan(&a.ID, &a.Kind, &a.ProductID, &a.ClientProductID, &a.ScopeName, &a.TitleID, &a.TitleEN, &a.BodyID, &a.BodyEN,
		&a.StartsAt, &a.EndsAt, &a.ClosedAt, &a.State, &a.CreatedAt)
	return a, err
}

// ListAnnouncements: yang belum berakhir dulu, lalu 30 hari terakhir.
func (s PgStore) ListAnnouncements(ctx context.Context) ([]Announcement, error) {
	rows, err := s.DB.Query(ctx, `SELECT `+announcementCols+`
		WHERE a.closed_at IS NULL AND (a.ends_at IS NULL OR a.ends_at > now()) OR a.created_at > now() - interval '30 days'
		ORDER BY (a.closed_at IS NULL AND (a.ends_at IS NULL OR a.ends_at > now())) DESC, a.starts_at DESC
		LIMIT 100`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, scanAnnouncement)
}

func (s PgStore) CreateAnnouncement(ctx context.Context, actorID string, in AnnouncementInput) (string, error) {
	in.Normalize()
	if err := in.Validate(); err != nil {
		return "", err
	}
	var id string
	err := pgx.BeginFunc(ctx, s.DB, func(tx pgx.Tx) error {
		if err := checkScope(ctx, tx, in); err != nil {
			return err
		}
		err := tx.QueryRow(ctx, `
			INSERT INTO announcements (kind, product_id, client_product_id, title_id, title_en, body_id, body_en, starts_at, ends_at, created_by)
			VALUES ($1, $2, $3, $4, $5, $6, $7, COALESCE($8, now()), $9, $10) RETURNING id`,
			in.Kind, nullable(in.ProductID), nullable(in.ClientProductID), in.TitleID, in.TitleEN, in.BodyID, in.BodyEN,
			in.StartsAt, in.EndsAt, actorID).Scan(&id)
		if err != nil {
			return err
		}
		if err := audit(ctx, tx, actorID, nil, "announcement.create", "announcement", id, map[string]any{"kind": in.Kind, "title": in.TitleID}); err != nil {
			return err
		}
		return notifyAnnouncement(ctx, tx, id, in)
	})
	return id, err
}

func (s PgStore) UpdateAnnouncement(ctx context.Context, actorID, id string, in AnnouncementInput) error {
	if !isUUID(id) {
		return ErrNotFound
	}
	in.Normalize()
	if err := in.Validate(); err != nil {
		return err
	}
	return pgx.BeginFunc(ctx, s.DB, func(tx pgx.Tx) error {
		if err := checkScope(ctx, tx, in); err != nil {
			return err
		}
		tag, err := tx.Exec(ctx, `
			UPDATE announcements SET kind = $2, product_id = $3, client_product_id = $4, title_id = $5, title_en = $6,
			       body_id = $7, body_en = $8, starts_at = COALESCE($9, starts_at), ends_at = $10, updated_at = now()
			WHERE id = $1`,
			id, in.Kind, nullable(in.ProductID), nullable(in.ClientProductID), in.TitleID, in.TitleEN, in.BodyID, in.BodyEN, in.StartsAt, in.EndsAt)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return ErrNotFound
		}
		return audit(ctx, tx, actorID, nil, "announcement.update", "announcement", id, nil)
	})
}

// CloseAnnouncement menutup pengumuman secara manual.
func (s PgStore) CloseAnnouncement(ctx context.Context, actorID, id string) error {
	if !isUUID(id) {
		return ErrNotFound
	}
	return pgx.BeginFunc(ctx, s.DB, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `UPDATE announcements SET closed_at = now(), updated_at = now() WHERE id = $1 AND closed_at IS NULL`, id)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return ErrNotFound
		}
		return audit(ctx, tx, actorID, nil, "announcement.close", "announcement", id, nil)
	})
}

func checkScope(ctx context.Context, tx pgx.Tx, in AnnouncementInput) error {
	var ok bool
	var err error
	if in.ProductID != "" {
		err = tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM products WHERE id = $1 AND archived_at IS NULL)`, in.ProductID).Scan(&ok)
	} else {
		err = tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM client_products WHERE id = $1)`, in.ClientProductID).Scan(&ok)
	}
	if err != nil {
		return err
	}
	if !ok {
		return FieldErrors{"scope": "Produk tidak ditemukan"}
	}
	return nil
}

// notifyAnnouncement: notifikasi "Pengumuman baru" ke semua user klien aktif yang memakai produk terkait.
func notifyAnnouncement(ctx context.Context, tx pgx.Tx, id string, in AnnouncementInput) error {
	rows, err := tx.Query(ctx, `
		SELECT DISTINCT u.id::text FROM users u
		JOIN client_products cp ON cp.id IN (SELECT visible_client_products(u.id))
		WHERE u.status = 'active' AND u.user_type = 'client' AND (cp.product_id = $1 OR cp.id = $2) AND cp.status = 'active'`,
		nullable(in.ProductID), nullable(in.ClientProductID))
	if err != nil {
		return err
	}
	users, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return err
	}
	return notify.Direct(ctx, tx, notify.Announcement, "", users, notify.Payload{
		Kind: in.Kind, Title: in.TitleID, TitleEN: in.TitleEN, Href: "/pengumuman",
	})
}

// AnnouncementScopes: pilihan cakupan di form — produk aktif, dan Produk Klien aktif ("KODE · Produk").
func (s PgStore) AnnouncementScopes(ctx context.Context) ([]NamedOption, []NamedOption, error) {
	rows, err := s.DB.Query(ctx, `SELECT id::text, name FROM products WHERE archived_at IS NULL ORDER BY name`)
	if err != nil {
		return nil, nil, err
	}
	products, err := pgx.CollectRows(rows, pgx.RowToStructByPos[NamedOption])
	if err != nil {
		return nil, nil, err
	}
	rows, err = s.DB.Query(ctx, `
		SELECT cp.id::text, o.code || ' · ' || p.name FROM client_products cp
		JOIN organizations o ON o.id = cp.organization_id JOIN products p ON p.id = cp.product_id
		WHERE cp.status = 'active' AND p.archived_at IS NULL ORDER BY o.code, p.name`)
	if err != nil {
		return nil, nil, err
	}
	cps, err := pgx.CollectRows(rows, pgx.RowToStructByPos[NamedOption])
	return products, cps, err
}

type AnnouncementStore interface {
	AnnouncementScopes(ctx context.Context) ([]NamedOption, []NamedOption, error)
	ListAnnouncements(ctx context.Context) ([]Announcement, error)
	CreateAnnouncement(ctx context.Context, actorID string, in AnnouncementInput) (string, error)
	UpdateAnnouncement(ctx context.Context, actorID, id string, in AnnouncementInput) error
	CloseAnnouncement(ctx context.Context, actorID, id string) error
}

func (h *Handler) listAnnouncements(c *fiber.Ctx) error {
	items, err := h.Announcements.ListAnnouncements(c.UserContext())
	if err != nil {
		return err
	}
	products, clientProducts, err := h.Announcements.AnnouncementScopes(c.UserContext())
	if err != nil {
		return err
	}
	return noStore(c).JSON(fiber.Map{"items": items, "products": products, "clientProducts": clientProducts})
}

func (h *Handler) createAnnouncement(c *fiber.Ctx) error {
	in, err := body[AnnouncementInput](c)
	if err != nil {
		return err
	}
	id, err := h.Announcements.CreateAnnouncement(c.UserContext(), h.actorID(c), in)
	if err != nil {
		return fail(c, err)
	}
	return c.Status(fiber.StatusCreated).JSON(fiber.Map{"id": id})
}

func (h *Handler) updateAnnouncement(c *fiber.Ctx) error {
	in, err := body[AnnouncementInput](c)
	if err != nil {
		return err
	}
	return done(c, h.Announcements.UpdateAnnouncement(c.UserContext(), h.actorID(c), c.Params("id"), in))
}

func (h *Handler) closeAnnouncement(c *fiber.Ctx) error {
	return done(c, h.Announcements.CloseAnnouncement(c.UserContext(), h.actorID(c), c.Params("id")))
}
