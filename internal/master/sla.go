package master

// Pengaturan SLA dan jam kerja: kalender kerja utama, hari libur, dan paket SLA.
// Dipakai kontrak (paket SLA) dan perhitungan tenggat tiket di tahap berikutnya.

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/gofiber/fiber/v2"
	"github.com/jackc/pgx/v5"
)

// Zona waktu yang bisa dipilih untuk kalender kerja.
var CalendarTimezones = []string{"Asia/Jakarta", "Asia/Makassar", "Asia/Jayapura", "Asia/Singapore"}

var Priorities = []string{"low", "medium", "high", "urgent"}

// Target SLA paling lama: satu tahun.
const maxSLAMinutes = 365 * 24 * 60

type BusinessHour struct {
	Weekday  int    `json:"weekday"` // 1 = Senin … 7 = Minggu
	OpensAt  string `json:"opensAt"` // "08:00"
	ClosesAt string `json:"closesAt"`
}

type Calendar struct {
	ID       string         `json:"id"`
	Name     string         `json:"name"`
	Timezone string         `json:"timezone"`
	Hours    []BusinessHour `json:"hours"`
}

type Holiday struct {
	ID   string `json:"id"`
	Date string `json:"date"` // "2026-12-25"
	Name string `json:"name"`
}

type SLATarget struct {
	Priority             string `json:"priority"`
	FirstResponseMinutes int    `json:"firstResponseMinutes"`
	ResolutionMinutes    int    `json:"resolutionMinutes"`
	AroundTheClock       bool   `json:"aroundTheClock"`
}

type SLAPolicy struct {
	ID            string      `json:"id"`
	Name          string      `json:"name"`
	Targets       []SLATarget `json:"targets"`
	ContractCount int         `json:"contractCount"`
}

type SLASettings struct {
	Calendar  Calendar    `json:"calendar"`
	Timezones []string    `json:"timezones"`
	Year      int         `json:"year"`
	Holidays  []Holiday   `json:"holidays"`
	Policies  []SLAPolicy `json:"policies"`
}

type CalendarInput struct {
	Timezone string         `json:"timezone"`
	Hours    []BusinessHour `json:"hours"`
}

type HolidayInput struct {
	Date string `json:"date"`
	Name string `json:"name"`
}

type SLAPolicyInput struct {
	Name    string      `json:"name"`
	Targets []SLATarget `json:"targets"`
}

type SLAStore interface {
	GetSLASettings(ctx context.Context, year int) (*SLASettings, error)
	UpdateCalendar(ctx context.Context, actorID string, in CalendarInput) error
	AddHoliday(ctx context.Context, actorID string, in HolidayInput) (string, error)
	DeleteHoliday(ctx context.Context, actorID, id string) error
	CreateSLAPolicy(ctx context.Context, actorID string, in SLAPolicyInput) (string, error)
	UpdateSLAPolicy(ctx context.Context, actorID, id string, in SLAPolicyInput) error
	DeleteSLAPolicy(ctx context.Context, actorID, id string) error
}

// ---------- validasi ----------

func parseClock(s string) (time.Time, bool) {
	t, err := time.Parse("15:04", s)
	return t, err == nil && len(s) == 5
}

func (in CalendarInput) Validate() error {
	e := FieldErrors{}
	known := false
	for _, tz := range CalendarTimezones {
		known = known || tz == in.Timezone
	}
	if !known {
		e["timezone"] = "Zona waktu tidak dikenal"
	}
	if len(in.Hours) == 0 {
		e["hours"] = "Pilih minimal satu hari kerja"
	}
	seen := map[int]bool{}
	for _, h := range in.Hours {
		key := fmt.Sprintf("hours.%d", h.Weekday)
		if h.Weekday < 1 || h.Weekday > 7 {
			e["hours"] = "Hari tidak valid"
			continue
		}
		if seen[h.Weekday] {
			e[key] = "Hari ini tercantum dua kali"
			continue
		}
		seen[h.Weekday] = true
		o, ok1 := parseClock(h.OpensAt)
		c, ok2 := parseClock(h.ClosesAt)
		switch {
		case !ok1 || !ok2:
			e[key] = "Format jam harus JJ:MM"
		case !c.After(o):
			e[key] = "Jam tutup harus setelah jam buka"
		}
	}
	return e.orNil()
}

func (in *HolidayInput) Normalize() { in.Name = strings.TrimSpace(in.Name) }

func (in HolidayInput) Validate() error {
	e := FieldErrors{}
	if _, err := time.Parse(time.DateOnly, in.Date); err != nil {
		e["date"] = "Tanggal tidak valid"
	}
	if n := utf8.RuneCountInString(in.Name); n < 2 || n > 100 {
		e["name"] = "Nama 2–100 karakter"
	}
	return e.orNil()
}

func (in *SLAPolicyInput) Normalize() { in.Name = strings.TrimSpace(in.Name) }

func (in SLAPolicyInput) Validate() error {
	e := FieldErrors{}
	if n := utf8.RuneCountInString(in.Name); n < 2 || n > 100 {
		e["name"] = "Nama 2–100 karakter"
	}
	got := map[string]bool{}
	for _, t := range in.Targets {
		key := "targets." + t.Priority
		known := false
		for _, p := range Priorities {
			known = known || p == t.Priority
		}
		switch {
		case !known:
			e["targets"] = "Prioritas tidak dikenal"
			continue
		case got[t.Priority]:
			e[key] = "Prioritas ini tercantum dua kali"
			continue
		}
		got[t.Priority] = true
		switch {
		case t.FirstResponseMinutes <= 0 || t.ResolutionMinutes <= 0:
			e[key] = "Target respons dan penyelesaian harus lebih dari 0"
		case t.FirstResponseMinutes > maxSLAMinutes || t.ResolutionMinutes > maxSLAMinutes:
			e[key] = "Target terlalu lama (maksimal 1 tahun)"
		case t.FirstResponseMinutes > t.ResolutionMinutes:
			e[key] = "Target respons tidak boleh lebih lama dari penyelesaian"
		case t.AroundTheClock && t.Priority != "urgent":
			e[key] = "24 jam hanya untuk prioritas Darurat"
		}
	}
	if len(got) != len(Priorities) && e["targets"] == "" {
		e["targets"] = "Isi target untuk semua prioritas"
	}
	return e.orNil()
}

// ---------- store ----------

// mainCalendar mengembalikan id kalender utama (paling awal dibuat); dibuat bila belum ada.
func mainCalendar(ctx context.Context, q DBTX) (string, error) {
	var id string
	err := q.QueryRow(ctx, `SELECT id FROM business_calendars ORDER BY created_at, id LIMIT 1`).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		err = q.QueryRow(ctx, `INSERT INTO business_calendars (name, timezone) VALUES ('Jam kerja utama', 'Asia/Jakarta') RETURNING id`).Scan(&id)
	}
	return id, err
}

func (s PgStore) GetSLASettings(ctx context.Context, year int) (*SLASettings, error) {
	calID, err := mainCalendar(ctx, s.DB)
	if err != nil {
		return nil, err
	}
	res := &SLASettings{Timezones: CalendarTimezones, Year: year, Holidays: []Holiday{}, Policies: []SLAPolicy{}}
	res.Calendar.ID = calID
	if err := s.DB.QueryRow(ctx, `SELECT name, timezone FROM business_calendars WHERE id = $1`, calID).
		Scan(&res.Calendar.Name, &res.Calendar.Timezone); err != nil {
		return nil, err
	}
	rows, _ := s.DB.Query(ctx, `
		SELECT weekday, to_char(opens_at, 'HH24:MI'), to_char(closes_at, 'HH24:MI')
		FROM business_hours WHERE calendar_id = $1 ORDER BY weekday, opens_at`, calID)
	res.Calendar.Hours, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (BusinessHour, error) {
		var h BusinessHour
		return h, r.Scan(&h.Weekday, &h.OpensAt, &h.ClosesAt)
	})
	if err != nil {
		return nil, err
	}
	rows, _ = s.DB.Query(ctx, `
		SELECT id, to_char(date, 'YYYY-MM-DD'), name FROM holidays
		WHERE (calendar_id IS NULL OR calendar_id = $1) AND extract(year FROM date) = $2
		ORDER BY date`, calID, year)
	res.Holidays, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (Holiday, error) {
		var h Holiday
		return h, r.Scan(&h.ID, &h.Date, &h.Name)
	})
	if err != nil {
		return nil, err
	}
	rows, _ = s.DB.Query(ctx, `
		SELECT p.id, p.name, (SELECT count(*) FROM contracts c WHERE c.sla_policy_id = p.id)
		FROM sla_policies p ORDER BY p.name`)
	res.Policies, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (SLAPolicy, error) {
		p := SLAPolicy{Targets: []SLATarget{}}
		return p, r.Scan(&p.ID, &p.Name, &p.ContractCount)
	})
	if err != nil {
		return nil, err
	}
	byID := map[string]*SLAPolicy{}
	for i := range res.Policies {
		byID[res.Policies[i].ID] = &res.Policies[i]
	}
	rows, _ = s.DB.Query(ctx, `
		SELECT sla_policy_id, priority, first_response_minutes, resolution_minutes, around_the_clock
		FROM sla_targets
		ORDER BY array_position(ARRAY['urgent', 'high', 'medium', 'low'], priority)`)
	var pid string
	var t SLATarget
	_, err = pgx.ForEachRow(rows, []any{&pid, &t.Priority, &t.FirstResponseMinutes, &t.ResolutionMinutes, &t.AroundTheClock}, func() error {
		if p := byID[pid]; p != nil {
			p.Targets = append(p.Targets, t)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return res, nil
}

func (s PgStore) UpdateCalendar(ctx context.Context, actorID string, in CalendarInput) error {
	if err := in.Validate(); err != nil {
		return err
	}
	return pgx.BeginFunc(ctx, s.DB, func(tx pgx.Tx) error {
		calID, err := mainCalendar(ctx, tx)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE business_calendars SET timezone = $2 WHERE id = $1`, calID, in.Timezone); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `DELETE FROM business_hours WHERE calendar_id = $1`, calID); err != nil {
			return err
		}
		for _, h := range in.Hours {
			if _, err := tx.Exec(ctx, `INSERT INTO business_hours (calendar_id, weekday, opens_at, closes_at) VALUES ($1, $2, $3, $4)`,
				calID, h.Weekday, h.OpensAt, h.ClosesAt); err != nil {
				return err
			}
		}
		return audit(ctx, tx, actorID, nil, "sla.calendar_update", "business_calendar", calID,
			map[string]any{"timezone": in.Timezone, "hours": in.Hours})
	})
}

func (s PgStore) AddHoliday(ctx context.Context, actorID string, in HolidayInput) (string, error) {
	in.Normalize()
	if err := in.Validate(); err != nil {
		return "", err
	}
	var id string
	err := pgx.BeginFunc(ctx, s.DB, func(tx pgx.Tx) error {
		// Libur dicatat untuk semua kalender (calendar_id NULL).
		err := tx.QueryRow(ctx, `INSERT INTO holidays (date, name) VALUES ($1, $2) RETURNING id`, in.Date, in.Name).Scan(&id)
		if uniqueViolation(err) != "" {
			return FieldErrors{"date": "Tanggal ini sudah ada di daftar libur"}
		}
		if err != nil {
			return err
		}
		return audit(ctx, tx, actorID, nil, "sla.holiday_add", "holiday", id, map[string]any{"date": in.Date, "name": in.Name})
	})
	return id, err
}

func (s PgStore) DeleteHoliday(ctx context.Context, actorID, id string) error {
	if !isUUID(id) {
		return ErrNotFound
	}
	return pgx.BeginFunc(ctx, s.DB, func(tx pgx.Tx) error {
		var date, name string
		err := tx.QueryRow(ctx, `DELETE FROM holidays WHERE id = $1 RETURNING to_char(date, 'YYYY-MM-DD'), name`, id).Scan(&date, &name)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		return audit(ctx, tx, actorID, nil, "sla.holiday_remove", "holiday", id, map[string]any{"date": date, "name": name})
	})
}

func writeTargets(ctx context.Context, tx pgx.Tx, policyID string, targets []SLATarget) error {
	if _, err := tx.Exec(ctx, `DELETE FROM sla_targets WHERE sla_policy_id = $1`, policyID); err != nil {
		return err
	}
	for _, t := range targets {
		if _, err := tx.Exec(ctx, `
			INSERT INTO sla_targets (sla_policy_id, priority, first_response_minutes, resolution_minutes, around_the_clock)
			VALUES ($1, $2, $3, $4, $5)`, policyID, t.Priority, t.FirstResponseMinutes, t.ResolutionMinutes, t.AroundTheClock); err != nil {
			return err
		}
	}
	return nil
}

func policyNameTaken(err error) error {
	if uniqueViolation(err) != "" {
		return FieldErrors{"name": "Nama paket sudah dipakai"}
	}
	return err
}

func (s PgStore) CreateSLAPolicy(ctx context.Context, actorID string, in SLAPolicyInput) (string, error) {
	in.Normalize()
	if err := in.Validate(); err != nil {
		return "", err
	}
	var id string
	err := pgx.BeginFunc(ctx, s.DB, func(tx pgx.Tx) error {
		calID, err := mainCalendar(ctx, tx)
		if err != nil {
			return err
		}
		if err := tx.QueryRow(ctx, `INSERT INTO sla_policies (name, calendar_id) VALUES ($1, $2) RETURNING id`, in.Name, calID).Scan(&id); err != nil {
			return policyNameTaken(err)
		}
		if err := writeTargets(ctx, tx, id, in.Targets); err != nil {
			return err
		}
		return audit(ctx, tx, actorID, nil, "sla.policy_create", "sla_policy", id, map[string]any{"name": in.Name, "targets": in.Targets})
	})
	return id, err
}

func (s PgStore) UpdateSLAPolicy(ctx context.Context, actorID, id string, in SLAPolicyInput) error {
	if !isUUID(id) {
		return ErrNotFound
	}
	in.Normalize()
	if err := in.Validate(); err != nil {
		return err
	}
	return pgx.BeginFunc(ctx, s.DB, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `UPDATE sla_policies SET name = $2, updated_at = now() WHERE id = $1`, id, in.Name)
		if err != nil {
			return policyNameTaken(err)
		}
		if tag.RowsAffected() == 0 {
			return ErrNotFound
		}
		if err := writeTargets(ctx, tx, id, in.Targets); err != nil {
			return err
		}
		return audit(ctx, tx, actorID, nil, "sla.policy_update", "sla_policy", id, map[string]any{"name": in.Name, "targets": in.Targets})
	})
}

func (s PgStore) DeleteSLAPolicy(ctx context.Context, actorID, id string) error {
	if !isUUID(id) {
		return ErrNotFound
	}
	return pgx.BeginFunc(ctx, s.DB, func(tx pgx.Tx) error {
		var used bool
		if err := tx.QueryRow(ctx, `
			SELECT EXISTS (SELECT 1 FROM contracts WHERE sla_policy_id = $1)
			    OR EXISTS (SELECT 1 FROM ticket_sla WHERE sla_policy_id = $1)`, id).Scan(&used); err != nil {
			return err
		}
		if used {
			return FieldErrors{"policy": "Paket ini masih dipakai kontrak atau tiket. Ganti paket di kontraknya dulu."}
		}
		var name string
		err := tx.QueryRow(ctx, `DELETE FROM sla_policies WHERE id = $1 RETURNING name`, id).Scan(&name)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		return audit(ctx, tx, actorID, nil, "sla.policy_delete", "sla_policy", id, map[string]any{"name": name})
	})
}

// ---------- handler ----------

func (h *Handler) mountSLA(g fiber.Router) {
	g.Get("/sla", h.getSLA)
	g.Put("/sla/calendar", h.updateCalendar)
	g.Post("/sla/holidays", h.addHoliday)
	g.Delete("/sla/holidays/:id", h.deleteHoliday)
	g.Post("/sla/policies", h.createSLAPolicy)
	g.Put("/sla/policies/:id", h.updateSLAPolicy)
	g.Delete("/sla/policies/:id", h.deleteSLAPolicy)
}

func (h *Handler) getSLA(c *fiber.Ctx) error {
	year := c.QueryInt("year", time.Now().Year())
	if year < 2000 || year > 2100 {
		year = time.Now().Year()
	}
	res, err := h.SLA.GetSLASettings(c.UserContext(), year)
	if err != nil {
		return fail(c, err)
	}
	return noStore(c).JSON(res)
}

func (h *Handler) updateCalendar(c *fiber.Ctx) error {
	in, err := body[CalendarInput](c)
	if err != nil {
		return err
	}
	return done(c, h.SLA.UpdateCalendar(c.UserContext(), h.actorID(c), in))
}

func (h *Handler) addHoliday(c *fiber.Ctx) error {
	in, err := body[HolidayInput](c)
	if err != nil {
		return err
	}
	id, err := h.SLA.AddHoliday(c.UserContext(), h.actorID(c), in)
	if err != nil {
		return fail(c, err)
	}
	return c.Status(fiber.StatusCreated).JSON(fiber.Map{"id": id})
}

func (h *Handler) deleteHoliday(c *fiber.Ctx) error {
	return done(c, h.SLA.DeleteHoliday(c.UserContext(), h.actorID(c), c.Params("id")))
}

func (h *Handler) createSLAPolicy(c *fiber.Ctx) error {
	in, err := body[SLAPolicyInput](c)
	if err != nil {
		return err
	}
	id, err := h.SLA.CreateSLAPolicy(c.UserContext(), h.actorID(c), in)
	if err != nil {
		return fail(c, err)
	}
	return c.Status(fiber.StatusCreated).JSON(fiber.Map{"id": id})
}

func (h *Handler) updateSLAPolicy(c *fiber.Ctx) error {
	in, err := body[SLAPolicyInput](c)
	if err != nil {
		return err
	}
	return done(c, h.SLA.UpdateSLAPolicy(c.UserContext(), h.actorID(c), c.Params("id"), in))
}

func (h *Handler) deleteSLAPolicy(c *fiber.Ctx) error {
	return done(c, h.SLA.DeleteSLAPolicy(c.UserContext(), h.actorID(c), c.Params("id")))
}
