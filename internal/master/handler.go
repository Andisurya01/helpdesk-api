package master

import (
	"errors"

	"github.com/gofiber/fiber/v2"

	"helpdesk-api/internal/auth"
	"helpdesk-api/internal/i18n"
)

// Handler memasang rute /admin/*. Semua rute khusus Super Admin.
type Handler struct {
	Store          Store
	SLA            SLAStore
	Contracts      ContractStore
	Settings       SettingsStore
	Announcements  AnnouncementStore
	Labels         LabelStore
	Fields         CustomFieldStore
	RequireSession fiber.Handler
	Session        func(c *fiber.Ctx) *auth.SessionUser
}

func (h *Handler) Mount(app *fiber.App) {
	g := app.Group("/admin", h.RequireSession, h.requireSuperAdmin)
	g.Get("/organizations", h.listOrgs)
	g.Post("/organizations", h.createOrg)
	g.Get("/organizations/:id", h.getOrg)
	g.Put("/organizations/:id", h.updateOrg)
	g.Post("/organizations/:id/products", h.addClientProduct)
	g.Post("/organizations/:id/users", h.createUser)
	g.Put("/client-products/:id", h.updateClientProduct)
	g.Put("/users/:id", h.updateUser)
	g.Post("/users/:id/invite", h.resendUserInvite)
	g.Get("/products", h.listProducts)
	g.Post("/products", h.createProduct)
	g.Put("/products/:id", h.updateProduct)
	g.Get("/team", h.listTeam)
	g.Post("/team", h.createTeamMember)
	g.Put("/team/:id", h.updateTeamMember)
	g.Post("/team/:id/invite", h.resendTeamInvite)
	g.Post("/access", h.grantAccess)
	g.Delete("/access/:id", h.revokeAccess)
	h.mountSLA(g)
	g.Post("/client-products/:id/contracts", h.createContract)
	g.Put("/contracts/:id", h.updateContract)
	g.Delete("/contracts/:id", h.deleteContract)
	g.Get("/settings/auto", h.getAutoSettings)
	g.Put("/settings/auto", h.updateAutoSettings)
	g.Get("/announcements", h.listAnnouncements)
	g.Post("/announcements", h.createAnnouncement)
	g.Put("/announcements/:id", h.updateAnnouncement)
	g.Post("/announcements/:id/close", h.closeAnnouncement)
	g.Get("/labels", h.listLabels)
	g.Get("/products/:id/fields", h.listCustomFields)
	g.Post("/products/:id/fields", h.createCustomField)
	g.Put("/fields/:id", h.updateCustomField)
	g.Post("/labels", h.createLabel)
	g.Put("/labels/:id", h.updateLabel)
	g.Delete("/labels/:id", h.deleteLabel)
}

func (h *Handler) requireSuperAdmin(c *fiber.Ctx) error {
	su := h.Session(c)
	if su == nil || su.UserType != auth.UserInternal || su.InternalRole == nil || *su.InternalRole != "super_admin" {
		return fiber.NewError(fiber.StatusForbidden, "Halaman ini khusus Super Admin")
	}
	return c.Next()
}

func (h *Handler) actorID(c *fiber.Ctx) string { return h.Session(c).UserID }

func body[T any](c *fiber.Ctx) (T, error) {
	var in T
	if err := c.BodyParser(&in); err != nil {
		return in, fiber.NewError(fiber.StatusBadRequest, "Format data tidak dikenali")
	}
	return in, nil
}

func (h *Handler) listOrgs(c *fiber.Ctx) error {
	res, err := h.Store.ListOrgs(c.UserContext())
	if err != nil {
		return fail(c, err)
	}
	return noStore(c).JSON(fiber.Map{"items": res})
}

func (h *Handler) getOrg(c *fiber.Ctx) error {
	res, err := h.Store.GetOrg(c.UserContext(), c.Params("id"))
	if err != nil {
		return fail(c, err)
	}
	return noStore(c).JSON(res)
}

func (h *Handler) createOrg(c *fiber.Ctx) error {
	in, err := body[OrgInput](c)
	if err != nil {
		return err
	}
	id, err := h.Store.CreateOrg(c.UserContext(), h.actorID(c), in)
	if err != nil {
		return fail(c, err)
	}
	return c.Status(fiber.StatusCreated).JSON(fiber.Map{"id": id})
}

func (h *Handler) updateOrg(c *fiber.Ctx) error {
	in, err := body[OrgInput](c)
	if err != nil {
		return err
	}
	return done(c, h.Store.UpdateOrg(c.UserContext(), h.actorID(c), c.Params("id"), in))
}

func (h *Handler) addClientProduct(c *fiber.Ctx) error {
	in, err := body[ClientProductInput](c)
	if err != nil {
		return err
	}
	return done(c, h.Store.AddClientProduct(c.UserContext(), h.actorID(c), c.Params("id"), in))
}

func (h *Handler) updateClientProduct(c *fiber.Ctx) error {
	in, err := body[ClientProductInput](c)
	if err != nil {
		return err
	}
	return done(c, h.Store.UpdateClientProduct(c.UserContext(), h.actorID(c), c.Params("id"), in))
}

func (h *Handler) createUser(c *fiber.Ctx) error {
	in, err := body[UserInput](c)
	if err != nil {
		return err
	}
	return done(c, h.Store.CreateUser(c.UserContext(), h.actorID(c), c.Params("id"), in))
}

func (h *Handler) updateUser(c *fiber.Ctx) error {
	in, err := body[UserInput](c)
	if err != nil {
		return err
	}
	return done(c, h.Store.UpdateUser(c.UserContext(), h.actorID(c), c.Params("id"), in))
}

func (h *Handler) resendUserInvite(c *fiber.Ctx) error {
	return done(c, h.Store.ResendInvite(c.UserContext(), h.actorID(c), "", "client", c.Params("id")))
}

func (h *Handler) resendTeamInvite(c *fiber.Ctx) error {
	return done(c, h.Store.ResendInvite(c.UserContext(), h.actorID(c), "", "internal", c.Params("id")))
}

func (h *Handler) listProducts(c *fiber.Ctx) error {
	res, err := h.Store.ListProducts(c.UserContext())
	if err != nil {
		return fail(c, err)
	}
	return noStore(c).JSON(fiber.Map{"items": res})
}

func (h *Handler) createProduct(c *fiber.Ctx) error {
	in, err := body[ProductInput](c)
	if err != nil {
		return err
	}
	id, err := h.Store.CreateProduct(c.UserContext(), h.actorID(c), in)
	if err != nil {
		return fail(c, err)
	}
	return c.Status(fiber.StatusCreated).JSON(fiber.Map{"id": id})
}

func (h *Handler) updateProduct(c *fiber.Ctx) error {
	in, err := body[ProductInput](c)
	if err != nil {
		return err
	}
	return done(c, h.Store.UpdateProduct(c.UserContext(), h.actorID(c), c.Params("id"), in))
}

func (h *Handler) listTeam(c *fiber.Ctx) error {
	res, err := h.Store.ListTeam(c.UserContext(), h.actorID(c))
	if err != nil {
		return fail(c, err)
	}
	return noStore(c).JSON(fiber.Map{"items": res})
}

func (h *Handler) createTeamMember(c *fiber.Ctx) error {
	in, err := body[TeamInput](c)
	if err != nil {
		return err
	}
	id, err := h.Store.CreateTeamMember(c.UserContext(), h.actorID(c), in)
	if err != nil {
		return fail(c, err)
	}
	return c.Status(fiber.StatusCreated).JSON(fiber.Map{"id": id})
}

func (h *Handler) updateTeamMember(c *fiber.Ctx) error {
	in, err := body[TeamInput](c)
	if err != nil {
		return err
	}
	return done(c, h.Store.UpdateTeamMember(c.UserContext(), h.actorID(c), c.Params("id"), in))
}

func (h *Handler) grantAccess(c *fiber.Ctx) error {
	in, err := body[AccessInput](c)
	if err != nil {
		return err
	}
	return done(c, h.Store.GrantAccess(c.UserContext(), h.actorID(c), in))
}

func (h *Handler) revokeAccess(c *fiber.Ctx) error {
	return done(c, h.Store.RevokeAccess(c.UserContext(), h.actorID(c), c.Params("id")))
}

func done(c *fiber.Ctx, err error) error {
	if err != nil {
		return fail(c, err)
	}
	return c.SendStatus(fiber.StatusNoContent)
}

func fail(c *fiber.Ctx, err error) error {
	var fe FieldErrors
	switch {
	case errors.As(err, &fe):
		return c.Status(fiber.StatusUnprocessableEntity).JSON(fiber.Map{"error": fiber.Map{
			"code": "validation_failed", "message": i18n.T(i18n.FromCtx(c), "Periksa kembali isian Anda"), "fields": i18n.Fields(i18n.FromCtx(c), fe),
		}})
	case errors.Is(err, ErrNotFound):
		return fiber.NewError(fiber.StatusNotFound, "Data tidak ditemukan")
	case errors.Is(err, ErrForbidden):
		return fiber.NewError(fiber.StatusForbidden, "Halaman ini khusus Super Admin")
	}
	return err
}

func noStore(c *fiber.Ctx) *fiber.Ctx {
	c.Set(fiber.HeaderCacheControl, "no-store")
	return c
}
