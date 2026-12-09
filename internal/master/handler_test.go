package master

import (
	"context"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v2"

	"helpdesk-api/internal/auth"
)

type stubStore struct {
	Store
	called bool
}

func (s *stubStore) ListOrgs(context.Context) ([]OrgSummary, error) {
	s.called = true
	return []OrgSummary{}, nil
}

func (s *stubStore) CreateOrg(context.Context, string, OrgInput) (string, error) {
	return "", FieldErrors{"code": "x"}
}

func appAs(st Store, user *auth.SessionUser) *fiber.App {
	h := &Handler{
		Store:          st,
		RequireSession: func(c *fiber.Ctx) error { return c.Next() },
		Session:        func(*fiber.Ctx) *auth.SessionUser { return user },
	}
	app := fiber.New(fiber.Config{ErrorHandler: func(c *fiber.Ctx, err error) error {
		if fe, ok := err.(*fiber.Error); ok {
			return c.SendStatus(fe.Code)
		}
		return c.SendStatus(500)
	}})
	h.Mount(app)
	return app
}

func str(s string) *string { return &s }

func TestHanyaSuperAdmin(t *testing.T) {
	cases := []struct {
		name string
		user *auth.SessionUser
		want int
	}{
		{"super admin", &auth.SessionUser{UserID: "1", UserType: auth.UserInternal, InternalRole: str("super_admin")}, 200},
		{"developer", &auth.SessionUser{UserID: "2", UserType: auth.UserInternal, InternalRole: str("developer")}, 403},
		{"admin klien", &auth.SessionUser{UserID: "3", UserType: auth.UserClient, ClientRole: str("admin")}, 403},
	}
	for _, c := range cases {
		st := &stubStore{}
		resp, _ := appAs(st, c.user).Test(httptest.NewRequest("GET", "/admin/organizations", nil), -1)
		if resp.StatusCode != c.want || st.called != (c.want == 200) {
			t.Errorf("%s: status %d, store dipanggil %v", c.name, resp.StatusCode, st.called)
		}
	}
}

func TestValidasi422(t *testing.T) {
	sa := &auth.SessionUser{UserID: "1", UserType: auth.UserInternal, InternalRole: str("super_admin")}
	req := httptest.NewRequest("POST", "/admin/organizations", strings.NewReader(`{}`))
	req.Header.Set("Content-Type", "application/json")
	resp, _ := appAs(&stubStore{}, sa).Test(req, -1)
	if resp.StatusCode != 422 {
		t.Fatalf("status %d", resp.StatusCode)
	}
}

func TestSlugDanValidasi(t *testing.T) {
	if got := Slugify("  Aplikasi Kasir v2 (Baru)! "); got != "aplikasi-kasir-v2-baru" {
		t.Fatalf("slug: %q", got)
	}
	in := OrgInput{Code: "pt-a", Name: "X", Email: "bukan email", AllowedEmailDomains: []string{"@Contoh", "ok.co.id"}}
	in.Normalize()
	var fe FieldErrors
	if err := in.Validate(false); err != nil {
		fe = err.(FieldErrors)
	}
	for _, k := range []string{"code", "name", "email", "allowedEmailDomains"} {
		if fe[k] == "" {
			t.Errorf("kolom %s seharusnya error", k)
		}
	}
	for _, ok := range []string{"budi@contoh.co.id", "a.b+c@pt-a.id"} {
		if !validEmail(ok) {
			t.Errorf("%s seharusnya sah", ok)
		}
	}
	for _, bad := range []string{"budi", "budi@", "Budi <budi@x.id>", "budi@localhost"} {
		if validEmail(bad) {
			t.Errorf("%s seharusnya ditolak", bad)
		}
	}
}
