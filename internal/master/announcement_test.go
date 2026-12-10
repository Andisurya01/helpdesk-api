package master

import (
	"context"
	"testing"
	"time"
)

func TestPengumuman(t *testing.T) {
	tx := testTx(t)
	ctx := context.Background()
	sa := superAdmin(t, tx)
	s := PgStore{DB: tx}
	var org, prod, cp, user string
	_ = tx.QueryRow(ctx, `INSERT INTO organizations (code, name) VALUES ('PG', 'PT Pengumuman') RETURNING id`).Scan(&org)
	_ = tx.QueryRow(ctx, `INSERT INTO products (name, slug, kind) VALUES ('Produk P', 'produk-p', 'own') RETURNING id`).Scan(&prod)
	_ = tx.QueryRow(ctx, `INSERT INTO client_products (organization_id, product_id) VALUES ($1, $2) RETURNING id`, org, prod).Scan(&cp)
	_ = tx.QueryRow(ctx, `INSERT INTO users (email, name, user_type, client_role, organization_id, status)
		VALUES ('klien@pg.test', 'Klien', 'client', 'member', $1, 'active') RETURNING id`, org).Scan(&user)
	if _, err := tx.Exec(ctx, `INSERT INTO user_product_access (user_id, client_product_id) VALUES ($1, $2)`, user, cp); err != nil {
		t.Fatal(err)
	}

	in := AnnouncementInput{Kind: "incident", ProductID: prod, TitleID: "Login gagal", TitleEN: "Login failing"}
	bad := in
	bad.ClientProductID = cp
	field(t, validateAnn(bad), "scope")
	bad = in
	bad.TitleEN = " "
	field(t, validateAnn(bad), "titleEn")
	now := time.Now()
	earlier := now.Add(-time.Hour)
	bad = in
	bad.StartsAt, bad.EndsAt = &now, &earlier
	field(t, validateAnn(bad), "endsAt")

	id, err := s.CreateAnnouncement(ctx, sa, in)
	if err != nil {
		t.Fatal(err)
	}
	var n int
	_ = tx.QueryRow(ctx, `SELECT count(*) FROM notifications WHERE user_id = $1 AND event_type = 'announcement'`, user).Scan(&n)
	if n != 1 {
		t.Fatalf("notifikasi ke pemakai produk: %d", n)
	}
	list, _ := s.ListAnnouncements(ctx)
	if len(list) != 1 || list[0].State != "active" || list[0].ScopeName != "Produk P" {
		t.Fatalf("daftar: %+v", list)
	}

	in.ProductID, in.ClientProductID, in.Kind = "", cp, "info"
	if err := s.UpdateAnnouncement(ctx, sa, id, in); err != nil {
		t.Fatal(err)
	}
	if err := s.CloseAnnouncement(ctx, sa, id); err != nil {
		t.Fatal(err)
	}
	if err := s.CloseAnnouncement(ctx, sa, id); err != ErrNotFound {
		t.Fatalf("tutup dua kali: %v", err)
	}
	list, _ = s.ListAnnouncements(ctx)
	if list[0].State != "ended" || list[0].ScopeName != "PG · Produk P" || list[0].Kind != "info" {
		t.Fatalf("setelah ditutup: %+v", list[0])
	}
}

func validateAnn(in AnnouncementInput) error {
	in.Normalize()
	return in.Validate()
}

func TestLabelInternal(t *testing.T) {
	tx := testTx(t)
	ctx := context.Background()
	s := PgStore{DB: tx}
	field(t, func() error { _, err := s.CreateLabel(ctx, LabelInput{Name: " "}); return err }(), "name")
	field(t, func() error { _, err := s.CreateLabel(ctx, LabelInput{Name: "x", Color: "merah"}); return err }(), "color")
	id, err := s.CreateLabel(ctx, LabelInput{Name: " Frontend ", Color: "#2563eb"})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.UpdateLabel(ctx, id, LabelInput{Name: "ui"}); err != nil {
		t.Fatal(err)
	}
	rows, _ := s.ListLabelRows(ctx)
	if len(rows) != 1 || rows[0].Name != "ui" || rows[0].Color != nil {
		t.Fatalf("label: %+v", rows)
	}
	if err := s.DeleteLabel(ctx, id); err != nil {
		t.Fatal(err)
	}
	// Nama kembar (terakhir: galat unik membatalkan transaksi tes).
	_, _ = s.CreateLabel(ctx, LabelInput{Name: "backend"})
	field(t, func() error { _, err := s.CreateLabel(ctx, LabelInput{Name: "Backend"}); return err }(), "name")
}

func TestFieldTambahan(t *testing.T) {
	tx := testTx(t)
	ctx := context.Background()
	sa := superAdmin(t, tx)
	s := PgStore{DB: tx}
	var prod string
	_ = tx.QueryRow(ctx, `INSERT INTO products (name, slug, kind) VALUES ('POS F', 'pos-f', 'own') RETURNING id`).Scan(&prod)

	in := CustomFieldInput{Key: "Nomor Struk", LabelID: "Nomor struk", LabelEN: "Receipt number", FieldType: "text", Types: []string{"bug"}}
	field(t, func() error { _, err := s.CreateCustomField(ctx, sa, prod, in); return err }(), "key")
	in.Key = "nomor_struk"
	in.FieldType = "select"
	in.Options = []string{"A", " ", "A"}
	field(t, func() error { _, err := s.CreateCustomField(ctx, sa, prod, in); return err }(), "options")
	in.FieldType, in.Options, in.Types = "text", nil, []string{"bogus"}
	field(t, func() error { _, err := s.CreateCustomField(ctx, sa, prod, in); return err }(), "types")
	in.Types = []string{"bug", "bug", "question"}
	id, err := s.CreateCustomField(ctx, sa, prod, in)
	if err != nil {
		t.Fatal(err)
	}
	in.Key, in.Active, in.LabelID = "diubah", false, "Nomor struk kasir"
	if err := s.UpdateCustomField(ctx, sa, id, in); err != nil {
		t.Fatal(err)
	}
	list, _ := s.ListCustomFields(ctx, prod)
	if len(list) != 1 || list[0].Key != "nomor_struk" || list[0].Active || len(list[0].Types) != 2 || list[0].LabelID != "Nomor struk kasir" {
		t.Fatalf("field: %+v", list)
	}
}
