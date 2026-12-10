package notify

// Notifikasi langsung ke penerima tertentu (Fase 2): pengingat kontrak, peringatan SLA, pengingat klien, kuota.
// Berbeda dengan Emit yang menghitung penerima dari kejadian tiket, di sini pemanggil yang menentukan penerimanya.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"

	"helpdesk-api/internal/jobs"
	"helpdesk-api/internal/mail"
)

const (
	ContractExpiring = "contract_expiring" // Super Admin: kontrak berakhir 30/7 hari lagi
	SLAWarning       = "sla_warning"       // assignee + Super Admin: 80% waktu SLA terpakai atau terlewati (Kind)
	Reminder         = "reminder"          // pelapor: tiket menunggu jawaban/cek
	QuotaLow         = "quota_low"         // Admin Klien + Super Admin: kuota revisi hampir/sudah habis
	AutoClosed       = "auto_closed"       // pelapor: tiket ditutup otomatis
	Announcement     = "announcement"      // semua user produk terkait: pengumuman baru (Kind: incident | maintenance | info)
	ReleaseDeployed  = "release_deployed"  // pelapor tiket di rilis + Admin Klien: rilis terpasang (Title: versi, Org: produk)
	WidgetReport     = "widget_report"     // Admin Klien: laporan widget tanpa akun portal (ActorName: nama/email pelapor)
)

// JobNotice: email satu notifikasi tanpa tiket (mis. kontrak berakhir).
const JobNotice = "email.notice"

// Direct menyimpan notifikasi untuk users. TicketID boleh kosong; bila ada, penerima yang tidak boleh
// melihat tiketnya dilewati dan emailnya ikut digabung dengan notifikasi tiket lain.
// typ menentukan preferensi; p.Kind boleh berisi jenis yang lebih rinci untuk teksnya.
func Direct(ctx context.Context, tx pgx.Tx, typ, ticketID string, users []string, p Payload) error {
	if len(users) == 0 {
		return nil
	}
	if ticketID != "" && p.TicketNo == "" {
		if err := tx.QueryRow(ctx, `SELECT ticket_no, title FROM tickets WHERE id = $1`, ticketID).Scan(&p.TicketNo, &p.Title); err != nil {
			return fmt.Errorf("notify: baca tiket: %w", err)
		}
	}
	payload, _ := json.Marshal(p)
	rows, err := tx.Query(ctx, `
		WITH r AS (
		    SELECT u.id AS user_id, u.organization_id,
		           COALESCE(pa.enabled, true) AS in_app, COALESCE(pe.enabled, true) AS email
		    FROM users u
		    LEFT JOIN notification_preferences pa ON pa.user_id = u.id AND pa.event_type = $2 AND pa.channel = 'in_app'
		    LEFT JOIN notification_preferences pe ON pe.user_id = u.id AND pe.event_type = $2 AND pe.channel = 'email'
		    WHERE u.id = ANY($1::uuid[]) AND u.status = 'active'
		      AND ($3::uuid IS NULL OR (SELECT client_product_id FROM tickets WHERE id = $3) IN (SELECT visible_client_products(u.id))))
		INSERT INTO notifications (user_id, organization_id, ticket_id, event_type, payload, in_app, email_pending)
		SELECT r.user_id, COALESCE((SELECT organization_id FROM tickets WHERE id = $3), r.organization_id), $3, $2, $4, r.in_app, r.email
		FROM r WHERE r.in_app OR r.email
		RETURNING id::text, user_id::text, email_pending`,
		dedupe(users), typ, nullUUID(ticketID), payload)
	if err != nil {
		return fmt.Errorf("notify: simpan: %w", err)
	}
	type inserted struct {
		ID, UserID string
		Email      bool
	}
	got, err := pgx.CollectRows(rows, pgx.RowToStructByPos[inserted])
	if err != nil {
		return err
	}
	minutes := settingInt(ctx, tx, "notify.email_batch_minutes", DefaultBatchMinutes)
	for _, r := range got {
		if !r.Email {
			continue
		}
		if ticketID != "" {
			key := "notify:" + r.UserID + ":" + ticketID
			if err := jobs.EnqueueOnce(ctx, tx, JobEmail, emailJob{UserID: r.UserID, TicketID: ticketID}, key, minutes*60); err != nil {
				return err
			}
			continue
		}
		if err := jobs.Enqueue(ctx, tx, JobNotice, noticeJob{NotificationID: r.ID}); err != nil {
			return err
		}
	}
	return nil
}

type noticeJob struct {
	NotificationID string `json:"notificationId"`
}

func dedupe(ids []string) []string {
	seen := map[string]bool{}
	out := ids[:0:0]
	for _, id := range ids {
		if id != "" && !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	return out
}

// SuperAdmins: id Super Admin aktif (penerima pengingat kontrak, peringatan SLA, kuota).
func SuperAdmins(ctx context.Context, tx pgx.Tx) ([]string, error) {
	rows, err := tx.Query(ctx, `SELECT id::text FROM users WHERE user_type = 'internal' AND internal_role = 'super_admin' AND status = 'active'`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}

// ClientAdmins: Admin Klien aktif di PT pemilik tiket.
func ClientAdmins(ctx context.Context, tx pgx.Tx, ticketID string) ([]string, error) {
	rows, err := tx.Query(ctx, `
		SELECT u.id::text FROM users u JOIN tickets t ON t.organization_id = u.organization_id
		WHERE t.id = $1 AND u.client_role = 'admin' AND u.status = 'active'`, ticketID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}

// NoticeJob mengirim email untuk satu notifikasi tanpa tiket (mis. kontrak berakhir).
func NoticeJob(db DB, m mail.Mailer, webOrigin string) jobs.Handler {
	return func(ctx context.Context, raw json.RawMessage) error {
		var j noticeJob
		if err := json.Unmarshal(raw, &j); err != nil {
			return err
		}
		return pgx.BeginFunc(ctx, db, func(tx pgx.Tx) error {
			var email, name, userType, status, lang, ev string
			var b []byte
			err := tx.QueryRow(ctx, `
				SELECT u.email::text, u.name, u.user_type, u.status, u.locale, n.event_type, n.payload
				FROM notifications n JOIN users u ON u.id = n.user_id
				WHERE n.id = $1 AND n.email_pending FOR UPDATE OF n`, j.NotificationID).
				Scan(&email, &name, &userType, &status, &lang, &ev, &b)
			if errors.Is(err, pgx.ErrNoRows) {
				return nil
			}
			if err != nil {
				return err
			}
			var p Payload
			_ = json.Unmarshal(b, &p)
			if status == "active" {
				line := Describe(lang, ev, p, userType == "internal", false)
				if err := m.Send(ctx, mail.Notice(lang, email, name, p.Title, line, webOrigin+p.Path(userType == "internal"))); err != nil {
					return err
				}
			}
			_, err = tx.Exec(ctx, `UPDATE notifications SET email_pending = false WHERE id = $1`, j.NotificationID)
			return err
		})
	}
}
