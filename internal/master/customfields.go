package master

// Field tambahan per produk (PRD: Produk). Dikelola Super Admin; field tidak dihapus, hanya dinonaktifkan,
// supaya nilai di tiket lama tetap punya label.

import (
	"context"
	"encoding/json"
	"errors"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/gofiber/fiber/v2"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

type CustomField struct {
	ID        string   `json:"id"`
	Key       string   `json:"key"`
	LabelID   string   `json:"labelId"`
	LabelEN   string   `json:"labelEn"`
	FieldType string   `json:"fieldType"`
	Options   []string `json:"options"`
	Required  bool     `json:"required"`
	Types     []string `json:"types"`
	SortOrder int      `json:"sortOrder"`
	Active    bool     `json:"active"`
}

type CustomFieldInput struct {
	Key       string   `json:"key"`
	LabelID   string   `json:"labelId"`
	LabelEN   string   `json:"labelEn"`
	FieldType string   `json:"fieldType"`
	Options   []string `json:"options"`
	Required  bool     `json:"required"`
	Types     []string `json:"types"`
	SortOrder int      `json:"sortOrder"`
	Active    bool     `json:"active"`
}

var fieldKeyRe = regexp.MustCompile(`^[a-z][a-z0-9_]*$`)
var ticketTypes = []string{"bug", "revision", "feature", "question"}

func (in *CustomFieldInput) validate() error {
	in.Key, in.LabelID, in.LabelEN = strings.TrimSpace(in.Key), strings.TrimSpace(in.LabelID), strings.TrimSpace(in.LabelEN)
	e := FieldErrors{}
	if !fieldKeyRe.MatchString(in.Key) || len(in.Key) > 40 {
		e["key"] = "Kunci memakai huruf kecil, angka, dan garis bawah, diawali huruf (mis. nomor_struk)"
	}
	for k, v := range map[string]string{"labelId": in.LabelID, "labelEn": in.LabelEN} {
		if v == "" {
			e[k] = "Label wajib diisi"
		} else if utf8.RuneCountInString(v) > 100 {
			e[k] = "Label maksimal 100 karakter"
		}
	}
	if !oneOf(in.FieldType, "text", "number", "date", "select") {
		e["fieldType"] = "Pilih tipe field"
	}
	var opts []string
	for _, o := range in.Options {
		if o = strings.TrimSpace(o); o != "" && !slices.Contains(opts, o) {
			opts = append(opts, o)
		}
	}
	in.Options = opts
	if in.FieldType == "select" && len(opts) < 2 {
		e["options"] = "Isi minimal 2 pilihan"
	}
	if in.FieldType != "select" {
		in.Options = nil
	}
	var types []string
	for _, t := range in.Types {
		if slices.Contains(ticketTypes, t) && !slices.Contains(types, t) {
			types = append(types, t)
		}
	}
	in.Types = types
	if len(types) == 0 {
		e["types"] = "Pilih minimal satu tipe tiket"
	}
	return e.orNil()
}

func optionsJSON(opts []string) []byte {
	if opts == nil {
		return nil
	}
	b, _ := json.Marshal(opts)
	return b
}

func fieldErr(err error) error {
	var pg *pgconn.PgError
	if errors.As(err, &pg) && pg.Code == "23505" {
		return FieldErrors{"key": "Kunci ini sudah dipakai field lain di produk ini"}
	}
	if errors.As(err, &pg) && pg.Code == "23503" {
		return ErrNotFound
	}
	return err
}

func (s PgStore) ListCustomFields(ctx context.Context, productID string) ([]CustomField, error) {
	if !isUUID(productID) {
		return nil, ErrNotFound
	}
	rows, err := s.DB.Query(ctx, `
		SELECT id, key, label_id, label_en, field_type, COALESCE(options, '[]'::jsonb), required, applies_to_types, sort_order, active
		FROM product_custom_fields WHERE product_id = $1 ORDER BY sort_order, label_id`, productID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (CustomField, error) {
		var f CustomField
		var opts []byte
		err := r.Scan(&f.ID, &f.Key, &f.LabelID, &f.LabelEN, &f.FieldType, &opts, &f.Required, &f.Types, &f.SortOrder, &f.Active)
		_ = json.Unmarshal(opts, &f.Options)
		if f.Options == nil {
			f.Options = []string{}
		}
		return f, err
	})
}

func (s PgStore) CreateCustomField(ctx context.Context, actorID, productID string, in CustomFieldInput) (string, error) {
	if !isUUID(productID) {
		return "", ErrNotFound
	}
	if err := in.validate(); err != nil {
		return "", err
	}
	var id string
	err := pgx.BeginFunc(ctx, s.DB, func(tx pgx.Tx) error {
		err := tx.QueryRow(ctx, `
			INSERT INTO product_custom_fields (product_id, key, label_id, label_en, field_type, options, required, applies_to_types, sort_order, active)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, true) RETURNING id`,
			productID, in.Key, in.LabelID, in.LabelEN, in.FieldType, optionsJSON(in.Options), in.Required, in.Types, in.SortOrder).Scan(&id)
		if err != nil {
			return fieldErr(err)
		}
		return audit(ctx, tx, actorID, nil, "product.field_create", "product", productID, map[string]any{"key": in.Key})
	})
	return id, err
}

// UpdateCustomField: kunci tidak bisa diubah (nilai tiket lama tersimpan per kunci).
func (s PgStore) UpdateCustomField(ctx context.Context, actorID, id string, in CustomFieldInput) error {
	if !isUUID(id) {
		return ErrNotFound
	}
	return pgx.BeginFunc(ctx, s.DB, func(tx pgx.Tx) error {
		var productID, key string
		err := tx.QueryRow(ctx, `SELECT product_id::text, key FROM product_custom_fields WHERE id = $1 FOR UPDATE`, id).Scan(&productID, &key)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		in.Key = key
		if err := in.validate(); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `
			UPDATE product_custom_fields SET label_id = $2, label_en = $3, field_type = $4, options = $5, required = $6,
			       applies_to_types = $7, sort_order = $8, active = $9, updated_at = now()
			WHERE id = $1`, id, in.LabelID, in.LabelEN, in.FieldType, optionsJSON(in.Options), in.Required, in.Types, in.SortOrder, in.Active); err != nil {
			return fieldErr(err)
		}
		return audit(ctx, tx, actorID, nil, "product.field_update", "product", productID, map[string]any{"key": key, "active": in.Active})
	})
}

type CustomFieldStore interface {
	ListCustomFields(ctx context.Context, productID string) ([]CustomField, error)
	CreateCustomField(ctx context.Context, actorID, productID string, in CustomFieldInput) (string, error)
	UpdateCustomField(ctx context.Context, actorID, id string, in CustomFieldInput) error
}

func (h *Handler) listCustomFields(c *fiber.Ctx) error {
	items, err := h.Fields.ListCustomFields(c.UserContext(), c.Params("id"))
	if err != nil {
		return fail(c, err)
	}
	return noStore(c).JSON(fiber.Map{"items": items})
}

func (h *Handler) createCustomField(c *fiber.Ctx) error {
	in, err := body[CustomFieldInput](c)
	if err != nil {
		return err
	}
	id, err := h.Fields.CreateCustomField(c.UserContext(), h.actorID(c), c.Params("id"), in)
	if err != nil {
		return fail(c, err)
	}
	return c.Status(fiber.StatusCreated).JSON(fiber.Map{"id": id})
}

func (h *Handler) updateCustomField(c *fiber.Ctx) error {
	in, err := body[CustomFieldInput](c)
	if err != nil {
		return err
	}
	return done(c, h.Fields.UpdateCustomField(c.UserContext(), h.actorID(c), c.Params("id"), in))
}
