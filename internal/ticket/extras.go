package ticket

// Data tambahan di detail tiket (Fase 2): kontrak, SLA, estimasi, rating, dan lain-lain.
// Dimuat terpisah dari Get supaya query utama tetap ringkas.

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
)

// TicketContract: kontrak yang berlaku saat tiket dibuat. Klien hanya melihatnya bila Admin Klien.
type TicketContract struct {
	Kind         string   `json:"kind"`
	EndsOn       string   `json:"endsOn"`
	RevisionMode string   `json:"revisionMode"`
	QuotaUnit    *string  `json:"quotaUnit"`
	QuotaAmount  *float64 `json:"quotaAmount"`
	QuotaPeriod  *string  `json:"quotaPeriod"`
	QuotaUsed    *float64 `json:"quotaUsed"`
	RateAmount   *int64   `json:"rateAmount,omitempty"`
	RateUnit     *string  `json:"rateUnit,omitempty"`
}

func (a Actor) IsClientAdmin() bool { return !a.Internal && a.ClientRole == "admin" }

// loadContract mengisi d.Contract (OutOfContract sudah terisi dari ringkasan untuk internal).
func loadContract(ctx context.Context, db DBTX, a Actor, d *Detail) error {
	var c TicketContract
	err := db.QueryRow(ctx, `
		SELECT c.kind, to_char(c.ends_on, 'YYYY-MM-DD'), c.revision_mode, c.quota_unit, c.quota_amount::float8, c.quota_period,
		       CASE WHEN c.revision_mode = 'quota' THEN contract_quota_used(c.id)::float8 END, c.rate_amount, c.rate_unit
		FROM tickets t JOIN contracts c ON c.id = t.contract_id
		WHERE t.id = $1`, d.ID).Scan(&c.Kind, &c.EndsOn, &c.RevisionMode, &c.QuotaUnit, &c.QuotaAmount, &c.QuotaPeriod,
		&c.QuotaUsed, &c.RateAmount, &c.RateUnit)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if a.Internal || a.IsClientAdmin() {
		d.Contract = &c
	}
	return nil
}

// outOfHoursReply: balasan otomatis untuk laporan klien di luar jam kerja (app_settings auto.out_of_hours_reply),
// dalam bahasa pelapor.
func outOfHoursReply(ctx context.Context, tx pgx.Tx, ticketID, reporterID string) error {
	var on bool
	if err := tx.QueryRow(ctx, `SELECT COALESCE((SELECT (value #>> '{}')::boolean FROM app_settings WHERE key = 'auto.out_of_hours_reply'), true)`).Scan(&on); err != nil || !on {
		return err
	}
	var locale string
	if err := tx.QueryRow(ctx, `SELECT locale FROM users WHERE id = $1`, reporterID).Scan(&locale); err != nil {
		return err
	}
	body := "Tiket diterima di luar jam kerja, akan diproses hari kerja berikutnya."
	if locale == "en" {
		body = "Your ticket was received outside working hours and will be handled on the next working day."
	}
	_, err := tx.Exec(ctx, `INSERT INTO ticket_messages (ticket_id, visibility, kind, body) VALUES ($1, 'public', 'auto_reply', $2)`, ticketID, body)
	return err
}

// loadExtras dipanggil Get setelah data utama terbaca.
func loadExtras(ctx context.Context, db DBTX, a Actor, d *Detail) error {
	for _, f := range []func(context.Context, DBTX, Actor, *Detail) error{loadContract, loadEstimate, loadFollowUp, loadAffected, loadWorkbench, loadCustomValues, loadRelations, loadRelease} {
		if err := f(ctx, db, a, d); err != nil {
			return err
		}
	}
	return nil
}
