package notify

import (
	"bufio"
	"context"
	"errors"
	"time"

	"github.com/gofiber/fiber/v2"

	"helpdesk-api/internal/auth"
)

type Handler struct {
	Store          Store
	Hub            *Hub
	RequireSession fiber.Handler
	Session        func(c *fiber.Ctx) *auth.SessionUser
	// SessionValid memeriksa ulang sesi selama stream terbuka (mis. akun dinonaktifkan di tengah jalan).
	SessionValid func(ctx context.Context, token string) bool
}

func (h *Handler) Mount(app *fiber.App) {
	g := app.Group("/notifications", h.RequireSession)
	g.Get("/", h.list)
	g.Get("/unread", h.unread)
	g.Post("/read", h.read)
	g.Get("/stream", h.stream)
	app.Get("/me/notification-preferences", h.RequireSession, h.preferences)
	app.Put("/me/notification-preferences", h.RequireSession, h.setPreferences)
	app.Get("/me/digest", h.RequireSession, h.digest)
	app.Put("/me/digest", h.RequireSession, h.setDigest)
}

func (h *Handler) viewer(c *fiber.Ctx) Viewer {
	su := h.Session(c)
	return Viewer{
		UserID:      su.UserID,
		Internal:    su.UserType == auth.UserInternal,
		ClientAdmin: su.ClientRole != nil && *su.ClientRole == "admin",
		Locale:      su.Locale,
	}
}

func (h *Handler) list(c *fiber.Ctx) error {
	p, err := h.Store.List(c.UserContext(), h.viewer(c), c.Query("before"), c.QueryInt("limit", 20))
	if err != nil {
		return err
	}
	c.Set(fiber.HeaderCacheControl, "no-store")
	return c.JSON(p)
}

func (h *Handler) unread(c *fiber.Ctx) error {
	n, err := h.Store.Unread(c.UserContext(), h.viewer(c))
	if err != nil {
		return err
	}
	c.Set(fiber.HeaderCacheControl, "no-store")
	return c.JSON(fiber.Map{"unread": n})
}

func (h *Handler) read(c *fiber.Ctx) error {
	var in struct {
		IDs      []string `json:"ids"`
		TicketNo string   `json:"ticketNo"`
	}
	if err := c.BodyParser(&in); err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "Format data tidak dikenali")
	}
	v := h.viewer(c)
	var err error
	if in.TicketNo != "" {
		err = h.Store.MarkTicketRead(c.UserContext(), v.UserID, in.TicketNo)
	} else {
		err = h.Store.MarkRead(c.UserContext(), v, in.IDs)
	}
	if err != nil {
		return err
	}
	return c.SendStatus(fiber.StatusNoContent)
}

func (h *Handler) preferences(c *fiber.Ctx) error {
	p, err := h.Store.Preferences(c.UserContext(), h.viewer(c))
	if err != nil {
		return err
	}
	c.Set(fiber.HeaderCacheControl, "no-store")
	return c.JSON(fiber.Map{"items": p})
}

func (h *Handler) setPreferences(c *fiber.Ctx) error {
	var in struct {
		Items []PreferenceInput `json:"items"`
	}
	if err := c.BodyParser(&in); err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "Format data tidak dikenali")
	}
	if err := h.Store.SetPreferences(c.UserContext(), h.viewer(c), in.Items); err != nil {
		if errors.Is(err, ErrUnknownEvent) {
			return fiber.NewError(fiber.StatusUnprocessableEntity, err.Error())
		}
		return err
	}
	return c.SendStatus(fiber.StatusNoContent)
}

// digest: pengaturan ringkasan email (harian internal / mingguan Admin Klien).
func (h *Handler) digest(c *fiber.Ctx) error {
	d, err := h.Store.DigestSetting(c.UserContext(), h.viewer(c))
	if err != nil {
		return err
	}
	c.Set(fiber.HeaderCacheControl, "no-store")
	return c.JSON(d)
}

func (h *Handler) setDigest(c *fiber.Ctx) error {
	var in DigestInput
	if err := c.BodyParser(&in); err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "Format data tidak dikenali")
	}
	v := h.viewer(c)
	switch err := h.Store.SetDigest(c.UserContext(), v, in); {
	case errors.Is(err, ErrDigestUnavailable):
		return fiber.NewError(fiber.StatusForbidden, err.Error())
	case errors.Is(err, ErrDigestHour):
		return fiber.NewError(fiber.StatusUnprocessableEntity, err.Error())
	case err != nil:
		return err
	}
	d, err := h.Store.DigestSetting(c.UserContext(), v)
	if err != nil {
		return err
	}
	return c.JSON(d)
}

// stream: Server-Sent Events. Browser menerima "notification" setiap ada notifikasi baru, lalu
// mengambil ulang daftar/jumlah belum dibaca. Tanpa polling; ping tiap 25 detik menjaga koneksi.
func (h *Handler) stream(c *fiber.Ctx) error {
	userID := h.Session(c).UserID
	token := c.Cookies(auth.SessionCookie)
	c.Set(fiber.HeaderContentType, "text/event-stream")
	c.Set(fiber.HeaderCacheControl, "no-store")
	c.Set(fiber.HeaderConnection, "keep-alive")
	c.Set("X-Accel-Buffering", "no") // supaya reverse proxy (Nginx) tidak menahan stream

	signal, unsubscribe := h.Hub.Subscribe(userID)
	done := h.Hub.Done()
	c.Context().SetBodyStreamWriter(func(w *bufio.Writer) {
		defer unsubscribe()
		ping := time.NewTicker(25 * time.Second)
		defer ping.Stop()
		send := func(s string) bool {
			if _, err := w.WriteString(s); err != nil {
				return false
			}
			return w.Flush() == nil
		}
		if !send("retry: 5000\nevent: ready\ndata: {}\n\n") {
			return
		}
		for {
			select {
			case <-done:
				return
			case <-signal:
				if !send("event: notification\ndata: {}\n\n") {
					return
				}
			case <-ping.C:
				if h.SessionValid != nil {
					ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
					ok := h.SessionValid(ctx, token)
					cancel()
					if !ok {
						send("event: expired\ndata: {}\n\n")
						return
					}
				}
				if !send(": ping\n\n") {
					return
				}
			}
		}
	})
	return nil
}
