package master

// Kelola pengguna oleh Admin Klien di portal (PRD: Aturan akun klien). Aturannya sama dengan saat
// Super Admin mengelola akun klien (batas akun, domain email, maksimal 2 Admin, Admin terakhir),
// hanya dibatasi ke PT Admin Klien itu sendiri. PT diambil dari sesi, tidak pernah dari request.

import (
	"context"

	"github.com/gofiber/fiber/v2"
	"github.com/jackc/pgx/v5"

	"helpdesk-api/internal/auth"
)

type PortalStore interface {
	OrgUsers(ctx context.Context, orgID string) (*OrgUsersView, error)
	OrgContracts(ctx context.Context, orgID string) (*OrgContractsView, error)
	CreateUser(ctx context.Context, actorID, orgID string, in UserInput) error
	UpdateOrgUser(ctx context.Context, actorID, orgID, id string, in UserInput) error
	ResendInvite(ctx context.Context, actorID, onlyOrg, userType, id string) error
}

// OrgUsersView: data halaman Pengguna di portal. Tanpa catatan internal PT.
type OrgUsersView struct {
	MaxUsers            *int            `json:"maxUsers"`
	UserCount           int             `json:"userCount"`
	AdminCount          int             `json:"adminCount"`
	MaxAdmins           int             `json:"maxAdmins"`
	AllowedEmailDomains []string        `json:"allowedEmailDomains"`
	Users               []OrgUser       `json:"users"`
	Products            []PortalProduct `json:"products"`
}

type PortalProduct struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

func (s PgStore) OrgUsers(ctx context.Context, orgID string) (*OrgUsersView, error) {
	v := OrgUsersView{MaxAdmins: MaxAdmins}
	err := s.DB.QueryRow(ctx, `
		SELECT o.max_users, o.allowed_email_domains,
		       (SELECT count(*) FROM users u WHERE u.organization_id = o.id AND u.status <> 'inactive'),
		       (SELECT count(*) FROM users u WHERE u.organization_id = o.id AND u.status <> 'inactive' AND u.client_role = 'admin')
		FROM organizations o WHERE o.id = $1`, orgID).Scan(&v.MaxUsers, &v.AllowedEmailDomains, &v.UserCount, &v.AdminCount)
	if err != nil {
		return nil, err
	}
	d, err := s.GetOrg(ctx, orgID)
	if err != nil {
		return nil, err
	}
	v.Users = d.Users
	rows, err := s.DB.Query(ctx, `
		SELECT cp.id, p.name FROM client_products cp JOIN products p ON p.id = cp.product_id
		WHERE cp.organization_id = $1 AND cp.status = 'active' ORDER BY p.name`, orgID)
	if err != nil {
		return nil, err
	}
	v.Products, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (PortalProduct, error) {
		var p PortalProduct
		err := r.Scan(&p.ID, &p.Name)
		return p, err
	})
	return &v, err
}

func (s PgStore) UpdateOrgUser(ctx context.Context, actorID, orgID, id string, in UserInput) error {
	if orgID == "" {
		return ErrForbidden
	}
	return s.updateUser(ctx, actorID, orgID, id, in)
}

// PortalHandler memasang rute /org/* untuk Admin Klien.
type PortalHandler struct {
	Store          PortalStore
	RequireSession fiber.Handler
	Session        func(c *fiber.Ctx) *auth.SessionUser
}

func (h *PortalHandler) Mount(app *fiber.App) {
	g := app.Group("/org", h.RequireSession, h.requireClientAdmin)
	g.Get("/users", h.list)
	g.Post("/users", h.create)
	g.Put("/users/:id", h.update)
	g.Post("/users/:id/invite", h.resendInvite)
	g.Get("/contracts", h.contracts)
}

func (h *PortalHandler) requireClientAdmin(c *fiber.Ctx) error {
	su := h.Session(c)
	if su == nil || su.UserType != auth.UserClient || su.OrgID == nil || su.ClientRole == nil || *su.ClientRole != "admin" {
		return fiber.NewError(fiber.StatusForbidden, "Halaman ini khusus Admin Klien")
	}
	return c.Next()
}

func (h *PortalHandler) list(c *fiber.Ctx) error {
	res, err := h.Store.OrgUsers(c.UserContext(), *h.Session(c).OrgID)
	if err != nil {
		return fail(c, err)
	}
	return noStore(c).JSON(res)
}

func (h *PortalHandler) create(c *fiber.Ctx) error {
	in, err := body[UserInput](c)
	if err != nil {
		return err
	}
	su := h.Session(c)
	return done(c, h.Store.CreateUser(c.UserContext(), su.UserID, *su.OrgID, in))
}

func (h *PortalHandler) resendInvite(c *fiber.Ctx) error {
	su := h.Session(c)
	return done(c, h.Store.ResendInvite(c.UserContext(), su.UserID, *su.OrgID, "client", c.Params("id")))
}

func (h *PortalHandler) update(c *fiber.Ctx) error {
	in, err := body[UserInput](c)
	if err != nil {
		return err
	}
	su := h.Session(c)
	return done(c, h.Store.UpdateOrgUser(c.UserContext(), su.UserID, *su.OrgID, c.Params("id"), in))
}
