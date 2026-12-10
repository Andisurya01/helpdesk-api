package sweep

import (
	"context"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"

	"helpdesk-api/internal/notify"
)

// ContractReminders memberi tahu Super Admin saat kontrak akan berakhir (bawaan 30 dan 7 hari sebelumnya).
// Dilewati bila sudah ada kontrak lanjutan yang mulai tepat sehari setelahnya. Kontrak yang dibuat saat
// sisa waktunya sudah pendek hanya mendapat satu pengingat (ambang terkecil yang berlaku).
func ContractReminders(ctx context.Context, tx pgx.Tx, _ time.Time) error {
	days := setting(ctx, tx, "contract.reminder_days", []int{30, 7})
	slices.Sort(days)
	if len(days) == 0 || days[0] < 0 {
		return nil
	}
	rows, err := tx.Query(ctx, `
		SELECT c.id::text, c.kind, to_char(c.ends_on, 'YYYY-MM-DD'), c.ends_on - app_today(), p.name, o.name, o.id::text,
		       COALESCE((SELECT array_agg(r.days_before) FROM contract_reminders r WHERE r.contract_id = c.id), '{}')
		FROM contracts c
		JOIN client_products cp ON cp.id = c.client_product_id
		JOIN products p ON p.id = cp.product_id
		JOIN organizations o ON o.id = cp.organization_id
		WHERE cp.status = 'active' AND c.ends_on - app_today() BETWEEN 0 AND $1
		  AND NOT EXISTS (SELECT 1 FROM contracts n WHERE n.client_product_id = c.client_product_id AND n.starts_on = c.ends_on + 1)`,
		days[len(days)-1])
	if err != nil {
		return err
	}
	type due struct {
		ID, Kind, EndsOn    string
		Left                int
		Product, Org, OrgID string
		Sent                []int32
	}
	list, err := pgx.CollectRows(rows, pgx.RowToStructByPos[due])
	if err != nil {
		return err
	}
	if len(list) == 0 {
		return nil
	}
	admins, err := notify.SuperAdmins(ctx, tx)
	if err != nil {
		return err
	}
	for _, c := range list {
		var applicable []int
		for _, d := range days {
			if c.Left <= d {
				applicable = append(applicable, d)
			}
		}
		if slices.Contains(c.Sent, int32(applicable[0])) {
			continue
		}
		for _, d := range applicable {
			if _, err := tx.Exec(ctx, `INSERT INTO contract_reminders (contract_id, days_before) VALUES ($1, $2) ON CONFLICT DO NOTHING`, c.ID, d); err != nil {
				return err
			}
		}
		err := notify.Direct(ctx, tx, notify.ContractExpiring, "", admins, notify.Payload{
			Title: c.Product, Org: c.Org, Kind: c.Kind, Days: c.Left, Date: c.EndsOn, Href: "/internal/klien/" + c.OrgID,
		})
		if err != nil {
			return err
		}
	}
	return nil
}
