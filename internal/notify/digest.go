package notify

// Ringkasan email (Fase 3 Tahap 3): harian untuk tim internal (developer + Super Admin), mingguan untuk
// Admin Klien. Isinya disusun oleh sweep (BuildDigest) lalu dikirim lewat job email.digest dalam bahasa
// penerima. Semua tiket dibatasi visible_client_products(user), sama seperti daftar tiket di aplikasi.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"helpdesk-api/internal/i18n"
	"helpdesk-api/internal/jobs"
	"helpdesk-api/internal/mail"
)

const (
	DigestDaily  = "daily"
	DigestWeekly = "weekly"
	// JobDigest: kirim satu ringkasan yang sudah disusun.
	JobDigest = "email.digest"
	// DigestDefaultHour: jam kirim bawaan (zona waktu user).
	DigestDefaultHour = 8
	digestItemLimit   = 10
)

// Kunci bagian ringkasan.
const (
	SecNew      = "new"      // internal: tiket baru 24 jam terakhir
	SecWaiting  = "waiting"  // internal: menunggu developer (belum di-assign)
	SecSLA      = "sla"      // internal: SLA hampir habis / terlewati
	SecAssigned = "assigned" // internal: tiket terbuka yang di-assign ke saya
	SecAction   = "action"   // klien: menunggu tindakan klien
	SecResolved = "resolved" // klien: selesai minggu ini
	SecReleases = "releases" // klien: rilis terpasang minggu ini
)

type DigestItem struct {
	No     string `json:"no"`
	Title  string `json:"title"`
	Status string `json:"status,omitempty"`
	Org    string `json:"org,omitempty"`
	Flag   string `json:"flag,omitempty"` // SLA: breached | warning
	Href   string `json:"href"`
}

type DigestSection struct {
	Key   string       `json:"key"`
	Total int          `json:"total"`
	Items []DigestItem `json:"items"`
}

type Digest struct {
	Kind     string          `json:"kind"`
	Sections []DigestSection `json:"sections"`
}

// Empty: tidak ada isi sama sekali (email tidak dikirim).
func (d Digest) Empty() bool {
	for _, s := range d.Sections {
		if s.Total > 0 {
			return false
		}
	}
	return true
}

// DigestKind: jenis ringkasan yang berlaku untuk user ("" = tidak ada; anggota/pemantau klien tidak menerima).
func DigestKind(internal, clientAdmin bool) string {
	switch {
	case internal:
		return DigestDaily
	case clientAdmin:
		return DigestWeekly
	}
	return ""
}

type digestQuery struct {
	key, sql string
}

// Kolom tiap kueri: no, title, status, org, flag, href, total. $1 = user, $2 = now, $3 = awal periode.
const digestOpen = `t.client_product_id IN (SELECT visible_client_products($1)) AND t.status NOT IN ('resolved', 'cancelled')`

var internalQueries = []digestQuery{
	{SecNew, `SELECT t.ticket_no, t.title, t.status, o.name, '', '/internal/tiket/' || t.ticket_no, count(*) OVER ()
		FROM tickets t JOIN organizations o ON o.id = t.organization_id
		WHERE t.client_product_id IN (SELECT visible_client_products($1)) AND t.merged_into_id IS NULL
		  AND t.created_at >= $3 AND t.created_at < $2
		ORDER BY t.created_at DESC, t.ticket_no DESC LIMIT ` + fmt.Sprint(digestItemLimit)},
	{SecWaiting, `SELECT t.ticket_no, t.title, t.status, o.name, '', '/internal/tiket/' || t.ticket_no, count(*) OVER ()
		FROM tickets t JOIN organizations o ON o.id = t.organization_id
		WHERE ` + digestOpen + ` AND t.assignee_id IS NULL
		  AND t.status IN ('new', 'triage', 'estimating', 'in_progress', 'in_review') AND t.created_at < $2
		ORDER BY t.created_at, t.ticket_no LIMIT ` + fmt.Sprint(digestItemLimit)},
	{SecSLA, `SELECT t.ticket_no, t.title, t.status, o.name,
		       CASE WHEN s.first_response_breached OR s.resolution_breached THEN 'breached' ELSE 'warning' END,
		       '/internal/tiket/' || t.ticket_no, count(*) OVER ()
		FROM tickets t JOIN organizations o ON o.id = t.organization_id JOIN ticket_sla s ON s.ticket_id = t.id
		WHERE ` + digestOpen + `
		  AND (s.first_response_breached OR s.resolution_breached
		       OR (s.first_responded_at IS NULL AND s.first_response_warn_at <= $2) OR s.resolution_warn_at <= $2)
		ORDER BY (s.first_response_breached OR s.resolution_breached) DESC, s.resolution_due_at LIMIT ` + fmt.Sprint(digestItemLimit)},
	{SecAssigned, `SELECT t.ticket_no, t.title, t.status, o.name, '', '/internal/tiket/' || t.ticket_no, count(*) OVER ()
		FROM tickets t JOIN organizations o ON o.id = t.organization_id
		WHERE ` + digestOpen + ` AND t.assignee_id = $1 AND t.created_at < $2
		ORDER BY array_position(ARRAY['urgent', 'high', 'medium', 'low'], t.priority), t.updated_at, t.ticket_no LIMIT ` + fmt.Sprint(digestItemLimit)},
}

var clientQueries = []digestQuery{
	{SecAction, `SELECT t.ticket_no, t.title, t.status, '', '', '/tiket/' || t.ticket_no, count(*) OVER ()
		FROM tickets t JOIN users u ON u.id = $1 AND u.organization_id = t.organization_id
		WHERE ` + digestOpen + ` AND t.status IN ('need_info', 'awaiting_approval', 'ready_for_uat') AND t.created_at < $2
		ORDER BY t.waiting_since NULLS LAST, t.created_at LIMIT ` + fmt.Sprint(digestItemLimit)},
	{SecResolved, `SELECT t.ticket_no, t.title, t.status, '', '', '/tiket/' || t.ticket_no, count(*) OVER ()
		FROM tickets t JOIN users u ON u.id = $1 AND u.organization_id = t.organization_id
		WHERE t.client_product_id IN (SELECT visible_client_products($1)) AND t.status = 'resolved'
		  AND t.resolved_at >= $3 AND t.resolved_at < $2
		ORDER BY t.resolved_at DESC LIMIT ` + fmt.Sprint(digestItemLimit)},
	{SecReleases, `SELECT r.version, p.name, '', '', '', '/produk/' || cp.id::text, count(*) OVER ()
		FROM release_deployments d
		JOIN releases r ON r.id = d.release_id
		JOIN client_products cp ON cp.id = d.client_product_id
		JOIN products p ON p.id = cp.product_id
		JOIN users u ON u.id = $1 AND u.organization_id = cp.organization_id
		WHERE d.client_product_id IN (SELECT visible_client_products($1)) AND d.deployed_at >= $3 AND d.deployed_at < $2
		ORDER BY d.deployed_at DESC LIMIT ` + fmt.Sprint(digestItemLimit)},
}

// BuildDigest menyusun ringkasan kind untuk user pada waktu now. Periode: 24 jam (harian) / 7 hari (mingguan) terakhir.
func BuildDigest(ctx context.Context, tx pgx.Tx, userID, kind string, now time.Time) (Digest, error) {
	queries, span := internalQueries, 24*time.Hour
	if kind == DigestWeekly {
		queries, span = clientQueries, 7*24*time.Hour
	}
	d := Digest{Kind: kind}
	for _, q := range queries {
		args := []any{userID, now}
		if strings.Contains(q.sql, "$3") {
			args = append(args, now.Add(-span))
		}
		rows, err := tx.Query(ctx, q.sql, args...)
		if err != nil {
			return d, fmt.Errorf("ringkasan %s: %w", q.key, err)
		}
		sec := DigestSection{Key: q.key, Items: []DigestItem{}}
		for rows.Next() {
			var it DigestItem
			if err := rows.Scan(&it.No, &it.Title, &it.Status, &it.Org, &it.Flag, &it.Href, &sec.Total); err != nil {
				rows.Close()
				return d, err
			}
			sec.Items = append(sec.Items, it)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return d, err
		}
		d.Sections = append(d.Sections, sec)
	}
	return d, nil
}

type digestJob struct {
	UserID string `json:"userId"`
	Digest Digest `json:"digest"`
}

// EnqueueDigest mengantrekan email ringkasan untuk user.
func EnqueueDigest(ctx context.Context, tx pgx.Tx, userID string, d Digest) error {
	return jobs.Enqueue(ctx, tx, JobDigest, digestJob{UserID: userID, Digest: d})
}

// ---------- teks ----------

type digestPhrases struct {
	headings          map[string]string
	breached, warning string
}

var digestText = map[string]digestPhrases{
	i18n.ID: {
		headings: map[string]string{
			SecNew: "Tiket baru (24 jam terakhir)", SecWaiting: "Menunggu developer (belum di-assign)",
			SecSLA: "SLA hampir habis atau terlewati", SecAssigned: "Di-assign ke Anda",
			SecAction: "Menunggu tindakan PT Anda", SecResolved: "Selesai minggu ini", SecReleases: "Rilis terpasang minggu ini",
		},
		breached: "SLA terlewati", warning: "SLA hampir habis",
	},
	i18n.EN: {
		headings: map[string]string{
			SecNew: "New tickets (last 24 hours)", SecWaiting: "Waiting for a developer (unassigned)",
			SecSLA: "SLA almost up or missed", SecAssigned: "Assigned to you",
			SecAction: "Waiting for your company", SecResolved: "Resolved this week", SecReleases: "Releases deployed this week",
		},
		breached: "SLA missed", warning: "SLA almost up",
	},
}

// DigestMail menyusun email ringkasan dalam bahasa lang. webOrigin ditambahkan ke setiap tautan.
func DigestMail(lang, to, name string, d Digest, webOrigin string) mail.Message {
	lang = i18n.Norm(lang)
	ph := digestText[lang]
	internal := d.Kind == DigestDaily
	labels := clientStatus[lang]
	if internal {
		labels = internalStatus[lang]
	}
	var secs []mail.DigestSection
	for _, s := range d.Sections {
		if s.Total == 0 {
			continue
		}
		ms := mail.DigestSection{Heading: fmt.Sprintf("%s (%d)", ph.headings[s.Key], s.Total), More: s.Total - len(s.Items)}
		for _, it := range s.Items {
			line := it.No + " · " + it.Title
			var notes []string
			if it.Flag == "breached" {
				notes = append(notes, ph.breached)
			} else if it.Flag == "warning" {
				notes = append(notes, ph.warning)
			}
			if l := labels[it.Status]; l != "" && s.Key != SecResolved {
				notes = append(notes, l)
			}
			if it.Org != "" {
				notes = append(notes, it.Org)
			}
			ms.Items = append(ms.Items, mail.DigestLine{Text: line, Note: strings.Join(notes, " · "), URL: webOrigin + it.Href})
		}
		secs = append(secs, ms)
	}
	home := "/tiket"
	if internal {
		home = "/internal"
	}
	return mail.Digest(lang, to, name, d.Kind == DigestWeekly, secs, webOrigin+home)
}

// DigestJob mengirim ringkasan. User yang sudah nonaktif atau mematikan ringkasan dilewati.
func DigestJob(db DB, m mail.Mailer, webOrigin string) jobs.Handler {
	return func(ctx context.Context, raw json.RawMessage) error {
		var j digestJob
		if err := json.Unmarshal(raw, &j); err != nil {
			return err
		}
		var email, name, status, lang string
		var enabled bool
		err := db.QueryRow(ctx, `
			SELECT u.email::text, u.name, u.status, u.locale, COALESCE(d.enabled, true)
			FROM users u LEFT JOIN email_digests d ON d.user_id = u.id WHERE u.id = $1`, j.UserID).
			Scan(&email, &name, &status, &lang, &enabled)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		if status != "active" || !enabled || j.Digest.Empty() {
			return nil
		}
		return m.Send(ctx, DigestMail(lang, email, name, j.Digest, webOrigin))
	}
}

// ---------- pengaturan per user ----------

// DigestSetting: pengaturan ringkasan untuk halaman Profil. Kind kosong = akun ini tidak menerima ringkasan.
type DigestSetting struct {
	Kind       string     `json:"kind"`
	Enabled    bool       `json:"enabled"`
	SendHour   int        `json:"sendHour"`
	Timezone   string     `json:"timezone"`
	LastSentAt *time.Time `json:"lastSentAt"`
}

var (
	ErrDigestUnavailable = errors.New("Ringkasan email tidak tersedia untuk akun Anda")
	ErrDigestHour        = errors.New("Jam kirim harus antara 0 dan 23")
)

func (s Store) DigestSetting(ctx context.Context, v Viewer) (DigestSetting, error) {
	out := DigestSetting{Kind: DigestKind(v.Internal, v.ClientAdmin), Enabled: true, SendHour: DigestDefaultHour}
	var hour int16
	err := s.DB.QueryRow(ctx, `
		SELECT u.timezone, COALESCE(d.enabled, true), COALESCE(d.send_hour, $2), d.last_sent_at
		FROM users u LEFT JOIN email_digests d ON d.user_id = u.id WHERE u.id = $1`, v.UserID, DigestDefaultHour).
		Scan(&out.Timezone, &out.Enabled, &hour, &out.LastSentAt)
	out.SendHour = int(hour)
	return out, err
}

type DigestInput struct {
	Enabled  bool `json:"enabled"`
	SendHour int  `json:"sendHour"`
}

// SetDigest menyimpan pilihan ringkasan. Mengubah jam tidak mengulang ringkasan periode yang sudah diproses.
func (s Store) SetDigest(ctx context.Context, v Viewer, in DigestInput) error {
	if DigestKind(v.Internal, v.ClientAdmin) == "" {
		return ErrDigestUnavailable
	}
	if in.SendHour < 0 || in.SendHour > 23 {
		return ErrDigestHour
	}
	_, err := s.DB.Exec(ctx, `
		INSERT INTO email_digests (user_id, enabled, send_hour) VALUES ($1, $2, $3)
		ON CONFLICT (user_id) DO UPDATE SET enabled = EXCLUDED.enabled, send_hour = EXCLUDED.send_hour, updated_at = now()`,
		v.UserID, in.Enabled, in.SendHour)
	return err
}
