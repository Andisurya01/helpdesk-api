package ticket

// Field tambahan per produk (PRD: Produk — "Nomor Struk" untuk POS, "NIK Karyawan" untuk HR).
// Definisi ada di product_custom_fields; nilai tiket disimpan di tickets.custom_fields (jsonb, per key).

import (
	"context"
	"encoding/json"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
)

type CustomField struct {
	Key      string   `json:"key"`
	LabelID  string   `json:"labelId"`
	LabelEN  string   `json:"labelEn"`
	Type     string   `json:"type"` // text | number | date | select
	Options  []string `json:"options"`
	Required bool     `json:"required"`
	Types    []string `json:"types"` // tipe tiket yang memakai field ini
}

// CustomValue: nilai field tambahan di detail tiket, lengkap dengan labelnya.
type CustomValue struct {
	Key     string `json:"key"`
	LabelID string `json:"labelId"`
	LabelEN string `json:"labelEn"`
	Type    string `json:"type"`
	Value   any    `json:"value"`
}

const customFieldCols = `f.key, f.label_id, f.label_en, f.field_type, COALESCE(f.options, '[]'::jsonb), f.required, f.applies_to_types`

func scanCustomField(r pgx.CollectableRow) (CustomField, error) {
	var f CustomField
	var opts []byte
	err := r.Scan(&f.Key, &f.LabelID, &f.LabelEN, &f.Type, &opts, &f.Required, &f.Types)
	if err == nil {
		_ = json.Unmarshal(opts, &f.Options)
		if f.Options == nil {
			f.Options = []string{}
		}
	}
	return f, err
}

// fieldsByClientProduct: field aktif per Produk Klien, urut sort_order.
func fieldsByClientProduct(ctx context.Context, db DBTX, cpIDs []string) (map[string][]CustomField, error) {
	rows, err := db.Query(ctx, `
		SELECT cp.id::text, `+customFieldCols+`
		FROM client_products cp JOIN product_custom_fields f ON f.product_id = cp.product_id AND f.active
		WHERE cp.id = ANY($1::uuid[])
		ORDER BY f.sort_order, f.label_id`, cpIDs)
	if err != nil {
		return nil, err
	}
	out := map[string][]CustomField{}
	_, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (struct{}, error) {
		var cp string
		var f CustomField
		var opts []byte
		if err := r.Scan(&cp, &f.Key, &f.LabelID, &f.LabelEN, &f.Type, &opts, &f.Required, &f.Types); err != nil {
			return struct{}{}, err
		}
		_ = json.Unmarshal(opts, &f.Options)
		if f.Options == nil {
			f.Options = []string{}
		}
		out[cp] = append(out[cp], f)
		return struct{}{}, nil
	})
	return out, err
}

// validateCustom memeriksa nilai field tambahan untuk tipe tiket ini. Key yang tidak dikenal diabaikan.
// Error per field dikirim dengan key "custom.<key>".
func validateCustom(ctx context.Context, db DBTX, clientProductID, ticketType string, in map[string]any) (map[string]any, error) {
	byCP, err := fieldsByClientProduct(ctx, db, []string{clientProductID})
	if err != nil {
		return nil, err
	}
	out := map[string]any{}
	e := FieldErrors{}
	for _, f := range byCP[clientProductID] {
		if !slices.Contains(f.Types, ticketType) {
			continue
		}
		k := "custom." + f.Key
		raw, ok := in[f.Key]
		s := ""
		if ok && raw != nil {
			switch v := raw.(type) {
			case string:
				s = strings.TrimSpace(v)
			case float64:
				s = strconv.FormatFloat(v, 'f', -1, 64)
			default:
				e[k] = "Nilai tidak dikenali"
				continue
			}
		}
		if s == "" {
			if f.Required {
				e[k] = "Wajib diisi"
			}
			continue
		}
		switch f.Type {
		case "text":
			if utf8.RuneCountInString(s) > 500 {
				e[k] = "Maksimal 500 karakter"
				continue
			}
			out[f.Key] = s
		case "number":
			n, err := strconv.ParseFloat(strings.ReplaceAll(s, ",", "."), 64)
			if err != nil {
				e[k] = "Isi angka"
				continue
			}
			out[f.Key] = n
		case "date":
			if _, err := time.Parse(time.DateOnly, s); err != nil {
				e[k] = "Isi tanggal"
				continue
			}
			out[f.Key] = s
		case "select":
			if !slices.Contains(f.Options, s) {
				e[k] = "Pilih salah satu pilihan"
				continue
			}
			out[f.Key] = s
		}
	}
	if len(e) > 0 {
		return nil, e
	}
	return out, nil
}

// loadCustomValues mengisi nilai field tambahan beserta labelnya (termasuk field yang sudah dinonaktifkan).
func loadCustomValues(ctx context.Context, db DBTX, _ Actor, d *Detail) error {
	var raw []byte
	if err := db.QueryRow(ctx, `SELECT custom_fields FROM tickets WHERE id = $1`, d.ID).Scan(&raw); err != nil {
		return err
	}
	values := map[string]any{}
	_ = json.Unmarshal(raw, &values)
	d.CustomFields = []CustomValue{}
	if len(values) == 0 {
		return nil
	}
	rows, err := db.Query(ctx, `
		SELECT `+customFieldCols+`
		FROM tickets t JOIN client_products cp ON cp.id = t.client_product_id
		JOIN product_custom_fields f ON f.product_id = cp.product_id
		WHERE t.id = $1 ORDER BY f.sort_order, f.label_id`, d.ID)
	if err != nil {
		return err
	}
	fields, err := pgx.CollectRows(rows, scanCustomField)
	if err != nil {
		return err
	}
	for _, f := range fields {
		if v, ok := values[f.Key]; ok {
			d.CustomFields = append(d.CustomFields, CustomValue{Key: f.Key, LabelID: f.LabelID, LabelEN: f.LabelEN, Type: f.Type, Value: v})
		}
	}
	return nil
}
