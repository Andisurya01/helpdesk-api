package ticket

// Dashboard dasar (PRD: Dashboard dan laporan; LAYAR-INTERNAL §3, LAYAR-PORTAL §2).
// Semua angka memakai filter isolasi yang sama dengan daftar tiket (visible_client_products),
// jadi developer hanya melihat PT/produk yang ditugaskan dan klien hanya PT-nya sendiri.
// Fase 2: kepatuhan SLA, tiket di luar kontrak, dan rating.

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
)

// DashboardTZ: zona waktu untuk batas minggu dan "bulan ini". Zona per user menyusul di tahap dua bahasa.
const DashboardTZ = "Asia/Jakarta"

type DashboardFilter struct {
	Period string // 7d | 30d (bawaan) | month
	OrgID  string
}

type InternalDashboard struct {
	Period string    `json:"period"`
	From   time.Time `json:"from"`
	// Dalam periode.
	Created             int      `json:"created"`
	Resolved            int      `json:"resolved"`
	AvgFirstResponseMin *float64 `json:"avgFirstResponseMin"`
	AvgResolutionMin    *float64 `json:"avgResolutionMin"`
	// Saat ini.
	Open            int `json:"open"`
	Unassigned      int `json:"unassigned"`
	Urgent          int `json:"urgent"`
	WaitingOnClient int `json:"waitingOnClient"`
	// SLA: persentase target terpenuhi dalam periode (nil = belum ada tiket ber-SLA), dan tiket terbuka yang melewati target.
	SLAFirstResponsePct *float64 `json:"slaFirstResponsePct"`
	SLAResolutionPct    *float64 `json:"slaResolutionPct"`
	SLAMeasured         int      `json:"slaMeasured"`
	SLABreachedOpen     int      `json:"slaBreachedOpen"`
	OutOfContractOpen   int      `json:"outOfContractOpen"`
	RatingUp            int      `json:"ratingUp"`
	RatingDown          int      `json:"ratingDown"`

	Weeks       []WeekPoint    `json:"weeks"`
	Orgs        []OrgRow       `json:"orgs"`
	Workload    []WorkloadRow  `json:"workload"`
	TopProducts []TopProduct   `json:"topProducts"`
	OrgOptions  []ProductOrgID `json:"orgOptions"`
}

type WeekPoint struct {
	Start    string `json:"start"` // YYYY-MM-DD, Senin
	Created  int    `json:"created"`
	Resolved int    `json:"resolved"`
}

type OrgRow struct {
	ID              string `json:"id"`
	Code            string `json:"code"`
	Name            string `json:"name"`
	Active          int    `json:"active"`
	WaitingOnClient int    `json:"waitingOnClient"`
	Urgent          int    `json:"urgent"`
	Unassigned      int    `json:"unassigned"`
}

type WorkloadRow struct {
	UserID   string         `json:"userId"`
	Name     string         `json:"name"`
	Total    int            `json:"total"`
	ByStatus map[string]int `json:"byStatus"`
}

type TopProduct struct {
	ClientProductID string `json:"clientProductId"`
	Name            string `json:"name"`
	OrgCode         string `json:"orgCode"`
	Count           int    `json:"count"`
}

type ProductOrgID struct {
	ID   string `json:"id"`
	Code string `json:"code"`
	Name string `json:"name"`
}

// Untuk Beranda klien.
type ClientHome struct {
	Actions  []ActionItem  `json:"actions"`
	Products []ProductCard `json:"products"`
}

type ActionItem struct {
	TicketNo string    `json:"ticketNo"`
	Title    string    `json:"title"`
	Status   string    `json:"status"`
	Since    time.Time `json:"since"`
}

type ProductCard struct {
	ID      string  `json:"id"`
	Name    string  `json:"name"`
	Version *string `json:"version"`
	Active  int     `json:"active"`
	Waiting int     `json:"waiting"`
	// Outage: ada pengumuman gangguan (incident) aktif untuk produk ini.
	Outage bool `json:"outage"`
	// Contract: kontrak aktif dan sisa kuota, hanya untuk Admin Klien.
	Contract *TicketContract `json:"contract,omitempty"`
}

func periodStart(ctx context.Context, db DBTX, period string) (string, time.Time, error) {
	expr := `now() - interval '30 days'`
	switch period {
	case "7d":
		expr = `now() - interval '7 days'`
	case "month":
		expr = `date_trunc('month', now() AT TIME ZONE '` + DashboardTZ + `') AT TIME ZONE '` + DashboardTZ + `'`
	default:
		period = "30d"
	}
	var from time.Time
	err := db.QueryRow(ctx, `SELECT `+expr).Scan(&from)
	return period, from, err
}

// scope: isolasi + filter PT opsional.
const scope = visible + ` AND (@org = '' OR t.organization_id::text = @org)`

func (s PgStore) InternalDashboard(ctx context.Context, a Actor, f DashboardFilter) (*InternalDashboard, error) {
	if !a.Internal {
		return nil, ErrForbidden
	}
	if !isUUID(f.OrgID) {
		f.OrgID = ""
	}
	d := InternalDashboard{Weeks: []WeekPoint{}, Orgs: []OrgRow{}, Workload: []WorkloadRow{}, TopProducts: []TopProduct{}, OrgOptions: []ProductOrgID{}}
	var err error
	if d.Period, d.From, err = periodStart(ctx, s.DB, f.Period); err != nil {
		return nil, err
	}
	args := pgx.NamedArgs{"actor": a.UserID, "org": f.OrgID, "from": d.From, "tz": DashboardTZ,
		"all": a.InternalRole == "super_admin"}

	err = s.DB.QueryRow(ctx, `
		SELECT
			count(*) FILTER (WHERE t.created_at >= @from),
			count(*) FILTER (WHERE t.status = 'resolved' AND t.resolved_at >= @from),
			avg(extract(epoch FROM t.resolved_at - t.created_at) / 60) FILTER (WHERE t.status = 'resolved' AND t.resolved_at >= @from),
			count(*) FILTER (WHERE t.status NOT IN ('resolved', 'cancelled')),
			count(*) FILTER (WHERE t.status NOT IN ('resolved', 'cancelled') AND t.assignee_id IS NULL),
			count(*) FILTER (WHERE t.status NOT IN ('resolved', 'cancelled') AND t.priority = 'urgent'),
			count(*) FILTER (WHERE t.status IN ('need_info', 'awaiting_approval', 'ready_for_uat'))
		FROM tickets t WHERE `+scope, args).
		Scan(&d.Created, &d.Resolved, &d.AvgResolutionMin, &d.Open, &d.Unassigned, &d.Urgent, &d.WaitingOnClient)
	if err != nil {
		return nil, err
	}

	err = s.DB.QueryRow(ctx, `
		SELECT
			100.0 * count(*) FILTER (WHERE t.created_at >= @from AND sla.first_responded_at IS NOT NULL AND NOT sla.first_response_breached)
			      / NULLIF(count(*) FILTER (WHERE t.created_at >= @from AND (sla.first_responded_at IS NOT NULL OR sla.first_response_breached)), 0),
			100.0 * count(*) FILTER (WHERE t.status = 'resolved' AND t.resolved_at >= @from AND NOT sla.resolution_breached)
			      / NULLIF(count(*) FILTER (WHERE t.status = 'resolved' AND t.resolved_at >= @from), 0),
			count(*) FILTER (WHERE t.created_at >= @from OR (t.status = 'resolved' AND t.resolved_at >= @from)),
			count(*) FILTER (WHERE t.status NOT IN ('resolved', 'cancelled') AND (sla.first_response_breached OR sla.resolution_breached
			      OR (sla.paused_at IS NULL AND (now() >= sla.resolution_due_at OR (sla.first_responded_at IS NULL AND now() >= sla.first_response_due_at)))))
		FROM tickets t JOIN ticket_sla sla ON sla.ticket_id = t.id WHERE `+scope, args).
		Scan(&d.SLAFirstResponsePct, &d.SLAResolutionPct, &d.SLAMeasured, &d.SLABreachedOpen)
	if err != nil {
		return nil, err
	}
	if err = s.DB.QueryRow(ctx, `
		SELECT count(*) FILTER (WHERE r.value = 'up'), count(*) FILTER (WHERE r.value = 'down')
		FROM ticket_ratings r JOIN tickets t ON t.id = r.ticket_id WHERE `+scope+` AND r.created_at >= @from`, args).
		Scan(&d.RatingUp, &d.RatingDown); err != nil {
		return nil, err
	}
	if err = s.DB.QueryRow(ctx, `SELECT count(*) FROM tickets t WHERE `+scope+` AND t.contract_id IS NULL AND t.status NOT IN ('resolved', 'cancelled')`, args).
		Scan(&d.OutOfContractOpen); err != nil {
		return nil, err
	}

	// Respons pertama = balasan publik pertama dari tim internal, untuk tiket yang masuk dalam periode.
	err = s.DB.QueryRow(ctx, `
		SELECT avg(extract(epoch FROM fr.first - t.created_at) / 60)
		FROM tickets t
		CROSS JOIN LATERAL (
			SELECT min(m.created_at) AS first
			FROM ticket_messages m JOIN users u ON u.id = m.author_id
			WHERE m.ticket_id = t.id AND m.visibility = 'public' AND m.kind = 'message'
			  AND m.deleted_at IS NULL AND u.user_type = 'internal'
		) fr
		WHERE `+scope+` AND t.created_at >= @from AND fr.first IS NOT NULL`, args).Scan(&d.AvgFirstResponseMin)
	if err != nil {
		return nil, err
	}

	// Delapan minggu terakhir (Senin–Minggu, zona waktu kantor), tidak tergantung pilihan periode.
	rows, err := s.DB.Query(ctx, `
		WITH w AS (
			SELECT generate_series(
				date_trunc('week', now() AT TIME ZONE @tz) - interval '7 weeks',
				date_trunc('week', now() AT TIME ZONE @tz), interval '1 week') AS start
		), t AS (
			SELECT t.created_at AT TIME ZONE @tz AS created, t.resolved_at AT TIME ZONE @tz AS resolved, t.status
			FROM tickets t WHERE `+scope+`
		)
		SELECT to_char(w.start, 'YYYY-MM-DD'),
			(SELECT count(*) FROM t WHERE t.created >= w.start AND t.created < w.start + interval '1 week'),
			(SELECT count(*) FROM t WHERE t.status = 'resolved' AND t.resolved >= w.start AND t.resolved < w.start + interval '1 week')
		FROM w ORDER BY w.start`, args)
	if err != nil {
		return nil, err
	}
	if d.Weeks, err = pgx.CollectRows(rows, pgx.RowToStructByPos[WeekPoint]); err != nil {
		return nil, err
	}

	rows, err = s.DB.Query(ctx, `
		SELECT o.id::text, o.code, o.name,
			count(t.id) FILTER (WHERE t.status NOT IN ('resolved', 'cancelled')),
			count(t.id) FILTER (WHERE t.status IN ('need_info', 'awaiting_approval', 'ready_for_uat')),
			count(t.id) FILTER (WHERE t.status NOT IN ('resolved', 'cancelled') AND t.priority = 'urgent'),
			count(t.id) FILTER (WHERE t.status NOT IN ('resolved', 'cancelled') AND t.assignee_id IS NULL)
		FROM organizations o
		JOIN client_products cp ON cp.organization_id = o.id AND cp.id IN (SELECT visible_client_products(@actor))
		LEFT JOIN tickets t ON t.client_product_id = cp.id
		GROUP BY o.id
		ORDER BY 4 DESC, o.code`, args)
	if err != nil {
		return nil, err
	}
	all, err := pgx.CollectRows(rows, pgx.RowToStructByPos[OrgRow])
	if err != nil {
		return nil, err
	}
	for _, o := range all {
		d.OrgOptions = append(d.OrgOptions, ProductOrgID{ID: o.ID, Code: o.Code, Name: o.Name})
		if f.OrgID == "" || o.ID == f.OrgID {
			d.Orgs = append(d.Orgs, o)
		}
	}

	// Beban kerja: Super Admin melihat semua developer, developer hanya angkanya sendiri.
	rows, err = s.DB.Query(ctx, `
		SELECT u.id::text, u.name, t.status, count(*)
		FROM tickets t JOIN users u ON u.id = t.assignee_id
		WHERE `+scope+` AND t.status NOT IN ('resolved', 'cancelled') AND (@all OR u.id = @actor)
		GROUP BY u.id, u.name, t.status
		ORDER BY u.name`, args)
	if err != nil {
		return nil, err
	}
	idx := map[string]int{}
	for rows.Next() {
		var id, name, status string
		var n int
		if err := rows.Scan(&id, &name, &status, &n); err != nil {
			rows.Close()
			return nil, err
		}
		i, ok := idx[id]
		if !ok {
			i = len(d.Workload)
			idx[id] = i
			d.Workload = append(d.Workload, WorkloadRow{UserID: id, Name: name, ByStatus: map[string]int{}})
		}
		d.Workload[i].ByStatus[status] = n
		d.Workload[i].Total += n
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	rows, err = s.DB.Query(ctx, `
		SELECT cp.id::text, p.name, o.code, count(*)
		FROM tickets t
		JOIN client_products cp ON cp.id = t.client_product_id
		JOIN products p ON p.id = cp.product_id
		JOIN organizations o ON o.id = cp.organization_id
		WHERE `+scope+` AND t.created_at >= @from
		GROUP BY cp.id, p.name, o.code
		ORDER BY 4 DESC, o.code, p.name
		LIMIT 5`, args)
	if err != nil {
		return nil, err
	}
	if d.TopProducts, err = pgx.CollectRows(rows, pgx.RowToStructByPos[TopProduct]); err != nil {
		return nil, err
	}
	return &d, nil
}

// ClientHome: kotak "Perlu tindakan Anda" dan kartu produk untuk Beranda klien.
// Tindakan: menunggu jawaban / silakan dicek untuk tiket yang dilaporkan user ini,
// dan menunggu persetujuan untuk Admin Klien. Pemantau tidak punya tindakan.
func (s PgStore) ClientHome(ctx context.Context, a Actor) (*ClientHome, error) {
	if a.Internal {
		return nil, ErrForbidden
	}
	h := ClientHome{Actions: []ActionItem{}, Products: []ProductCard{}}
	args := pgx.NamedArgs{"actor": a.UserID, "admin": a.ClientRole == "admin", "viewer": a.ClientRole == "viewer"}
	rows, err := s.DB.Query(ctx, `
		SELECT t.ticket_no, t.title, t.status, coalesce(t.waiting_since, t.updated_at)
		FROM tickets t
		WHERE `+visible+` AND NOT @viewer AND (
			(t.status IN ('need_info', 'ready_for_uat') AND t.reporter_id = @actor)
			OR (t.status = 'awaiting_approval' AND @admin))
		ORDER BY 4, t.ticket_no
		LIMIT 10`, args)
	if err != nil {
		return nil, err
	}
	if h.Actions, err = pgx.CollectRows(rows, pgx.RowToStructByPos[ActionItem]); err != nil {
		return nil, err
	}

	rows, err = s.DB.Query(ctx, `
		SELECT cp.id::text, p.name, cp.installed_version,
			count(t.id) FILTER (WHERE t.status NOT IN ('resolved', 'cancelled')),
			count(t.id) FILTER (WHERE t.status IN ('need_info', 'awaiting_approval', 'ready_for_uat')),
			EXISTS (SELECT 1 FROM announcements a
			        WHERE a.kind = 'incident' AND a.closed_at IS NULL AND a.starts_at <= now() AND (a.ends_at IS NULL OR a.ends_at > now())
			          AND (a.client_product_id = cp.id OR a.product_id = cp.product_id))
		FROM client_products cp
		JOIN products p ON p.id = cp.product_id
		LEFT JOIN tickets t ON t.client_product_id = cp.id
		WHERE cp.id IN (SELECT visible_client_products(@actor)) AND cp.status = 'active' AND p.archived_at IS NULL
		GROUP BY cp.id, p.name
		ORDER BY p.name`, args)
	if err != nil {
		return nil, err
	}
	if h.Products, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (ProductCard, error) {
		var p ProductCard
		return p, r.Scan(&p.ID, &p.Name, &p.Version, &p.Active, &p.Waiting, &p.Outage)
	}); err != nil {
		return nil, err
	}
	if a.IsClientAdmin() {
		for i := range h.Products {
			var c TicketContract
			err := s.DB.QueryRow(ctx, `
				SELECT c.kind, to_char(c.ends_on, 'YYYY-MM-DD'), c.revision_mode, c.quota_unit, c.quota_amount::float8, c.quota_period,
				       CASE WHEN c.revision_mode = 'quota' THEN contract_quota_used(c.id)::float8 END
				FROM contracts c WHERE c.id = active_contract($1)`, h.Products[i].ID).
				Scan(&c.Kind, &c.EndsOn, &c.RevisionMode, &c.QuotaUnit, &c.QuotaAmount, &c.QuotaPeriod, &c.QuotaUsed)
			if err == nil {
				h.Products[i].Contract = &c
			} else if !errors.Is(err, pgx.ErrNoRows) {
				return nil, err
			}
		}
	}
	return &h, nil
}
