package ticket

import (
	"context"
	"errors"
	"testing"
)

func TestDashboard(t *testing.T) {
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
	t1 := create(s.memberA, s.cpA) // dibalas tim 2 jam setelah masuk
	t2 := create(s.memberA, s.cpA) // selesai 1 hari setelah masuk
	t3 := create(s.adminA, s.cpA2) // butuh info, darurat, di-assign ke dev
	create(s.adminB, s.cpB)        // PT lain
	t5 := create(s.memberA, s.cpA) // masuk 60 hari lalu, silakan dicek
	t6 := create(s.memberA, s.cpA) // menunggu persetujuan Admin

	mustExec(t, tx, `UPDATE tickets SET created_at = now() - interval '2 hours' WHERE ticket_no = $1`, t1)
	if err := st.AddMessage(ctx, s.superAdmin, t1, MessageInput{Body: "Sedang kami cek"}); err != nil {
		t.Fatal(err)
	}
	mustExec(t, tx, `UPDATE tickets SET created_at = now() - interval '1 day', status = 'resolved', close_reason = 'developer_resolved', resolved_at = now() WHERE ticket_no = $1`, t2)
	mustExec(t, tx, `UPDATE tickets SET status = 'need_info', priority = 'urgent', assignee_id = $2 WHERE ticket_no = $1`, t3, s.dev.UserID)
	mustExec(t, tx, `UPDATE tickets SET created_at = now() - interval '60 days', status = 'ready_for_uat' WHERE ticket_no = $1`, t5)
	mustExec(t, tx, `UPDATE tickets SET status = 'awaiting_approval' WHERE ticket_no = $1`, t6)

	sa, err := st.InternalDashboard(ctx, s.superAdmin, DashboardFilter{})
	if err != nil {
		t.Fatal(err)
	}
	if sa.Period != "30d" || sa.Created != 5 || sa.Resolved != 1 || sa.Open != 5 || sa.Unassigned != 4 || sa.Urgent != 1 || sa.WaitingOnClient != 3 {
		t.Fatalf("angka Super Admin salah: %+v", sa)
	}
	if sa.AvgFirstResponseMin == nil || *sa.AvgFirstResponseMin < 119 || *sa.AvgFirstResponseMin > 121 {
		t.Fatalf("respons pertama mau ~120 menit, dapat %v", sa.AvgFirstResponseMin)
	}
	if sa.AvgResolutionMin == nil || *sa.AvgResolutionMin != 1440 {
		t.Fatalf("penyelesaian mau 1440 menit, dapat %v", sa.AvgResolutionMin)
	}
	if len(sa.Weeks) != 8 || sa.Weeks[7].Created < 4 {
		t.Fatalf("grafik mingguan: %+v", sa.Weeks)
	}
	if len(sa.Orgs) != 2 || sa.Orgs[0].Code != "TA" || sa.Orgs[0].Active != 4 || sa.Orgs[0].WaitingOnClient != 3 {
		t.Fatalf("tabel per PT: %+v", sa.Orgs)
	}
	if len(sa.Workload) != 1 || sa.Workload[0].UserID != s.dev.UserID || sa.Workload[0].ByStatus["need_info"] != 1 {
		t.Fatalf("beban kerja: %+v", sa.Workload)
	}
	if len(sa.TopProducts) == 0 || sa.TopProducts[0].ClientProductID != s.cpA || sa.TopProducts[0].Count != 3 {
		t.Fatalf("produk teratas: %+v", sa.TopProducts)
	}

	orgB := sa.Orgs[1].ID
	onlyB, err := st.InternalDashboard(ctx, s.superAdmin, DashboardFilter{OrgID: orgB, Period: "7d"})
	if err != nil {
		t.Fatal(err)
	}
	if onlyB.Period != "7d" || onlyB.Created != 1 || len(onlyB.Orgs) != 1 || len(onlyB.OrgOptions) != 2 {
		t.Fatalf("filter PT: %+v", onlyB)
	}

	// Developer: hanya PT yang ditugaskan; filter ke PT lain tidak membuka apa-apa.
	dev, err := st.InternalDashboard(ctx, s.dev, DashboardFilter{})
	if err != nil {
		t.Fatal(err)
	}
	if dev.Created != 4 || dev.Open != 4 || len(dev.Orgs) != 1 || len(dev.OrgOptions) != 1 || dev.Orgs[0].Code != "TA" {
		t.Fatalf("developer melihat di luar aksesnya: %+v", dev)
	}
	if len(dev.Workload) != 1 || dev.Workload[0].UserID != s.dev.UserID {
		t.Fatalf("developer hanya melihat bebannya sendiri: %+v", dev.Workload)
	}
	peek, _ := st.InternalDashboard(ctx, s.dev, DashboardFilter{OrgID: orgB})
	if peek.Created != 0 || peek.Open != 0 || len(peek.Orgs) != 0 {
		t.Fatalf("filter ke PT lain bocor: %+v", peek)
	}
	devB, _ := st.InternalDashboard(ctx, s.devB, DashboardFilter{})
	if devB.Created != 1 || len(devB.Workload) != 0 {
		t.Fatalf("devB: %+v", devB)
	}
	if _, err := st.InternalDashboard(ctx, s.adminA, DashboardFilter{}); !errors.Is(err, ErrForbidden) {
		t.Fatalf("klien tidak boleh membuka dashboard internal, dapat %v", err)
	}

	// Beranda klien.
	member, err := st.ClientHome(ctx, s.memberA)
	if err != nil {
		t.Fatal(err)
	}
	if len(member.Actions) != 1 || member.Actions[0].TicketNo != t5 {
		t.Fatalf("anggota: tindakan %+v", member.Actions)
	}
	if len(member.Products) != 1 || member.Products[0].Active != 3 || member.Products[0].Waiting != 2 {
		t.Fatalf("anggota: produk %+v", member.Products)
	}
	admin, _ := st.ClientHome(ctx, s.adminA)
	if len(admin.Actions) != 2 || len(admin.Products) != 2 {
		t.Fatalf("admin: %+v", admin)
	}
	viewer, _ := st.ClientHome(ctx, s.viewerA)
	if len(viewer.Actions) != 0 || len(viewer.Products) != 1 {
		t.Fatalf("pemantau: %+v", viewer)
	}
	other, _ := st.ClientHome(ctx, s.adminB)
	if len(other.Actions) != 0 || len(other.Products) != 1 || other.Products[0].Active != 1 {
		t.Fatalf("PT lain: %+v", other)
	}
	if _, err := st.ClientHome(ctx, s.superAdmin); !errors.Is(err, ErrForbidden) {
		t.Fatalf("internal tidak punya Beranda klien, dapat %v", err)
	}
}
