package ticket

import (
	"errors"
	"strconv"

	"github.com/gofiber/fiber/v2"

	"helpdesk-api/internal/auth"
)

// Handler memasang rute /tickets. Semua rute butuh sesi; izin per aksi diputuskan di Store.
type Handler struct {
	Store Store
	// RequireSession dan Session berasal dari modul auth; di tes diganti versi palsu.
	RequireSession fiber.Handler
	Session        func(c *fiber.Ctx) *auth.SessionUser
}

func (h *Handler) Mount(app *fiber.App) {
	g := app.Group("/tickets", h.RequireSession)
	g.Get("/", h.list)
	g.Post("/", h.create)
	g.Get("/counts", h.counts)
	g.Get("/products", h.products)
	g.Get("/:no", h.get)
	g.Post("/:no/messages", h.addMessage)
	g.Post("/:no/status", h.changeStatus)
	g.Post("/:no/priority", h.setPriority)
	g.Post("/:no/assign", h.assign)
	g.Get("/:no/assignees", h.assignees)
}

func (h *Handler) actor(c *fiber.Ctx) Actor { return ActorFrom(h.Session(c)) }

func (h *Handler) list(c *fiber.Ctx) error {
	page, _ := strconv.Atoi(c.Query("page"))
	res, err := h.Store.List(c.UserContext(), h.actor(c), Filter{
		View:            c.Query("view"),
		Q:               c.Query("q"),
		ClientProductID: c.Query("product"),
		Priority:        c.Query("priority"),
		Assigned:        c.Query("assigned"),
		Page:            page,
	})
	if err != nil {
		return h.fail(c, err)
	}
	return noStore(c).JSON(res)
}

func (h *Handler) counts(c *fiber.Ctx) error {
	res, err := h.Store.Counts(c.UserContext(), h.actor(c))
	if err != nil {
		return h.fail(c, err)
	}
	return noStore(c).JSON(res)
}

func (h *Handler) products(c *fiber.Ctx) error {
	res, err := h.Store.Products(c.UserContext(), h.actor(c))
	if err != nil {
		return h.fail(c, err)
	}
	return noStore(c).JSON(fiber.Map{"items": res})
}

func (h *Handler) create(c *fiber.Ctx) error {
	var in CreateInput
	if err := c.BodyParser(&in); err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "Format data tidak dikenali")
	}
	no, err := h.Store.Create(c.UserContext(), h.actor(c), in)
	if err != nil {
		return h.fail(c, err)
	}
	return c.Status(fiber.StatusCreated).JSON(fiber.Map{"ticketNo": no})
}

func (h *Handler) get(c *fiber.Ctx) error {
	d, err := h.Store.Get(c.UserContext(), h.actor(c), c.Params("no"))
	if err != nil {
		return h.fail(c, err)
	}
	return noStore(c).JSON(d)
}

func (h *Handler) addMessage(c *fiber.Ctx) error {
	var in struct {
		Body     string `json:"body"`
		Internal bool   `json:"internal"`
	}
	if err := c.BodyParser(&in); err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "Format data tidak dikenali")
	}
	if err := h.Store.AddMessage(c.UserContext(), h.actor(c), c.Params("no"), in.Body, in.Internal); err != nil {
		return h.fail(c, err)
	}
	return c.SendStatus(fiber.StatusCreated)
}

func (h *Handler) changeStatus(c *fiber.Ctx) error {
	var in StatusInput
	if err := c.BodyParser(&in); err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "Format data tidak dikenali")
	}
	if err := h.Store.ChangeStatus(c.UserContext(), h.actor(c), c.Params("no"), in); err != nil {
		return h.fail(c, err)
	}
	return c.SendStatus(fiber.StatusNoContent)
}

func (h *Handler) setPriority(c *fiber.Ctx) error {
	var in struct {
		Priority string `json:"priority"`
	}
	if err := c.BodyParser(&in); err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "Format data tidak dikenali")
	}
	if err := h.Store.SetPriority(c.UserContext(), h.actor(c), c.Params("no"), in.Priority); err != nil {
		return h.fail(c, err)
	}
	return c.SendStatus(fiber.StatusNoContent)
}

func (h *Handler) assign(c *fiber.Ctx) error {
	var in struct {
		AssigneeID *string `json:"assigneeId"`
	}
	if err := c.BodyParser(&in); err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "Format data tidak dikenali")
	}
	if err := h.Store.Assign(c.UserContext(), h.actor(c), c.Params("no"), in.AssigneeID); err != nil {
		return h.fail(c, err)
	}
	return c.SendStatus(fiber.StatusNoContent)
}

func (h *Handler) assignees(c *fiber.Ctx) error {
	res, err := h.Store.Assignees(c.UserContext(), h.actor(c), c.Params("no"))
	if err != nil {
		return h.fail(c, err)
	}
	return noStore(c).JSON(fiber.Map{"items": res})
}

// fail menerjemahkan error Store ke respons HTTP. Error validasi membawa pesan per kolom.
func (h *Handler) fail(c *fiber.Ctx, err error) error {
	var fe FieldErrors
	switch {
	case errors.As(err, &fe):
		return c.Status(fiber.StatusUnprocessableEntity).JSON(fiber.Map{"error": fiber.Map{
			"code": "validation_failed", "message": "Periksa kembali isian Anda", "fields": fe,
		}})
	case errors.Is(err, ErrNotFound):
		// Tiket PT lain juga dijawab 404, bukan 403, supaya keberadaannya tidak bocor.
		return fiber.NewError(fiber.StatusNotFound, "Tiket tidak ditemukan")
	case errors.Is(err, ErrForbidden):
		return fiber.NewError(fiber.StatusForbidden, "Anda tidak punya izin untuk aksi ini")
	case errors.Is(err, ErrTransition):
		return fiber.NewError(fiber.StatusConflict, "Status tiket sudah berubah atau perpindahan ini tidak diizinkan. Muat ulang halaman.")
	}
	return err
}

func noStore(c *fiber.Ctx) *fiber.Ctx {
	c.Set(fiber.HeaderCacheControl, "no-store")
	return c
}
