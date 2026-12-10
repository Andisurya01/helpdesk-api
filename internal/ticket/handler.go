package ticket

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"strconv"
	"strings"

	"github.com/gofiber/fiber/v2"

	"helpdesk-api/internal/auth"
	"helpdesk-api/internal/i18n"
	"helpdesk-api/internal/storage"
)

// Handler memasang rute /tickets. Semua rute butuh sesi; izin per aksi diputuskan di Store.
type Handler struct {
	Store Store
	// RequireSession dan Session berasal dari modul auth; di tes diganti versi palsu.
	RequireSession fiber.Handler
	Session        func(c *fiber.Ctx) *auth.SessionUser
	// Signer membuat URL unduhan lampiran; Files tempat file dibaca saat diunduh.
	Signer Signer
	Files  storage.Storage
	// OnView dipanggil setelah detail tiket dibuka (menandai notifikasi tiket itu sebagai dibaca).
	OnView func(ctx context.Context, userID, ticketNo string)
	// Ext: operasi Fase 2 (estimasi, rating, label, dll.) yang langsung memakai PgStore.
	Ext PgStore
	// WidgetLimit: batas laporan widget per kunci+IP; nil = 10 laporan per 10 menit.
	WidgetLimit *Limiter
}

func (h *Handler) Mount(app *fiber.App) {
	g := app.Group("/tickets", h.RequireSession)
	g.Get("/", h.list)
	g.Post("/", h.create)
	g.Get("/counts", h.counts)
	g.Get("/products", h.products)
	g.Get("/similar", h.similar) // sebelum /:no
	g.Get("/:no", h.get)
	g.Post("/:no/messages", h.addMessage)
	g.Post("/:no/status", h.changeStatus)
	g.Post("/:no/priority", h.setPriority)
	g.Post("/:no/assign", h.assign)
	g.Get("/:no/assignees", h.assignees)
	h.mountExt(g)
	h.mountIssues(app)
	h.mountReleases(app)
	h.mountReports(app)
	h.mountBoard(app)
	h.mountWidgetKeys(app)
	h.mountWidget(app)
	h.mountGitHub(app)
	h.mountKB(app)

	app.Get("/announcements/active", h.RequireSession, h.activeAnnouncements)
	app.Get("/labels", h.RequireSession, h.labels)
	tp := app.Group("/templates", h.RequireSession)
	tp.Get("/", h.listTemplates)
	tp.Post("/", h.createTemplate)
	tp.Put("/:id", h.updateTemplate)
	tp.Delete("/:id", h.deleteTemplate)

	d := app.Group("/dashboard", h.RequireSession)
	d.Get("/internal", h.internalDashboard)
	d.Get("/home", h.clientHome)
	d.Get("/workload", h.workload)
	app.Get("/search", h.RequireSession, h.search)
	// Unduhan lampiran tidak butuh sesi: izinnya ada di tanda tangan URL, yang hanya dibagikan di detail tiket.
	app.Get("/attachments/:id", h.download)
}

// readInput membaca JSON biasa, atau multipart dengan kolom "data" (JSON) dan "files" (lampiran).
func readInput(c *fiber.Ctx, dst any) ([]NewFile, error) {
	bad := fiber.NewError(fiber.StatusBadRequest, "Format data tidak dikenali")
	if !strings.HasPrefix(c.Get(fiber.HeaderContentType), fiber.MIMEMultipartForm) {
		if err := c.BodyParser(dst); err != nil {
			return nil, bad
		}
		return nil, nil
	}
	form, err := c.MultipartForm()
	if err != nil {
		return nil, bad
	}
	if v := form.Value["data"]; len(v) > 0 {
		if err := json.Unmarshal([]byte(v[0]), dst); err != nil {
			return nil, bad
		}
	}
	// "annotated": nomor urut file (0, 1, ...) yang merupakan hasil coretan.
	annotated := map[int]bool{}
	for _, v := range form.Value["annotated"] {
		if i, err := strconv.Atoi(v); err == nil {
			annotated[i] = true
		}
	}
	var files []NewFile
	for i, fh := range form.File["files"] {
		f, err := fh.Open()
		if err != nil {
			return nil, bad
		}
		data, err := io.ReadAll(f)
		f.Close()
		if err != nil {
			return nil, bad
		}
		files = append(files, NewFile{Name: fh.Filename, Data: data, Annotated: annotated[i]})
	}
	return files, nil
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
		LabelID:         c.Query("label"),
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

func (h *Handler) internalDashboard(c *fiber.Ctx) error {
	res, err := h.Store.InternalDashboard(c.UserContext(), h.actor(c), DashboardFilter{Period: c.Query("period"), OrgID: c.Query("org")})
	if err != nil {
		return h.fail(c, err)
	}
	return noStore(c).JSON(res)
}

func (h *Handler) search(c *fiber.Ctx) error {
	a := h.actor(c)
	res, err := h.Store.Search(c.UserContext(), a, c.Query("q"))
	if err != nil {
		return h.fail(c, err)
	}
	// Artikel knowledge base ikut dicari (penyaring visibilitas sama dengan /kb).
	res.Articles = []SearchArticle{}
	if h.Ext.DB != nil {
		if res.Articles, err = h.Ext.SearchKB(c.UserContext(), a, i18n.FromCtx(c), c.Query("q")); err != nil {
			return h.fail(c, err)
		}
	}
	return noStore(c).JSON(res)
}

func (h *Handler) clientHome(c *fiber.Ctx) error {
	res, err := h.Store.ClientHome(c.UserContext(), h.actor(c))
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
	files, err := readInput(c, &in)
	if err != nil {
		return err
	}
	no, err := h.Store.Create(c.UserContext(), h.actor(c), in, files...)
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
	h.Signer.signAll(d)
	if h.OnView != nil {
		h.OnView(c.UserContext(), h.actor(c).UserID, d.TicketNo)
	}
	return noStore(c).JSON(d)
}

func (h *Handler) addMessage(c *fiber.Ctx) error {
	var in MessageInput
	files, err := readInput(c, &in)
	if err != nil {
		return err
	}
	if err := h.Store.AddMessage(c.UserContext(), h.actor(c), c.Params("no"), in, files...); err != nil {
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

func (h *Handler) download(c *fiber.Ctx) error {
	id := c.Params("id")
	if !isUUID(id) || !h.Signer.Valid(id, c.Query("exp"), c.Query("sig")) {
		return fiber.NewError(fiber.StatusForbidden, "Tautan lampiran tidak berlaku. Muat ulang halaman tiket.")
	}
	f, err := h.Store.AttachmentFile(c.UserContext(), id)
	if err != nil {
		return h.fail(c, err)
	}
	r, err := h.Files.Open(c.UserContext(), f.StorageKey)
	if err != nil {
		return fiber.NewError(fiber.StatusNotFound, "File lampiran tidak ditemukan")
	}
	defer r.Close()
	disposition := "attachment"
	if inlineTypes[f.MimeType] {
		disposition = "inline"
	}
	c.Set(fiber.HeaderContentType, f.MimeType)
	c.Set(fiber.HeaderContentDisposition, mime.FormatMediaType(disposition, map[string]string{"filename": f.FileName}))
	c.Set(fiber.HeaderContentLength, fmt.Sprint(f.Size))
	c.Set("X-Content-Type-Options", "nosniff")
	// PDF butuh penampil bawaan browser, yang tidak jalan di dokumen ber-sandbox.
	if f.MimeType != "application/pdf" {
		c.Set("Content-Security-Policy", "default-src 'none'; img-src 'self'; media-src 'self'; sandbox")
	}
	c.Set(fiber.HeaderCacheControl, "private, max-age=3600")
	data, err := io.ReadAll(r)
	if err != nil {
		return err
	}
	return c.Send(data)
}

// fail menerjemahkan error Store ke respons HTTP. Error validasi membawa pesan per kolom.
func (h *Handler) fail(c *fiber.Ctx, err error) error {
	var fe FieldErrors
	switch {
	case errors.As(err, &fe):
		return c.Status(fiber.StatusUnprocessableEntity).JSON(fiber.Map{"error": fiber.Map{
			"code": "validation_failed", "message": i18n.T(i18n.FromCtx(c), "Periksa kembali isian Anda"), "fields": i18n.Fields(i18n.FromCtx(c), fe),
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
