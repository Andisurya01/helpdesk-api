package sweep

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"

	"helpdesk-api/internal/notify"
)

// SLAChecks mengirim peringatan 80% dan pelanggaran SLA ke assignee dan Super Admin (sekali per target).
// Tiket yang dijeda atau sudah ditutup dilewati; tenggatnya bergeser saat jam SLA lanjut.
func SLAChecks(ctx context.Context, tx pgx.Tx, now time.Time) error {
	rows, err := tx.Query(ctx, `
		SELECT s.ticket_id::text, t.assignee_id::text,
		       s.first_responded_at IS NULL AND NOT s.first_response_breached AND s.first_response_due_at <= $1,
		       s.first_responded_at IS NULL AND NOT s.first_response_warned AND s.first_response_warn_at <= $1,
		       NOT s.resolution_breached AND s.resolution_due_at <= $1,
		       NOT s.resolution_warned AND s.resolution_warn_at <= $1
		FROM ticket_sla s JOIN tickets t ON t.id = s.ticket_id
		WHERE s.paused_at IS NULL AND t.status NOT IN ('resolved', 'cancelled')
		  AND ((s.first_responded_at IS NULL AND ((NOT s.first_response_breached AND s.first_response_due_at <= $1)
		                                       OR (NOT s.first_response_warned AND s.first_response_warn_at <= $1)))
		       OR (NOT s.resolution_breached AND s.resolution_due_at <= $1)
		       OR (NOT s.resolution_warned AND s.resolution_warn_at <= $1))
		ORDER BY s.resolution_due_at
		LIMIT 200
		FOR UPDATE OF s SKIP LOCKED`, now)
	if err != nil {
		return err
	}
	type due struct {
		TicketID               string
		AssigneeID             *string
		FirstBreach, FirstWarn bool
		ResBreach, ResWarn     bool
	}
	list, err := pgx.CollectRows(rows, pgx.RowToStructByPos[due])
	if err != nil || len(list) == 0 {
		return err
	}
	admins, err := notify.SuperAdmins(ctx, tx)
	if err != nil {
		return err
	}
	for _, d := range list {
		// Pelanggaran menggantikan peringatan yang belum terkirim.
		var kinds []string
		switch {
		case d.FirstBreach:
			kinds = append(kinds, "first_response_breached")
		case d.FirstWarn:
			kinds = append(kinds, "first_response")
		}
		switch {
		case d.ResBreach:
			kinds = append(kinds, "resolution_breached")
		case d.ResWarn:
			kinds = append(kinds, "resolution")
		}
		_, err := tx.Exec(ctx, `
			UPDATE ticket_sla SET
				first_response_breached = first_response_breached OR $2,
				first_response_warned = first_response_warned OR $2 OR $3,
				resolution_breached = resolution_breached OR $4,
				resolution_warned = resolution_warned OR $4 OR $5
			WHERE ticket_id = $1`, d.TicketID, d.FirstBreach, d.FirstWarn, d.ResBreach, d.ResWarn)
		if err != nil {
			return err
		}
		users := append([]string{}, admins...)
		if d.AssigneeID != nil {
			users = append(users, *d.AssigneeID)
		}
		for _, k := range kinds {
			if err := notify.Direct(ctx, tx, notify.SLAWarning, d.TicketID, users, notify.Payload{Kind: k}); err != nil {
				return err
			}
		}
	}
	return nil
}
