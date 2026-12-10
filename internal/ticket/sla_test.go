package ticket

import (
	"context"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"helpdesk-api/internal/sweep"
)

// withContract memberi cpA kontrak aktif dengan paket SLA 24 jam (jam dinding) supaya hasil tidak bergantung jam tes.
func withContract(t *testing.T, tx pgx.Tx, cp string, mode string) (policyID, contractID string) {
	t.Helper()
	cal := one(t, tx, `SELECT id FROM business_calendars ORDER BY created_at, id LIMIT 1`)
	policyID = one(t, tx, `INSERT INTO sla_policies (name, calendar_id) VALUES ('SLA Uji Tiket', $1) RETURNING id`, cal)
	mustExec(t, tx, `
		INSERT INTO sla_targets (sla_policy_id, priority, first_response_minutes, resolution_minutes, around_the_clock)
		SELECT $1, p, 60, 240, true FROM unnest(ARRAY['low','medium','high','urgent']) p`, policyID)
	switch mode {
	case "quota":
		contractID = one(t, tx, `
			INSERT INTO contracts (client_product_id, kind, starts_on, ends_on, sla_policy_id, revision_mode, quota_unit, quota_amount, quota_period)
			VALUES ($1, 'maintenance', app_today() - 10, app_today() + 10, $2, 'quota', 'ticket', 5, 'monthly') RETURNING id`, cp, policyID)
	case "paid":
		contractID = one(t, tx, `
			INSERT INTO contracts (client_product_id, kind, starts_on, ends_on, sla_policy_id, revision_mode, rate_amount, rate_unit)
			VALUES ($1, 'maintenance', app_today() - 10, app_today() + 10, $2, 'paid', 150000, 'hour') RETURNING id`, cp, policyID)
	default:
		contractID = one(t, tx, `
			INSERT INTO contracts (client_product_id, kind, starts_on, ends_on, sla_policy_id, revision_mode)
			VALUES ($1, 'warranty', app_today() - 10, app_today() + 10, $2, $3) RETURNING id`, cp, policyID, mode)
	}
	return policyID, contractID
}

func countNotif(t *testing.T, tx pgx.Tx, userID, event string) int {
	t.Helper()
	var n int
	if err := tx.QueryRow(context.Background(), `SELECT count(*) FROM notifications WHERE user_id = $1 AND event_type = $2`, userID, event).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestSLATiket(t *testing.T) {
	tx := testTx(t)
	ctx := context.Background()
	s := seedData(t, tx)
	st := PgStore{DB: tx}
	_, contractID := withContract(t, tx, s.cpA, "free")

	no, err := st.Create(ctx, s.memberA, bug(s.cpA))
	if err != nil {
		t.Fatal(err)
	}
	d, err := st.Get(ctx, s.dev, no)
	if err != nil {
		t.Fatal(err)
	}
	if d.SLA == nil || d.SLA.State != "ok" || d.SLA.Target != "first_response" || d.OutOfContract {
		t.Fatalf("SLA awal: %+v out=%v", d.SLA, d.OutOfContract)
	}
	if got := d.SLA.FirstResponseDueAt.Sub(d.CreatedAt); got < 59*time.Minute || got > 61*time.Minute {
		t.Fatalf("tenggat respons pertama: %v", got)
	}
	resDue := d.SLA.ResolutionDueAt
	if c, _ := st.Get(ctx, s.memberA, no); c.SLA != nil || c.Contract != nil {
		t.Fatal("anggota klien tidak melihat SLA/kontrak")
	}
	if c, _ := st.Get(ctx, s.adminA, no); c.Contract == nil || c.Contract.Kind != "warranty" {
		t.Fatal("Admin Klien melihat kontraknya")
	}
	var cid string
	_ = tx.QueryRow(ctx, `SELECT contract_id FROM tickets WHERE ticket_no = $1`, no).Scan(&cid)
	if cid != contractID {
		t.Fatalf("tiket tidak tertaut kontrak aktif: %q", cid)
	}

	// Tiket tanpa kontrak: di luar kontrak, tanpa SLA.
	other, _ := st.Create(ctx, s.adminA, bug(s.cpA2))
	if o, _ := st.Get(ctx, s.dev, other); !o.OutOfContract || o.SLA != nil {
		t.Fatalf("tiket di luar kontrak: out=%v sla=%+v", o.OutOfContract, o.SLA)
	}

	// Balasan publik developer = respons pertama; Butuh Info menjeda jam SLA.
	if err := st.Assign(ctx, s.superAdmin, no, &s.dev.UserID); err != nil {
		t.Fatal(err)
	}
	if err := st.ChangeStatus(ctx, s.dev, no, StatusInput{Status: "need_info", Note: "Printer merek apa?"}); err != nil {
		t.Fatal(err)
	}
	d, _ = st.Get(ctx, s.dev, no)
	if d.SLA.FirstRespondedAt == nil || d.SLA.State != "paused" || d.SLA.Target != "resolution" {
		t.Fatalf("setelah Butuh Info: %+v", d.SLA)
	}
	// Seolah dijeda 30 menit, lalu klien menjawab: tenggat penyelesaian bergeser 30 menit.
	mustExec(t, tx, `UPDATE ticket_sla SET paused_at = paused_at - interval '30 minutes' WHERE ticket_id = $1`, d.ID)
	if err := st.AddMessage(ctx, s.memberA, no, MessageInput{Body: "Epson TM-T82"}); err != nil {
		t.Fatal(err)
	}
	d, _ = st.Get(ctx, s.dev, no)
	if shift := d.SLA.ResolutionDueAt.Sub(resDue); d.SLA.State != "ok" || shift < 29*time.Minute || shift > 31*time.Minute {
		t.Fatalf("lanjut setelah jeda: state=%s geser=%v", d.SLA.State, shift)
	}

	// Ubah prioritas: target dihitung ulang dari paket yang sama.
	mustExec(t, tx, `UPDATE sla_targets SET resolution_minutes = 600 WHERE sla_policy_id = (SELECT sla_policy_id FROM ticket_sla WHERE ticket_id = $1) AND priority = 'urgent'`, d.ID)
	if err := st.SetPriority(ctx, s.dev, no, "urgent"); err != nil {
		t.Fatal(err)
	}
	if d2, _ := st.Get(ctx, s.dev, no); d2.SLA.ResolutionMinutes != 600 || !d2.SLA.ResolutionDueAt.After(d.SLA.ResolutionDueAt) {
		t.Fatalf("prioritas baru: %+v", d2.SLA)
	}

	// Pemeriksa berkala: 80% terlewati → peringatan; tenggat lewat → pelanggaran (sekali saja).
	mustExec(t, tx, `UPDATE ticket_sla SET resolution_warn_at = now() - interval '1 minute' WHERE ticket_id = $1`, d.ID)
	run := func(task func(context.Context, pgx.Tx, time.Time) error) {
		t.Helper()
		if err := task(ctx, tx, time.Now()); err != nil {
			t.Fatal(err)
		}
	}
	run(sweep.SLAChecks)
	run(sweep.SLAChecks)
	if n := countNotif(t, tx, s.dev.UserID, "sla_warning"); n != 1 {
		t.Fatalf("peringatan SLA ke assignee: %d", n)
	}
	if n := countNotif(t, tx, s.superAdmin.UserID, "sla_warning"); n != 1 {
		t.Fatalf("peringatan SLA ke Super Admin: %d", n)
	}
	mustExec(t, tx, `UPDATE ticket_sla SET resolution_due_at = now() - interval '1 minute' WHERE ticket_id = $1`, d.ID)
	run(sweep.SLAChecks)
	d, _ = st.Get(ctx, s.dev, no)
	if d.SLA.State != "breached" || !d.SLA.ResolutionBreached || countNotif(t, tx, s.dev.UserID, "sla_warning") != 2 {
		t.Fatalf("pelanggaran SLA: %+v", d.SLA)
	}

	// Selesai → dinilai terlewat.
	if err := st.ChangeStatus(ctx, s.dev, no, StatusInput{Status: "resolved"}); err != nil {
		t.Fatal(err)
	}
	if d, _ = st.Get(ctx, s.dev, no); d.SLA.State != "missed" {
		t.Fatalf("SLA setelah selesai: %s", d.SLA.State)
	}
}

func TestBalasanLuarJamKerja(t *testing.T) {
	tx := testTx(t)
	ctx := context.Background()
	s := seedData(t, tx)
	st := PgStore{DB: tx}
	mustExec(t, tx, `UPDATE app_settings SET value = 'true' WHERE key = 'auto.out_of_hours_reply'`)
	// Kalender utama tanpa jam kerja sama sekali = selalu buka; jadi pakai jam kerja yang mustahil (Minggu 00:00–00:01)
	// kecuali saat itu, supaya tes selalu "di luar jam kerja".
	cal := one(t, tx, `SELECT id FROM business_calendars ORDER BY created_at, id LIMIT 1`)
	mustExec(t, tx, `DELETE FROM business_hours WHERE calendar_id = $1`, cal)
	mustExec(t, tx, `INSERT INTO business_hours (calendar_id, weekday, opens_at, closes_at) VALUES ($1, 7, '00:00', '00:01')`, cal)

	no, err := st.Create(ctx, s.memberA, bug(s.cpA))
	if err != nil {
		t.Fatal(err)
	}
	d, _ := st.Get(ctx, s.memberA, no)
	if !d.OutOfHours || len(d.Messages) != 1 || d.Messages[0].Kind != "auto_reply" {
		t.Fatalf("balasan otomatis: out=%v %+v", d.OutOfHours, d.Messages)
	}
	// Tiket buatan tim internal tidak dibalas otomatis.
	no2, _ := st.Create(ctx, s.dev, bug(s.cpA))
	if d2, _ := st.Get(ctx, s.dev, no2); len(d2.Messages) != 0 {
		t.Fatal("tiket internal tidak perlu balasan otomatis")
	}
}

func TestAturanOtomatis(t *testing.T) {
	tx := testTx(t)
	ctx := context.Background()
	s := seedData(t, tx)
	st := PgStore{DB: tx}
	now := time.Now()

	waiting, _ := st.Create(ctx, s.memberA, bug(s.cpA))
	uat, _ := st.Create(ctx, s.memberA, bug(s.cpA))
	if err := st.ChangeStatus(ctx, s.dev, waiting, StatusInput{Status: "need_info", Note: "Mohon screenshot"}); err != nil {
		t.Fatal(err)
	}
	for _, to := range []string{"in_progress", "ready_for_uat"} {
		if err := st.ChangeStatus(ctx, s.dev, uat, StatusInput{Status: to}); err != nil {
			t.Fatal(err)
		}
	}

	// Pengingat: 3 hari kalender lalu (≥ 2 hari kerja bila tidak melewati akhir pekan panjang): pakai 6 hari supaya pasti.
	mustExec(t, tx, `UPDATE tickets SET waiting_since = now() - interval '6 days' WHERE ticket_no = $1`, waiting)
	for range 2 {
		if err := sweep.NeedInfoReminders(ctx, tx, now); err != nil {
			t.Fatal(err)
		}
	}
	if n := countNotif(t, tx, s.memberA.UserID, "reminder"); n != 1 {
		t.Fatalf("pengingat Butuh Info: %d", n)
	}

	// Tutup otomatis: Butuh Info 8 hari, Siap UAT 6 hari.
	mustExec(t, tx, `UPDATE tickets SET waiting_since = now() - interval '8 days' WHERE ticket_no = $1`, waiting)
	mustExec(t, tx, `UPDATE tickets SET waiting_since = now() - interval '6 days' WHERE ticket_no = $1`, uat)
	if err := sweep.AutoClose(ctx, tx, now); err != nil {
		t.Fatal(err)
	}
	for no, reason := range map[string]string{waiting: "auto_need_info", uat: "auto_uat"} {
		d, _ := st.Get(ctx, s.memberA, no)
		if d.Status != "resolved" || d.CloseReason == nil || *d.CloseReason != reason {
			t.Fatalf("%s: %s %v", no, d.Status, d.CloseReason)
		}
	}
	if n := countNotif(t, tx, s.memberA.UserID, "auto_closed"); n != 2 {
		t.Fatalf("notifikasi tutup otomatis: %d", n)
	}
}

func TestPengingatKontrak(t *testing.T) {
	tx := testTx(t)
	ctx := context.Background()
	s := seedData(t, tx)
	// Berakhir 10 hari lagi: hanya pengingat 30 hari; 5 hari lagi: pengingat 7 hari menyusul.
	c := one(t, tx, `INSERT INTO contracts (client_product_id, kind, starts_on, ends_on) VALUES ($1, 'warranty', app_today() - 30, app_today() + 10) RETURNING id`, s.cpA)
	// Kontrak dengan lanjutan tidak diingatkan.
	mustExec(t, tx, `INSERT INTO contracts (client_product_id, kind, starts_on, ends_on) VALUES ($1, 'warranty', app_today() - 30, app_today() + 3)`, s.cpA2)
	mustExec(t, tx, `INSERT INTO contracts (client_product_id, kind, starts_on, ends_on) VALUES ($1, 'maintenance', app_today() + 4, app_today() + 300)`, s.cpA2)

	for range 2 {
		if err := sweep.ContractReminders(ctx, tx, time.Now()); err != nil {
			t.Fatal(err)
		}
	}
	if n := countNotif(t, tx, s.superAdmin.UserID, "contract_expiring"); n != 1 {
		t.Fatalf("pengingat 30 hari: %d", n)
	}
	mustExec(t, tx, `UPDATE contracts SET ends_on = app_today() + 5 WHERE id = $1`, c)
	if err := sweep.ContractReminders(ctx, tx, time.Now()); err != nil {
		t.Fatal(err)
	}
	if n := countNotif(t, tx, s.superAdmin.UserID, "contract_expiring"); n != 2 {
		t.Fatalf("pengingat 7 hari: %d", n)
	}
	if n := countNotif(t, tx, s.dev.UserID, "contract_expiring"); n != 0 {
		t.Fatal("developer tidak menerima pengingat kontrak")
	}
}
