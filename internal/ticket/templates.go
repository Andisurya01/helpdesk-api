package ticket

// Template balasan dua bahasa (PRD: Percakapan). Saat dipakai, web memilih bahasa sesuai bahasa pelapor,
// dan bila template mengubah status, balasan dikirim lewat perubahan status dengan catatan.

import (
	"context"
	"errors"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/gofiber/fiber/v2"
	"github.com/jackc/pgx/v5"
)

type ReplyTemplate struct {
	ID          string    `json:"id"`
	Title       string    `json:"title"`
	BodyID      string    `json:"bodyId"`
	BodyEN      string    `json:"bodyEn"`
	ProductID   *string   `json:"productId"`
	ProductName *string   `json:"productName"`
	SetsStatus  *string   `json:"setsStatus"`
	Shared      bool      `json:"shared"`
	CreatedBy   string    `json:"createdBy"`
	CreatorName string    `json:"creatorName"`
	Editable    bool      `json:"editable"`
	UpdatedAt   time.Time `json:"updatedAt"`
}

type TemplateInput struct {
	Title      string `json:"title"`
	BodyID     string `json:"bodyId"`
	BodyEN     string `json:"bodyEn"`
	ProductID  string `json:"productId"`
	SetsStatus string `json:"setsStatus"`
	Shared     bool   `json:"shared"`
}

func (in *TemplateInput) validate() error {
	in.Title, in.BodyID, in.BodyEN = strings.TrimSpace(in.Title), strings.TrimSpace(in.BodyID), strings.TrimSpace(in.BodyEN)
	in.ProductID, in.SetsStatus = strings.TrimSpace(in.ProductID), strings.TrimSpace(in.SetsStatus)
	e := FieldErrors{}
	if in.Title == "" {
		e["title"] = "Isi nama template"
	} else if utf8.RuneCountInString(in.Title) > 100 {
		e["title"] = "Nama maksimal 100 karakter"
	}
	if in.BodyID == "" {
		e["bodyId"] = "Isi balasan Bahasa Indonesia"
	}
	if in.BodyEN == "" {
		e["bodyEn"] = "Isi balasan Bahasa Inggris"
	}
	for k, v := range map[string]string{"bodyId": in.BodyID, "bodyEn": in.BodyEN} {
		if utf8.RuneCountInString(v) > 20000 {
			e[k] = "Balasan terlalu panjang"
		}
	}
	if in.ProductID != "" && !isUUID(in.ProductID) {
		e["productId"] = "Produk tidak ditemukan"
	}
	switch in.SetsStatus {
	case "", "need_info", "in_progress", "ready_for_uat", "resolved":
	default:
		e["setsStatus"] = "Status tidak dikenal"
	}
	if len(e) > 0 {
		return e
	}
	return nil
}

// ListTemplates: template bersama dan milik sendiri.
func (s PgStore) ListTemplates(ctx context.Context, a Actor) ([]ReplyTemplate, error) {
	if !a.Internal {
		return nil, ErrForbidden
	}
	rows, err := s.DB.Query(ctx, `
		SELECT rt.id, rt.title, rt.body_id, rt.body_en, rt.product_id, p.name, rt.sets_status, rt.shared,
		       rt.created_by::text, u.name, rt.created_by = $1 OR $2, rt.updated_at
		FROM reply_templates rt JOIN users u ON u.id = rt.created_by LEFT JOIN products p ON p.id = rt.product_id
		WHERE rt.shared OR rt.created_by = $1
		ORDER BY rt.title`, a.UserID, a.InternalRole == "super_admin")
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[ReplyTemplate])
}

func (s PgStore) CreateTemplate(ctx context.Context, a Actor, in TemplateInput) (string, error) {
	if !a.Internal {
		return "", ErrForbidden
	}
	if err := in.validate(); err != nil {
		return "", err
	}
	var id string
	err := s.DB.QueryRow(ctx, `
		INSERT INTO reply_templates (title, body_id, body_en, product_id, sets_status, shared, created_by)
		VALUES ($1, $2, $3, $4, $5, $6, $7) RETURNING id`,
		in.Title, in.BodyID, in.BodyEN, nullable(in.ProductID), nullable(in.SetsStatus), in.Shared, a.UserID).Scan(&id)
	return id, templateErr(err)
}

// UpdateTemplate: pembuat atau Super Admin.
func (s PgStore) UpdateTemplate(ctx context.Context, a Actor, id string, in TemplateInput) error {
	if !a.Internal || !isUUID(id) {
		return ErrNotFound
	}
	if err := in.validate(); err != nil {
		return err
	}
	tag, err := s.DB.Exec(ctx, `
		UPDATE reply_templates SET title = $2, body_id = $3, body_en = $4, product_id = $5, sets_status = $6, shared = $7, updated_at = now()
		WHERE id = $1 AND (created_by = $8 OR $9)`,
		id, in.Title, in.BodyID, in.BodyEN, nullable(in.ProductID), nullable(in.SetsStatus), in.Shared, a.UserID, a.InternalRole == "super_admin")
	if err != nil {
		return templateErr(err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// DeleteTemplate: pesan yang pernah memakai template tetap ada (template_id dikosongkan).
func (s PgStore) DeleteTemplate(ctx context.Context, a Actor, id string) error {
	if !a.Internal || !isUUID(id) {
		return ErrNotFound
	}
	return pgx.BeginFunc(ctx, s.DB, func(tx pgx.Tx) error {
		var ok bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM reply_templates WHERE id = $1 AND (created_by = $2 OR $3))`,
			id, a.UserID, a.InternalRole == "super_admin").Scan(&ok); err != nil {
			return err
		}
		if !ok {
			return ErrNotFound
		}
		if _, err := tx.Exec(ctx, `UPDATE ticket_messages SET template_id = NULL WHERE template_id = $1`, id); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `DELETE FROM reply_templates WHERE id = $1`, id)
		return err
	})
}

func templateErr(err error) error {
	if err != nil && strings.Contains(err.Error(), "reply_templates_product_id_fkey") {
		return FieldErrors{"productId": "Produk tidak ditemukan"}
	}
	return err
}

// ---------- handler ----------

// TemplateProducts: produk yang bisa dilihat pengguna, untuk pilihan "berlaku untuk produk".
func (s PgStore) TemplateProducts(ctx context.Context, a Actor) ([]Option, error) {
	rows, err := s.DB.Query(ctx, `
		SELECT DISTINCT p.id::text, p.name FROM client_products cp JOIN products p ON p.id = cp.product_id
		WHERE cp.id IN (SELECT visible_client_products($1)) AND p.archived_at IS NULL ORDER BY p.name`, a.UserID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[Option])
}

func (h *Handler) listTemplates(c *fiber.Ctx) error {
	a := h.actor(c)
	res, err := h.Ext.ListTemplates(c.UserContext(), a)
	if err != nil {
		return h.fail(c, err)
	}
	products, err := h.Ext.TemplateProducts(c.UserContext(), a)
	if err != nil {
		return err
	}
	return noStore(c).JSON(fiber.Map{"items": res, "products": products})
}

func (h *Handler) createTemplate(c *fiber.Ctx) error {
	var in TemplateInput
	if err := c.BodyParser(&in); err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "Format data tidak dikenali")
	}
	id, err := h.Ext.CreateTemplate(c.UserContext(), h.actor(c), in)
	if err != nil {
		return h.fail(c, err)
	}
	return c.Status(fiber.StatusCreated).JSON(fiber.Map{"id": id})
}

func (h *Handler) updateTemplate(c *fiber.Ctx) error {
	var in TemplateInput
	if err := c.BodyParser(&in); err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "Format data tidak dikenali")
	}
	if err := h.Ext.UpdateTemplate(c.UserContext(), h.actor(c), c.Params("id"), in); err != nil {
		return h.fail(c, err)
	}
	return c.SendStatus(fiber.StatusNoContent)
}

func (h *Handler) deleteTemplate(c *fiber.Ctx) error {
	err := h.Ext.DeleteTemplate(c.UserContext(), h.actor(c), c.Params("id"))
	if errors.Is(err, ErrNotFound) {
		return h.fail(c, err)
	}
	if err != nil {
		return err
	}
	return c.SendStatus(fiber.StatusNoContent)
}
