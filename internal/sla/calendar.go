// Package sla menghitung waktu kerja (PRD: SLA). Tenggat hanya berjalan di jam kerja kalender,
// melewati hari libur, kecuali target "24 jam" (around the clock) yang memakai waktu jam dinding.
package sla

import (
	"context"
	"sort"
	"time"

	"github.com/jackc/pgx/v5"
)

type span struct{ open, close int } // detik sejak tengah malam

// Calendar: jam kerja mingguan dan hari libur pada satu zona waktu.
type Calendar struct {
	ID       string
	Loc      *time.Location
	week     [8][]span // indeks 1 = Senin … 7 = Minggu (ISO)
	holidays map[string]bool
}

type Querier interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// Load membaca kalender id (kosong = kalender utama, yang paling lama dibuat).
func Load(ctx context.Context, db Querier, id string) (*Calendar, error) {
	c := &Calendar{holidays: map[string]bool{}}
	var tz string
	err := db.QueryRow(ctx, `
		SELECT id::text, timezone FROM business_calendars
		WHERE ($1 = '' OR id::text = $1) ORDER BY created_at, id LIMIT 1`, id).Scan(&c.ID, &tz)
	if err == pgx.ErrNoRows {
		c.Loc, _ = time.LoadLocation("Asia/Jakarta")
		return c, nil
	}
	if err != nil {
		return nil, err
	}
	if c.Loc, err = time.LoadLocation(tz); err != nil {
		c.Loc = time.UTC
	}
	rows, err := db.Query(ctx, `
		SELECT weekday, extract(epoch FROM opens_at)::int, extract(epoch FROM closes_at)::int
		FROM business_hours WHERE calendar_id = $1`, c.ID)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var wd, o, cl int
		if err := rows.Scan(&wd, &o, &cl); err != nil {
			rows.Close()
			return nil, err
		}
		if wd >= 1 && wd <= 7 && cl > o {
			c.week[wd] = append(c.week[wd], span{o, cl})
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for i := range c.week {
		sort.Slice(c.week[i], func(a, b int) bool { return c.week[i][a].open < c.week[i][b].open })
	}
	rows, err = db.Query(ctx, `SELECT to_char(date, 'YYYY-MM-DD') FROM holidays WHERE calendar_id IS NULL OR calendar_id = $1`, c.ID)
	if err != nil {
		return nil, err
	}
	days, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return nil, err
	}
	for _, d := range days {
		c.holidays[d] = true
	}
	return c, nil
}

// NewCalendar membuat kalender langsung (untuk uji). hours: weekday ISO → pasangan "HH:MM".
func NewCalendar(loc *time.Location, hours map[int][2]string, holidays ...string) *Calendar {
	c := &Calendar{Loc: loc, holidays: map[string]bool{}}
	for wd, h := range hours {
		c.week[wd] = append(c.week[wd], span{clock(h[0]), clock(h[1])})
	}
	for _, d := range holidays {
		c.holidays[d] = true
	}
	return c
}

func clock(s string) int {
	t, _ := time.Parse("15:04", s)
	return t.Hour()*3600 + t.Minute()*60
}

func (c *Calendar) hasHours() bool {
	for _, w := range c.week {
		if len(w) > 0 {
			return true
		}
	}
	return false
}

// spans: rentang jam kerja pada hari (tengah malam lokal) day.
func (c *Calendar) spans(day time.Time) [][2]time.Time {
	if c.holidays[day.Format(time.DateOnly)] {
		return nil
	}
	wd := int(day.Weekday())
	if wd == 0 {
		wd = 7
	}
	out := make([][2]time.Time, 0, len(c.week[wd]))
	for _, s := range c.week[wd] {
		out = append(out, [2]time.Time{day.Add(time.Duration(s.open) * time.Second), day.Add(time.Duration(s.close) * time.Second)})
	}
	return out
}

func midnight(t time.Time, loc *time.Location) time.Time {
	t = t.In(loc)
	return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, loc)
}

func nextDay(day time.Time) time.Time {
	return time.Date(day.Year(), day.Month(), day.Day()+1, 0, 0, 0, 0, day.Location())
}

const maxDays = 3 * 366 // batas aman perulangan (kalender tanpa jam kerja di sisa tahun)

// Add: waktu setelah d waktu kerja berlalu sejak start. Kalender tanpa jam kerja = jam dinding.
func (c *Calendar) Add(start time.Time, d time.Duration, aroundTheClock bool) time.Time {
	if aroundTheClock || !c.hasHours() || d <= 0 {
		return start.Add(max(d, 0))
	}
	t := start.In(c.Loc)
	day := midnight(t, c.Loc)
	for i := 0; i < maxDays; i++ {
		for _, s := range c.spans(day) {
			if t.Before(s[0]) {
				t = s[0]
			}
			if !t.Before(s[1]) {
				continue
			}
			if avail := s[1].Sub(t); d <= avail {
				return t.Add(d)
			} else {
				d -= avail
				t = s[1]
			}
		}
		day = nextDay(day)
	}
	return t.Add(d)
}

// Elapsed: waktu kerja di antara a dan b (0 bila b ≤ a).
func (c *Calendar) Elapsed(a, b time.Time, aroundTheClock bool) time.Duration {
	if !b.After(a) {
		return 0
	}
	if aroundTheClock || !c.hasHours() {
		return b.Sub(a)
	}
	var total time.Duration
	day := midnight(a, c.Loc)
	for i := 0; i < maxDays && day.Before(b); i++ {
		for _, s := range c.spans(day) {
			lo, hi := s[0], s[1]
			if a.After(lo) {
				lo = a
			}
			if b.Before(hi) {
				hi = b
			}
			if hi.After(lo) {
				total += hi.Sub(lo)
			}
		}
		day = nextDay(day)
	}
	return total
}

// Open: t berada di dalam jam kerja.
func (c *Calendar) Open(t time.Time) bool {
	if !c.hasHours() {
		return true
	}
	for _, s := range c.spans(midnight(t, c.Loc)) {
		if !t.Before(s[0]) && t.Before(s[1]) {
			return true
		}
	}
	return false
}

// AddBusinessDays: tengah malam setelah n hari kerja penuh berlalu sejak t (untuk aturan "2 hari kerja").
func (c *Calendar) AddBusinessDays(t time.Time, n int) time.Time {
	day := midnight(t, c.Loc)
	for i := 0; n > 0 && i < maxDays; i++ {
		day = nextDay(day)
		if !c.hasHours() || len(c.spans(day)) > 0 {
			n--
		}
	}
	// Waktu yang sama di hari kerja ke-n.
	return time.Date(day.Year(), day.Month(), day.Day(), t.In(c.Loc).Hour(), t.In(c.Loc).Minute(), t.In(c.Loc).Second(), 0, c.Loc)
}
