package ticket

// Fase 3 Tahap 5: Kanban dan tampilan beban kerja (PRD "Kerja developer"; LAYAR-INTERNAL §2–3).
// Keduanya khusus tim internal dan memakai isolasi yang sama dengan daftar tiket (visible_client_products).
// Pindah kolom di Kanban tidak punya endpoint sendiri: web memakai POST /tickets/:no/status, jadi aturan
// transisi, catatan wajib, SLA, dan notifikasi tetap berlaku.

import (
	"context"
	"strings"

	"github.com/gofiber/fiber/v2"
	"github.com/jackc/pgx/v5"
)

// BoardLimit: batas kartu yang dimuat sekaligus; sisanya ditandai Truncated supaya web bisa meminta filter.
const BoardLimit = 500

// BoardStatuses: kolom Kanban. Selesai hanya berisi tiket yang selesai 7 hari terakhir; Dibatalkan tidak ditampilkan.
var BoardStatuses = []string{"new", "triage", "need_info", "estimating", "awaiting_approval", "in_progress", "in_review", "ready_for_uat", "resolved"}

type BoardFilter struct {
	OrgID     string
	ProductID string // products.id (produk, bukan client product)
	Assignee  string // me | none | <uuid> | ""
}

type BoardItem struct {
	Summary
	OrgID     string `json:"orgId"`
	ProductID string `json:"productId"`
}

type BoardOption struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Code string `json:"code,omitempty"`
}

type Board struct {
	Statuses  []string    `json:"statuses"`
	Items     []BoardItem `json:"items"`
	Truncated bool        `json:"truncated"`
	// Transitions: status tujuan yang boleh dipilih dari tiap status (sama untuk semua kartu berstatus itu).
	Transitions map[string][]string `json:"transitions"`
	Orgs        []BoardOption       `json:"orgs"`
	Products    []BoardOption       `json:"products"`
	Assignees   []BoardOption       `json:"assignees"`
}

func (s PgStore) Board(ctx context.Context, a Actor, f BoardFilter) (*Board, error) {
	if !a.Internal {
		return nil, ErrForbidden
	}
	b := &Board{Statuses: BoardStatuses, Items: []BoardItem{}, Transitions: map[string][]string{}}
	for _, st := range BoardStatuses {
		b.Transitions[st], _ = AllowedTransitions(a, st)
	}
	args := pgx.NamedArgs{"actor": a.UserID, "limit": BoardLimit + 1}
	where := []string{visible, `(t.status NOT IN ('resolved', 'cancelled') OR (t.status = 'resolved' AND t.resolved_at >= now() - interval '7 days'))`}
	if isUUID(f.OrgID) {
		where = append(where, `t.organization_id = @org`)
		args["org"] = f.OrgID
	}
	if isUUID(f.ProductID) {
		where = append(where, `cp.product_id = @product`)
		args["product"] = f.ProductID
	}
	switch {
	case f.Assignee == "me":
		where = append(where, `t.assignee_id = @actor`)
	case f.Assignee == "none":
		where = append(where, `t.assignee_id IS NULL`)
	case isUUID(f.Assignee):
		where = append(where, `t.assignee_id = @assignee`)
		args["assignee"] = f.Assignee
	}
	rows, err := s.DB.Query(ctx, `SELECT `+summaryCols+`, t.organization_id::text, cp.product_id::text `+summaryFrom+`
		WHERE `+strings.Join(where, " AND ")+`
		ORDER BY CASE t.priority WHEN 'urgent' THEN 0 WHEN 'high' THEN 1 WHEN 'medium' THEN 2 ELSE 3 END, t.created_at, t.id
		LIMIT @limit`, args)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var it BoardItem
		if _, it.Summary, err = scanSummary(a, rows, &it.OrgID, &it.ProductID); err != nil {
			return nil, err
		}
		b.Items = append(b.Items, it)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(b.Items) > BoardLimit {
		b.Items, b.Truncated = b.Items[:BoardLimit], true
	}

	opt := func(sql string) ([]BoardOption, error) {
		rows, err := s.DB.Query(ctx, sql, pgx.NamedArgs{"actor": a.UserID})
		if err != nil {
			return nil, err
		}
		return pgx.CollectRows(rows, pgx.RowToStructByPos[BoardOption])
	}
	if b.Orgs, err = opt(`
		SELECT DISTINCT o.id::text, o.name, o.code FROM client_products cp JOIN organizations o ON o.id = cp.organization_id
		WHERE cp.id IN (SELECT visible_client_products(@actor)) ORDER BY o.code`); err != nil {
		return nil, err
	}
	if b.Products, err = opt(`
		SELECT DISTINCT p.id::text, p.name, '' FROM client_products cp JOIN products p ON p.id = cp.product_id
		WHERE cp.id IN (SELECT visible_client_products(@actor)) ORDER BY p.name`); err != nil {
		return nil, err
	}
	// Assignee: orang yang sedang memegang tiket aktif yang terlihat oleh actor.
	if b.Assignees, err = opt(`
		SELECT DISTINCT u.id::text, u.name, '' FROM tickets t JOIN users u ON u.id = t.assignee_id
		WHERE ` + visible + ` AND t.status NOT IN ('resolved', 'cancelled') ORDER BY u.name`); err != nil {
		return nil, err
	}
	return b, nil
}

// ---------- beban kerja ----------

type WorkloadEntry struct {
	// UserID kosong = belum di-assign.
	UserID     string         `json:"userId"`
	Name       string         `json:"name"`
	Total      int            `json:"total"`
	ByStatus   map[string]int `json:"byStatus"`
	ByPriority map[string]int `json:"byPriority"`
}

type Workload struct {
	Rows       []WorkloadEntry `json:"rows"`
	Unassigned WorkloadEntry   `json:"unassigned"`
	Total      int             `json:"total"`
	OrgOptions []ProductOrgID  `json:"orgOptions"`
}

// Workload: tiket aktif (belum Selesai/Dibatalkan) per assignee, dipecah per status dan prioritas.
// Hanya tiket yang terlihat oleh actor yang dihitung, jadi developer melihat beban rekan sebatas PT yang ditugaskan
// kepadanya (nama assignee sudah terlihat di Inbox). Super Admin juga melihat anggota tim aktif yang belum memegang tiket.
func (s PgStore) Workload(ctx context.Context, a Actor, orgID string) (*Workload, error) {
	if !a.Internal {
		return nil, ErrForbidden
	}
	if !isUUID(orgID) {
		orgID = ""
	}
	w := &Workload{Rows: []WorkloadEntry{}, OrgOptions: []ProductOrgID{},
		Unassigned: WorkloadEntry{ByStatus: map[string]int{}, ByPriority: map[string]int{}}}
	args := pgx.NamedArgs{"actor": a.UserID, "org": orgID, "all": a.InternalRole == "super_admin"}
	rows, err := s.DB.Query(ctx, `
		SELECT coalesce(u.id::text, ''), coalesce(u.name, ''), t.status, t.priority, count(*)
		FROM tickets t LEFT JOIN users u ON u.id = t.assignee_id
		WHERE `+scope+` AND t.status NOT IN ('resolved', 'cancelled')
		GROUP BY 1, 2, 3, 4
		ORDER BY 2`, args)
	if err != nil {
		return nil, err
	}
	idx := map[string]int{}
	for rows.Next() {
		var id, name, status, priority string
		var n int
		if err := rows.Scan(&id, &name, &status, &priority, &n); err != nil {
			rows.Close()
			return nil, err
		}
		e := &w.Unassigned
		if id != "" {
			i, ok := idx[id]
			if !ok {
				i = len(w.Rows)
				idx[id] = i
				w.Rows = append(w.Rows, WorkloadEntry{UserID: id, Name: name, ByStatus: map[string]int{}, ByPriority: map[string]int{}})
			}
			e = &w.Rows[i]
		}
		e.ByStatus[status] += n
		e.ByPriority[priority] += n
		e.Total += n
		w.Total += n
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	// Anggota tim aktif tanpa tiket (Super Admin saja), supaya yang masih longgar ikut terlihat.
	idle, err := s.DB.Query(ctx, `
		SELECT u.id::text, u.name FROM users u
		WHERE @all AND u.user_type = 'internal' AND u.status = 'active'
		ORDER BY u.name`, args)
	if err != nil {
		return nil, err
	}
	for idle.Next() {
		var id, name string
		if err := idle.Scan(&id, &name); err != nil {
			idle.Close()
			return nil, err
		}
		if _, ok := idx[id]; !ok {
			idx[id] = len(w.Rows)
			w.Rows = append(w.Rows, WorkloadEntry{UserID: id, Name: name, ByStatus: map[string]int{}, ByPriority: map[string]int{}})
		}
	}
	if err := idle.Err(); err != nil {
		return nil, err
	}
	// Terberat di atas.
	for i := 1; i < len(w.Rows); i++ {
		for j := i; j > 0 && w.Rows[j].Total > w.Rows[j-1].Total; j-- {
			w.Rows[j], w.Rows[j-1] = w.Rows[j-1], w.Rows[j]
		}
	}

	orgs, err := s.DB.Query(ctx, `
		SELECT DISTINCT o.id::text, o.code, o.name FROM client_products cp JOIN organizations o ON o.id = cp.organization_id
		WHERE cp.id IN (SELECT visible_client_products(@actor)) ORDER BY o.code`, args)
	if err != nil {
		return nil, err
	}
	if w.OrgOptions, err = pgx.CollectRows(orgs, pgx.RowToStructByPos[ProductOrgID]); err != nil {
		return nil, err
	}
	return w, nil
}

// ---------- handler ----------

func (h *Handler) mountBoard(app *fiber.App) {
	app.Get("/board", h.RequireSession, h.board)
}

func (h *Handler) board(c *fiber.Ctx) error {
	res, err := h.Ext.Board(c.UserContext(), h.actor(c), BoardFilter{OrgID: c.Query("org"), ProductID: c.Query("product"), Assignee: c.Query("assignee")})
	if err != nil {
		return h.fail(c, err)
	}
	return noStore(c).JSON(res)
}

func (h *Handler) workload(c *fiber.Ctx) error {
	res, err := h.Ext.Workload(c.UserContext(), h.actor(c), c.Query("org"))
	if err != nil {
		return h.fail(c, err)
	}
	return noStore(c).JSON(res)
}
