package ticket

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"helpdesk-api/internal/notify"
	"helpdesk-api/internal/secretbox"
	"helpdesk-api/internal/sla"
	"helpdesk-api/internal/storage"
)

// Store adalah semua operasi tiket. Setiap metode menerima Actor dan menyaring data dengan
// visible_client_products(actor), jadi pemanggil tidak perlu (dan tidak bisa) memilih PT sendiri.
type Store interface {
	Products(ctx context.Context, a Actor) ([]ProductOption, error)
	List(ctx context.Context, a Actor, f Filter) (*ListResult, error)
	Counts(ctx context.Context, a Actor) (*Counts, error)
	Create(ctx context.Context, a Actor, in CreateInput, files ...NewFile) (string, error)
	Get(ctx context.Context, a Actor, ticketNo string) (*Detail, error)
	AddMessage(ctx context.Context, a Actor, ticketNo string, in MessageInput, files ...NewFile) error
	InternalDashboard(ctx context.Context, a Actor, f DashboardFilter) (*InternalDashboard, error)
	ClientHome(ctx context.Context, a Actor) (*ClientHome, error)
	Search(ctx context.Context, a Actor, q string) (*SearchResult, error)
	ChangeStatus(ctx context.Context, a Actor, ticketNo string, in StatusInput) error
	SetPriority(ctx context.Context, a Actor, ticketNo, priority string) error
	Assign(ctx context.Context, a Actor, ticketNo string, assigneeID *string) error
	Assignees(ctx context.Context, a Actor, ticketNo string) ([]Option, error)
	AttachmentFile(ctx context.Context, id string) (*StoredFile, error)
}

var (
	ErrForbidden  = errors.New("tidak diizinkan")
	ErrTransition = errors.New("perpindahan status tidak diizinkan")
)

type ProductOption struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	OrgCode string `json:"orgCode"`
	OrgName string `json:"orgName"`
	// Fields: field tambahan produk untuk form tiket.
	Fields []CustomField `json:"fields"`
}

type Option struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type Filter struct {
	View            string // open (bawaan) | waiting | closed | all
	Q               string
	ClientProductID string
	Priority        string
	Assigned        string // me | none | "" (khusus internal)
	LabelID         string // khusus internal
	Page            int
}

type ListResult struct {
	Items    []Summary `json:"items"`
	Total    int       `json:"total"`
	Page     int       `json:"page"`
	PageSize int       `json:"pageSize"`
}

type Counts struct {
	Open            int `json:"open"`
	WaitingOnClient int `json:"waitingOnClient"`
	InProgress      int `json:"inProgress"`
	ResolvedMonth   int `json:"resolvedThisMonth"`
	Unassigned      int `json:"unassigned"`
	Mine            int `json:"mine"`
	Urgent          int `json:"urgent"`
}

type StatusInput struct {
	Status       string `json:"status"`
	Note         string `json:"note"`
	CancelReason string `json:"cancelReason"`
}

const PageSize = 25

// DBTX dipenuhi *pgxpool.Pool maupun pgx.Tx (tes berjalan di dalam transaksi yang di-rollback).
type DBTX interface {
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
	Begin(ctx context.Context) (pgx.Tx, error)
}

type PgStore struct {
	DB DBTX
	// Files: tempat lampiran disimpan. Boleh nil bila tidak ada file yang dikirim (mis. di tes).
	Files storage.Storage
	// MaxFileBytes: ukuran maksimal per file; 0 = DefaultMaxFileBytes.
	MaxFileBytes int64
	// Secrets: enkripsi kolom rahasia; nil bila ENCRYPTION_KEY kosong.
	Secrets *secretbox.Box
}

const DefaultMaxFileBytes = 20 << 20

func (s PgStore) maxBytes() int64 {
	if s.MaxFileBytes > 0 {
		return s.MaxFileBytes
	}
	return DefaultMaxFileBytes
}

var uuidRe = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)

func isUUID(s string) bool { return uuidRe.MatchString(s) }

// visible adalah penyaring yang dipakai semua query: tiket hanya terlihat bila Produk Kliennya terlihat.
const visible = `t.client_product_id IN (SELECT visible_client_products(@actor))`

// ---------- produk untuk form ----------

func (s PgStore) Products(ctx context.Context, a Actor) ([]ProductOption, error) {
	rows, err := s.DB.Query(ctx, `
		SELECT cp.id, p.name, o.code, o.name
		FROM client_products cp
		JOIN products p ON p.id = cp.product_id
		JOIN organizations o ON o.id = cp.organization_id
		WHERE cp.id IN (SELECT visible_client_products($1))
		  AND cp.status = 'active' AND p.archived_at IS NULL
		ORDER BY o.code, p.name`, a.UserID)
	if err != nil {
		return nil, err
	}
	out, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (ProductOption, error) {
		var p ProductOption
		err := r.Scan(&p.ID, &p.Name, &p.OrgCode, &p.OrgName)
		return p, err
	})
	if err != nil || len(out) == 0 {
		return out, err
	}
	ids := make([]string, len(out))
	for i, p := range out {
		ids[i] = p.ID
	}
	fields, err := fieldsByClientProduct(ctx, s.DB, ids)
	if err != nil {
		return nil, err
	}
	for i := range out {
		out[i].Fields = fields[out[i].ID]
		if out[i].Fields == nil {
			out[i].Fields = []CustomField{}
		}
	}
	return out, nil
}

// ---------- daftar ----------

const summaryCols = `
	t.id, t.ticket_no, t.title, t.type, t.priority, t.status, p.name, o.code, o.name,
	t.reporter_id, ru.name, ru.user_type, t.reporter_label,
	t.assignee_id, au.name, t.affected_count, t.created_at, t.last_public_activity_at, t.contract_id IS NULL, t.source, ` + sla.Columns

const summaryFrom = `
	FROM tickets t
	JOIN client_products cp ON cp.id = t.client_product_id
	JOIN products p ON p.id = cp.product_id
	JOIN organizations o ON o.id = t.organization_id
	LEFT JOIN users ru ON ru.id = t.reporter_id
	LEFT JOIN users au ON au.id = t.assignee_id
	LEFT JOIN ticket_sla sla ON sla.ticket_id = t.id`

func scanSummary(a Actor, r pgx.Row, extra ...any) (string, Summary, error) {
	var (
		id                                string
		s                                 Summary
		reporterID, reporterName, rType   *string
		reporterLabel, assigneeID, asName *string
		outOfContract                     bool
		raw                               sla.Raw
	)
	dest := []any{&id, &s.TicketNo, &s.Title, &s.Type, &s.Priority, &s.Status, &s.ProductName, &s.OrgCode, &s.OrgName,
		&reporterID, &reporterName, &rType, &reporterLabel, &assigneeID, &asName, &s.AffectedCount, &s.CreatedAt, &s.LastActivityAt,
		&outOfContract, &s.Source}
	dest = append(dest, raw.Dest()...)
	if err := r.Scan(append(dest, extra...)...); err != nil {
		return "", s, err
	}
	if a.Internal {
		s.OutOfContract = outOfContract
		s.SLA = raw.Compute(s.Status, time.Now())
	}
	if p := person(a, reporterID, reporterName, rType, reporterLabel); p != nil {
		s.Reporter = *p
	}
	if a.Internal && assigneeID != nil {
		s.Assignee = &Person{ID: assigneeID, Name: deref(asName), Support: true}
	}
	return id, s, nil
}

// person menyamarkan semua orang internal menjadi "Tim Support" bila yang melihat adalah klien.
func person(viewer Actor, id, name, userType, label *string) *Person {
	if id == nil {
		if label != nil {
			return &Person{Name: *label}
		}
		return nil
	}
	internal := userType != nil && *userType == "internal"
	if internal && !viewer.Internal {
		return &Person{Name: "Tim Support", Support: true}
	}
	return &Person{ID: id, Name: deref(name), Support: internal}
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

func (s PgStore) List(ctx context.Context, a Actor, f Filter) (*ListResult, error) {
	where := []string{visible}
	args := pgx.NamedArgs{"actor": a.UserID}

	switch f.View {
	case "waiting":
		where = append(where, `t.status IN ('need_info', 'awaiting_approval', 'ready_for_uat')`)
	case "closed":
		where = append(where, `t.status IN ('resolved', 'cancelled')`)
	case "all":
	default:
		where = append(where, `t.status NOT IN ('resolved', 'cancelled')`)
	}
	if q := strings.TrimSpace(f.Q); q != "" {
		where = append(where, `(t.title ILIKE '%' || @q || '%' OR t.ticket_no ILIKE @q || '%')`)
		args["q"] = escapeLike(q)
	}
	if f.ClientProductID != "" {
		if !isUUID(f.ClientProductID) {
			return &ListResult{Items: []Summary{}, Page: 1, PageSize: PageSize}, nil
		}
		where = append(where, `t.client_product_id = @cp`)
		args["cp"] = f.ClientProductID
	}
	if f.Priority != "" {
		where = append(where, `t.priority = @priority`)
		args["priority"] = f.Priority
	}
	if a.Internal && isUUID(f.LabelID) {
		where = append(where, `EXISTS (SELECT 1 FROM ticket_labels tl WHERE tl.ticket_id = t.id AND tl.label_id = @label)`)
		args["label"] = f.LabelID
	}
	if a.Internal {
		switch f.Assigned {
		case "me":
			where = append(where, `t.assignee_id = @actor`)
		case "none":
			where = append(where, `t.assignee_id IS NULL`)
		}
	}
	page := max(f.Page, 1)
	args["limit"] = PageSize
	args["offset"] = (page - 1) * PageSize

	order := `t.last_public_activity_at DESC, t.id DESC`
	if a.Internal {
		// Tim internal: yang darurat dan paling lama menunggu di atas.
		order = `CASE t.priority WHEN 'urgent' THEN 0 WHEN 'high' THEN 1 WHEN 'medium' THEN 2 ELSE 3 END, t.created_at`
	}

	rows, err := s.DB.Query(ctx, `SELECT `+summaryCols+`, count(*) OVER () `+summaryFrom+`
		WHERE `+strings.Join(where, " AND ")+`
		ORDER BY `+order+`
		LIMIT @limit OFFSET @offset`, args)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	res := &ListResult{Items: []Summary{}, Page: page, PageSize: PageSize}
	for rows.Next() {
		_, item, err := scanSummary(a, rows, &res.Total)
		if err != nil {
			return nil, err
		}
		res.Items = append(res.Items, item)
	}
	return res, rows.Err()
}

func escapeLike(s string) string {
	return strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(s)
}

func (s PgStore) Counts(ctx context.Context, a Actor) (*Counts, error) {
	var c Counts
	err := s.DB.QueryRow(ctx, `
		SELECT
			count(*) FILTER (WHERE status NOT IN ('resolved', 'cancelled')),
			count(*) FILTER (WHERE status IN ('need_info', 'awaiting_approval', 'ready_for_uat')),
			count(*) FILTER (WHERE status IN ('in_progress', 'in_review')),
			count(*) FILTER (WHERE status = 'resolved' AND resolved_at >= date_trunc('month', now())),
			count(*) FILTER (WHERE status NOT IN ('resolved', 'cancelled') AND assignee_id IS NULL),
			count(*) FILTER (WHERE status NOT IN ('resolved', 'cancelled') AND assignee_id = @actor),
			count(*) FILTER (WHERE status NOT IN ('resolved', 'cancelled') AND priority = 'urgent')
		FROM tickets t
		WHERE `+visible, pgx.NamedArgs{"actor": a.UserID}).
		Scan(&c.Open, &c.WaitingOnClient, &c.InProgress, &c.ResolvedMonth, &c.Unassigned, &c.Mine, &c.Urgent)
	if err != nil {
		return nil, err
	}
	if !a.Internal {
		c.Unassigned, c.Mine = 0, 0
	}
	return &c, nil
}

// ---------- buat ----------

func (s PgStore) Create(ctx context.Context, a Actor, in CreateInput, files ...NewFile) (string, error) {
	if !a.CanWrite() {
		return "", ErrForbidden
	}
	in.Normalize()
	if err := in.Validate(); err != nil {
		return "", err
	}
	prepared, err := prepareFiles(files, s.maxBytes())
	if err != nil {
		return "", err
	}
	if !isUUID(in.ClientProductID) {
		return "", FieldErrors{"clientProductId": "Produk tidak tersedia untuk akun Anda"}
	}
	var clientInfo []byte
	if len(in.ClientInfo) > 0 {
		if b, err := json.Marshal(in.ClientInfo); err == nil && len(b) <= 4096 {
			clientInfo = b
		}
	}
	source := "portal"
	if a.Internal {
		source = "internal"
	}

	var ticketNo string
	cleanup := func() {}
	err = pgx.BeginFunc(ctx, s.DB, func(tx pgx.Tx) error {
		var orgID string
		err := tx.QueryRow(ctx, `
			SELECT cp.organization_id
			FROM client_products cp JOIN products p ON p.id = cp.product_id
			WHERE cp.id = $1 AND cp.status = 'active' AND p.archived_at IS NULL
			  AND cp.id IN (SELECT visible_client_products($2))`, in.ClientProductID, a.UserID).Scan(&orgID)
		if errors.Is(err, pgx.ErrNoRows) {
			return FieldErrors{"clientProductId": "Produk tidak tersedia untuk akun Anda"}
		}
		if err != nil {
			return err
		}

		custom, err := validateCustom(ctx, tx, in.ClientProductID, in.Type, in.CustomFields)
		if err != nil {
			return err
		}
		customJSON, _ := json.Marshal(custom)

		reporter := a.UserID
		var id string
		id, ticketNo, err = insertTicket(ctx, tx, newTicket{OrgID: orgID, In: in, Custom: customJSON, ClientInfo: clientInfo,
			Source: source, ReporterID: &reporter})
		if err != nil {
			return err
		}
		if in.FollowUpOf != "" {
			if err := linkFollowUp(ctx, tx, a, id, in.ClientProductID, in.FollowUpOf); err != nil {
				return err
			}
		}
		if cleanup, err = s.saveFiles(ctx, tx, prepared, id, nil, a.UserID, "public"); err != nil {
			return err
		}
		if err := addEvent(ctx, tx, id, a.UserID, "created", nil, map[string]any{"status": "new"}, true); err != nil {
			return err
		}
		outOfHours, err := sla.Start(ctx, tx, id, time.Now())
		if err != nil {
			return err
		}
		if outOfHours && !a.Internal {
			if err := outOfHoursReply(ctx, tx, id, a.UserID); err != nil {
				return err
			}
		}
		return notify.Emit(ctx, tx, notify.Event{Type: notify.TicketCreated, TicketID: id, ActorID: a.UserID})
	})
	if err != nil {
		cleanup()
	}
	return ticketNo, err
}

// newTicket: isi baris tiket baru, dipakai bersama oleh form (Create) dan widget (CreateFromWidget).
type newTicket struct {
	OrgID      string
	In         CreateInput // sudah dinormalisasi dan divalidasi
	Custom     []byte      // JSON field tambahan
	ClientInfo []byte
	Source     string
	// ReporterID nil = laporan widget tanpa akun; ReporterLabel lalu wajib diisi.
	ReporterID    *string
	ReporterLabel *string
}

// insertTicket memberi nomor urut per PT, menyimpan tiket, dan menjadikan pelapor (bila ada) pengikut.
func insertTicket(ctx context.Context, tx pgx.Tx, t newTicket) (id, ticketNo string, err error) {
	// Nomor urut per PT. Baris organisasi terkunci sampai transaksi selesai, jadi tidak ada nomor ganda.
	var code string
	var n int
	if err := tx.QueryRow(ctx, `UPDATE organizations SET ticket_seq = ticket_seq + 1 WHERE id = $1 RETURNING code, ticket_seq`, t.OrgID).Scan(&code, &n); err != nil {
		return "", "", err
	}
	ticketNo = fmt.Sprintf("%s-%04d", code, n)
	in := t.In
	if t.Custom == nil {
		t.Custom = []byte(`{}`)
	}
	err = tx.QueryRow(ctx, `
		INSERT INTO tickets (organization_id, client_product_id, number, ticket_no, type, priority, title, description,
		                     environment, page_url, steps, expected, actual, client_info, source, reporter_id, reporter_label,
		                     contract_id, custom_fields)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17, active_contract($2), $18)
		RETURNING id`,
		t.OrgID, in.ClientProductID, n, ticketNo, in.Type, in.Priority, in.Title, in.Description,
		nullable(in.Environment), nullable(in.PageURL), nullable(in.Steps), nullable(in.Expected), nullable(in.Actual),
		t.ClientInfo, t.Source, t.ReporterID, t.ReporterLabel, t.Custom).Scan(&id)
	if err != nil {
		return "", "", err
	}
	if t.ReporterID != nil {
		if _, err := tx.Exec(ctx, `INSERT INTO ticket_watchers (ticket_id, user_id) VALUES ($1, $2) ON CONFLICT DO NOTHING`, id, *t.ReporterID); err != nil {
			return "", "", err
		}
	}
	return id, ticketNo, nil
}

func nullable(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

func addEvent(ctx context.Context, tx pgx.Tx, ticketID, actorID, typ string, old, new map[string]any, visibleToClient bool) error {
	var oldJSON, newJSON []byte
	if old != nil {
		oldJSON, _ = json.Marshal(old)
	}
	if new != nil {
		newJSON, _ = json.Marshal(new)
	}
	_, err := tx.Exec(ctx, `
		INSERT INTO ticket_events (ticket_id, actor_id, event_type, old_value, new_value, visible_to_client)
		VALUES ($1, $2, $3, $4, $5, $6)`, ticketID, nullable(actorID), typ, oldJSON, newJSON, visibleToClient)
	return err
}

// ---------- detail ----------

func (s PgStore) Get(ctx context.Context, a Actor, ticketNo string) (*Detail, error) {
	var d Detail
	var closeReason *string
	row := s.DB.QueryRow(ctx, `SELECT `+summaryCols+`,
			t.client_product_id, t.description, t.environment, t.page_url, t.steps, t.expected, t.actual,
			t.client_info, t.close_reason, t.resolved_at, t.waiting_since, t.out_of_hours
		`+summaryFrom+`
		WHERE t.ticket_no = @no AND `+visible, pgx.NamedArgs{"no": ticketNo, "actor": a.UserID})
	id, sum, err := scanSummary(a, row, &d.ClientProductID, &d.Description, &d.Environment, &d.PageURL,
		&d.Steps, &d.Expected, &d.Actual, &d.ClientInfo, &closeReason, &d.ResolvedAt, &d.WaitingSince, &d.OutOfHours)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	d.ID, d.Summary, d.CloseReason = id, sum, closeReason
	d.Permissions = PermissionsFor(a, d.Status)

	rows, err := s.DB.Query(ctx, `
		SELECT m.id, m.kind, m.visibility, m.body, m.created_at, m.author_id, u.name, u.user_type
		FROM ticket_messages m LEFT JOIN users u ON u.id = m.author_id
		WHERE m.ticket_id = $1 AND m.deleted_at IS NULL AND ($2 OR (m.visibility = 'public' AND m.kind <> 'git'))
		ORDER BY m.created_at, m.id`, id, a.Internal)
	if err != nil {
		return nil, err
	}
	d.Messages, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (Message, error) {
		var m Message
		var authorID, name, userType *string
		err := r.Scan(&m.ID, &m.Kind, &m.Visibility, &m.Body, &m.CreatedAt, &authorID, &name, &userType)
		m.Author = person(a, authorID, name, userType, nil)
		if m.Kind == "git" {
			parseGitMessage(&m)
		}
		return m, err
	})
	if err != nil {
		return nil, err
	}

	atts, err := attachmentsFor(ctx, s.DB, id, a.Internal)
	if err != nil {
		return nil, err
	}
	byMsg := map[string]int{}
	for i := range d.Messages {
		d.Messages[i].Attachments = []Attachment{}
		byMsg[d.Messages[i].ID] = i
	}
	d.Attachments = []Attachment{}
	for _, at := range atts {
		if at.MessageID == nil {
			d.Attachments = append(d.Attachments, at)
		} else if i, ok := byMsg[*at.MessageID]; ok {
			d.Messages[i].Attachments = append(d.Messages[i].Attachments, at)
		}
	}

	if a.Internal {
		if err := loadMentions(ctx, s.DB, id, d.Messages); err != nil {
			return nil, err
		}
		if d.GitRefs, err = loadGitRefs(ctx, s.DB, id); err != nil {
			return nil, err
		}
	}
	rows, err = s.DB.Query(ctx, `
		SELECT e.event_type, e.old_value, e.new_value, e.created_at, e.actor_id, u.name, u.user_type
		FROM ticket_events e LEFT JOIN users u ON u.id = e.actor_id
		WHERE e.ticket_id = $1 AND ($2 OR e.visible_to_client)
		ORDER BY e.created_at, e.id`, id, a.Internal)
	if err != nil {
		return nil, err
	}
	d.Events, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (Event, error) {
		var e Event
		var actorID, name, userType *string
		err := r.Scan(&e.Type, &e.Old, &e.New, &e.CreatedAt, &actorID, &name, &userType)
		e.Actor = person(a, actorID, name, userType, nil)
		return e, err
	})
	if err != nil {
		return nil, err
	}
	if err := loadExtras(ctx, s.DB, a, &d); err != nil {
		return nil, err
	}
	return &d, nil
}

// ---------- perubahan ----------

type locked struct {
	ID, ClientProductID, Status, Priority string
	AssigneeID                            *string
}

// lockTicket mengunci baris tiket (FOR UPDATE) supaya dua perubahan bersamaan tidak saling menimpa.
func lockTicket(ctx context.Context, tx pgx.Tx, a Actor, ticketNo string) (locked, error) {
	var l locked
	err := tx.QueryRow(ctx, `
		SELECT t.id, t.client_product_id, t.status, t.priority, t.assignee_id FROM tickets t
		WHERE t.ticket_no = @no AND `+visible+` FOR UPDATE`,
		pgx.NamedArgs{"no": ticketNo, "actor": a.UserID}).Scan(&l.ID, &l.ClientProductID, &l.Status, &l.Priority, &l.AssigneeID)
	if errors.Is(err, pgx.ErrNoRows) {
		err = ErrNotFound
	}
	return l, err
}

func (s PgStore) AddMessage(ctx context.Context, a Actor, ticketNo string, in MessageInput, files ...NewFile) error {
	body, internal := in.Body, in.Internal
	prepared, err := prepareFiles(files, s.maxBytes())
	if err != nil {
		return err
	}
	// Balasan boleh hanya berisi lampiran (mis. screenshot), asal ada salah satunya.
	if len(prepared) == 0 || strings.TrimSpace(body) != "" {
		if body, err = ValidateBody(body); err != nil {
			return err
		}
	}
	if internal && !a.Internal {
		return ErrForbidden
	}
	cleanup := func() {}
	err = pgx.BeginFunc(ctx, s.DB, func(tx pgx.Tx) error {
		t, err := lockTicket(ctx, tx, a, ticketNo)
		if err != nil {
			return err
		}
		id, status := t.ID, t.Status
		if !internal && !PermissionsFor(a, status).Reply {
			return ErrForbidden
		}
		visibility := "public"
		if internal {
			visibility = "internal"
		}
		var msgID string
		if err := tx.QueryRow(ctx, `INSERT INTO ticket_messages (ticket_id, author_id, visibility, body) VALUES ($1, $2, $3, $4) RETURNING id`,
			id, a.UserID, visibility, body).Scan(&msgID); err != nil {
			return err
		}
		if cleanup, err = s.saveFiles(ctx, tx, prepared, id, &msgID, a.UserID, visibility); err != nil {
			return err
		}
		if internal {
			if _, err = tx.Exec(ctx, `UPDATE tickets SET updated_at = now() WHERE id = $1`, id); err != nil {
				return err
			}
			mentioned, err := saveMentions(ctx, tx, t.ClientProductID, msgID, a.UserID, body, in.Mentions)
			if err != nil {
				return err
			}
			return notify.Emit(ctx, tx, notify.Event{Type: notify.InternalNote, TicketID: id, ActorID: a.UserID, Excerpt: body, Mentions: mentioned})
		}
		if err := notify.Emit(ctx, tx, notify.Event{Type: notify.Reply, TicketID: id, ActorID: a.UserID, Excerpt: body}); err != nil {
			return err
		}
		if a.Internal {
			if err := sla.Responded(ctx, tx, id, time.Now()); err != nil {
				return err
			}
		}
		// Jawaban klien saat tim menunggu info mengembalikan giliran ke tim.
		next := status
		if !a.Internal {
			if s, ok := StatusAfterClientReply(status); ok {
				next = s
			}
		}
		if _, err := tx.Exec(ctx, `
			UPDATE tickets SET status = $2, updated_at = now(), last_public_activity_at = now(),
			       waiting_since = CASE WHEN $3 THEN waiting_since ELSE NULL END
			WHERE id = $1`, id, next, IsWaiting(next)); err != nil {
			return err
		}
		if next != status {
			if err := sla.Transition(ctx, tx, id, status, next, time.Now()); err != nil {
				return err
			}
			return addEvent(ctx, tx, id, a.UserID, "status_changed", map[string]any{"status": status}, map[string]any{"status": next}, true)
		}
		return nil
	})
	if err != nil {
		cleanup()
	}
	return err
}

func (s PgStore) ChangeStatus(ctx context.Context, a Actor, ticketNo string, in StatusInput) error {
	note := strings.TrimSpace(in.Note)
	return pgx.BeginFunc(ctx, s.DB, func(tx pgx.Tx) error {
		t, err := lockTicket(ctx, tx, a, ticketNo)
		if err != nil {
			return err
		}
		id, from := t.ID, t.Status
		rule := CheckTransition(a, from, in.Status, in.CancelReason)
		if !rule.Allowed {
			return ErrTransition
		}
		if rule.NoteRequired && note == "" {
			return FieldErrors{"note": "Tuliskan keterangannya"}
		}
		if note != "" {
			if note, err = ValidateBody(note); err != nil {
				return FieldErrors{"note": err.(FieldErrors)["body"]}
			}
		}
		if !a.Internal && from == "resolved" {
			ok, err := withinReopenWindow(ctx, tx, id)
			if err != nil {
				return err
			}
			if !ok {
				return FieldErrors{"note": "Batas buka ulang sudah lewat. Buat laporan lanjutan dari tiket ini."}
			}
		}
		if a.Internal && from == "estimating" && in.Status == "in_progress" {
			if err := checkSkipEstimate(ctx, tx, id, note); err != nil {
				return err
			}
		}
		return applyStatus(ctx, tx, a.UserID, id, from, in.Status, rule.CloseReason, note, a.Internal)
	})
}

// applyStatus menyimpan perpindahan status yang sudah diperiksa: kolom tiket, catatan publik, SLA,
// kejadian, dan notifikasi. Dipakai ChangeStatus, penyelesaian Issue Induk, dan gabung tiket.
func applyStatus(ctx context.Context, tx pgx.Tx, actorID, id, from, to, closeReason, note string, internal bool) error {
	closing := IsClosed(to)
	_, err := tx.Exec(ctx, `
			UPDATE tickets SET
				status = $2,
				updated_at = now(),
				last_public_activity_at = now(),
				waiting_since = CASE WHEN $3 THEN now() ELSE NULL END,
				resolved_at   = CASE WHEN $2 = 'resolved' THEN now() ELSE NULL END,
				closed_by     = CASE WHEN $4 THEN $5::uuid ELSE NULL END,
				close_reason  = $6,
				reopen_count  = reopen_count + CASE WHEN $7 THEN 1 ELSE 0 END
			WHERE id = $1`,
		id, to, IsWaiting(to), closing, actorID, nullable(closeReason), IsClosed(from))
	if err != nil {
		return err
	}
	if note != "" {
		if _, err := tx.Exec(ctx, `INSERT INTO ticket_messages (ticket_id, author_id, visibility, body) VALUES ($1, $2, 'public', $3)`,
			id, actorID, note); err != nil {
			return err
		}
		if internal {
			if err := sla.Responded(ctx, tx, id, time.Now()); err != nil {
				return err
			}
		}
	}
	if err := sla.Transition(ctx, tx, id, from, to, time.Now()); err != nil {
		return err
	}
	newVal := map[string]any{"status": to}
	if closeReason != "" {
		newVal["reason"] = closeReason
	}
	if err := addEvent(ctx, tx, id, actorID, "status_changed", map[string]any{"status": from}, newVal, true); err != nil {
		return err
	}
	return notify.Emit(ctx, tx, notify.Event{Type: notify.StatusChanged, TicketID: id, ActorID: actorID,
		OldStatus: from, NewStatus: to, Excerpt: note})
}

func (s PgStore) SetPriority(ctx context.Context, a Actor, ticketNo, priority string) error {
	if !a.Internal {
		return ErrForbidden
	}
	if !slices.Contains(Priorities, priority) {
		return FieldErrors{"priority": "Prioritas tidak dikenal"}
	}
	return pgx.BeginFunc(ctx, s.DB, func(tx pgx.Tx) error {
		t, err := lockTicket(ctx, tx, a, ticketNo)
		if err != nil || t.Priority == priority {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE tickets SET priority = $2, updated_at = now() WHERE id = $1`, t.ID, priority); err != nil {
			return err
		}
		if err := sla.Reprioritize(ctx, tx, t.ID, priority); err != nil {
			return err
		}
		return addEvent(ctx, tx, t.ID, a.UserID, "priority_changed", map[string]any{"priority": t.Priority}, map[string]any{"priority": priority}, true)
	})
}

// eligibleAssignee: user internal aktif yang boleh melihat Produk Klien tiket ini.
// cpParam adalah placeholder parameter Produk Klien, mis. "$2".
func eligibleAssignee(cpParam string) string {
	return `u.user_type = 'internal' AND u.status = 'active' AND ` + cpParam + `::uuid IN (SELECT visible_client_products(u.id))`
}

func (s PgStore) Assign(ctx context.Context, a Actor, ticketNo string, assigneeID *string) error {
	if !a.Internal {
		return ErrForbidden
	}
	if assigneeID != nil && !isUUID(*assigneeID) {
		return FieldErrors{"assigneeId": "Developer tidak dikenal"}
	}
	return pgx.BeginFunc(ctx, s.DB, func(tx pgx.Tx) error {
		t, err := lockTicket(ctx, tx, a, ticketNo)
		if err != nil || deref(t.AssigneeID) == deref(assigneeID) {
			return err
		}
		if assigneeID != nil {
			var ok bool
			if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM users u WHERE u.id = $1 AND `+eligibleAssignee("$2")+`)`,
				*assigneeID, t.ClientProductID).Scan(&ok); err != nil {
				return err
			}
			if !ok {
				return FieldErrors{"assigneeId": "Developer ini tidak punya akses ke produk tiket"}
			}
		}
		if _, err := tx.Exec(ctx, `UPDATE tickets SET assignee_id = $2, updated_at = now() WHERE id = $1`, t.ID, assigneeID); err != nil {
			return err
		}
		if err := addEvent(ctx, tx, t.ID, a.UserID, "assigned", map[string]any{"assigneeId": t.AssigneeID}, map[string]any{"assigneeId": assigneeID}, false); err != nil {
			return err
		}
		if assigneeID == nil {
			return nil
		}
		return notify.Emit(ctx, tx, notify.Event{Type: notify.Assigned, TicketID: t.ID, ActorID: a.UserID, AssigneeID: *assigneeID})
	})
}

func (s PgStore) Assignees(ctx context.Context, a Actor, ticketNo string) ([]Option, error) {
	if !a.Internal {
		return nil, ErrForbidden
	}
	var cpID string
	err := s.DB.QueryRow(ctx, `SELECT t.client_product_id FROM tickets t WHERE t.ticket_no = @no AND `+visible,
		pgx.NamedArgs{"no": ticketNo, "actor": a.UserID}).Scan(&cpID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	rows, err := s.DB.Query(ctx, `SELECT u.id, u.name FROM users u WHERE `+eligibleAssignee("$1")+` ORDER BY u.name`, cpID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (Option, error) {
		var o Option
		err := r.Scan(&o.ID, &o.Name)
		return o, err
	})
}
