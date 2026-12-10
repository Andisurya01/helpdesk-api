package master

// Kontrak per Produk Klien (PRD: Kontrak): garansi/maintenance berurutan, paket SLA, mode revisi, kuota, tarif.

import (
	"context"
	"errors"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/gofiber/fiber/v2"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

type Contract struct {
	ID            string   `json:"id"`
	Kind          string   `json:"kind"` // warranty | maintenance
	StartsOn      string   `json:"startsOn"`
	EndsOn        string   `json:"endsOn"`
	SLAPolicyID   *string  `json:"slaPolicyId"`
	SLAPolicyName *string  `json:"slaPolicyName"`
	RevisionMode  string   `json:"revisionMode"` // free | quota | paid
	QuotaUnit     *string  `json:"quotaUnit"`    // ticket | hour
	QuotaAmount   *float64 `json:"quotaAmount"`
	QuotaPeriod   *string  `json:"quotaPeriod"` // monthly | contract
	QuotaUsed     *float64 `json:"quotaUsed"`   // hanya kontrak aktif dengan mode kuota
	RateAmount    *int64   `json:"rateAmount"`
	RateUnit      *string  `json:"rateUnit"` // hour | ticket
	Notes         *string  `json:"notes"`
	State         string   `json:"state"` // active | upcoming | ended
	TicketCount   int      `json:"ticketCount"`
}

type ContractInput struct {
	Kind         string   `json:"kind"`
	StartsOn     string   `json:"startsOn"`
	EndsOn       string   `json:"endsOn"`
	SLAPolicyID  string   `json:"slaPolicyId"`
	RevisionMode string   `json:"revisionMode"`
	QuotaUnit    string   `json:"quotaUnit"`
	QuotaAmount  *float64 `json:"quotaAmount"`
	QuotaPeriod  string   `json:"quotaPeriod"`
	RateAmount   *int64   `json:"rateAmount"`
	RateUnit     string   `json:"rateUnit"`
	Notes        string   `json:"notes"`
}

func oneOf(v string, opts ...string) bool {
	for _, o := range opts {
		if v == o {
			return true
		}
	}
	return false
}

// Normalize mengosongkan isian yang tidak dipakai mode revisinya.
func (in *ContractInput) Normalize() {
	in.Notes = strings.TrimSpace(in.Notes)
	in.SLAPolicyID = strings.TrimSpace(in.SLAPolicyID)
	if in.RevisionMode == "" {
		in.RevisionMode = "free"
	}
	if in.RevisionMode != "quota" {
		in.QuotaUnit, in.QuotaAmount, in.QuotaPeriod = "", nil, ""
	}
	if in.RevisionMode != "paid" {
		in.RateAmount, in.RateUnit = nil, ""
	}
}

func (in ContractInput) Validate() error {
	e := FieldErrors{}
	if !oneOf(in.Kind, "warranty", "maintenance") {
		e["kind"] = "Pilih jenis kontrak"
	}
	start, err1 := time.Parse(time.DateOnly, in.StartsOn)
	end, err2 := time.Parse(time.DateOnly, in.EndsOn)
	if err1 != nil {
		e["startsOn"] = "Tanggal tidak valid"
	}
	if err2 != nil {
		e["endsOn"] = "Tanggal tidak valid"
	}
	if err1 == nil && err2 == nil && end.Before(start) {
		e["endsOn"] = "Tanggal selesai harus setelah tanggal mulai"
	}
	if in.SLAPolicyID != "" && !isUUID(in.SLAPolicyID) {
		e["slaPolicyId"] = "Paket SLA tidak dikenal"
	}
	switch in.RevisionMode {
	case "free":
	case "quota":
		if !oneOf(in.QuotaUnit, "ticket", "hour") {
			e["quotaUnit"] = "Pilih satuan kuota"
		}
		if in.QuotaAmount == nil || *in.QuotaAmount <= 0 || *in.QuotaAmount > 100000 {
			e["quotaAmount"] = "Isi jumlah kuota lebih dari 0"
		}
		if !oneOf(in.QuotaPeriod, "monthly", "contract") {
			e["quotaPeriod"] = "Pilih periode kuota"
		}
	case "paid":
		if in.RateAmount == nil || *in.RateAmount < 0 {
			e["rateAmount"] = "Isi tarif"
		}
		if !oneOf(in.RateUnit, "hour", "ticket") {
			e["rateUnit"] = "Pilih satuan tarif"
		}
	default:
		e["revisionMode"] = "Pilih mode revisi"
	}
	if utf8.RuneCountInString(in.Notes) > 2000 {
		e["notes"] = "Catatan terlalu panjang"
	}
	return e.orNil()
}

const contractCols = `
	c.id, c.kind, to_char(c.starts_on, 'YYYY-MM-DD'), to_char(c.ends_on, 'YYYY-MM-DD'), c.sla_policy_id, sp.name,
	c.revision_mode, c.quota_unit, c.quota_amount::float8, c.quota_period,
	CASE WHEN c.revision_mode = 'quota' AND app_today() BETWEEN c.starts_on AND c.ends_on THEN contract_quota_used(c.id)::float8 END,
	c.rate_amount, c.rate_unit, c.notes,
	CASE WHEN app_today() < c.starts_on THEN 'upcoming' WHEN app_today() > c.ends_on THEN 'ended' ELSE 'active' END,
	(SELECT count(*) FROM tickets t WHERE t.contract_id = c.id)`

// contractsByClientProduct: semua kontrak Produk Klien milik satu PT, terbaru dulu.
func contractsByClientProduct(ctx context.Context, db DBTX, orgID string) (map[string][]Contract, error) {
	rows, _ := db.Query(ctx, `
		SELECT c.client_product_id, `+contractCols+`
		FROM contracts c
		JOIN client_products cp ON cp.id = c.client_product_id
		LEFT JOIN sla_policies sp ON sp.id = c.sla_policy_id
		WHERE cp.organization_id = $1
		ORDER BY c.starts_on DESC`, orgID)
	out := map[string][]Contract{}
	var cpID string
	_, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (struct{}, error) {
		var c Contract
		err := r.Scan(append([]any{&cpID}, &c.ID, &c.Kind, &c.StartsOn, &c.EndsOn, &c.SLAPolicyID, &c.SLAPolicyName, &c.RevisionMode,
			&c.QuotaUnit, &c.QuotaAmount, &c.QuotaPeriod, &c.QuotaUsed, &c.RateAmount, &c.RateUnit, &c.Notes, &c.State, &c.TicketCount)...)
		if err == nil {
			out[cpID] = append(out[cpID], c)
		}
		return struct{}{}, err
	})
	return out, err
}

// contractDBError menerjemahkan pelanggaran constraint kontrak menjadi pesan per kolom.
func contractDBError(err error) error {
	var pe *pgconn.PgError
	if errors.As(err, &pe) {
		switch {
		case pe.Code == "23P01": // exclusion: periode tumpang tindih
			return FieldErrors{"startsOn": "Periode ini bertabrakan dengan kontrak lain untuk produk yang sama"}
		case pe.Code == "23503" && strings.Contains(pe.ConstraintName, "sla_policy"):
			return FieldErrors{"slaPolicyId": "Paket SLA tidak dikenal"}
		}
	}
	return err
}

func (s PgStore) contractOrg(ctx context.Context, tx pgx.Tx, cpID string) (string, error) {
	var orgID string
	err := tx.QueryRow(ctx, `SELECT organization_id FROM client_products WHERE id = $1`, cpID).Scan(&orgID)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", ErrNotFound
	}
	return orgID, err
}

func contractArgs(in ContractInput) []any {
	return []any{in.Kind, in.StartsOn, in.EndsOn, nullable(in.SLAPolicyID), in.RevisionMode,
		nullable(in.QuotaUnit), in.QuotaAmount, nullable(in.QuotaPeriod), in.RateAmount, nullable(in.RateUnit), nullable(in.Notes)}
}

func contractAudit(in ContractInput) map[string]any {
	return map[string]any{"kind": in.Kind, "startsOn": in.StartsOn, "endsOn": in.EndsOn, "slaPolicyId": in.SLAPolicyID,
		"revisionMode": in.RevisionMode, "quotaUnit": in.QuotaUnit, "quotaAmount": in.QuotaAmount, "quotaPeriod": in.QuotaPeriod,
		"rateAmount": in.RateAmount, "rateUnit": in.RateUnit}
}

func (s PgStore) CreateContract(ctx context.Context, actorID, cpID string, in ContractInput) (string, error) {
	if !isUUID(cpID) {
		return "", ErrNotFound
	}
	in.Normalize()
	if err := in.Validate(); err != nil {
		return "", err
	}
	var id string
	err := pgx.BeginFunc(ctx, s.DB, func(tx pgx.Tx) error {
		orgID, err := s.contractOrg(ctx, tx, cpID)
		if err != nil {
			return err
		}
		err = tx.QueryRow(ctx, `
			INSERT INTO contracts (client_product_id, kind, starts_on, ends_on, sla_policy_id, revision_mode,
			                       quota_unit, quota_amount, quota_period, rate_amount, rate_unit, notes)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12) RETURNING id`,
			append([]any{cpID}, contractArgs(in)...)...).Scan(&id)
		if err != nil {
			return contractDBError(err)
		}
		return audit(ctx, tx, actorID, &orgID, "contract.create", "contract", id, contractAudit(in))
	})
	return id, err
}

func (s PgStore) UpdateContract(ctx context.Context, actorID, id string, in ContractInput) error {
	if !isUUID(id) {
		return ErrNotFound
	}
	in.Normalize()
	if err := in.Validate(); err != nil {
		return err
	}
	return pgx.BeginFunc(ctx, s.DB, func(tx pgx.Tx) error {
		var orgID string
		err := tx.QueryRow(ctx, `
			UPDATE contracts c SET kind = $2, starts_on = $3, ends_on = $4, sla_policy_id = $5, revision_mode = $6,
			       quota_unit = $7, quota_amount = $8, quota_period = $9, rate_amount = $10, rate_unit = $11, notes = $12,
			       updated_at = now()
			FROM client_products cp WHERE c.id = $1 AND cp.id = c.client_product_id
			RETURNING cp.organization_id`, append([]any{id}, contractArgs(in)...)...).Scan(&orgID)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return contractDBError(err)
		}
		// Tanggal berubah: pengingat berakhir dihitung ulang.
		if _, err := tx.Exec(ctx, `DELETE FROM contract_reminders WHERE contract_id = $1`, id); err != nil {
			return err
		}
		return audit(ctx, tx, actorID, &orgID, "contract.update", "contract", id, contractAudit(in))
	})
}

func (s PgStore) DeleteContract(ctx context.Context, actorID, id string) error {
	if !isUUID(id) {
		return ErrNotFound
	}
	return pgx.BeginFunc(ctx, s.DB, func(tx pgx.Tx) error {
		var used bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM tickets WHERE contract_id = $1)`, id).Scan(&used); err != nil {
			return err
		}
		if used {
			return FieldErrors{"contract": "Kontrak ini sudah dipakai tiket, jadi tidak bisa dihapus. Ubah tanggal selesainya bila kontrak berhenti lebih awal."}
		}
		var orgID string
		err := tx.QueryRow(ctx, `
			DELETE FROM contracts c USING client_products cp WHERE c.id = $1 AND cp.id = c.client_product_id
			RETURNING cp.organization_id`, id).Scan(&orgID)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		return audit(ctx, tx, actorID, &orgID, "contract.delete", "contract", id, nil)
	})
}

// ---------- handler ----------

func (h *Handler) createContract(c *fiber.Ctx) error {
	in, err := body[ContractInput](c)
	if err != nil {
		return err
	}
	id, err := h.Contracts.CreateContract(c.UserContext(), h.actorID(c), c.Params("id"), in)
	if err != nil {
		return fail(c, err)
	}
	return c.Status(fiber.StatusCreated).JSON(fiber.Map{"id": id})
}

func (h *Handler) updateContract(c *fiber.Ctx) error {
	in, err := body[ContractInput](c)
	if err != nil {
		return err
	}
	return done(c, h.Contracts.UpdateContract(c.UserContext(), h.actorID(c), c.Params("id"), in))
}

func (h *Handler) deleteContract(c *fiber.Ctx) error {
	return done(c, h.Contracts.DeleteContract(c.UserContext(), h.actorID(c), c.Params("id")))
}

type ContractStore interface {
	CreateContract(ctx context.Context, actorID, cpID string, in ContractInput) (string, error)
	UpdateContract(ctx context.Context, actorID, id string, in ContractInput) error
	DeleteContract(ctx context.Context, actorID, id string) error
}
