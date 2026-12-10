package ticket

// Issue Induk (PRD: Relasi antar tiket). Satu masalah di produk yang sama, dilaporkan beberapa PT, ditautkan ke
// satu issue internal. Saat issue diselesaikan, tiket tertaut yang masih terbuka pindah ke Siap UAT dan
// pelapornya mendapat notifikasi. Issue tidak pernah terlihat klien.

import (
	"context"
	"errors"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/gofiber/fiber/v2"
	"github.com/jackc/pgx/v5"
)

var ErrIssueNotFound = errors.New("issue tidak ditemukan")

type Issue struct {
	ID          string     `json:"id"`
	ProductID   string     `json:"productId"`
	ProductName string     `json:"productName"`
	Title       string     `json:"title"`
	Description *string    `json:"description"`
	Status      string     `json:"status"` // open | resolved
	CreatedBy   string     `json:"createdBy"`
	CreatedAt   time.Time  `json:"createdAt"`
	UpdatedAt   time.Time  `json:"updatedAt"`
	ResolvedAt  *time.Time `json:"resolvedAt"`
	ResolvedBy  *string    `json:"resolvedBy"`
	TicketCount int        `json:"ticketCount"`
	OpenCount   int        `json:"openCount"`
	OrgCodes    []string   `json:"orgCodes"`
}

// IssueTicket: tiket tertaut yang terlihat oleh pembaca.
type IssueTicket struct {
	TicketNo string    `json:"ticketNo"`
	Title    string    `json:"title"`
	Status   string    `json:"status"`
	OrgCode  string    `json:"orgCode"`
	OrgName  string    `json:"orgName"`
	Priority string    `json:"priority"`
	Created  time.Time `json:"createdAt"`
}

type IssueDetail struct {
	Issue
	Tickets []IssueTicket `json:"tickets"`
	// HiddenCount: tiket tertaut milik PT yang tidak bisa diakses pembaca.
	HiddenCount int `json:"hiddenCount"`
}

type IssueInput struct {
	ProductID   string `json:"productId"`
	Title       string `json:"title"`
	Description string `json:"description"`
}

type IssueFilter struct {
	Status    string // open | resolved | "" (semua)
	ProductID string
	Q         string
}

// IssueRef: issue tiket ini (hanya internal).
type IssueRef struct {
	ID     string `json:"id"`
	Title  string `json:"title"`
	Status string `json:"status"`
}

// issueVisible: issue di produk yang punya minimal satu produk klien yang bisa diakses pembaca (Super Admin: semua).
const issueVisible = `(@sa OR i.product_id IN (
	SELECT cp.product_id FROM client_products cp WHERE cp.id IN (SELECT visible_client_products(@actor))))`

func issueArgs(a Actor, extra pgx.NamedArgs) pgx.NamedArgs {
	args := pgx.NamedArgs{"actor": a.UserID, "sa": a.InternalRole == "super_admin"}
	for k, v := range extra {
		args[k] = v
	}
	return args
}

const issueCols = `
	i.id, i.product_id, p.name, i.title, i.description, i.status, u.name, i.created_at, i.updated_at,
	i.resolved_at, ru.name,
	(SELECT count(*) FROM tickets t WHERE t.issue_id = i.id)::int,
	(SELECT count(*) FROM tickets t WHERE t.issue_id = i.id AND t.status NOT IN ('resolved', 'cancelled'))::int,
	COALESCE((SELECT array_agg(DISTINCT o.code ORDER BY o.code) FROM tickets t
		JOIN organizations o ON o.id = t.organization_id WHERE t.issue_id = i.id), '{}')
	FROM issues i
	JOIN products p ON p.id = i.product_id
	JOIN users u ON u.id = i.created_by
	LEFT JOIN users ru ON ru.id = i.resolved_by`

func scanIssue(r pgx.Row) (Issue, error) {
	var i Issue
	err := r.Scan(&i.ID, &i.ProductID, &i.ProductName, &i.Title, &i.Description, &i.Status, &i.CreatedBy, &i.CreatedAt,
		&i.UpdatedAt, &i.ResolvedAt, &i.ResolvedBy, &i.TicketCount, &i.OpenCount, &i.OrgCodes)
	return i, err
}

func (s PgStore) ListIssues(ctx context.Context, a Actor, f IssueFilter) ([]Issue, error) {
	if !a.Internal {
		return nil, ErrForbidden
	}
	where := []string{issueVisible}
	args := issueArgs(a, nil)
	if f.Status == "open" || f.Status == "resolved" {
		where = append(where, "i.status = @status")
		args["status"] = f.Status
	}
	if isUUID(f.ProductID) {
		where = append(where, "i.product_id = @product")
		args["product"] = f.ProductID
	}
	if q := strings.TrimSpace(f.Q); q != "" {
		where = append(where, "i.title ILIKE @q")
		args["q"] = "%" + escapeLike(q) + "%"
	}
	rows, err := s.DB.Query(ctx, `SELECT `+issueCols+` WHERE `+strings.Join(where, " AND ")+`
		ORDER BY i.status, i.updated_at DESC LIMIT 200`, args)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (Issue, error) { return scanIssue(r) })
}

// IssueProducts: produk yang bisa dipakai untuk issue baru oleh pembaca.
func (s PgStore) IssueProducts(ctx context.Context, a Actor) ([]Option, error) {
	if !a.Internal {
		return nil, ErrForbidden
	}
	rows, err := s.DB.Query(ctx, `SELECT i.id, i.name FROM products i WHERE i.archived_at IS NULL AND `+
		strings.ReplaceAll(issueVisible, "i.product_id", "i.id")+` ORDER BY i.name`, issueArgs(a, nil))
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[Option])
}

func (s PgStore) GetIssue(ctx context.Context, a Actor, id string) (*IssueDetail, error) {
	if !a.Internal {
		return nil, ErrForbidden
	}
	if !isUUID(id) {
		return nil, ErrIssueNotFound
	}
	i, err := scanIssue(s.DB.QueryRow(ctx, `SELECT `+issueCols+` WHERE i.id = @id AND `+issueVisible, issueArgs(a, pgx.NamedArgs{"id": id})))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrIssueNotFound
	}
	if err != nil {
		return nil, err
	}
	d := IssueDetail{Issue: i}
	rows, err := s.DB.Query(ctx, `
		SELECT t.ticket_no, t.title, t.status, o.code, o.name, t.priority, t.created_at
		FROM tickets t JOIN organizations o ON o.id = t.organization_id
		WHERE t.issue_id = @id AND `+visible+`
		ORDER BY t.created_at`, pgx.NamedArgs{"id": id, "actor": a.UserID})
	if err != nil {
		return nil, err
	}
	if d.Tickets, err = pgx.CollectRows(rows, pgx.RowToStructByPos[IssueTicket]); err != nil {
		return nil, err
	}
	d.HiddenCount = i.TicketCount - len(d.Tickets)
	return &d, nil
}

func validateIssue(in *IssueInput) error {
	in.Title = strings.TrimSpace(in.Title)
	in.Description = strings.TrimSpace(in.Description)
	switch n := utf8.RuneCountInString(in.Title); {
	case n < 3:
		return FieldErrors{"title": "Judul minimal 3 karakter"}
	case n > 200:
		return FieldErrors{"title": "Judul maksimal 200 karakter"}
	}
	if utf8.RuneCountInString(in.Description) > 20000 {
		return FieldErrors{"description": "Deskripsi terlalu panjang"}
	}
	return nil
}

func (s PgStore) CreateIssue(ctx context.Context, a Actor, in IssueInput) (string, error) {
	if !a.Internal {
		return "", ErrForbidden
	}
	if err := validateIssue(&in); err != nil {
		return "", err
	}
	var ok bool
	if isUUID(in.ProductID) {
		if err := s.DB.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM products i WHERE i.id = @product AND `+
			strings.ReplaceAll(issueVisible, "i.product_id", "i.id")+`)`, issueArgs(a, pgx.NamedArgs{"product": in.ProductID})).Scan(&ok); err != nil {
			return "", err
		}
	}
	if !ok {
		return "", FieldErrors{"productId": "Pilih produk"}
	}
	var id string
	err := s.DB.QueryRow(ctx, `INSERT INTO issues (product_id, title, description, created_by) VALUES ($1, $2, $3, $4) RETURNING id`,
		in.ProductID, in.Title, nullable(in.Description), a.UserID).Scan(&id)
	return id, err
}

// lockIssue: issue yang terlihat pembaca, dikunci untuk diubah.
func lockIssue(ctx context.Context, tx pgx.Tx, a Actor, id string) (productID, status string, err error) {
	if !a.Internal {
		return "", "", ErrForbidden
	}
	if !isUUID(id) {
		return "", "", ErrIssueNotFound
	}
	err = tx.QueryRow(ctx, `SELECT i.product_id, i.status FROM issues i WHERE i.id = @id AND `+issueVisible+` FOR UPDATE`,
		issueArgs(a, pgx.NamedArgs{"id": id})).Scan(&productID, &status)
	if errors.Is(err, pgx.ErrNoRows) {
		err = ErrIssueNotFound
	}
	return
}

func (s PgStore) UpdateIssue(ctx context.Context, a Actor, id string, in IssueInput) error {
	if err := validateIssue(&in); err != nil {
		return err
	}
	return pgx.BeginFunc(ctx, s.DB, func(tx pgx.Tx) error {
		if _, _, err := lockIssue(ctx, tx, a, id); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `UPDATE issues SET title = $2, description = $3, updated_at = now() WHERE id = $1`,
			id, in.Title, nullable(in.Description))
		return err
	})
}

// DeleteIssue: hanya issue tanpa tiket tertaut.
func (s PgStore) DeleteIssue(ctx context.Context, a Actor, id string) error {
	return pgx.BeginFunc(ctx, s.DB, func(tx pgx.Tx) error {
		if _, _, err := lockIssue(ctx, tx, a, id); err != nil {
			return err
		}
		var n int
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM tickets WHERE issue_id = $1`, id).Scan(&n); err != nil {
			return err
		}
		if n > 0 {
			return FieldErrors{"issue": "Lepas dulu semua tiket dari issue ini"}
		}
		_, err := tx.Exec(ctx, `DELETE FROM issues WHERE id = $1`, id)
		return err
	})
}

// LinkIssue menautkan tiket ke issue. Tiket harus di produk yang sama dan belum tertaut ke issue lain.
func (s PgStore) LinkIssue(ctx context.Context, a Actor, id, ticketNo string) error {
	return pgx.BeginFunc(ctx, s.DB, func(tx pgx.Tx) error {
		productID, status, err := lockIssue(ctx, tx, a, id)
		if err != nil {
			return err
		}
		if status != "open" {
			return FieldErrors{"issue": "Issue sudah selesai. Buka ulang dulu untuk menautkan tiket."}
		}
		var tid string
		var current *string
		var sameProduct bool
		err = tx.QueryRow(ctx, `
			SELECT t.id, t.issue_id, cp.product_id = @product FROM tickets t JOIN client_products cp ON cp.id = t.client_product_id
			WHERE t.ticket_no = @no AND `+visible+` FOR UPDATE OF t`,
			pgx.NamedArgs{"no": strings.TrimSpace(ticketNo), "actor": a.UserID, "product": productID}).Scan(&tid, &current, &sameProduct)
		if errors.Is(err, pgx.ErrNoRows) {
			return FieldErrors{"ticketNo": "Tiket tidak ditemukan"}
		}
		if err != nil {
			return err
		}
		switch {
		case !sameProduct:
			return FieldErrors{"ticketNo": "Tiket harus dari produk yang sama dengan issue"}
		case current != nil && *current == id:
			return nil
		case current != nil:
			return FieldErrors{"ticketNo": "Tiket sudah tertaut ke issue lain"}
		}
		return setTicketIssue(ctx, tx, a.UserID, tid, id)
	})
}

// UnlinkIssue melepas tiket dari issue.
func (s PgStore) UnlinkIssue(ctx context.Context, a Actor, id, ticketNo string) error {
	return pgx.BeginFunc(ctx, s.DB, func(tx pgx.Tx) error {
		if _, _, err := lockIssue(ctx, tx, a, id); err != nil {
			return err
		}
		var tid string
		err := tx.QueryRow(ctx, `SELECT t.id FROM tickets t WHERE t.ticket_no = @no AND t.issue_id = @issue AND `+visible+` FOR UPDATE`,
			pgx.NamedArgs{"no": ticketNo, "issue": id, "actor": a.UserID}).Scan(&tid)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		return setTicketIssue(ctx, tx, a.UserID, tid, "")
	})
}

// setTicketIssue mengisi/mengosongkan tickets.issue_id dan mencatat kejadian internal.
func setTicketIssue(ctx context.Context, tx pgx.Tx, actorID, ticketID, issueID string) error {
	var oldID, oldTitle, newTitle *string
	if err := tx.QueryRow(ctx, `
		SELECT t.issue_id::text, oi.title, (SELECT title FROM issues WHERE id = $2::uuid)
		FROM tickets t LEFT JOIN issues oi ON oi.id = t.issue_id WHERE t.id = $1`,
		ticketID, nullable(issueID)).Scan(&oldID, &oldTitle, &newTitle); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `UPDATE tickets SET issue_id = $2, updated_at = now() WHERE id = $1`, ticketID, nullable(issueID)); err != nil {
		return err
	}
	if issueID == "" {
		if oldID == nil {
			return nil
		}
		return addEvent(ctx, tx, ticketID, actorID, "issue_unlinked", map[string]any{"issueId": *oldID, "title": deref(oldTitle)}, nil, false)
	}
	return addEvent(ctx, tx, ticketID, actorID, "issue_linked", nil, map[string]any{"issueId": issueID, "title": deref(newTitle)}, false)
}

type ResolveIssueInput struct {
	// Note: pesan publik opsional untuk setiap tiket tertaut (mis. "Perbaikan sudah dipasang").
	Note string `json:"note"`
}

// ResolveIssue menandai issue selesai dan memindahkan tiket tertaut yang masih terbuka ke Siap UAT.
// Ditolak bila ada tiket tertaut milik PT yang tidak bisa diakses pembaca. Mengembalikan jumlah tiket yang dipindah.
func (s PgStore) ResolveIssue(ctx context.Context, a Actor, id string, in ResolveIssueInput) (int, error) {
	note := strings.TrimSpace(in.Note)
	if note != "" {
		var err error
		if note, err = ValidateBody(note); err != nil {
			return 0, FieldErrors{"note": err.(FieldErrors)["body"]}
		}
	}
	moved := 0
	err := pgx.BeginFunc(ctx, s.DB, func(tx pgx.Tx) error {
		_, status, err := lockIssue(ctx, tx, a, id)
		if err != nil {
			return err
		}
		if status != "open" {
			return FieldErrors{"issue": "Issue sudah selesai"}
		}
		var hidden int
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM tickets t WHERE t.issue_id = @issue AND NOT `+visible,
			pgx.NamedArgs{"issue": id, "actor": a.UserID}).Scan(&hidden); err != nil {
			return err
		}
		if hidden > 0 {
			return FieldErrors{"issue": "Ada tiket tertaut dari PT yang tidak bisa Anda akses. Minta Super Admin menyelesaikan issue ini."}
		}
		rows, err := tx.Query(ctx, `
			SELECT id, status FROM tickets
			WHERE issue_id = $1 AND status NOT IN ('ready_for_uat', 'resolved', 'cancelled')
			ORDER BY id FOR UPDATE`, id)
		if err != nil {
			return err
		}
		type tk struct{ ID, Status string }
		list, err := pgx.CollectRows(rows, pgx.RowToStructByPos[tk])
		if err != nil {
			return err
		}
		for _, t := range list {
			if err := applyStatus(ctx, tx, a.UserID, t.ID, t.Status, "ready_for_uat", "", note, true); err != nil {
				return err
			}
		}
		moved = len(list)
		_, err = tx.Exec(ctx, `UPDATE issues SET status = 'resolved', resolved_at = now(), resolved_by = $2, updated_at = now() WHERE id = $1`,
			id, a.UserID)
		return err
	})
	return moved, err
}

// ReopenIssue membuka kembali issue. Status tiket tertaut tidak diubah.
func (s PgStore) ReopenIssue(ctx context.Context, a Actor, id string) error {
	return pgx.BeginFunc(ctx, s.DB, func(tx pgx.Tx) error {
		_, status, err := lockIssue(ctx, tx, a, id)
		if err != nil {
			return err
		}
		if status == "open" {
			return nil
		}
		_, err = tx.Exec(ctx, `UPDATE issues SET status = 'open', resolved_at = NULL, resolved_by = NULL, updated_at = now() WHERE id = $1`, id)
		return err
	})
}

// ---------- handler ----------

func (h *Handler) mountIssues(app *fiber.App) {
	g := app.Group("/issues", h.RequireSession)
	g.Get("/", h.listIssues)
	g.Post("/", h.createIssue)
	g.Get("/:id", h.getIssue)
	g.Put("/:id", h.updateIssue)
	g.Delete("/:id", h.deleteIssue)
	g.Post("/:id/tickets", h.linkIssue)
	g.Delete("/:id/tickets/:no", h.unlinkIssue)
	g.Post("/:id/resolve", h.resolveIssue)
	g.Post("/:id/reopen", h.reopenIssue)
}

func (h *Handler) failIssue(c *fiber.Ctx, err error) error {
	if errors.Is(err, ErrIssueNotFound) {
		return fiber.NewError(fiber.StatusNotFound, "Issue tidak ditemukan")
	}
	return h.fail(c, err)
}

func (h *Handler) listIssues(c *fiber.Ctx) error {
	list, err := h.Ext.ListIssues(c.UserContext(), h.actor(c),
		IssueFilter{Status: c.Query("status"), ProductID: c.Query("productId"), Q: c.Query("q")})
	if err != nil {
		return h.failIssue(c, err)
	}
	products, err := h.Ext.IssueProducts(c.UserContext(), h.actor(c))
	if err != nil {
		return h.failIssue(c, err)
	}
	return noStore(c).JSON(fiber.Map{"items": list, "products": products})
}

func (h *Handler) getIssue(c *fiber.Ctx) error {
	d, err := h.Ext.GetIssue(c.UserContext(), h.actor(c), c.Params("id"))
	if err != nil {
		return h.failIssue(c, err)
	}
	return noStore(c).JSON(d)
}

func (h *Handler) createIssue(c *fiber.Ctx) error {
	var in IssueInput
	if err := c.BodyParser(&in); err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "Format data tidak dikenali")
	}
	id, err := h.Ext.CreateIssue(c.UserContext(), h.actor(c), in)
	if err != nil {
		return h.failIssue(c, err)
	}
	return c.Status(fiber.StatusCreated).JSON(fiber.Map{"id": id})
}

func (h *Handler) updateIssue(c *fiber.Ctx) error {
	var in IssueInput
	if err := c.BodyParser(&in); err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "Format data tidak dikenali")
	}
	if err := h.Ext.UpdateIssue(c.UserContext(), h.actor(c), c.Params("id"), in); err != nil {
		return h.failIssue(c, err)
	}
	return c.SendStatus(fiber.StatusNoContent)
}

func (h *Handler) deleteIssue(c *fiber.Ctx) error {
	if err := h.Ext.DeleteIssue(c.UserContext(), h.actor(c), c.Params("id")); err != nil {
		return h.failIssue(c, err)
	}
	return c.SendStatus(fiber.StatusNoContent)
}

func (h *Handler) linkIssue(c *fiber.Ctx) error {
	var in struct {
		TicketNo string `json:"ticketNo"`
	}
	if err := c.BodyParser(&in); err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "Format data tidak dikenali")
	}
	if err := h.Ext.LinkIssue(c.UserContext(), h.actor(c), c.Params("id"), in.TicketNo); err != nil {
		return h.failIssue(c, err)
	}
	return c.SendStatus(fiber.StatusNoContent)
}

func (h *Handler) unlinkIssue(c *fiber.Ctx) error {
	if err := h.Ext.UnlinkIssue(c.UserContext(), h.actor(c), c.Params("id"), c.Params("no")); err != nil {
		return h.failIssue(c, err)
	}
	return c.SendStatus(fiber.StatusNoContent)
}

func (h *Handler) resolveIssue(c *fiber.Ctx) error {
	var in ResolveIssueInput
	if len(c.Body()) > 0 {
		if err := c.BodyParser(&in); err != nil {
			return fiber.NewError(fiber.StatusBadRequest, "Format data tidak dikenali")
		}
	}
	n, err := h.Ext.ResolveIssue(c.UserContext(), h.actor(c), c.Params("id"), in)
	if err != nil {
		return h.failIssue(c, err)
	}
	return c.JSON(fiber.Map{"moved": n})
}

func (h *Handler) reopenIssue(c *fiber.Ctx) error {
	if err := h.Ext.ReopenIssue(c.UserContext(), h.actor(c), c.Params("id")); err != nil {
		return h.failIssue(c, err)
	}
	return c.SendStatus(fiber.StatusNoContent)
}
