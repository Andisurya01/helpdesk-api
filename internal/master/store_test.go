package master

// Tes integrasi di database tes (TEST_DATABASE_URL). Semua dalam satu transaksi yang di-rollback.

import (
	"context"
	"errors"
	"os"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/joho/godotenv"

	"helpdesk-api/internal/db"
)

func testTx(t *testing.T) pgx.Tx {
	t.Helper()
	_ = godotenv.Load("../../.env")
	url := os.Getenv("TEST_DATABASE_URL")
	if url == "" {
		t.Skip("TEST_DATABASE_URL kosong, tes integrasi dilewati")
	}
	ctx := context.Background()
	pool, err := db.Open(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = tx.Rollback(context.Background()) })
	return tx
}

func superAdmin(t *testing.T, tx pgx.Tx) string {
	var id string
	if err := tx.QueryRow(context.Background(), `
		INSERT INTO users (email, name, user_type, internal_role, status)
		VALUES ('sa-master@tes.id', 'SA', 'internal', 'super_admin', 'active') RETURNING id`).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

func field(t *testing.T, err error, key string) {
	t.Helper()
	var fe FieldErrors
	if !errors.As(err, &fe) || fe[key] == "" {
		t.Fatalf("mau error di kolom %q, dapat %v", key, err)
	}
}

func intp(n int) *int { return &n }

func TestPTProdukDanPengguna(t *testing.T) {
	tx := testTx(t)
	ctx := context.Background()
	st := PgStore{DB: tx}
	sa := superAdmin(t, tx)

	// PT baru dengan Admin pertama, batas 3 akun, hanya domain @ta.co.id.
	orgID, err := st.CreateOrg(ctx, sa, OrgInput{
		Code: " tm ", Name: "PT Tes Master", MaxUsers: intp(3), AllowedEmailDomains: []string{"@TA.co.id"},
		FirstAdmin: &UserInput{Name: "Admin Satu", Email: "Admin1@ta.co.id"},
	})
	if err != nil {
		t.Fatal(err)
	}
	_, err = st.CreateOrg(ctx, sa, OrgInput{Code: "TM", Name: "PT Kembar"})
	field(t, err, "code")
	_, err = st.CreateOrg(ctx, sa, OrgInput{Code: "TN", Name: "PT Domain", AllowedEmailDomains: []string{"tn.id"},
		FirstAdmin: &UserInput{Name: "Salah", Email: "x@gmail.com"}})
	field(t, err, "firstAdmin.email")

	// Produk: sendiri (bisa dipasang di mana saja) dan custom (hanya PT pemilik).
	own, err := st.CreateProduct(ctx, sa, ProductInput{Name: "Kasir Tes Master", Kind: "own"})
	if err != nil {
		t.Fatal(err)
	}
	_, err = st.CreateProduct(ctx, sa, ProductInput{Name: "Kasir Tes Master", Kind: "own"})
	field(t, err, "slug")
	_, err = st.CreateProduct(ctx, sa, ProductInput{Name: "Custom Tanpa Pemilik", Kind: "custom"})
	field(t, err, "ownerOrganizationId")
	otherOrg, _ := st.CreateOrg(ctx, sa, OrgInput{Code: "TO", Name: "PT Lain"})
	custom, err := st.CreateProduct(ctx, sa, ProductInput{Name: "Web Profil TO", Kind: "custom", OwnerOrganizationID: otherOrg})
	if err != nil {
		t.Fatal(err)
	}

	if err := st.AddClientProduct(ctx, sa, orgID, ClientProductInput{ProductID: own, ProductionURL: "https://kasir.ta.co.id", GoLiveDate: "2026-12-01"}); err != nil {
		t.Fatal(err)
	}
	field(t, st.AddClientProduct(ctx, sa, orgID, ClientProductInput{ProductID: own}), "productId")
	field(t, st.AddClientProduct(ctx, sa, orgID, ClientProductInput{ProductID: custom}), "productId")
	field(t, st.AddClientProduct(ctx, sa, orgID, ClientProductInput{ProductID: own, ProductionURL: "kasir.ta.co.id"}), "productionUrl")

	d, err := st.GetOrg(ctx, orgID)
	if err != nil {
		t.Fatal(err)
	}
	if d.Code != "TM" || len(d.AllowedEmailDomains) != 1 || d.AllowedEmailDomains[0] != "ta.co.id" {
		t.Fatalf("normalisasi PT salah: %+v", d)
	}
	if len(d.ClientProducts) != 1 || *d.ClientProducts[0].GoLiveDate != "2026-12-01" || len(d.AvailableProducts) != 0 {
		t.Fatalf("produk PT salah: %+v / tersedia %+v", d.ClientProducts, d.AvailableProducts)
	}
	if len(d.Users) != 1 || d.Users[0].Email != "admin1@ta.co.id" || d.Users[0].Role != "admin" || d.Users[0].Status != "invited" {
		t.Fatalf("admin pertama salah: %+v", d.Users)
	}
	cp := d.ClientProducts[0].ID
	admin1 := d.Users[0].ID

	// Anggota dengan akses produk; domain lain ditolak.
	if err := st.CreateUser(ctx, sa, orgID, UserInput{Name: "Anggota", Email: "anggota@ta.co.id", Role: "member", ProductIDs: []string{cp}}); err != nil {
		t.Fatal(err)
	}
	field(t, st.CreateUser(ctx, sa, orgID, UserInput{Name: "Luar", Email: "luar@gmail.com", Role: "member"}), "email")
	field(t, st.CreateUser(ctx, sa, orgID, UserInput{Name: "Kembar", Email: "ANGGOTA@ta.co.id", Role: "viewer"}), "email")

	// Admin kedua boleh, ketiga tidak (sekaligus batas 3 akun tercapai).
	if err := st.CreateUser(ctx, sa, orgID, UserInput{Name: "Admin Dua", Email: "admin2@ta.co.id", Role: "admin"}); err != nil {
		t.Fatal(err)
	}
	field(t, st.CreateUser(ctx, sa, orgID, UserInput{Name: "Pemantau", Email: "pantau@ta.co.id", Role: "viewer"}), "form")

	// Naikkan batas, lalu admin ketiga tetap ditolak.
	up := OrgInput{Code: "TM", Name: "PT Tes Master", MaxUsers: intp(5), AllowedEmailDomains: []string{"ta.co.id"}, Status: "active"}
	if err := st.UpdateOrg(ctx, sa, orgID, up); err != nil {
		t.Fatal(err)
	}
	field(t, st.CreateUser(ctx, sa, orgID, UserInput{Name: "Admin Tiga", Email: "admin3@ta.co.id", Role: "admin"}), "role")
	low := up
	low.MaxUsers = intp(2)
	field(t, st.UpdateOrg(ctx, sa, orgID, low), "maxUsers")

	// Nonaktifkan admin pertama (masih ada admin kedua) → sesinya dicabut.
	if _, err := tx.Exec(ctx, `INSERT INTO sessions (user_id, token_hash, expires_at) VALUES ($1, '\xAA', now() + interval '1 day')`, admin1); err != nil {
		t.Fatal(err)
	}
	if err := st.UpdateUser(ctx, sa, admin1, UserInput{Name: "Admin Satu", Email: "admin1@ta.co.id", Role: "admin", Status: "inactive"}); err != nil {
		t.Fatal(err)
	}
	var revoked bool
	_ = tx.QueryRow(ctx, `SELECT revoked_at IS NOT NULL FROM sessions WHERE user_id = $1`, admin1).Scan(&revoked)
	if !revoked {
		t.Fatal("sesi akun nonaktif harus dicabut")
	}

	// Admin terakhir tidak bisa diturunkan atau dinonaktifkan.
	var admin2 string
	_ = tx.QueryRow(ctx, `SELECT id FROM users WHERE email = 'admin2@ta.co.id'`).Scan(&admin2)
	field(t, st.UpdateUser(ctx, sa, admin2, UserInput{Name: "Admin Dua", Email: "admin2@ta.co.id", Role: "member", Status: "active"}), "role")
	field(t, st.UpdateUser(ctx, sa, admin2, UserInput{Name: "Admin Dua", Email: "admin2@ta.co.id", Role: "admin", Status: "inactive"}), "role")

	// Aktifkan kembali: belum pernah login → kembali "invited".
	if err := st.UpdateUser(ctx, sa, admin1, UserInput{Name: "Admin Satu", Email: "admin1@ta.co.id", Role: "admin", Status: "active"}); err != nil {
		t.Fatal(err)
	}
	var status string
	_ = tx.QueryRow(ctx, `SELECT status FROM users WHERE id = $1`, admin1).Scan(&status)
	if status != "invited" {
		t.Fatalf("status setelah aktif kembali: %s", status)
	}

	// Akses produk hanya ke Produk Klien PT sendiri.
	var anggota string
	_ = tx.QueryRow(ctx, `SELECT id FROM users WHERE email = 'anggota@ta.co.id'`).Scan(&anggota)
	var otherCP string
	_ = st.AddClientProduct(ctx, sa, otherOrg, ClientProductInput{ProductID: custom})
	_ = tx.QueryRow(ctx, `SELECT id FROM client_products WHERE organization_id = $1`, otherOrg).Scan(&otherCP)
	field(t, st.UpdateUser(ctx, sa, anggota, UserInput{Name: "Anggota", Email: "anggota@ta.co.id", Role: "member", Status: "active", ProductIDs: []string{cp, otherCP}}), "productIds")

	// Kode PT terkunci setelah ada tiket.
	if _, err := tx.Exec(ctx, `UPDATE organizations SET ticket_seq = 1 WHERE id = $1`, orgID); err != nil {
		t.Fatal(err)
	}
	renamed := up
	renamed.Code = "TX"
	field(t, st.UpdateOrg(ctx, sa, orgID, renamed), "code")

	// Daftar & arsip produk; produk diarsipkan tidak bisa dipasang.
	if err := st.UpdateProduct(ctx, sa, own, ProductInput{Name: "Kasir Tes Master", Slug: "kasir-tes-master", Archived: true}); err != nil {
		t.Fatal(err)
	}
	newOrg, _ := st.CreateOrg(ctx, sa, OrgInput{Code: "TP", Name: "PT Baru"})
	field(t, st.AddClientProduct(ctx, sa, newOrg, ClientProductInput{ProductID: own}), "productId")
	products, _ := st.ListProducts(ctx)
	found := false
	for _, p := range products {
		if p.ID == own {
			found = p.Archived && p.OrgCount == 1
		}
		if p.ID == custom && (p.OwnerOrg == nil || p.OwnerOrg.Code != "TO") {
			t.Fatalf("pemilik produk custom salah: %+v", p)
		}
	}
	if !found {
		t.Fatal("produk diarsipkan tidak tampil dengan benar")
	}

	orgs, _ := st.ListOrgs(ctx)
	for _, o := range orgs {
		if o.ID == orgID && (o.UserCount != 3 || o.Products != 1) {
			t.Fatalf("ringkasan PT: %+v", o)
		}
	}

	var audits int
	_ = tx.QueryRow(ctx, `SELECT count(*) FROM audit_logs WHERE organization_id = $1`, orgID).Scan(&audits)
	if audits < 6 {
		t.Fatalf("audit log terlalu sedikit: %d", audits)
	}
}
