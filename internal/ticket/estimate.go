package ticket

// Estimasi, persetujuan, dan kuota revisi (PRD: Kontrak — mode revisi; Alur status Estimasi → Menunggu Persetujuan).

import (
	"context"
	"errors"
	"math"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/gofiber/fiber/v2"
	"github.com/jackc/pgx/v5"

	"helpdesk-api/internal/notify"
	"helpdesk-api/internal/sla"
)

type EstimateInput struct {
	Hours              float64 `json:"hours"`
	Amount             *int64  `json:"amount"`
	Note               string  `json:"note"`
	CountsAgainstQuota *bool   `json:"countsAgainstQuota"`
}

type ApprovalInput struct {
	Decision string `json:"decision"` // approve | reject
	Note     string `json:"note"`
}

// Estimate: estimasi yang sudah dikirim beserta keputusan Admin Klien.
type Estimate struct {
	Hours              float64    `json:"hours"`
	Amount             *int64     `json:"amount"`
	Note               *string    `json:"note"`
	CountsAgainstQuota bool       `json:"countsAgainstQuota"`
	OverQuota          bool       `json:"overQuota"`
	EstimatedAt        time.Time  `json:"estimatedAt"`
	EstimatedBy        *Person    `json:"estimatedBy"`
	Decision           *string    `json:"decision"`
	DecidedAt          *time.Time `json:"decidedAt"`
	DecidedBy          *Person    `json:"decidedBy"`
	DecisionNote       *string    `json:"decisionNote"`
}

// contractTerms: mode revisi kontrak tiket ("" = tanpa kontrak) dan sisa kuota periode berjalan.
type contractTerms struct {
	ID, Mode, QuotaUnit string
	QuotaAmount, Used   float64
}

func termsOf(ctx context.Context, db DBTX, ticketID string) (contractTerms, error) {
	var c contractTerms
	var unit *string
	var amount, used *float64
	err := db.QueryRow(ctx, `
		SELECT c.id::text, c.revision_mode, c.quota_unit, c.quota_amount::float8, contract_quota_used(c.id)::float8
		FROM tickets t JOIN contracts c ON c.id = t.contract_id WHERE t.id = $1`, ticketID).Scan(&c.ID, &c.Mode, &unit, &amount, &used)
	if errors.Is(err, pgx.ErrNoRows) {
		return contractTerms{}, nil
	}
	if unit != nil {
		c.QuotaUnit = *unit
	}
	if amount != nil {
		c.QuotaAmount = *amount
	}
	if used != nil {
		c.Used = *used
	}
	return c, err
}

// cost: pemakaian kuota satu tiket (1 tiket, atau jam estimasinya).
func (c contractTerms) cost(hours float64) float64 {
	if c.QuotaUnit == "hour" {
		return hours
	}
	return 1
}

func (in *EstimateInput) Validate(mode string) error {
	in.Note = strings.TrimSpace(in.Note)
	e := FieldErrors{}
	if in.Hours <= 0 || in.Hours > 9999 || math.IsNaN(in.Hours) {
		e["hours"] = "Isi perkiraan jam lebih dari 0"
	}
	in.Hours = math.Round(in.Hours*100) / 100
	if mode == "paid" && in.Amount == nil {
		e["amount"] = "Isi perkiraan biaya untuk kontrak berbayar"
	}
	if in.Amount != nil && *in.Amount < 0 {
		e["amount"] = "Biaya tidak boleh negatif"
	}
	if utf8.RuneCountInString(in.Note) > 2000 {
		e["note"] = "Catatan terlalu panjang"
	}
	if len(e) > 0 {
		return e
	}
	return nil
}

// SubmitEstimate: tim internal mengirim estimasi; tiket pindah ke Menunggu Persetujuan (jam SLA dijeda).
func (s PgStore) SubmitEstimate(ctx context.Context, a Actor, ticketNo string, in EstimateInput) error {
	if !a.Internal {
		return ErrForbidden
	}
	return pgx.BeginFunc(ctx, s.DB, func(tx pgx.Tx) error {
		t, err := lockTicket(ctx, tx, a, ticketNo)
		if err != nil {
			return err
		}
		if t.Status != "estimating" {
			return ErrTransition
		}
		terms, err := termsOf(ctx, tx, t.ID)
		if err != nil {
			return err
		}
		if err := in.Validate(terms.Mode); err != nil {
			return err
		}
		counts := terms.Mode == "quota" && (in.CountsAgainstQuota == nil || *in.CountsAgainstQuota)
		over := counts && terms.Used+terms.cost(in.Hours) > terms.QuotaAmount
		if over && in.Note == "" {
			return FieldErrors{"note": "Estimasi ini melebihi sisa kuota. Tuliskan catatan untuk klien."}
		}
		_, err = tx.Exec(ctx, `
			UPDATE tickets SET estimate_hours = $2, estimate_amount = $3, estimate_note = $4, estimated_by = $5, estimated_at = now(),
			       counts_against_quota = $6, over_quota = $7,
			       approval_decision = NULL, approved_by = NULL, approved_at = NULL, approval_note = NULL,
			       status = 'awaiting_approval', waiting_since = now(), updated_at = now(), last_public_activity_at = now()
			WHERE id = $1`, t.ID, in.Hours, in.Amount, nullable(in.Note), a.UserID, counts, over)
		if err != nil {
			return err
		}
		if err := sla.Transition(ctx, tx, t.ID, t.Status, "awaiting_approval", time.Now()); err != nil {
			return err
		}
		if err := addEvent(ctx, tx, t.ID, a.UserID, "estimated", nil,
			map[string]any{"hours": in.Hours, "amount": in.Amount, "overQuota": over}, true); err != nil {
			return err
		}
		if err := addEvent(ctx, tx, t.ID, a.UserID, "status_changed", map[string]any{"status": t.Status}, map[string]any{"status": "awaiting_approval"}, true); err != nil {
			return err
		}
		return notify.Emit(ctx, tx, notify.Event{Type: notify.StatusChanged, TicketID: t.ID, ActorID: a.UserID,
			OldStatus: t.Status, NewStatus: "awaiting_approval", Excerpt: in.Note})
	})
}

// Decide: hanya Admin Klien yang menyetujui atau menolak estimasi.
func (s PgStore) Decide(ctx context.Context, a Actor, ticketNo string, in ApprovalInput) error {
	if !a.IsClientAdmin() {
		return ErrForbidden
	}
	note := strings.TrimSpace(in.Note)
	if utf8.RuneCountInString(note) > 2000 {
		return FieldErrors{"note": "Catatan terlalu panjang"}
	}
	if in.Decision != "approve" && in.Decision != "reject" {
		return FieldErrors{"decision": "Pilih setujui atau tolak"}
	}
	if in.Decision == "reject" && note == "" {
		return FieldErrors{"note": "Tuliskan alasan penolakan"}
	}
	return pgx.BeginFunc(ctx, s.DB, func(tx pgx.Tx) error {
		t, err := lockTicket(ctx, tx, a, ticketNo)
		if err != nil {
			return err
		}
		if t.Status != "awaiting_approval" {
			return ErrTransition
		}
		terms, err := termsOf(ctx, tx, t.ID)
		if err != nil {
			return err
		}
		decision, to, reason := "approved", "in_progress", ""
		if in.Decision == "reject" {
			decision, to, reason = "rejected", "cancelled", "rejected"
		}
		var hours float64
		var counts bool
		err = tx.QueryRow(ctx, `
			UPDATE tickets SET approval_decision = $2, approved_by = $3, approved_at = now(), approval_note = $4,
			       status = $5, waiting_since = NULL, updated_at = now(), last_public_activity_at = now(),
			       close_reason = $6::text, closed_by = CASE WHEN $6::text IS NULL THEN NULL ELSE $3::uuid END,
			       resolved_at = NULL
			WHERE id = $1
			RETURNING COALESCE(estimate_hours, 0)::float8, counts_against_quota`,
			t.ID, decision, a.UserID, nullable(note), to, nullable(reason)).Scan(&hours, &counts)
		if err != nil {
			return err
		}
		if note != "" {
			if _, err := tx.Exec(ctx, `INSERT INTO ticket_messages (ticket_id, author_id, visibility, body) VALUES ($1, $2, 'public', $3)`,
				t.ID, a.UserID, note); err != nil {
				return err
			}
		}
		if err := sla.Transition(ctx, tx, t.ID, t.Status, to, time.Now()); err != nil {
			return err
		}
		if err := addEvent(ctx, tx, t.ID, a.UserID, decision, nil, map[string]any{"decision": decision}, true); err != nil {
			return err
		}
		newVal := map[string]any{"status": to}
		if reason != "" {
			newVal["reason"] = reason
		}
		if err := addEvent(ctx, tx, t.ID, a.UserID, "status_changed", map[string]any{"status": t.Status}, newVal, true); err != nil {
			return err
		}
		if err := notify.Emit(ctx, tx, notify.Event{Type: notify.StatusChanged, TicketID: t.ID, ActorID: a.UserID,
			OldStatus: t.Status, NewStatus: to, Excerpt: note}); err != nil {
			return err
		}
		if decision == "approved" && counts && terms.Mode == "quota" {
			// terms dibaca sebelum persetujuan ini tercatat.
			after := terms
			after.Used += terms.cost(hours)
			return quotaCheck(ctx, tx, t.ID, after, terms.Used)
		}
		return nil
	})
}

// quotaCheck memberi tahu Admin Klien dan Super Admin saat sisa kuota baru turun ke ≤ 20% atau habis.
// terms.Used = pemakaian setelah persetujuan; before = pemakaian sebelumnya.
func quotaCheck(ctx context.Context, tx pgx.Tx, ticketID string, terms contractTerms, before float64) error {
	if terms.QuotaAmount <= 0 {
		return nil
	}
	low := terms.QuotaAmount * 0.8
	crossedLow := before < low && terms.Used >= low
	crossedOut := before < terms.QuotaAmount && terms.Used >= terms.QuotaAmount
	if !crossedLow && !crossedOut {
		return nil
	}
	admins, err := notify.ClientAdmins(ctx, tx, ticketID)
	if err != nil {
		return err
	}
	supers, err := notify.SuperAdmins(ctx, tx)
	if err != nil {
		return err
	}
	var product string
	if err := tx.QueryRow(ctx, `
		SELECT p.name FROM tickets t JOIN client_products cp ON cp.id = t.client_product_id JOIN products p ON p.id = cp.product_id
		WHERE t.id = $1`, ticketID).Scan(&product); err != nil {
		return err
	}
	return notify.Direct(ctx, tx, notify.QuotaLow, ticketID, append(admins, supers...),
		notify.Payload{Org: product, Used: terms.Used, Total: terms.QuotaAmount, Unit: terms.QuotaUnit})
}

// loadEstimate mengisi d.Estimate dan izin estimasi/persetujuan yang bergantung pada kontrak.
func loadEstimate(ctx context.Context, db DBTX, a Actor, d *Detail) error {
	var e Estimate
	var hours *float64
	var at *time.Time
	var byID, byName, byType, decID, decName, decType *string
	err := db.QueryRow(ctx, `
		SELECT t.estimate_hours::float8, t.estimate_amount, t.estimate_note, t.counts_against_quota, t.over_quota, t.estimated_at,
		       eb.id::text, eb.name, eb.user_type, t.approval_decision, t.approved_at, ab.id::text, ab.name, ab.user_type, t.approval_note
		FROM tickets t LEFT JOIN users eb ON eb.id = t.estimated_by LEFT JOIN users ab ON ab.id = t.approved_by
		WHERE t.id = $1`, d.ID).Scan(&hours, &e.Amount, &e.Note, &e.CountsAgainstQuota, &e.OverQuota, &at,
		&byID, &byName, &byType, &e.Decision, &e.DecidedAt, &decID, &decName, &decType, &e.DecisionNote)
	if err != nil {
		return err
	}
	if at != nil && hours != nil {
		e.Hours, e.EstimatedAt = *hours, *at
		e.EstimatedBy = person(a, byID, byName, byType, nil)
		e.DecidedBy = person(a, decID, decName, decType, nil)
		d.Estimate = &e
	}
	terms, err := termsOf(ctx, db, d.ID)
	if err != nil {
		return err
	}
	d.RevisionMode = terms.Mode
	if a.Internal && d.Status == "estimating" {
		d.Permissions.Estimate = true
		d.Permissions.SkipEstimate = terms.Mode == "free"
	}
	d.Permissions.Approve = a.IsClientAdmin() && d.Status == "awaiting_approval"
	if !d.Permissions.SkipEstimate {
		d.Permissions.Transitions = without(d.Permissions.Transitions, "in_progress", d.Status == "estimating")
	}
	return nil
}

func without(list []string, s string, when bool) []string {
	if !when {
		return list
	}
	out := list[:0:0]
	for _, v := range list {
		if v != s {
			out = append(out, v)
		}
	}
	return out
}

// checkSkipEstimate: Estimasi → Dikerjakan tanpa estimasi hanya untuk kontrak mode gratis, dengan alasan.
func checkSkipEstimate(ctx context.Context, tx pgx.Tx, ticketID, note string) error {
	terms, err := termsOf(ctx, tx, ticketID)
	if err != nil {
		return err
	}
	if terms.Mode != "free" {
		return FieldErrors{"note": "Estimasi hanya boleh dilewati untuk kontrak mode gratis. Kirim estimasi untuk disetujui klien."}
	}
	if note == "" {
		return FieldErrors{"note": "Tuliskan alasan melewati estimasi"}
	}
	return nil
}

// ---------- handler ----------

func (h *Handler) submitEstimate(c *fiber.Ctx) error {
	var in EstimateInput
	if err := c.BodyParser(&in); err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "Format data tidak dikenali")
	}
	if err := h.Ext.SubmitEstimate(c.UserContext(), h.actor(c), c.Params("no"), in); err != nil {
		return h.fail(c, err)
	}
	return c.SendStatus(fiber.StatusNoContent)
}

func (h *Handler) decide(c *fiber.Ctx) error {
	var in ApprovalInput
	if err := c.BodyParser(&in); err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "Format data tidak dikenali")
	}
	if err := h.Ext.Decide(c.UserContext(), h.actor(c), c.Params("no"), in); err != nil {
		return h.fail(c, err)
	}
	return c.SendStatus(fiber.StatusNoContent)
}
