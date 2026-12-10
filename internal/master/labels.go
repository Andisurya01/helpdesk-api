package master

// Label teknis internal (PRD: Kerja developer), mis. frontend, backend, database. Dikelola Super Admin.

import (
	"context"
	"errors"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/gofiber/fiber/v2"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

type LabelRow struct {
	ID      string  `json:"id"`
	Name    string  `json:"name"`
	Color   *string `json:"color"`
	Tickets int     `json:"tickets"`
}

type LabelInput struct {
	Name  string `json:"name"`
	Color string `json:"color"`
}

var colorRe = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)

func (in *LabelInput) validate() error {
	in.Name, in.Color = strings.ToLower(strings.TrimSpace(in.Name)), strings.TrimSpace(in.Color)
	e := FieldErrors{}
	if in.Name == "" {
		e["name"] = "Isi nama label"
	} else if utf8.RuneCountInString(in.Name) > 40 {
		e["name"] = "Nama label maksimal 40 karakter"
	}
	if in.Color != "" && !colorRe.MatchString(in.Color) {
		e["color"] = "Warna tidak dikenal"
	}
	return e.orNil()
}

func (s PgStore) ListLabelRows(ctx context.Context) ([]LabelRow, error) {
	rows, err := s.DB.Query(ctx, `
		SELECT l.id, l.name, l.color, (SELECT count(*) FROM ticket_labels tl WHERE tl.label_id = l.id)::int
		FROM labels l ORDER BY l.name`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[LabelRow])
}

func labelErr(err error) error {
	var pg *pgconn.PgError
	if errors.As(err, &pg) && pg.Code == "23505" {
		return FieldErrors{"name": "Label dengan nama ini sudah ada"}
	}
	return err
}

func (s PgStore) CreateLabel(ctx context.Context, in LabelInput) (string, error) {
	if err := in.validate(); err != nil {
		return "", err
	}
	var id string
	err := s.DB.QueryRow(ctx, `INSERT INTO labels (name, color) VALUES ($1, $2) RETURNING id`, in.Name, nullable(in.Color)).Scan(&id)
	return id, labelErr(err)
}

func (s PgStore) UpdateLabel(ctx context.Context, id string, in LabelInput) error {
	if !isUUID(id) {
		return ErrNotFound
	}
	if err := in.validate(); err != nil {
		return err
	}
	tag, err := s.DB.Exec(ctx, `UPDATE labels SET name = $2, color = $3 WHERE id = $1`, id, in.Name, nullable(in.Color))
	if err != nil {
		return labelErr(err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// DeleteLabel melepas label dari semua tiket lalu menghapusnya.
func (s PgStore) DeleteLabel(ctx context.Context, id string) error {
	if !isUUID(id) {
		return ErrNotFound
	}
	tag, err := s.DB.Exec(ctx, `DELETE FROM labels WHERE id = $1`, id)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

type LabelStore interface {
	ListLabelRows(ctx context.Context) ([]LabelRow, error)
	CreateLabel(ctx context.Context, in LabelInput) (string, error)
	UpdateLabel(ctx context.Context, id string, in LabelInput) error
	DeleteLabel(ctx context.Context, id string) error
}

func (h *Handler) listLabels(c *fiber.Ctx) error {
	items, err := h.Labels.ListLabelRows(c.UserContext())
	if err != nil {
		return err
	}
	return noStore(c).JSON(fiber.Map{"items": items})
}

func (h *Handler) createLabel(c *fiber.Ctx) error {
	in, err := body[LabelInput](c)
	if err != nil {
		return err
	}
	id, err := h.Labels.CreateLabel(c.UserContext(), in)
	if err != nil {
		return fail(c, err)
	}
	return c.Status(fiber.StatusCreated).JSON(fiber.Map{"id": id})
}

func (h *Handler) updateLabel(c *fiber.Ctx) error {
	in, err := body[LabelInput](c)
	if err != nil {
		return err
	}
	return done(c, h.Labels.UpdateLabel(c.UserContext(), c.Params("id"), in))
}

func (h *Handler) deleteLabel(c *fiber.Ctx) error {
	return done(c, h.Labels.DeleteLabel(c.UserContext(), c.Params("id")))
}
