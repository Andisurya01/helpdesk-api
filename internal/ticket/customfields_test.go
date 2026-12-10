package ticket

import (
	"context"
	"testing"
)

func TestFieldTambahanTiket(t *testing.T) {
	tx := testTx(t)
	ctx := context.Background()
	s := seedData(t, tx)
	st := PgStore{DB: tx}
	var prod string
	_ = tx.QueryRow(ctx, `SELECT product_id FROM client_products WHERE id = $1`, s.cpA).Scan(&prod)
	mustExec(t, tx, `INSERT INTO product_custom_fields (product_id, key, label_id, label_en, field_type, required, applies_to_types, sort_order)
		VALUES ($1, 'nomor_struk', 'Nomor struk', 'Receipt number', 'text', true, '{bug}', 1),
		       ($1, 'jumlah', 'Jumlah', 'Amount', 'number', false, '{bug,question}', 2)`, prod)
	mustExec(t, tx, `INSERT INTO product_custom_fields (product_id, key, label_id, label_en, field_type, options, applies_to_types, sort_order)
		VALUES ($1, 'cabang', 'Cabang', 'Branch', 'select', '["Pusat","Cabang 1"]', '{bug}', 3)`, prod)
	mustExec(t, tx, `INSERT INTO product_custom_fields (product_id, key, label_id, label_en, field_type, applies_to_types, active)
		VALUES ($1, 'lama', 'Lama', 'Old', 'text', '{bug}', false)`, prod)

	opts, _ := st.Products(ctx, s.memberA)
	if len(opts) != 1 || len(opts[0].Fields) != 3 || opts[0].Fields[0].Key != "nomor_struk" {
		t.Fatalf("field di form: %+v", opts)
	}

	in := bug(s.cpA)
	_, err := st.Create(ctx, s.memberA, in)
	field(t, err, "custom.nomor_struk")
	in.CustomFields = map[string]any{"nomor_struk": "S-001", "jumlah": "abc", "cabang": "Pusat"}
	_, err = st.Create(ctx, s.memberA, in)
	field(t, err, "custom.jumlah")
	in.CustomFields = map[string]any{"nomor_struk": "S-001", "jumlah": "12,5", "cabang": "Lain"}
	_, err = st.Create(ctx, s.memberA, in)
	field(t, err, "custom.cabang")
	in.CustomFields = map[string]any{"nomor_struk": " S-001 ", "jumlah": 3.0, "cabang": "Pusat", "lama": "x", "asing": "y"}
	no, err := st.Create(ctx, s.memberA, in)
	if err != nil {
		t.Fatal(err)
	}
	d, _ := st.Get(ctx, s.memberA, no)
	if len(d.CustomFields) != 3 || d.CustomFields[0].Value != "S-001" || d.CustomFields[1].Value != 3.0 {
		t.Fatalf("nilai: %+v", d.CustomFields)
	}

	// Tipe pertanyaan: field wajib bug tidak berlaku.
	q := bug(s.cpA)
	q.Type = "question"
	if _, err := st.Create(ctx, s.memberA, q); err != nil {
		t.Fatalf("pertanyaan: %v", err)
	}
}
