package sla

// SLA per tiket (tabel ticket_sla). Semua fungsi dipanggil di dalam transaksi perubahan tiket.

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
)

// PausedStatuses: jam SLA berhenti saat menunggu klien (PRD: SLA dijeda saat Butuh Info, Menunggu Persetujuan, Siap UAT).
var PausedStatuses = map[string]bool{"need_info": true, "awaiting_approval": true, "ready_for_uat": true}

func closed(status string) bool { return status == "resolved" || status == "cancelled" }

// WarnRatio: peringatan dikirim saat 80% waktu target terpakai.
const WarnRatio = 0.8

type row struct {
	CalendarID                 *string
	StartedAt                  time.Time
	FirstMin, ResMin           int
	AroundTheClock             bool
	PausedAt                   *time.Time
	PausedSeconds              int
	FirstRespondedAt           *time.Time
	FirstBreached, ResBreached bool
}

func load(ctx context.Context, tx pgx.Tx, ticketID string) (*row, error) {
	var r row
	err := tx.QueryRow(ctx, `
		SELECT calendar_id::text, started_at, first_response_minutes, resolution_minutes, around_the_clock,
		       paused_at, paused_seconds, first_responded_at, first_response_breached, resolution_breached
		FROM ticket_sla WHERE ticket_id = $1 FOR UPDATE`, ticketID).
		Scan(&r.CalendarID, &r.StartedAt, &r.FirstMin, &r.ResMin, &r.AroundTheClock, &r.PausedAt, &r.PausedSeconds,
			&r.FirstRespondedAt, &r.FirstBreached, &r.ResBreached)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	return &r, err
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

// recompute menghitung ulang tenggat dan saat peringatan dari target + jeda.
func recompute(ctx context.Context, tx pgx.Tx, ticketID string, r *row) error {
	cal, err := Load(ctx, tx, deref(r.CalendarID))
	if err != nil {
		return err
	}
	paused := time.Duration(r.PausedSeconds) * time.Second
	at := func(minutes int, ratio float64) time.Time {
		return cal.Add(r.StartedAt, time.Duration(float64(minutes)*ratio*float64(time.Minute))+paused, r.AroundTheClock)
	}
	_, err = tx.Exec(ctx, `
		UPDATE ticket_sla SET first_response_due_at = $2, first_response_warn_at = $3, resolution_due_at = $4, resolution_warn_at = $5
		WHERE ticket_id = $1`, ticketID, at(r.FirstMin, 1), at(r.FirstMin, WarnRatio), at(r.ResMin, 1), at(r.ResMin, WarnRatio))
	return err
}

// Start membuat SLA tiket dari paket SLA kontraknya (tidak ada paket = tidak ada SLA) dan menandai tiket yang
// masuk di luar jam kerja. Mengembalikan true bila tiket masuk di luar jam kerja.
func Start(ctx context.Context, tx pgx.Tx, ticketID string, now time.Time) (outOfHours bool, err error) {
	var policyID, calendarID, priority *string
	err = tx.QueryRow(ctx, `
		SELECT c.sla_policy_id::text, sp.calendar_id::text, t.priority
		FROM tickets t
		LEFT JOIN contracts c ON c.id = t.contract_id
		LEFT JOIN sla_policies sp ON sp.id = c.sla_policy_id
		WHERE t.id = $1`, ticketID).Scan(&policyID, &calendarID, &priority)
	if err != nil {
		return false, err
	}
	cal, err := Load(ctx, tx, deref(calendarID))
	if err != nil {
		return false, err
	}
	outOfHours = !cal.Open(now)
	if outOfHours {
		if _, err := tx.Exec(ctx, `UPDATE tickets SET out_of_hours = true WHERE id = $1`, ticketID); err != nil {
			return false, err
		}
	}
	if policyID == nil {
		return outOfHours, nil
	}
	tag, err := tx.Exec(ctx, `
		INSERT INTO ticket_sla (ticket_id, sla_policy_id, calendar_id, started_at, first_response_minutes, resolution_minutes,
		                        around_the_clock, first_response_due_at, resolution_due_at)
		SELECT $1, st.sla_policy_id, $3, $4, st.first_response_minutes, st.resolution_minutes, st.around_the_clock, $4, $4
		FROM sla_targets st WHERE st.sla_policy_id = $2 AND st.priority = $5`,
		ticketID, *policyID, calendarID, now, deref(priority))
	if err != nil || tag.RowsAffected() == 0 {
		return outOfHours, err
	}
	r, err := load(ctx, tx, ticketID)
	if err != nil || r == nil {
		return outOfHours, err
	}
	return outOfHours, recompute(ctx, tx, ticketID, r)
}

// Responded mencatat respons pertama (balasan publik pertama dari tim internal).
func Responded(ctx context.Context, tx pgx.Tx, ticketID string, now time.Time) error {
	_, err := tx.Exec(ctx, `
		UPDATE ticket_sla SET first_responded_at = $2, first_response_breached = first_response_breached OR $2 > first_response_due_at
		WHERE ticket_id = $1 AND first_responded_at IS NULL`, ticketID, now)
	return err
}

// Transition menjeda/melanjutkan jam SLA sesuai perubahan status. Tiket ditutup = jam berhenti
// (target penyelesaian dinilai saat itu); dibuka lagi = jam lanjut dari sisa waktunya.
func Transition(ctx context.Context, tx pgx.Tx, ticketID, from, to string, now time.Time) error {
	stopped := func(s string) bool { return PausedStatuses[s] || closed(s) }
	if stopped(from) == stopped(to) && !(closed(to) && !closed(from)) {
		return nil
	}
	r, err := load(ctx, tx, ticketID)
	if err != nil || r == nil {
		return err
	}
	if stopped(to) {
		if r.PausedAt == nil {
			if _, err := tx.Exec(ctx, `UPDATE ticket_sla SET paused_at = $2 WHERE ticket_id = $1`, ticketID, now); err != nil {
				return err
			}
		}
		if to == "resolved" {
			// Dinilai saat jam berhenti (bisa lebih awal, mis. dari Siap UAT).
			stopAt := now
			if r.PausedAt != nil {
				stopAt = *r.PausedAt
			}
			_, err := tx.Exec(ctx, `UPDATE ticket_sla SET resolution_breached = resolution_breached OR $2 > resolution_due_at WHERE ticket_id = $1`,
				ticketID, stopAt)
			return err
		}
		return nil
	}
	// Lanjut: tambahkan lama jeda (dalam waktu kerja) lalu hitung ulang tenggat.
	if r.PausedAt == nil {
		return nil
	}
	cal, err := Load(ctx, tx, deref(r.CalendarID))
	if err != nil {
		return err
	}
	r.PausedSeconds += int(cal.Elapsed(*r.PausedAt, now, r.AroundTheClock) / time.Second)
	if _, err := tx.Exec(ctx, `UPDATE ticket_sla SET paused_at = NULL, paused_seconds = $2 WHERE ticket_id = $1`, ticketID, r.PausedSeconds); err != nil {
		return err
	}
	return recompute(ctx, tx, ticketID, r)
}

// Reprioritize memakai target prioritas baru dari paket yang sama (dihitung dari awal tiket).
func Reprioritize(ctx context.Context, tx pgx.Tx, ticketID, priority string) error {
	tag, err := tx.Exec(ctx, `
		UPDATE ticket_sla s SET first_response_minutes = st.first_response_minutes, resolution_minutes = st.resolution_minutes,
		       around_the_clock = st.around_the_clock, first_response_warned = false, resolution_warned = false
		FROM sla_targets st WHERE s.ticket_id = $1 AND st.sla_policy_id = s.sla_policy_id AND st.priority = $2`, ticketID, priority)
	if err != nil || tag.RowsAffected() == 0 {
		return err
	}
	r, err := load(ctx, tx, ticketID)
	if err != nil || r == nil {
		return err
	}
	return recompute(ctx, tx, ticketID, r)
}

// ---------- tampilan ----------

// Status: ringkasan SLA tiket untuk daftar dan detail internal.
type Status struct {
	// State: ok | warning | breached | paused | met | missed
	State  string     `json:"state"`
	Target string     `json:"target"` // first_response | resolution (target yang sedang berjalan)
	DueAt  *time.Time `json:"dueAt"`

	FirstResponseDueAt    time.Time  `json:"firstResponseDueAt"`
	FirstRespondedAt      *time.Time `json:"firstRespondedAt"`
	FirstResponseBreached bool       `json:"firstResponseBreached"`
	ResolutionDueAt       time.Time  `json:"resolutionDueAt"`
	ResolutionBreached    bool       `json:"resolutionBreached"`
	FirstResponseMinutes  int        `json:"firstResponseMinutes"`
	ResolutionMinutes     int        `json:"resolutionMinutes"`
	AroundTheClock        bool       `json:"aroundTheClock"`
}

// Raw: kolom ticket_sla untuk Compute (nil = tiket tanpa SLA).
type Raw struct {
	FirstDue, FirstWarn, ResDue, ResWarn *time.Time
	FirstRespondedAt, PausedAt           *time.Time
	FirstBreached, ResBreached           *bool
	FirstMin, ResMin                     *int
	AroundTheClock                       *bool
}

// Dest: tujuan Scan, urutan sama dengan Columns.
func (r *Raw) Dest() []any {
	return []any{&r.FirstDue, &r.FirstWarn, &r.ResDue, &r.ResWarn, &r.FirstRespondedAt, &r.PausedAt,
		&r.FirstBreached, &r.ResBreached, &r.FirstMin, &r.ResMin, &r.AroundTheClock}
}

// Columns: kolom ticket_sla (alias tabel "sla") untuk SELECT dengan LEFT JOIN.
const Columns = `sla.first_response_due_at, sla.first_response_warn_at, sla.resolution_due_at, sla.resolution_warn_at,
	sla.first_responded_at, sla.paused_at, sla.first_response_breached, sla.resolution_breached,
	sla.first_response_minutes, sla.resolution_minutes, sla.around_the_clock`

func (r Raw) Compute(status string, now time.Time) *Status {
	if r.FirstDue == nil || r.ResDue == nil {
		return nil
	}
	s := &Status{FirstResponseDueAt: *r.FirstDue, FirstRespondedAt: r.FirstRespondedAt, ResolutionDueAt: *r.ResDue,
		FirstResponseBreached: r.FirstBreached != nil && *r.FirstBreached, ResolutionBreached: r.ResBreached != nil && *r.ResBreached}
	if r.FirstMin != nil {
		s.FirstResponseMinutes, s.ResolutionMinutes, s.AroundTheClock = *r.FirstMin, *r.ResMin, *r.AroundTheClock
	}
	if closed(status) {
		s.State = "met"
		if s.ResolutionBreached || s.FirstResponseBreached {
			s.State = "missed"
		}
		return s
	}
	due, warn, breached := r.ResDue, r.ResWarn, s.ResolutionBreached
	s.Target = "resolution"
	if r.FirstRespondedAt == nil {
		due, warn, breached = r.FirstDue, r.FirstWarn, s.FirstResponseBreached
		s.Target = "first_response"
	}
	s.DueAt = due
	// Saat dijeda tenggat belum final (bergeser saat lanjut), jadi hanya pelanggaran yang sudah tercatat yang dihitung.
	switch {
	case breached:
		s.State = "breached"
	case r.PausedAt != nil:
		s.State = "paused"
	case !now.Before(*due):
		s.State = "breached"
	case warn != nil && !now.Before(*warn):
		s.State = "warning"
	default:
		s.State = "ok"
	}
	return s
}
