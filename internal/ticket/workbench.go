package ticket

// Kerja developer (PRD: Kerja developer; Keamanan — Kolom rahasia): label internal, pengikut, catat waktu,
// dan kolom rahasia terenkripsi.

import (
	"context"
	"errors"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/gofiber/fiber/v2"
	"github.com/jackc/pgx/v5"

	"helpdesk-api/internal/secretbox"
)

type Label struct {
	ID    string  `json:"id"`
	Name  string  `json:"name"`
	Color *string `json:"color"`
}

type TimeLog struct {
	ID        string    `json:"id"`
	UserID    string    `json:"userId"`
	UserName  string    `json:"userName"`
	WorkDate  string    `json:"workDate"`
	Minutes   int       `json:"minutes"`
	Note      *string   `json:"note"`
	CreatedAt time.Time `json:"createdAt"`
}

type TimeLogInput struct {
	WorkDate string `json:"workDate"`
	Minutes  int    `json:"minutes"`
	Note     string `json:"note"`
}

type SecretInfo struct {
	ID        string     `json:"id"`
	Label     string     `json:"label"`
	CreatedBy *Person    `json:"createdBy"`
	CreatedAt time.Time  `json:"createdAt"`
	PurgedAt  *time.Time `json:"purgedAt"`
}

type SecretInput struct {
	Label string `json:"label"`
	Value string `json:"value"`
}

// Workbench: data kerja tiket. Label, pengikut, dan catat waktu hanya untuk internal.
type Workbench struct {
	Labels       []Label      `json:"labels,omitempty"`
	Watchers     []Person     `json:"watchers,omitempty"`
	TimeLogs     []TimeLog    `json:"timeLogs,omitempty"`
	TotalMinutes int          `json:"totalMinutes,omitempty"`
	Secrets      []SecretInfo `json:"secrets"`
	Watching     bool         `json:"watching"`
	// ProductID dan ReporterLocale: untuk memilih template balasan (internal).
	ProductID      string `json:"productId,omitempty"`
	ReporterLocale string `json:"reporterLocale,omitempty"`
}

// canRevealSecret: developer yang di-assign dan Super Admin (PRD: Keamanan).
func canRevealSecret(a Actor, assigneeID *string) bool {
	if !a.Internal {
		return false
	}
	return a.InternalRole == "super_admin" || (assigneeID != nil && *assigneeID == a.UserID)
}

func loadWorkbench(ctx context.Context, db DBTX, a Actor, d *Detail) error {
	w := &d.Workbench
	open := !IsClosed(d.Status)
	if err := db.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM ticket_watchers WHERE ticket_id = $1 AND user_id = $2)`, d.ID, a.UserID).
		Scan(&w.Watching); err != nil {
		return err
	}
	d.Permissions.Watch = true
	d.Permissions.AddSecret = open && (a.Internal || a.CanWrite())

	rows, err := db.Query(ctx, `
		SELECT s.id, s.label, s.created_by, u.name, u.user_type, s.created_at, s.purged_at
		FROM ticket_secrets s JOIN users u ON u.id = s.created_by
		WHERE s.ticket_id = $1 ORDER BY s.created_at`, d.ID)
	if err != nil {
		return err
	}
	if w.Secrets, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (SecretInfo, error) {
		var s SecretInfo
		var by, name, userType *string
		err := r.Scan(&s.ID, &s.Label, &by, &name, &userType, &s.CreatedAt, &s.PurgedAt)
		s.CreatedBy = person(a, by, name, userType, nil)
		return s, err
	}); err != nil {
		return err
	}

	if !a.Internal {
		return nil
	}
	var assignee *string
	if d.Assignee != nil {
		assignee = d.Assignee.ID
	}
	d.Permissions.RevealSecret = canRevealSecret(a, assignee)
	d.Permissions.Labels = true
	d.Permissions.TimeLog = true

	if err := db.QueryRow(ctx, `
		SELECT cp.product_id::text, COALESCE(u.locale, 'id')
		FROM tickets t JOIN client_products cp ON cp.id = t.client_product_id LEFT JOIN users u ON u.id = t.reporter_id
		WHERE t.id = $1`, d.ID).Scan(&w.ProductID, &w.ReporterLocale); err != nil {
		return err
	}
	rows, err = db.Query(ctx, `SELECT l.id, l.name, l.color FROM ticket_labels tl JOIN labels l ON l.id = tl.label_id WHERE tl.ticket_id = $1 ORDER BY l.name`, d.ID)
	if err != nil {
		return err
	}
	if w.Labels, err = pgx.CollectRows(rows, pgx.RowToStructByPos[Label]); err != nil {
		return err
	}
	rows, err = db.Query(ctx, `
		SELECT u.id::text, u.name, false FROM ticket_watchers w JOIN users u ON u.id = w.user_id
		WHERE w.ticket_id = $1 AND u.status = 'active' ORDER BY u.name`, d.ID)
	if err != nil {
		return err
	}
	if w.Watchers, err = pgx.CollectRows(rows, pgx.RowToStructByPos[Person]); err != nil {
		return err
	}
	rows, err = db.Query(ctx, `
		SELECT l.id, l.user_id::text, u.name, to_char(l.work_date, 'YYYY-MM-DD'), l.minutes, l.note, l.created_at
		FROM time_logs l JOIN users u ON u.id = l.user_id
		WHERE l.ticket_id = $1 ORDER BY l.work_date DESC, l.created_at DESC`, d.ID)
	if err != nil {
		return err
	}
	if w.TimeLogs, err = pgx.CollectRows(rows, pgx.RowToStructByPos[TimeLog]); err != nil {
		return err
	}
	for _, l := range w.TimeLogs {
		w.TotalMinutes += l.Minutes
	}
	return nil
}

// ---------- pengikut ----------

// SetWatching: ikuti atau berhenti mengikuti tiket. Siapa pun yang bisa melihat tiket.
func (s PgStore) SetWatching(ctx context.Context, a Actor, ticketNo string, watch bool) error {
	return pgx.BeginFunc(ctx, s.DB, func(tx pgx.Tx) error {
		t, err := lockTicket(ctx, tx, a, ticketNo)
		if err != nil {
			return err
		}
		if watch {
			_, err = tx.Exec(ctx, `INSERT INTO ticket_watchers (ticket_id, user_id, source) VALUES ($1, $2, 'manual') ON CONFLICT DO NOTHING`, t.ID, a.UserID)
		} else {
			_, err = tx.Exec(ctx, `DELETE FROM ticket_watchers WHERE ticket_id = $1 AND user_id = $2`, t.ID, a.UserID)
		}
		return err
	})
}

// ---------- label ----------

// ListLabels: semua label internal (untuk pilihan dan filter).
func (s PgStore) ListLabels(ctx context.Context, a Actor) ([]Label, error) {
	if !a.Internal {
		return nil, ErrForbidden
	}
	rows, err := s.DB.Query(ctx, `SELECT id, name, color FROM labels ORDER BY name`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[Label])
}

// SetLabels mengganti label tiket. Label tidak terlihat klien.
func (s PgStore) SetLabels(ctx context.Context, a Actor, ticketNo string, labelIDs []string) error {
	if !a.Internal {
		return ErrForbidden
	}
	for _, id := range labelIDs {
		if !isUUID(id) {
			return FieldErrors{"labelIds": "Label tidak dikenal"}
		}
	}
	return pgx.BeginFunc(ctx, s.DB, func(tx pgx.Tx) error {
		t, err := lockTicket(ctx, tx, a, ticketNo)
		if err != nil {
			return err
		}
		var known int
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM labels WHERE id = ANY($1::uuid[])`, labelIDs).Scan(&known); err != nil {
			return err
		}
		if known != len(dedupeStrings(labelIDs)) {
			return FieldErrors{"labelIds": "Label tidak dikenal"}
		}
		var before []string
		if err := tx.QueryRow(ctx, `SELECT COALESCE(array_agg(l.name ORDER BY l.name), '{}') FROM ticket_labels tl JOIN labels l ON l.id = tl.label_id WHERE tl.ticket_id = $1`, t.ID).Scan(&before); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `DELETE FROM ticket_labels WHERE ticket_id = $1 AND NOT (label_id = ANY($2::uuid[]))`, t.ID, labelIDs); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO ticket_labels (ticket_id, label_id) SELECT $1, unnest($2::uuid[]) ON CONFLICT DO NOTHING`, t.ID, labelIDs); err != nil {
			return err
		}
		var after []string
		if err := tx.QueryRow(ctx, `SELECT COALESCE(array_agg(l.name ORDER BY l.name), '{}') FROM ticket_labels tl JOIN labels l ON l.id = tl.label_id WHERE tl.ticket_id = $1`, t.ID).Scan(&after); err != nil {
			return err
		}
		if strings.Join(before, ",") == strings.Join(after, ",") {
			return nil
		}
		return addEvent(ctx, tx, t.ID, a.UserID, "labels_changed", map[string]any{"labels": before}, map[string]any{"labels": after}, false)
	})
}

func dedupeStrings(in []string) []string {
	seen := map[string]bool{}
	out := in[:0:0]
	for _, s := range in {
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	return out
}

// ---------- catat waktu ----------

func (in *TimeLogInput) validate() error {
	in.Note = strings.TrimSpace(in.Note)
	e := FieldErrors{}
	d, err := time.Parse(time.DateOnly, in.WorkDate)
	switch {
	case err != nil:
		e["workDate"] = "Isi tanggal kerja"
	case d.After(time.Now().AddDate(0, 0, 1)):
		e["workDate"] = "Tanggal kerja tidak boleh di masa depan"
	}
	if in.Minutes <= 0 || in.Minutes > 24*60 {
		e["minutes"] = "Isi durasi 1 menit sampai 24 jam"
	}
	if utf8.RuneCountInString(in.Note) > 500 {
		e["note"] = "Catatan maksimal 500 karakter"
	}
	if len(e) > 0 {
		return e
	}
	return nil
}

func (s PgStore) AddTimeLog(ctx context.Context, a Actor, ticketNo string, in TimeLogInput) error {
	if !a.Internal {
		return ErrForbidden
	}
	if err := in.validate(); err != nil {
		return err
	}
	return pgx.BeginFunc(ctx, s.DB, func(tx pgx.Tx) error {
		t, err := lockTicket(ctx, tx, a, ticketNo)
		if err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `INSERT INTO time_logs (ticket_id, user_id, work_date, minutes, note) VALUES ($1, $2, $3, $4, $5)`,
			t.ID, a.UserID, in.WorkDate, in.Minutes, nullable(in.Note))
		return err
	})
}

// DeleteTimeLog: pencatat sendiri atau Super Admin.
func (s PgStore) DeleteTimeLog(ctx context.Context, a Actor, ticketNo, id string) error {
	if !a.Internal || !isUUID(id) {
		return ErrNotFound
	}
	return pgx.BeginFunc(ctx, s.DB, func(tx pgx.Tx) error {
		t, err := lockTicket(ctx, tx, a, ticketNo)
		if err != nil {
			return err
		}
		tag, err := tx.Exec(ctx, `DELETE FROM time_logs WHERE id = $1 AND ticket_id = $2 AND (user_id = $3 OR $4)`,
			id, t.ID, a.UserID, a.InternalRole == "super_admin")
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return ErrNotFound
		}
		return nil
	})
}

// ---------- kolom rahasia ----------

var ErrSecretsDisabled = errors.New("ticket: kolom rahasia belum aktif")

func (s PgStore) AddSecret(ctx context.Context, a Actor, ticketNo string, in SecretInput) error {
	if !a.Internal && !a.CanWrite() {
		return ErrForbidden
	}
	label, value := strings.TrimSpace(in.Label), strings.TrimSpace(in.Value)
	e := FieldErrors{}
	if label == "" {
		e["label"] = "Isi nama rahasia, mis. Akses cPanel"
	} else if utf8.RuneCountInString(label) > 100 {
		e["label"] = "Nama maksimal 100 karakter"
	}
	if value == "" {
		e["value"] = "Isi rahasianya"
	} else if len(value) > 4000 {
		e["value"] = "Isi maksimal 4000 karakter"
	}
	if len(e) > 0 {
		return e
	}
	if s.Secrets == nil {
		return ErrSecretsDisabled
	}
	return pgx.BeginFunc(ctx, s.DB, func(tx pgx.Tx) error {
		t, err := lockTicket(ctx, tx, a, ticketNo)
		if err != nil {
			return err
		}
		if IsClosed(t.Status) {
			return FieldErrors{"value": "Tiket ini sudah ditutup"}
		}
		ct, nonce, version, err := s.Secrets.Seal([]byte(value), []byte(t.ID))
		if err != nil {
			return err
		}
		var id string
		if err := tx.QueryRow(ctx, `
			INSERT INTO ticket_secrets (ticket_id, label, ciphertext, nonce, key_version, created_by)
			VALUES ($1, $2, $3, $4, $5, $6) RETURNING id`, t.ID, label, ct, nonce, version, a.UserID).Scan(&id); err != nil {
			return err
		}
		return addEvent(ctx, tx, t.ID, a.UserID, "secret_added", nil, map[string]any{"label": label}, true)
	})
}

// RevealSecret membuka isi rahasia. Hanya developer yang di-assign dan Super Admin; setiap pembukaan masuk audit log.
func (s PgStore) RevealSecret(ctx context.Context, a Actor, ticketNo, secretID string) (string, error) {
	if !isUUID(secretID) {
		return "", ErrNotFound
	}
	var value string
	err := pgx.BeginFunc(ctx, s.DB, func(tx pgx.Tx) error {
		t, err := lockTicket(ctx, tx, a, ticketNo)
		if err != nil {
			return err
		}
		if !canRevealSecret(a, t.AssigneeID) {
			return ErrForbidden
		}
		var label, orgID string
		var ct, nonce []byte
		var version int
		err = tx.QueryRow(ctx, `
			SELECT s.label, s.ciphertext, s.nonce, s.key_version, tk.organization_id::text
			FROM ticket_secrets s JOIN tickets tk ON tk.id = s.ticket_id
			WHERE s.id = $1 AND s.ticket_id = $2`, secretID, t.ID).Scan(&label, &ct, &nonce, &version, &orgID)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if ct == nil {
			return FieldErrors{"secret": "Rahasia ini sudah dihapus karena tiket ditutup"}
		}
		plain, err := s.Secrets.Open(ct, nonce, []byte(t.ID), version)
		if err != nil {
			return err
		}
		value = string(plain)
		_, err = tx.Exec(ctx, `
			INSERT INTO audit_logs (actor_id, organization_id, action, target_type, target_id, details)
			VALUES ($1, $2, 'secret.viewed', 'ticket_secret', $3, jsonb_build_object('ticketNo', $4::text, 'label', $5::text))`,
			a.UserID, orgID, secretID, ticketNo, label)
		return err
	})
	return value, err
}

// ---------- handler ----------

func (h *Handler) watch(c *fiber.Ctx) error {
	if err := h.Ext.SetWatching(c.UserContext(), h.actor(c), c.Params("no"), c.Method() == fiber.MethodPost); err != nil {
		return h.fail(c, err)
	}
	return c.SendStatus(fiber.StatusNoContent)
}

func (h *Handler) labels(c *fiber.Ctx) error {
	res, err := h.Ext.ListLabels(c.UserContext(), h.actor(c))
	if err != nil {
		return h.fail(c, err)
	}
	return noStore(c).JSON(fiber.Map{"items": res})
}

func (h *Handler) setLabels(c *fiber.Ctx) error {
	var in struct {
		LabelIDs []string `json:"labelIds"`
	}
	if err := c.BodyParser(&in); err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "Format data tidak dikenali")
	}
	if in.LabelIDs == nil {
		in.LabelIDs = []string{}
	}
	if err := h.Ext.SetLabels(c.UserContext(), h.actor(c), c.Params("no"), in.LabelIDs); err != nil {
		return h.fail(c, err)
	}
	return c.SendStatus(fiber.StatusNoContent)
}

func (h *Handler) addTimeLog(c *fiber.Ctx) error {
	var in TimeLogInput
	if err := c.BodyParser(&in); err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "Format data tidak dikenali")
	}
	if err := h.Ext.AddTimeLog(c.UserContext(), h.actor(c), c.Params("no"), in); err != nil {
		return h.fail(c, err)
	}
	return c.SendStatus(fiber.StatusNoContent)
}

func (h *Handler) deleteTimeLog(c *fiber.Ctx) error {
	if err := h.Ext.DeleteTimeLog(c.UserContext(), h.actor(c), c.Params("no"), c.Params("id")); err != nil {
		return h.fail(c, err)
	}
	return c.SendStatus(fiber.StatusNoContent)
}

func (h *Handler) addSecret(c *fiber.Ctx) error {
	var in SecretInput
	if err := c.BodyParser(&in); err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "Format data tidak dikenali")
	}
	err := h.Ext.AddSecret(c.UserContext(), h.actor(c), c.Params("no"), in)
	if errors.Is(err, ErrSecretsDisabled) {
		return fiber.NewError(fiber.StatusServiceUnavailable, "Kolom rahasia belum aktif karena ENCRYPTION_KEY belum diisi")
	}
	if err != nil {
		return h.fail(c, err)
	}
	return c.SendStatus(fiber.StatusNoContent)
}

func (h *Handler) revealSecret(c *fiber.Ctx) error {
	v, err := h.Ext.RevealSecret(c.UserContext(), h.actor(c), c.Params("no"), c.Params("id"))
	if errors.Is(err, secretbox.ErrNoKey) || errors.Is(err, secretbox.ErrUnknownKey) {
		return fiber.NewError(fiber.StatusServiceUnavailable, "Kunci enkripsi tidak cocok, rahasia tidak bisa dibuka")
	}
	if err != nil {
		return h.fail(c, err)
	}
	return noStore(c).JSON(fiber.Map{"value": v})
}
