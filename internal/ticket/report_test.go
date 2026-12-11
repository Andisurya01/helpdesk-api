package ticket

import (
	"context"
	"errors"
	"strings"
	"testing"
)

func TestLaporanBulanan(t *testing.T) {
	tx := testTx(t)
	ctx := context.Background()
	st := PgStore{DB: tx}
	s := seedData(t, tx)

	create := func(a Actor, cp string) string {
		t.Helper()
		no, err := st.Create(ctx, a, bug(cp))
		if err != nil {
			t.Fatal(err)
		}
		return no
	}
	t1 := create(s.memberA, s.cpA) // Maret: masuk, dibalas, selesai sehari kemudian
	t2 := create(s.adminA, s.cpA2) // Maret: masuk, masih terbuka
	t3 := create(s.memberA, s.cpA) // Februari, selesai April → terbuka sepanjang Maret
	t4 := create(s.memberA, s.cpA) // Januari, selesai Januari → bukan riwayat Maret
	t5 := create(s.adminB, s.cpB)  // PT lain
	orgB := one(t, tx, `SELECT organization_id::text FROM tickets WHERE ticket_no = $1`, t5)

	mustExec(t, tx, `UPDATE tickets SET created_at = '2025-03-05 09:00+07', status = 'resolved', close_reason = 'developer_resolved',
		resolved_at = '2025-03-06 09:00+07', assignee_id = $2 WHERE ticket_no = $1`, t1, s.dev.UserID)
	mustExec(t, tx, `UPDATE ticket_messages SET created_at = '2025-03-05 09:00+07' WHERE ticket_id = (SELECT id FROM tickets WHERE ticket_no = $1)`, t1)
	if err := st.AddMessage(ctx, s.superAdmin, t1, MessageInput{Body: "Sedang kami cek"}); err != nil {
		t.Fatal(err)
	}
	mustExec(t, tx, `UPDATE ticket_messages m SET created_at = '2025-03-05 11:00+07' FROM users u
		WHERE u.id = m.author_id AND u.user_type = 'internal' AND m.ticket_id = (SELECT id FROM tickets WHERE ticket_no = $1)`, t1)
	mustExec(t, tx, `UPDATE tickets SET created_at = '2025-03-20 10:00+07', type = 'feature', priority = 'high', title = '=1+1' WHERE ticket_no = $1`, t2)
	mustExec(t, tx, `UPDATE tickets SET created_at = '2025-02-10 10:00+07', status = 'resolved', close_reason = 'developer_resolved', resolved_at = '2025-04-02 10:00+07' WHERE ticket_no = $1`, t3)
	mustExec(t, tx, `UPDATE tickets SET created_at = '2025-01-01 10:00+07', status = 'resolved', close_reason = 'developer_resolved', resolved_at = '2025-01-05 10:00+07' WHERE ticket_no = $1`, t4)
	mustExec(t, tx, `UPDATE tickets SET created_at = '2025-03-10 10:00+07' WHERE ticket_no = $1`, t5)

	// Kontrak kuota bulanan 5 tiket; t1 memotong kuota bulan Maret.
	c := one(t, tx, `INSERT INTO contracts (client_product_id, kind, starts_on, ends_on, revision_mode, quota_unit, quota_amount, quota_period)
		VALUES ($1, 'maintenance', '2025-01-01', '2025-12-31', 'quota', 'ticket', 5, 'monthly') RETURNING id`, s.cpA)
	mustExec(t, tx, `UPDATE tickets SET contract_id = $2, counts_against_quota = true, estimate_amount = 500000, approval_decision = 'approved',
		approved_at = '2025-03-04 10:00+07', approved_by = $3 WHERE ticket_no = $1`, t1, c, s.adminA.UserID)
	mustExec(t, tx, `INSERT INTO time_logs (ticket_id, user_id, work_date, minutes) SELECT id, $2, '2025-03-05', 90 FROM tickets WHERE ticket_no = $1`, t1, s.dev.UserID)
	mustExec(t, tx, `INSERT INTO time_logs (ticket_id, user_id, work_date, minutes) SELECT id, $2, '2025-04-01', 30 FROM tickets WHERE ticket_no = $1`, t3, s.dev.UserID)
	mustExec(t, tx, `INSERT INTO ticket_ratings (ticket_id, user_id, value, created_at) SELECT id, $2, 'up', '2025-03-06 12:00+07' FROM tickets WHERE ticket_no = $1`, t1, s.memberA.UserID)
	rel := one(t, tx, `INSERT INTO releases (product_id, version, status, created_by)
		SELECT product_id, '1.2.0', 'released', $2 FROM client_products WHERE id = $1 RETURNING id`, s.cpA, s.superAdmin.UserID)
	mustExec(t, tx, `INSERT INTO release_deployments (release_id, client_product_id, deployed_by, deployed_at) VALUES ($1, $2, $3, '2025-03-15 10:00+07')`, rel, s.cpA, s.superAdmin.UserID)
	mustExec(t, tx, `UPDATE tickets SET release_id = $2, deployed_at = '2025-03-15 10:00+07' WHERE ticket_no = $1`, t1, rel)

	// Super Admin tanpa PT: hanya pilihan PT.
	r, err := st.MonthlyReport(ctx, s.superAdmin, ReportFilter{Month: "2025-03"})
	if err != nil {
		t.Fatal(err)
	}
	if r.Org != nil || len(r.OrgOptions) != 2 || r.Month != "2025-03" {
		t.Fatalf("tanpa PT: %+v", r)
	}
	orgA := r.OrgOptions[0].ID

	r, err = st.MonthlyReport(ctx, s.superAdmin, ReportFilter{Month: "2025-03", OrgID: orgA})
	if err != nil {
		t.Fatal(err)
	}
	sm := r.Summary
	if r.Org.Code != "TA" || len(r.Products) != 2 || sm.Created != 2 || sm.Resolved != 1 || sm.OpenAtEnd != 2 {
		t.Fatalf("ringkasan: %+v %+v", r.Org, sm)
	}
	if sm.AvgResolutionMin == nil || *sm.AvgResolutionMin != 1440 || sm.AvgFirstResponseMin == nil || *sm.AvgFirstResponseMin != 120 {
		t.Fatalf("waktu respons/penyelesaian: %v %v", sm.AvgFirstResponseMin, sm.AvgResolutionMin)
	}
	if sm.RatingUp != 1 || r.ByType["bug"] != 1 || r.ByType["feature"] != 1 || r.ByPriority["high"] != 1 || r.ByStatus["resolved"] != 1 {
		t.Fatalf("rincian: %+v %v %v %v", sm, r.ByType, r.ByPriority, r.ByStatus)
	}
	if len(r.Contracts) != 1 || r.Contracts[0].QuotaUsed == nil || *r.Contracts[0].QuotaUsed != 1 ||
		r.Contracts[0].ApprovedCount != 1 || r.Contracts[0].ApprovedAmount != 500000 {
		t.Fatalf("kontrak: %+v", r.Contracts)
	}
	if len(r.Releases) != 1 || r.Releases[0].Version != "1.2.0" {
		t.Fatalf("rilis: %+v", r.Releases)
	}
	if r.TimeMinutes == nil || *r.TimeMinutes != 90 {
		t.Fatalf("catat waktu bulan ini mau 90, dapat %v", r.TimeMinutes)
	}
	if len(r.Tickets) != 3 || r.Tickets[0].TicketNo != t3 || r.Tickets[1].TicketNo != t1 || r.Tickets[2].TicketNo != t2 {
		t.Fatalf("riwayat tiket: %+v", r.Tickets)
	}
	tk := r.Tickets[1]
	if tk.Assignee == nil || *tk.Assignee != "dev@tes.id" || tk.TimeMinutes == nil || *tk.TimeMinutes != 90 ||
		tk.Version == nil || *tk.Version != "1.2.0" || tk.Rating == nil || *tk.Rating != "up" || tk.FirstResponseAt == nil {
		t.Fatalf("baris tiket internal: %+v", tk)
	}

	// Filter produk.
	r, err = st.MonthlyReport(ctx, s.superAdmin, ReportFilter{Month: "2025-03", OrgID: orgA, ClientProductID: s.cpA2})
	if err != nil || r.ClientProductID != s.cpA2 || r.Summary.Created != 1 || len(r.Tickets) != 1 || r.Tickets[0].TicketNo != t2 || len(r.Contracts) != 0 {
		t.Fatalf("filter produk: %+v %v", r, err)
	}

	// Developer: hanya PT yang ditugaskan.
	r, err = st.MonthlyReport(ctx, s.dev, ReportFilter{Month: "2025-03"})
	if err != nil || len(r.OrgOptions) != 1 || r.OrgOptions[0].Code != "TA" {
		t.Fatalf("pilihan PT developer: %+v %v", r, err)
	}
	if _, err = st.MonthlyReport(ctx, s.dev, ReportFilter{Month: "2025-03", OrgID: orgB}); !errors.Is(err, ErrReportOrgNotFound) {
		t.Fatalf("developer membuka PT lain mau ErrReportOrgNotFound, dapat %v", err)
	}

	// Admin Klien: PT sendiri walau meminta PT lain, tanpa data internal.
	r, err = st.MonthlyReport(ctx, s.adminA, ReportFilter{Month: "2025-03", OrgID: orgB})
	if err != nil {
		t.Fatal(err)
	}
	if r.Internal || r.Org.Code != "TA" || len(r.OrgOptions) != 0 || r.TimeMinutes != nil || len(r.Tickets) != 3 || r.Summary.Created != 2 {
		t.Fatalf("laporan Admin Klien: %+v", r)
	}
	for _, tk := range r.Tickets {
		if tk.Assignee != nil || tk.TimeMinutes != nil {
			t.Fatalf("klien melihat data internal: %+v", tk)
		}
	}
	csvA, err := ReportCSV(r, "id")
	if err != nil {
		t.Fatal(err)
	}
	out := string(csvA)
	if !strings.HasPrefix(out, "\xEF\xBB\xBFNo. tiket,") || strings.Contains(out, "Developer") || strings.Contains(out, "dev@tes.id") {
		t.Fatalf("CSV klien:\n%s", out)
	}
	if !strings.Contains(out, t1+",Struk tidak tercetak,Kasir Tes,Bug,Sedang,Selesai,2025-03-05 09:00,2025-03-05 11:00,2025-03-06 09:00,,Puas,1.2.0") {
		t.Fatalf("baris CSV t1 salah:\n%s", out)
	}
	if !strings.Contains(out, ",'=1+1,") {
		t.Fatalf("judul berawalan = harus dinetralkan:\n%s", out)
	}
	if ReportFileName(r, "id") != "laporan-TA-2025-03.csv" || ReportFileName(r, "en") != "report-TA-2025-03.csv" {
		t.Fatalf("nama file: %s", ReportFileName(r, "id"))
	}

	r, _ = st.MonthlyReport(ctx, s.superAdmin, ReportFilter{Month: "2025-03", OrgID: orgA})
	csvI, err := ReportCSV(r, "en")
	if err != nil {
		t.Fatal(err)
	}
	if out := string(csvI); !strings.Contains(out, "Ticket no.,") || !strings.Contains(out, ",Satisfied,1.2.0,dev@tes.id,1.50") {
		t.Fatalf("CSV internal:\n%s", out)
	}

	// Admin PT B hanya melihat tiket PT B.
	r, err = st.MonthlyReport(ctx, s.adminB, ReportFilter{Month: "2025-03"})
	if err != nil || r.Org.Code != "TB" || len(r.Tickets) != 1 || r.Tickets[0].TicketNo != t5 {
		t.Fatalf("isolasi PT B: %+v %v", r, err)
	}

	// Kolom SLA: tiket yang masih berjalan bukan "Terpenuhi"; baru dinilai saat Selesai atau begitu lewat tenggat.
	cal := one(t, tx, `INSERT INTO business_calendars (name) VALUES ('Kalender laporan') RETURNING id`)
	pol := one(t, tx, `INSERT INTO sla_policies (name, calendar_id) VALUES ('SLA laporan', $1) RETURNING id`, cal)
	for _, no := range []string{t1, t2, t3} {
		mustExec(t, tx, `INSERT INTO ticket_sla (ticket_id, sla_policy_id, first_response_due_at, resolution_due_at)
			SELECT id, $2, now() + interval '1 hour', now() + interval '1 day' FROM tickets WHERE ticket_no = $1`, no, pol)
	}
	mustExec(t, tx, `UPDATE ticket_sla SET resolution_breached = true WHERE ticket_id = (SELECT id FROM tickets WHERE ticket_no = $1)`, t3)
	slaOf := func() string {
		t.Helper()
		r, err := st.MonthlyReport(ctx, s.adminA, ReportFilter{Month: "2025-03"})
		if err != nil {
			t.Fatal(err)
		}
		out := ""
		for _, tk := range r.Tickets { // urut: t3, t1, t2
			if tk.SLA == nil {
				out += "- "
			} else {
				out += *tk.SLA + " "
			}
		}
		return out
	}
	if got := slaOf(); got != "breached met running " {
		t.Fatalf("kolom SLA: %q", got)
	}
	r, _ = st.MonthlyReport(ctx, s.adminA, ReportFilter{Month: "2025-03"})
	if b, err := ReportCSV(r, "id"); err != nil || !strings.Contains(string(b), ",Terlewat,") || !strings.Contains(string(b), ",Terpenuhi,") || !strings.Contains(string(b), ",Berjalan,") {
		t.Fatalf("SLA di CSV: %v\n%s", err, b)
	}

	// Anggota dan Pemantau tidak mendapat laporan; bulan harus valid.
	for _, a := range []Actor{s.memberA, s.viewerA} {
		if _, err := st.MonthlyReport(ctx, a, ReportFilter{}); !errors.Is(err, ErrForbidden) {
			t.Fatalf("peran %s mau ErrForbidden, dapat %v", a.ClientRole, err)
		}
	}
	var fe FieldErrors
	if _, err := st.MonthlyReport(ctx, s.adminA, ReportFilter{Month: "2025-13"}); !errors.As(err, &fe) || fe["month"] == "" {
		t.Fatalf("bulan tidak valid: %v", err)
	}
	// Bulan kosong = bulan berjalan; tiket yang masih terbuka tetap muncul di riwayat.
	if r, err := st.MonthlyReport(ctx, s.adminA, ReportFilter{}); err != nil || len(r.Month) != 7 || r.Summary.Created != 0 ||
		len(r.Tickets) != 1 || r.Tickets[0].TicketNo != t2 {
		t.Fatalf("bulan berjalan: %+v %v", r, err)
	}
}
