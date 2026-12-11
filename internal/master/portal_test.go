package master

import (
	"context"
	"errors"
	"net/http/httptest"
	"testing"

	"github.com/gofiber/fiber/v2"

	"helpdesk-api/internal/auth"
)

// Admin Klien hanya mengelola akun di PT-nya sendiri, dengan aturan akun yang sama.
func TestAdminKlienKelolaPengguna(t *testing.T) {
	tx := testTx(t)
	ctx := context.Background()
	st := PgStore{DB: tx}
	sa := superAdmin(t, tx)

	orgA, err := st.CreateOrg(ctx, sa, OrgInput{Code: "PA", Name: "PT Portal A", MaxUsers: intp(3),
		FirstAdmin: &UserInput{Name: "Admin A", Email: "admin@pa.id"}})
	if err != nil {
		t.Fatal(err)
	}
	orgB, err := st.CreateOrg(ctx, sa, OrgInput{Code: "PB", Name: "PT Portal B",
		FirstAdmin: &UserInput{Name: "Admin B", Email: "admin@pb.id"}})
	if err != nil {
		t.Fatal(err)
	}
	prod, _ := st.CreateProduct(ctx, sa, ProductInput{Name: "Produk Portal", Kind: "own"})
	_ = st.AddClientProduct(ctx, sa, orgA, ClientProductInput{ProductID: prod})
	_ = st.AddClientProduct(ctx, sa, orgB, ClientProductInput{ProductID: prod})

	va, err := st.OrgUsers(ctx, orgA)
	if err != nil {
		t.Fatal(err)
	}
	vb, _ := st.OrgUsers(ctx, orgB)
	adminA, adminB := va.Users[0].ID, vb.Users[0].ID
	if va.UserCount != 1 || va.AdminCount != 1 || len(va.Products) != 1 || va.MaxAdmins != MaxAdmins {
		t.Fatalf("ringkasan PT A salah: %+v", va)
	}

	// Anggota baru dengan produk PT sendiri; produk PT lain ditolak.
	if err := st.CreateUser(ctx, adminA, orgA, UserInput{Name: "Anggota A", Email: "anggota@pa.id", Role: "member", ProductIDs: []string{va.Products[0].ID}}); err != nil {
		t.Fatal(err)
	}
	field(t, st.CreateUser(ctx, adminA, orgA, UserInput{Name: "Salah Produk", Email: "x@pa.id", Role: "member", ProductIDs: []string{vb.Products[0].ID}}), "productIds")

	// Akun PT lain tidak bisa diubah (404, bukan 403, supaya keberadaannya tidak bocor).
	err = st.UpdateOrgUser(ctx, adminA, orgA, adminB, UserInput{Name: "Diambil", Email: "admin@pb.id", Role: "member", Status: "inactive"})
	if !errors.Is(err, ErrNotFound) {
		t.Fatalf("mau ErrNotFound untuk akun PT lain, dapat %v", err)
	}

	// Admin terakhir tidak bisa menurunkan dirinya.
	field(t, st.UpdateOrgUser(ctx, adminA, orgA, adminA, UserInput{Name: "Admin A", Email: "admin@pa.id", Role: "member", Status: "active"}), "role")

	// Angkat Anggota jadi Admin kedua, lalu Admin ketiga ditolak.
	va, _ = st.OrgUsers(ctx, orgA)
	var anggota string
	for _, u := range va.Users {
		if u.Email == "anggota@pa.id" {
			anggota = u.ID
		}
	}
	if err := st.UpdateOrgUser(ctx, adminA, orgA, anggota, UserInput{Name: "Anggota A", Email: "anggota@pa.id", Role: "admin", Status: "active"}); err != nil {
		t.Fatal(err)
	}
	field(t, st.CreateUser(ctx, adminA, orgA, UserInput{Name: "Admin Tiga", Email: "admin3@pa.id", Role: "admin"}), "role")

	// Batas akun 3: akun ketiga boleh, keempat ditolak.
	if err := st.CreateUser(ctx, adminA, orgA, UserInput{Name: "Pemantau A", Email: "pemantau@pa.id", Role: "viewer"}); err != nil {
		t.Fatal(err)
	}
	field(t, st.CreateUser(ctx, adminA, orgA, UserInput{Name: "Lebih", Email: "lebih@pa.id", Role: "viewer"}), "form")
}

func TestPortalHanyaAdminKlien(t *testing.T) {
	org := "org-1"
	cases := []struct {
		name string
		user *auth.SessionUser
		want int
	}{
		{"admin klien", &auth.SessionUser{UserID: "1", UserType: auth.UserClient, ClientRole: str("admin"), OrgID: &org}, 200},
		{"anggota", &auth.SessionUser{UserID: "2", UserType: auth.UserClient, ClientRole: str("member"), OrgID: &org}, 403},
		{"super admin", &auth.SessionUser{UserID: "3", UserType: auth.UserInternal, InternalRole: str("super_admin")}, 403},
	}
	for _, path := range []string{"/org/users", "/org/contracts"} {
		for _, c := range cases {
			st := &stubPortal{}
			app := fiberApp()
			h := &PortalHandler{Store: st, RequireSession: passThrough, Session: func(*fiber.Ctx) *auth.SessionUser { return c.user }}
			h.Mount(app)
			resp, _ := app.Test(httptest.NewRequest("GET", path, nil), -1)
			if resp.StatusCode != c.want || (st.org == org) != (c.want == 200) {
				t.Errorf("%s %s: status %d, org %q", path, c.name, resp.StatusCode, st.org)
			}
		}
	}
}

type stubPortal struct {
	PortalStore
	org string
}

func (s *stubPortal) OrgUsers(_ context.Context, orgID string) (*OrgUsersView, error) {
	s.org = orgID
	return &OrgUsersView{}, nil
}

func (s *stubPortal) OrgContracts(_ context.Context, orgID string) (*OrgContractsView, error) {
	s.org = orgID
	return &OrgContractsView{}, nil
}

func passThrough(c *fiber.Ctx) error { return c.Next() }

func fiberApp() *fiber.App {
	return fiber.New(fiber.Config{ErrorHandler: func(c *fiber.Ctx, err error) error {
		if fe, ok := err.(*fiber.Error); ok {
			return c.SendStatus(fe.Code)
		}
		return c.SendStatus(500)
	}})
}
