// Package notify membuat notifikasi dari kejadian tiket (PRD: bagian Notifikasi).
//
// Emit dipanggil di dalam transaksi perubahan tiket, jadi notifikasi hanya ada bila perubahannya tersimpan.
// Penerima selalu disaring dengan visible_client_products(penerima): user yang tidak boleh melihat tiket
// tidak pernah menerima notifikasinya (isolasi antar PT). Pelaku tidak menerima notifikasi atas aksinya sendiri,
// kecuali konfirmasi "laporan diterima" untuk klien yang melapor.
package notify

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"

	"helpdesk-api/internal/jobs"
)

// Jenis kejadian (kolom notifications.event_type dan notification_preferences.event_type).
const (
	TicketCreated = "ticket_created"
	Reply         = "reply"
	InternalNote  = "internal_note"
	StatusChanged = "status_changed"
	Assigned      = "assigned"
	Mention       = "mention"
	OrgActivity   = "org_activity" // Admin Klien: balasan di tiket PT-nya yang tidak ia ikuti (PRD: opsional)
)

// JobEmail: pengerja email notifikasi gabungan per user per tiket.
const JobEmail = "email.notify"

// DefaultBatchMinutes: kejadian dalam rentang ini untuk tiket yang sama digabung jadi satu email.
const DefaultBatchMinutes = 5

type Event struct {
	Type      string
	TicketID  string
	ActorID   string
	Excerpt   string // isi balasan/catatan (dipotong)
	OldStatus string
	NewStatus string
	// AssigneeID: penerima kejadian Assigned.
	AssigneeID string
	// Mentions: user yang di-mention di catatan internal (sudah divalidasi modul tiket).
	Mentions []string
}

// Payload disimpan di notifications.payload; teks untuk penerima dibuat saat dibaca (Describe).
type Payload struct {
	TicketNo      string `json:"ticketNo"`
	Title         string `json:"title"`
	ActorName     string `json:"actorName"`
	ActorInternal bool   `json:"actorInternal"`
	Excerpt       string `json:"excerpt,omitempty"`
	OldStatus     string `json:"oldStatus,omitempty"`
	Status        string `json:"status,omitempty"`
	// Isian notifikasi langsung (direct.go).
	Kind  string  `json:"kind,omitempty"`
	Org   string  `json:"org,omitempty"`
	Days  int     `json:"days,omitempty"`
	Date  string  `json:"date,omitempty"` // YYYY-MM-DD
	Used  float64 `json:"used,omitempty"`
	Total float64 `json:"total,omitempty"`
	Unit  string  `json:"unit,omitempty"` // ticket | hour
	Href  string  `json:"href,omitempty"` // tujuan bila bukan halaman tiket
	// TitleEN: judul versi Inggris untuk notifikasi yang isinya dua bahasa (pengumuman).
	TitleEN string `json:"titleEn,omitempty"`
}

// defaultOn: saluran yang aktif bila user belum mengatur preferensinya.
func defaultOn(eventType string) bool { return eventType != OrgActivity }

// Emit menghitung penerima kejadian lalu menyimpan notifikasinya dan menjadwalkan email gabungan.
func Emit(ctx context.Context, tx pgx.Tx, e Event) error {
	var p Payload
	var orgID, clientProductID string
	var reporterID, assigneeID *string
	var reporterLabel string
	err := tx.QueryRow(ctx, `
		SELECT t.ticket_no, t.title, t.organization_id, t.client_product_id, t.reporter_id, t.assignee_id,
		       COALESCE(a.name, ''), COALESCE(a.user_type = 'internal', false), COALESCE(t.reporter_label, '')
		FROM tickets t LEFT JOIN users a ON a.id = $2
		WHERE t.id = $1`, e.TicketID, nullUUID(e.ActorID)).Scan(&p.TicketNo, &p.Title, &orgID, &clientProductID,
		&reporterID, &assigneeID, &p.ActorName, &p.ActorInternal, &reporterLabel)
	if err != nil {
		return fmt.Errorf("notify: baca tiket: %w", err)
	}
	if e.Type == TicketCreated && p.ActorName == "" {
		p.ActorName = reporterLabel // laporan widget tanpa akun
	}
	p.Excerpt = excerpt(e.Excerpt)
	p.OldStatus, p.Status = e.OldStatus, e.NewStatus

	// Urutan penting: penerima pertama menentukan jenis kejadiannya (mis. pelapor yang juga Admin Klien
	// mendapat "Balasan baru", bukan "Aktivitas PT").
	var ids, types []string
	seen := map[string]bool{}
	add := func(id *string, typ string) {
		if id != nil && *id != "" && !seen[*id] {
			seen[*id] = true
			ids, types = append(ids, *id), append(types, typ)
		}
	}
	addQuery := func(typ, sql string, args ...any) error {
		rows, err := tx.Query(ctx, sql, args...)
		if err != nil {
			return err
		}
		list, err := pgx.CollectRows(rows, pgx.RowTo[string])
		if err != nil {
			return err
		}
		for i := range list {
			add(&list[i], typ)
		}
		return nil
	}
	watchers := `SELECT user_id::text FROM ticket_watchers WHERE ticket_id = $1 ORDER BY created_at`
	internalOnly, skipClients := false, false

	switch e.Type {
	case TicketCreated:
		add(reporterID, TicketCreated)
		// Tim internal yang bisa melihat produk tiket ini (Super Admin dan developer yang punya akses).
		if err := addQuery(TicketCreated, `
			SELECT u.id::text FROM users u
			WHERE u.user_type = 'internal' AND u.status = 'active' AND $1::uuid IN (SELECT visible_client_products(u.id))
			ORDER BY u.created_at`, clientProductID); err != nil {
			return err
		}
	case Reply:
		add(reporterID, Reply)
		if err := addQuery(Reply, watchers, e.TicketID); err != nil {
			return err
		}
		add(assigneeID, Reply)
		if err := addQuery(OrgActivity, `
			SELECT id::text FROM users WHERE organization_id = $1 AND client_role = 'admin' AND status = 'active'`, orgID); err != nil {
			return err
		}
	case InternalNote:
		internalOnly = true
		for i := range e.Mentions {
			add(&e.Mentions[i], Mention)
		}
		add(assigneeID, InternalNote)
		if err := addQuery(InternalNote, watchers, e.TicketID); err != nil {
			return err
		}
	case StatusChanged:
		// Klien hanya diberi tahu bila label yang mereka lihat berubah (mis. Baru → Ditinjau sama-sama "Diterima").
		skipClients = ClientStatusLabel(e.OldStatus) == ClientStatusLabel(e.NewStatus)
		add(reporterID, StatusChanged)
		if err := addQuery(StatusChanged, watchers, e.TicketID); err != nil {
			return err
		}
		add(assigneeID, StatusChanged)
		// Estimasi menunggu keputusan: hanya Admin Klien yang bisa menyetujui, jadi mereka ikut diberi tahu.
		if e.NewStatus == "awaiting_approval" {
			if err := addQuery(StatusChanged, `
				SELECT id::text FROM users WHERE organization_id = $1 AND client_role = 'admin' AND status = 'active'`, orgID); err != nil {
				return err
			}
		}
	case Assigned:
		internalOnly = true
		add(&e.AssigneeID, Assigned)
	default:
		return fmt.Errorf("notify: jenis kejadian tidak dikenal: %s", e.Type)
	}
	if len(ids) == 0 {
		return nil
	}

	payload, _ := json.Marshal(p)
	rows, err := tx.Query(ctx, `
		WITH c AS (SELECT * FROM unnest($1::uuid[], $2::text[]) AS c(user_id, event_type)),
		     r AS (
		         SELECT c.user_id, c.event_type,
		                COALESCE(pa.enabled, c.event_type <> 'org_activity') AS in_app,
		                COALESCE(pe.enabled, c.event_type <> 'org_activity') AS email
		         FROM c
		         JOIN users u ON u.id = c.user_id
		         JOIN tickets t ON t.id = $3
		         LEFT JOIN notification_preferences pa ON pa.user_id = c.user_id AND pa.event_type = c.event_type AND pa.channel = 'in_app'
		         LEFT JOIN notification_preferences pe ON pe.user_id = c.user_id AND pe.event_type = c.event_type AND pe.channel = 'email'
		         WHERE u.status = 'active'
		           AND (u.id IS DISTINCT FROM $4::uuid OR ($9 AND u.user_type = 'client'))
		           AND (NOT $6 OR u.user_type = 'internal')
		           AND NOT ($7 AND u.user_type = 'client')
		           AND t.client_product_id IN (SELECT visible_client_products(u.id)))
		INSERT INTO notifications (user_id, organization_id, ticket_id, event_type, payload, in_app, email_pending)
		SELECT r.user_id, $5, $3, r.event_type, $8, r.in_app, r.email
		FROM r WHERE r.in_app OR r.email
		RETURNING user_id::text, email_pending`,
		ids, types, e.TicketID, nullUUID(e.ActorID), orgID, internalOnly, skipClients, payload, e.Type == TicketCreated)
	if err != nil {
		return fmt.Errorf("notify: simpan: %w", err)
	}
	type inserted struct {
		UserID string
		Email  bool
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
		key := "notify:" + r.UserID + ":" + e.TicketID
		if err := jobs.EnqueueOnce(ctx, tx, JobEmail, emailJob{UserID: r.UserID, TicketID: e.TicketID}, key, minutes*60); err != nil {
			return err
		}
	}
	return nil
}

type emailJob struct {
	UserID   string `json:"userId"`
	TicketID string `json:"ticketId"`
}

func nullUUID(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

// excerpt: potongan pendek isi pesan, spasi dirapikan.
func excerpt(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	if utf8.RuneCountInString(s) <= 140 {
		return s
	}
	r := []rune(s)
	return strings.TrimSpace(string(r[:137])) + "…"
}

func settingInt(ctx context.Context, db interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}, key string, def int) int {
	var v int
	if err := db.QueryRow(ctx, `SELECT (value #>> '{}')::int FROM app_settings WHERE key = $1`, key).Scan(&v); err != nil || v < 0 {
		return def
	}
	return v
}
