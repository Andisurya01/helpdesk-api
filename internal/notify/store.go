package notify

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

type DB interface {
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
	Begin(ctx context.Context) (pgx.Tx, error)
}

// Viewer: penerima yang sedang login.
type Viewer struct {
	UserID      string
	Internal    bool
	ClientAdmin bool
	Locale      string
}

type Item struct {
	ID        string    `json:"id"`
	EventType string    `json:"eventType"`
	TicketNo  string    `json:"ticketNo"`
	Title     string    `json:"title"`
	Text      string    `json:"text"`
	Href      string    `json:"href"`
	Read      bool      `json:"read"`
	CreatedAt time.Time `json:"createdAt"`
}

type Page struct {
	Items  []Item `json:"items"`
	Unread int    `json:"unread"`
	// More: masih ada notifikasi lebih lama (ambil dengan ?before=<id terakhir>).
	More bool `json:"more"`
}

type Store struct{ DB DB }

// Tiket yang tidak lagi boleh dilihat penerima (akses dicabut) tidak ditampilkan.
const visibleToViewer = `n.user_id = $1 AND n.in_app
	AND (n.ticket_id IS NULL OR EXISTS (
	    SELECT 1 FROM tickets t WHERE t.id = n.ticket_id AND t.client_product_id IN (SELECT visible_client_products($1))))`

func (s Store) Unread(ctx context.Context, v Viewer) (int, error) {
	var n int
	err := s.DB.QueryRow(ctx, `SELECT count(*) FROM notifications n WHERE `+visibleToViewer+` AND n.read_at IS NULL`, v.UserID).Scan(&n)
	return n, err
}

func (s Store) List(ctx context.Context, v Viewer, before string, limit int) (*Page, error) {
	if limit <= 0 || limit > 50 {
		limit = 20
	}
	var cursor *string
	if isUUID(before) {
		cursor = &before
	}
	rows, err := s.DB.Query(ctx, `
		SELECT n.id::text, n.event_type, n.payload, n.read_at IS NOT NULL, n.created_at,
		       COALESCE((SELECT t.reporter_id = $1 FROM tickets t WHERE t.id = n.ticket_id), false)
		FROM notifications n
		WHERE `+visibleToViewer+` AND ($2::uuid IS NULL OR n.id < $2)
		ORDER BY n.id DESC
		LIMIT $3`, v.UserID, cursor, limit+1)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	page := &Page{Items: []Item{}}
	for rows.Next() {
		var it Item
		var raw []byte
		var reporter bool
		if err := rows.Scan(&it.ID, &it.EventType, &raw, &it.Read, &it.CreatedAt, &reporter); err != nil {
			return nil, err
		}
		var p Payload
		_ = json.Unmarshal(raw, &p)
		it.TicketNo, it.Title = p.TicketNo, p.Title
		it.Text = Describe(v.Locale, it.EventType, p, v.Internal, reporter)
		it.Href = p.Path(v.Internal)
		page.Items = append(page.Items, it)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(page.Items) > limit {
		page.Items, page.More = page.Items[:limit], true
	}
	page.Unread, err = s.Unread(ctx, v)
	return page, err
}

// MarkRead menandai notifikasi tertentu (ids) atau semuanya (ids kosong) sebagai dibaca.
func (s Store) MarkRead(ctx context.Context, v Viewer, ids []string) error {
	valid := slices.DeleteFunc(slices.Clone(ids), func(id string) bool { return !isUUID(id) })
	if len(ids) > 0 && len(valid) == 0 {
		return nil
	}
	_, err := s.DB.Exec(ctx, `
		UPDATE notifications SET read_at = now()
		WHERE user_id = $1 AND read_at IS NULL AND (cardinality($2::uuid[]) = 0 OR id = ANY($2))`, v.UserID, valid)
	return err
}

// MarkTicketRead: membuka tiket menandai notifikasi tiket itu sebagai dibaca.
// Lonceng di tab lain ikut diperbarui lewat sinyal yang sama dengan notifikasi baru.
func (s Store) MarkTicketRead(ctx context.Context, userID, ticketNo string) error {
	tag, err := s.DB.Exec(ctx, `
		UPDATE notifications n SET read_at = now()
		FROM tickets t
		WHERE n.user_id = $1 AND n.read_at IS NULL AND n.ticket_id = t.id AND t.ticket_no = $2`, userID, ticketNo)
	if err != nil || tag.RowsAffected() == 0 {
		return err
	}
	_, err = s.DB.Exec(ctx, `SELECT pg_notify('notifications', $1)`, userID)
	return err
}

// ---------- preferensi ----------

type Channels struct {
	Email bool `json:"email"`
	InApp bool `json:"inApp"`
}

type Preference struct {
	EventOption
	Channels Channels `json:"channels"`
}

func (s Store) Preferences(ctx context.Context, v Viewer) ([]Preference, error) {
	opts := EventOptions(v.Locale, v.Internal, v.ClientAdmin)
	out := make([]Preference, len(opts))
	idx := map[string]int{}
	for i, o := range opts {
		on := defaultOn(o.Type)
		out[i] = Preference{EventOption: o, Channels: Channels{Email: on, InApp: on}}
		idx[o.Type] = i
	}
	rows, err := s.DB.Query(ctx, `SELECT event_type, channel, enabled FROM notification_preferences WHERE user_id = $1`, v.UserID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var ev, ch string
		var on bool
		if err := rows.Scan(&ev, &ch, &on); err != nil {
			return nil, err
		}
		i, ok := idx[ev]
		if !ok {
			continue
		}
		switch ch {
		case "email":
			out[i].Channels.Email = on
		case "in_app":
			out[i].Channels.InApp = on
		}
	}
	return out, rows.Err()
}

var ErrUnknownEvent = errors.New("jenis notifikasi tidak dikenal")

type PreferenceInput struct {
	Type     string   `json:"type"`
	Channels Channels `json:"channels"`
}

// SetPreferences menyimpan pilihan saluran. Hanya jenis kejadian yang berlaku untuk user ini yang diterima.
func (s Store) SetPreferences(ctx context.Context, v Viewer, in []PreferenceInput) error {
	allowed := map[string]bool{}
	for _, o := range EventOptions(v.Locale, v.Internal, v.ClientAdmin) {
		allowed[o.Type] = true
	}
	for _, p := range in {
		if !allowed[p.Type] {
			return ErrUnknownEvent
		}
	}
	return pgx.BeginFunc(ctx, s.DB, func(tx pgx.Tx) error {
		for _, p := range in {
			for ch, on := range map[string]bool{"email": p.Channels.Email, "in_app": p.Channels.InApp} {
				if _, err := tx.Exec(ctx, `
					INSERT INTO notification_preferences (user_id, event_type, channel, enabled) VALUES ($1, $2, $3, $4)
					ON CONFLICT (user_id, event_type, channel) DO UPDATE SET enabled = EXCLUDED.enabled`,
					v.UserID, p.Type, ch, on); err != nil {
					return err
				}
			}
		}
		return nil
	})
}

// Path: halaman tujuan notifikasi untuk penerima.
func (p Payload) Path(internal bool) string {
	if p.Href != "" {
		return p.Href
	}
	return TicketPath(internal, p.TicketNo)
}

func TicketPath(internal bool, ticketNo string) string {
	if internal {
		return "/internal/tiket/" + ticketNo
	}
	return "/tiket/" + ticketNo
}

func isUUID(s string) bool {
	if len(s) != 36 {
		return false
	}
	for i, c := range s {
		switch {
		case i == 8 || i == 13 || i == 18 || i == 23:
			if c != '-' {
				return false
			}
		case (c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F'):
		default:
			return false
		}
	}
	return true
}
