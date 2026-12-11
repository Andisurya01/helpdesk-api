package master

// Halaman Kontrak di portal (LAYAR-PORTAL 8): kontrak, kuota, dan target layanan per produk PT sendiri.
// Hanya Admin Klien; PT diambil dari sesi. Catatan kontrak bersifat internal, jadi tidak ikut dikirim.

import (
	"context"
	"errors"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/jackc/pgx/v5"
)

// PortalContract: kontrak seperti yang boleh dilihat klien (tanpa catatan dan jumlah tiket).
type PortalContract struct {
	ID            string      `json:"id"`
	Kind          string      `json:"kind"`
	StartsOn      string      `json:"startsOn"`
	EndsOn        string      `json:"endsOn"`
	State         string      `json:"state"`
	DaysLeft      *int        `json:"daysLeft"` // hanya kontrak aktif; 0 = berakhir hari ini
	RevisionMode  string      `json:"revisionMode"`
	QuotaUnit     *string     `json:"quotaUnit"`
	QuotaAmount   *float64    `json:"quotaAmount"`
	QuotaPeriod   *string     `json:"quotaPeriod"`
	QuotaUsed     *float64    `json:"quotaUsed"`
	RateAmount    *int64      `json:"rateAmount"`
	RateUnit      *string     `json:"rateUnit"`
	SLAPolicyName *string     `json:"slaPolicyName"`
	Targets       []SLATarget `json:"targets"` // kosong = tanpa SLA, atau kontrak sudah berakhir
}

type PortalContractProduct struct {
	ID        string           `json:"id"`
	Name      string           `json:"name"`
	Contracts []PortalContract `json:"contracts"` // terbaru dulu
}

type PortalWorkHours struct {
	Timezone string         `json:"timezone"`
	Hours    []BusinessHour `json:"hours"`
}

type OrgContractsView struct {
	Products  []PortalContractProduct `json:"products"`
	WorkHours *PortalWorkHours        `json:"workHours"` // null bila jam kerja belum diatur
}

func (s PgStore) OrgContracts(ctx context.Context, orgID string) (*OrgContractsView, error) {
	var todayStr string
	if err := s.DB.QueryRow(ctx, `SELECT to_char(app_today(), 'YYYY-MM-DD')`).Scan(&todayStr); err != nil {
		return nil, err
	}
	today, err := time.Parse(time.DateOnly, todayStr)
	if err != nil {
		return nil, err
	}
	byProduct, err := contractsByClientProduct(ctx, s.DB, orgID)
	if err != nil {
		return nil, err
	}
	targets, err := orgTargets(ctx, s.DB, orgID)
	if err != nil {
		return nil, err
	}

	rows, _ := s.DB.Query(ctx, `
		SELECT cp.id, p.name FROM client_products cp JOIN products p ON p.id = cp.product_id
		WHERE cp.organization_id = $1 AND cp.status = 'active' ORDER BY p.name`, orgID)
	v := OrgContractsView{}
	v.Products, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (PortalContractProduct, error) {
		p := PortalContractProduct{Contracts: []PortalContract{}}
		err := r.Scan(&p.ID, &p.Name)
		return p, err
	})
	if err != nil {
		return nil, err
	}
	for i := range v.Products {
		p := &v.Products[i]
		for _, c := range byProduct[p.ID] {
			pc := PortalContract{ID: c.ID, Kind: c.Kind, StartsOn: c.StartsOn, EndsOn: c.EndsOn, State: c.State,
				RevisionMode: c.RevisionMode, QuotaUnit: c.QuotaUnit, QuotaAmount: c.QuotaAmount, QuotaPeriod: c.QuotaPeriod,
				QuotaUsed: c.QuotaUsed, RateAmount: c.RateAmount, RateUnit: c.RateUnit, SLAPolicyName: c.SLAPolicyName,
				Targets: []SLATarget{}}
			if c.State == "active" {
				end, err := time.Parse(time.DateOnly, c.EndsOn)
				if err != nil {
					return nil, err
				}
				n := int(end.Sub(today).Hours() / 24)
				pc.DaysLeft = &n
			}
			if c.State != "ended" && c.SLAPolicyID != nil && targets[*c.SLAPolicyID] != nil {
				pc.Targets = targets[*c.SLAPolicyID]
			}
			p.Contracts = append(p.Contracts, pc)
		}
	}
	v.WorkHours, err = portalWorkHours(ctx, s.DB)
	return &v, err
}

// orgTargets: target SLA per paket yang dipakai kontrak PT ini, Darurat dulu.
func orgTargets(ctx context.Context, db DBTX, orgID string) (map[string][]SLATarget, error) {
	rows, _ := db.Query(ctx, `
		SELECT t.sla_policy_id, t.priority, t.first_response_minutes, t.resolution_minutes, t.around_the_clock
		FROM sla_targets t
		WHERE t.sla_policy_id IN (SELECT c.sla_policy_id FROM contracts c
			JOIN client_products cp ON cp.id = c.client_product_id WHERE cp.organization_id = $1)
		ORDER BY array_position(ARRAY['urgent', 'high', 'medium', 'low'], t.priority)`, orgID)
	out := map[string][]SLATarget{}
	var pid string
	var t SLATarget
	_, err := pgx.ForEachRow(rows, []any{&pid, &t.Priority, &t.FirstResponseMinutes, &t.ResolutionMinutes, &t.AroundTheClock}, func() error {
		out[pid] = append(out[pid], t)
		return nil
	})
	return out, err
}

// portalWorkHours membaca kalender utama tanpa membuatnya (halaman ini murni baca).
func portalWorkHours(ctx context.Context, db DBTX) (*PortalWorkHours, error) {
	var id string
	var w PortalWorkHours
	err := db.QueryRow(ctx, `SELECT id, timezone FROM business_calendars ORDER BY created_at, id LIMIT 1`).Scan(&id, &w.Timezone)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	rows, _ := db.Query(ctx, `
		SELECT weekday, to_char(opens_at, 'HH24:MI'), to_char(closes_at, 'HH24:MI')
		FROM business_hours WHERE calendar_id = $1 ORDER BY weekday, opens_at`, id)
	w.Hours, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (BusinessHour, error) {
		var h BusinessHour
		err := r.Scan(&h.Weekday, &h.OpensAt, &h.ClosesAt)
		return h, err
	})
	if err != nil || len(w.Hours) == 0 {
		return nil, err
	}
	return &w, nil
}

func (h *PortalHandler) contracts(c *fiber.Ctx) error {
	res, err := h.Store.OrgContracts(c.UserContext(), *h.Session(c).OrgID)
	if err != nil {
		return fail(c, err)
	}
	return noStore(c).JSON(res)
}
