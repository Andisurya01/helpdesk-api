package ticket

// Laporan bulanan per PT (PRD: Dashboard dan laporan → Laporan) + ekspor riwayat tiket ke CSV.
// PDF dibuat di web sebagai halaman siap cetak, jadi API cukup JSON + CSV.
//
// Akses: internal = PT/produk yang terlihat lewat visible_client_products (Super Admin semua);
// Admin Klien = PT-nya sendiri, tanpa data internal (nama developer, catat waktu).
// Anggota dan Pemantau klien tidak mendapat laporan.

import (
	"bytes"
	"context"
	"encoding/csv"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"time"
	_ "time/tzdata" // zona waktu laporan tidak tergantung OS server

	"github.com/gofiber/fiber/v2"
	"github.com/jackc/pgx/v5"

	"helpdesk-api/internal/i18n"
	"helpdesk-api/internal/notify"
)

var ErrReportOrgNotFound = errors.New("PT laporan tidak ditemukan")

var monthRe = regexp.MustCompile(`^\d{4}-(0[1-9]|1[0-2])$`)

// reportMaxTickets: batas baris riwayat tiket per laporan.
const reportMaxTickets = 2000

type ReportFilter struct {
	Month           string // YYYY-MM; kosong = bulan berjalan
	OrgID           string // diabaikan untuk klien
	ClientProductID string // opsional
}

type ReportOrg struct {
	ID   string `json:"id"`
	Code string `json:"code"`
	Name string `json:"name"`
}

type ReportProduct struct {
	ID      string  `json:"id"`
	Name    string  `json:"name"`
	Version *string `json:"version"`
}

type ReportSummary struct {
	Created             int      `json:"created"`
	Resolved            int      `json:"resolved"`
	OpenAtEnd           int      `json:"openAtEnd"`
	AvgFirstResponseMin *float64 `json:"avgFirstResponseMin"`
	AvgResolutionMin    *float64 `json:"avgResolutionMin"`
	SLAFirstResponsePct *float64 `json:"slaFirstResponsePct"`
	SLAResolutionPct    *float64 `json:"slaResolutionPct"`
	SLAMeasured         int      `json:"slaMeasured"`
	RatingUp            int      `json:"ratingUp"`
	RatingDown          int      `json:"ratingDown"`
}

// ReportContract: kontrak yang berlaku di bulan itu untuk satu produk, dengan pemakaian kuota.
type ReportContract struct {
	ClientProductID string   `json:"clientProductId"`
	ProductName     string   `json:"productName"`
	Kind            string   `json:"kind"`
	StartsOn        string   `json:"startsOn"`
	EndsOn          string   `json:"endsOn"`
	RevisionMode    string   `json:"revisionMode"`
	QuotaUnit       *string  `json:"quotaUnit"`
	QuotaAmount     *float64 `json:"quotaAmount"`
	QuotaPeriod     *string  `json:"quotaPeriod"`
	// QuotaUsed: bulanan = pemakaian bulan ini; per kontrak = sejak awal kontrak sampai akhir bulan ini.
	QuotaUsed *float64 `json:"quotaUsed"`
	// Estimasi yang disetujui di bulan ini (berbayar maupun kuota).
	ApprovedCount  int   `json:"approvedCount"`
	ApprovedAmount int64 `json:"approvedAmount"`
}

type ReportRelease struct {
	Version     string    `json:"version"`
	ProductName string    `json:"productName"`
	DeployedAt  time.Time `json:"deployedAt"`
}

type ReportTicket struct {
	TicketNo        string     `json:"ticketNo"`
	Title           string     `json:"title"`
	ProductName     string     `json:"productName"`
	Type            string     `json:"type"`
	Priority        string     `json:"priority"`
	Status          string     `json:"status"`
	CreatedAt       time.Time  `json:"createdAt"`
	FirstResponseAt *time.Time `json:"firstResponseAt"`
	ResolvedAt      *time.Time `json:"resolvedAt"`
	// SLA: met | breached | running (belum selesai dan belum lewat tenggat); nil = tanpa SLA atau dibatalkan.
	SLA     *string `json:"sla"`
	Rating  *string `json:"rating"`
	Version *string `json:"version"`
	// Hanya internal.
	Assignee    *string `json:"assignee,omitempty"`
	TimeMinutes *int    `json:"timeMinutes,omitempty"`
}

type MonthlyReport struct {
	Month       string     `json:"month"`
	From        time.Time  `json:"from"`
	To          time.Time  `json:"to"` // eksklusif
	GeneratedAt time.Time  `json:"generatedAt"`
	Internal    bool       `json:"internal"`
	Org         *ReportOrg `json:"org"`
	// OrgOptions: pilihan PT untuk internal (kosong untuk klien).
	OrgOptions      []ReportOrg      `json:"orgOptions"`
	Products        []ReportProduct  `json:"products"`
	ClientProductID string           `json:"clientProductId"`
	Summary         ReportSummary    `json:"summary"`
	ByType          map[string]int   `json:"byType"`
	ByPriority      map[string]int   `json:"byPriority"`
	ByStatus        map[string]int   `json:"byStatus"`
	Contracts       []ReportContract `json:"contracts"`
	Releases        []ReportRelease  `json:"releases"`
	// TimeMinutes: total catat waktu bulan ini (hanya internal).
	TimeMinutes *int           `json:"timeMinutes,omitempty"`
	Tickets     []ReportTicket `json:"tickets"`
	Truncated   bool           `json:"truncated"`
}

func (s PgStore) MonthlyReport(ctx context.Context, a Actor, f ReportFilter) (*MonthlyReport, error) {
	if !a.Internal && !a.IsClientAdmin() {
		return nil, ErrForbidden
	}
	if f.Month != "" && !monthRe.MatchString(f.Month) {
		return nil, FieldErrors{"month": "Bulan tidak valid"}
	}
	r := MonthlyReport{Internal: a.Internal, OrgOptions: []ReportOrg{}, Products: []ReportProduct{},
		ByType: map[string]int{}, ByPriority: map[string]int{}, ByStatus: map[string]int{},
		Contracts: []ReportContract{}, Releases: []ReportRelease{}, Tickets: []ReportTicket{}}

	// Batas bulan di zona waktu kantor.
	err := s.DB.QueryRow(ctx, `
		WITH m AS (SELECT CASE WHEN @month = '' THEN date_trunc('month', now() AT TIME ZONE @tz)::date
		                       ELSE (@month || '-01')::date END AS d)
		SELECT to_char(m.d, 'YYYY-MM'), m.d::timestamp AT TIME ZONE @tz, (m.d + interval '1 month') AT TIME ZONE @tz, now()
		FROM m`, pgx.NamedArgs{"month": f.Month, "tz": DashboardTZ}).Scan(&r.Month, &r.From, &r.To, &r.GeneratedAt)
	if err != nil {
		return nil, err
	}

	// Pilihan PT (internal) atau PT sendiri (klien).
	if a.Internal {
		rows, err := s.DB.Query(ctx, `
			SELECT DISTINCT o.id::text, o.code, o.name
			FROM organizations o JOIN client_products cp ON cp.organization_id = o.id
			WHERE cp.id IN (SELECT visible_client_products($1))
			ORDER BY o.code`, a.UserID)
		if err != nil {
			return nil, err
		}
		if r.OrgOptions, err = pgx.CollectRows(rows, pgx.RowToStructByPos[ReportOrg]); err != nil {
			return nil, err
		}
		if f.OrgID == "" {
			return &r, nil
		}
		for i := range r.OrgOptions {
			if r.OrgOptions[i].ID == f.OrgID {
				o := r.OrgOptions[i]
				r.Org = &o
			}
		}
	} else {
		var o ReportOrg
		err := s.DB.QueryRow(ctx, `SELECT o.id::text, o.code, o.name FROM users u JOIN organizations o ON o.id = u.organization_id WHERE u.id = $1`, a.UserID).
			Scan(&o.ID, &o.Code, &o.Name)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return nil, err
		}
		if err == nil {
			r.Org = &o
		}
	}
	if r.Org == nil {
		return nil, ErrReportOrgNotFound
	}

	rows, err := s.DB.Query(ctx, `
		SELECT cp.id::text, p.name, cp.installed_version
		FROM client_products cp JOIN products p ON p.id = cp.product_id
		WHERE cp.organization_id = $1 AND cp.id IN (SELECT visible_client_products($2))
		ORDER BY p.name`, r.Org.ID, a.UserID)
	if err != nil {
		return nil, err
	}
	if r.Products, err = pgx.CollectRows(rows, pgx.RowToStructByPos[ReportProduct]); err != nil {
		return nil, err
	}
	// Produk yang dilaporkan: satu yang dipilih (bila memang terlihat) atau semua produk PT yang terlihat.
	cps := []string{}
	for _, p := range r.Products {
		if p.ID == f.ClientProductID {
			cps, r.ClientProductID = []string{p.ID}, p.ID
		}
	}
	if r.ClientProductID == "" {
		for _, p := range r.Products {
			cps = append(cps, p.ID)
		}
	}

	args := pgx.NamedArgs{"cps": cps, "from": r.From, "to": r.To, "internal": a.Internal}
	const in = `t.client_product_id::text = ANY(@cps)`

	err = s.DB.QueryRow(ctx, `
		SELECT
			count(*) FILTER (WHERE t.created_at >= @from AND t.created_at < @to),
			count(*) FILTER (WHERE t.status = 'resolved' AND t.resolved_at >= @from AND t.resolved_at < @to),
			count(*) FILTER (WHERE t.created_at < @to AND t.status <> 'cancelled' AND (t.resolved_at IS NULL OR t.resolved_at >= @to)),
			avg(extract(epoch FROM t.resolved_at - t.created_at) / 60) FILTER (WHERE t.status = 'resolved' AND t.resolved_at >= @from AND t.resolved_at < @to)
		FROM tickets t WHERE `+in, args).
		Scan(&r.Summary.Created, &r.Summary.Resolved, &r.Summary.OpenAtEnd, &r.Summary.AvgResolutionMin)
	if err != nil {
		return nil, err
	}
	err = s.DB.QueryRow(ctx, `
		SELECT
			100.0 * count(*) FILTER (WHERE t.created_at >= @from AND t.created_at < @to AND sla.first_responded_at IS NOT NULL AND NOT sla.first_response_breached)
			      / NULLIF(count(*) FILTER (WHERE t.created_at >= @from AND t.created_at < @to AND (sla.first_responded_at IS NOT NULL OR sla.first_response_breached)), 0),
			100.0 * count(*) FILTER (WHERE t.status = 'resolved' AND t.resolved_at >= @from AND t.resolved_at < @to AND NOT sla.resolution_breached)
			      / NULLIF(count(*) FILTER (WHERE t.status = 'resolved' AND t.resolved_at >= @from AND t.resolved_at < @to), 0),
			count(*) FILTER (WHERE (t.created_at >= @from AND t.created_at < @to) OR (t.status = 'resolved' AND t.resolved_at >= @from AND t.resolved_at < @to))
		FROM tickets t JOIN ticket_sla sla ON sla.ticket_id = t.id WHERE `+in, args).
		Scan(&r.Summary.SLAFirstResponsePct, &r.Summary.SLAResolutionPct, &r.Summary.SLAMeasured)
	if err != nil {
		return nil, err
	}
	if err = s.DB.QueryRow(ctx, `
		SELECT count(*) FILTER (WHERE r.value = 'up'), count(*) FILTER (WHERE r.value = 'down')
		FROM ticket_ratings r JOIN tickets t ON t.id = r.ticket_id
		WHERE `+in+` AND r.created_at >= @from AND r.created_at < @to`, args).
		Scan(&r.Summary.RatingUp, &r.Summary.RatingDown); err != nil {
		return nil, err
	}
	// Respons pertama = balasan publik pertama tim internal, untuk tiket yang masuk bulan ini.
	if err = s.DB.QueryRow(ctx, `
		SELECT avg(extract(epoch FROM fr.first - t.created_at) / 60)
		FROM tickets t CROSS JOIN LATERAL (`+firstReplySQL+`) fr
		WHERE `+in+` AND t.created_at >= @from AND t.created_at < @to AND fr.first IS NOT NULL`, args).
		Scan(&r.Summary.AvgFirstResponseMin); err != nil {
		return nil, err
	}

	// Rincian tiket yang masuk bulan ini per jenis, prioritas, dan status saat ini.
	rows, err = s.DB.Query(ctx, `
		SELECT 'type', t.type, count(*) FROM tickets t WHERE `+in+` AND t.created_at >= @from AND t.created_at < @to GROUP BY t.type
		UNION ALL
		SELECT 'priority', t.priority, count(*) FROM tickets t WHERE `+in+` AND t.created_at >= @from AND t.created_at < @to GROUP BY t.priority
		UNION ALL
		SELECT 'status', t.status, count(*) FROM tickets t WHERE `+in+` AND t.created_at >= @from AND t.created_at < @to GROUP BY t.status`, args)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var kind, key string
		var n int
		if err := rows.Scan(&kind, &key, &n); err != nil {
			rows.Close()
			return nil, err
		}
		switch kind {
		case "type":
			r.ByType[key] = n
		case "priority":
			r.ByPriority[key] = n
		default:
			r.ByStatus[key] = n
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	// Kontrak yang berlaku di bulan ini (yang terakhir dimulai bila ada lebih dari satu).
	rows, err = s.DB.Query(ctx, `
		SELECT cp.id::text, p.name, c.kind, to_char(c.starts_on, 'YYYY-MM-DD'), to_char(c.ends_on, 'YYYY-MM-DD'),
			c.revision_mode, c.quota_unit, c.quota_amount::float8, c.quota_period,
			CASE WHEN c.revision_mode = 'quota' THEN (
				SELECT COALESCE(CASE c.quota_unit WHEN 'hour' THEN sum(q.estimate_hours) ELSE count(q.id) END, 0)::float8
				FROM tickets q
				WHERE q.contract_id = c.id AND q.counts_against_quota AND q.approval_decision = 'approved' AND q.approved_at < @to
				  AND q.approved_at >= CASE WHEN c.quota_period = 'monthly' THEN @from ELSE c.starts_on::timestamp AT TIME ZONE '`+DashboardTZ+`' END
			) END,
			(SELECT count(*) FROM tickets q WHERE q.contract_id = c.id AND q.approval_decision = 'approved' AND q.approved_at >= @from AND q.approved_at < @to),
			(SELECT COALESCE(sum(q.estimate_amount), 0)::bigint FROM tickets q WHERE q.contract_id = c.id AND q.approval_decision = 'approved' AND q.approved_at >= @from AND q.approved_at < @to)
		FROM client_products cp
		JOIN products p ON p.id = cp.product_id
		JOIN LATERAL (
			SELECT * FROM contracts c
			WHERE c.client_product_id = cp.id
			  AND c.starts_on < (@to::timestamptz AT TIME ZONE '`+DashboardTZ+`')::date AND c.ends_on >= (@from::timestamptz AT TIME ZONE '`+DashboardTZ+`')::date
			ORDER BY c.starts_on DESC LIMIT 1
		) c ON true
		WHERE cp.id::text = ANY(@cps)
		ORDER BY p.name`, args)
	if err != nil {
		return nil, err
	}
	if r.Contracts, err = pgx.CollectRows(rows, pgx.RowToStructByPos[ReportContract]); err != nil {
		return nil, err
	}

	rows, err = s.DB.Query(ctx, `
		SELECT rl.version, p.name, d.deployed_at
		FROM release_deployments d
		JOIN releases rl ON rl.id = d.release_id
		JOIN products p ON p.id = rl.product_id
		WHERE d.client_product_id::text = ANY(@cps) AND d.deployed_at >= @from AND d.deployed_at < @to
		ORDER BY d.deployed_at`, args)
	if err != nil {
		return nil, err
	}
	if r.Releases, err = pgx.CollectRows(rows, pgx.RowToStructByPos[ReportRelease]); err != nil {
		return nil, err
	}

	if a.Internal {
		var m int
		if err := s.DB.QueryRow(ctx, `
			SELECT COALESCE(sum(l.minutes), 0) FROM time_logs l JOIN tickets t ON t.id = l.ticket_id
			WHERE `+in+` AND l.work_date >= (@from::timestamptz AT TIME ZONE '`+DashboardTZ+`')::date AND l.work_date < (@to::timestamptz AT TIME ZONE '`+DashboardTZ+`')::date`, args).
			Scan(&m); err != nil {
			return nil, err
		}
		r.TimeMinutes = &m
	}

	// Riwayat tiket bulan ini: masuk atau selesai bulan ini, atau masih terbuka.
	rows, err = s.DB.Query(ctx, `
		SELECT t.ticket_no, t.title, p.name, t.type, t.priority, t.status, t.created_at, fr.first, t.resolved_at,
			CASE WHEN sla.ticket_id IS NULL THEN NULL
			     WHEN sla.first_response_breached OR sla.resolution_breached THEN 'breached'
			     WHEN t.status = 'resolved' THEN 'met'
			     WHEN t.status <> 'cancelled' THEN 'running' END,
			rt.value,
			CASE WHEN t.deployed_at IS NOT NULL THEN rl.version END,
			CASE WHEN @internal THEN u.name END,
			CASE WHEN @internal THEN (SELECT COALESCE(sum(l.minutes), 0)::int FROM time_logs l WHERE l.ticket_id = t.id) END
		FROM tickets t
		JOIN client_products cp ON cp.id = t.client_product_id
		JOIN products p ON p.id = cp.product_id
		LEFT JOIN ticket_sla sla ON sla.ticket_id = t.id
		LEFT JOIN ticket_ratings rt ON rt.ticket_id = t.id
		LEFT JOIN releases rl ON rl.id = t.release_id
		LEFT JOIN users u ON u.id = t.assignee_id
		CROSS JOIN LATERAL (`+firstReplySQL+`) fr
		WHERE `+in+` AND t.created_at < @to
		  AND (t.created_at >= @from OR (t.resolved_at >= @from AND t.resolved_at < @to)
		       OR (t.status NOT IN ('resolved', 'cancelled')) OR (t.resolved_at >= @to))
		ORDER BY t.created_at, t.ticket_no
		LIMIT `+strconv.Itoa(reportMaxTickets+1), args)
	if err != nil {
		return nil, err
	}
	if r.Tickets, err = pgx.CollectRows(rows, pgx.RowToStructByPos[ReportTicket]); err != nil {
		return nil, err
	}
	if len(r.Tickets) > reportMaxTickets {
		r.Tickets, r.Truncated = r.Tickets[:reportMaxTickets], true
	}
	return &r, nil
}

// firstReplySQL: waktu balasan publik pertama dari tim internal untuk tiket t.
const firstReplySQL = `
	SELECT min(m.created_at) AS first
	FROM ticket_messages m JOIN users u ON u.id = m.author_id
	WHERE m.ticket_id = t.id AND m.visibility = 'public' AND m.kind = 'message'
	  AND m.deleted_at IS NULL AND u.user_type = 'internal'`

// ---------- CSV ----------

var reportTypeLabel = map[string]map[string]string{
	i18n.ID: {"bug": "Bug", "revision": "Revisi", "feature": "Fitur baru", "question": "Pertanyaan"},
	i18n.EN: {"bug": "Bug", "revision": "Revision", "feature": "New feature", "question": "Question"},
}

var reportPriorityLabel = map[string]map[string]string{
	i18n.ID: {"low": "Rendah", "medium": "Sedang", "high": "Tinggi", "urgent": "Darurat"},
	i18n.EN: {"low": "Low", "medium": "Medium", "high": "High", "urgent": "Urgent"},
}

var reportCSVHeader = map[string][]string{
	i18n.ID: {"No. tiket", "Judul", "Produk", "Jenis", "Prioritas", "Status", "Dibuat", "Respons pertama", "Selesai", "SLA", "Rating", "Versi terpasang"},
	i18n.EN: {"Ticket no.", "Title", "Product", "Type", "Priority", "Status", "Created", "First response", "Resolved", "SLA", "Rating", "Deployed version"},
}

var reportCSVInternal = map[string][]string{
	i18n.ID: {"Developer", "Catat waktu (jam)"},
	i18n.EN: {"Developer", "Time logged (hours)"},
}

var reportWords = map[string]map[string]string{
	i18n.ID: {"met": "Terpenuhi", "breached": "Terlewat", "running": "Berjalan", "up": "Puas", "down": "Tidak puas"},
	i18n.EN: {"met": "Met", "breached": "Breached", "running": "In progress", "up": "Satisfied", "down": "Not satisfied"},
}

// ReportCSV menulis riwayat tiket laporan sebagai CSV UTF-8 dengan BOM (supaya Excel membaca huruf dengan benar).
func ReportCSV(r *MonthlyReport, lang string) ([]byte, error) {
	lang = i18n.Norm(lang)
	loc, err := time.LoadLocation(DashboardTZ)
	if err != nil {
		return nil, err
	}
	ts := func(t *time.Time) string {
		if t == nil {
			return ""
		}
		return t.In(loc).Format("2006-01-02 15:04")
	}
	str := func(s *string) string {
		if s == nil {
			return ""
		}
		return *s
	}
	var buf bytes.Buffer
	buf.WriteString("\xEF\xBB\xBF")
	w := csv.NewWriter(&buf)
	header := append([]string{}, reportCSVHeader[lang]...)
	if r.Internal {
		header = append(header, reportCSVInternal[lang]...)
	}
	if err := w.Write(header); err != nil {
		return nil, err
	}
	words := reportWords[lang]
	for _, t := range r.Tickets {
		sla := ""
		if t.SLA != nil {
			sla = words[*t.SLA]
		}
		rating := ""
		if t.Rating != nil {
			rating = words[*t.Rating]
		}
		created := t.CreatedAt
		row := []string{t.TicketNo, csvSafe(t.Title), t.ProductName, reportTypeLabel[lang][t.Type], reportPriorityLabel[lang][t.Priority],
			notify.StatusLabel(lang, t.Status, r.Internal), ts(&created), ts(t.FirstResponseAt), ts(t.ResolvedAt), sla, rating, str(t.Version)}
		if r.Internal {
			hours := ""
			if t.TimeMinutes != nil && *t.TimeMinutes > 0 {
				hours = strconv.FormatFloat(float64(*t.TimeMinutes)/60, 'f', 2, 64)
			}
			row = append(row, str(t.Assignee), hours)
		}
		if err := w.Write(row); err != nil {
			return nil, err
		}
	}
	w.Flush()
	return buf.Bytes(), w.Error()
}

// csvSafe mencegah teks dari klien dibaca Excel sebagai rumus (CSV injection).
func csvSafe(s string) string {
	if s != "" && (s[0] == '=' || s[0] == '+' || s[0] == '-' || s[0] == '@' || s[0] == '\t' || s[0] == '\r') {
		return "'" + s
	}
	return s
}

// ReportFileName: laporan-<KODE PT>-<YYYY-MM>.csv (report-... untuk bahasa Inggris).
func ReportFileName(r *MonthlyReport, lang string) string {
	prefix := "laporan"
	if i18n.Norm(lang) == i18n.EN {
		prefix = "report"
	}
	code := ""
	if r.Org != nil {
		code = r.Org.Code
	}
	return fmt.Sprintf("%s-%s-%s.csv", prefix, code, r.Month)
}

// ---------- handler ----------

func (h *Handler) mountReports(app *fiber.App) {
	g := app.Group("/reports", h.RequireSession)
	g.Get("/monthly", h.monthlyReport)
	g.Get("/monthly/csv", h.monthlyReportCSV)
}

func (h *Handler) loadReport(c *fiber.Ctx) (*MonthlyReport, error) {
	return h.Ext.MonthlyReport(c.UserContext(), h.actor(c), ReportFilter{
		Month: c.Query("month"), OrgID: c.Query("org"), ClientProductID: c.Query("product")})
}

func (h *Handler) failReport(c *fiber.Ctx, err error) error {
	if errors.Is(err, ErrReportOrgNotFound) {
		return fiber.NewError(fiber.StatusNotFound, "PT tidak ditemukan")
	}
	return h.fail(c, err)
}

func (h *Handler) monthlyReport(c *fiber.Ctx) error {
	r, err := h.loadReport(c)
	if err != nil {
		return h.failReport(c, err)
	}
	return noStore(c).JSON(r)
}

func (h *Handler) monthlyReportCSV(c *fiber.Ctx) error {
	r, err := h.loadReport(c)
	if err != nil {
		return h.failReport(c, err)
	}
	if r.Org == nil {
		return h.failReport(c, ErrReportOrgNotFound)
	}
	lang := i18n.FromCtx(c)
	b, err := ReportCSV(r, lang)
	if err != nil {
		return err
	}
	noStore(c).Set(fiber.HeaderContentType, "text/csv; charset=utf-8")
	c.Set(fiber.HeaderContentDisposition, `attachment; filename="`+ReportFileName(r, lang)+`"`)
	return c.Send(b)
}
