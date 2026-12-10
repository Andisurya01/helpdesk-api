package ticket

import (
	"context"
	"errors"
	"slices"
	"testing"
)

func TestKanbanDanBebanKerja(t *testing.T) {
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
	t1 := create(s.memberA, s.cpA) // dikerjakan dev, prioritas tinggi
	t2 := create(s.memberA, s.cpA) // baru, belum di-assign
	t3 := create(s.adminB, s.cpB)  // PT lain, dipegang devB
	t4 := create(s.memberA, s.cpA) // selesai 10 hari lalu: tidak tampil
	t5 := create(s.memberA, s.cpA) // selesai hari ini: kolom Selesai
	t6 := create(s.memberA, s.cpA) // dibatalkan: tidak tampil
	mustExec(t, tx, `UPDATE tickets SET status = 'in_progress', priority = 'high', assignee_id = $2 WHERE ticket_no = $1`, t1, s.dev.UserID)
	mustExec(t, tx, `UPDATE tickets SET assignee_id = $2 WHERE ticket_no = $1`, t3, s.devB.UserID)
	mustExec(t, tx, `UPDATE tickets SET status = 'resolved', close_reason = 'developer_resolved', resolved_at = now() - interval '10 days' WHERE ticket_no = $1`, t4)
	mustExec(t, tx, `UPDATE tickets SET status = 'resolved', close_reason = 'developer_resolved', resolved_at = now(), assignee_id = $2 WHERE ticket_no = $1`, t5, s.dev.UserID)
	mustExec(t, tx, `UPDATE tickets SET status = 'cancelled', close_reason = 'invalid', resolved_at = now() WHERE ticket_no = $1`, t6)

	nos := func(b *Board) []string {
		out := []string{}
		for _, it := range b.Items {
			out = append(out, it.TicketNo)
		}
		slices.Sort(out)
		return out
	}
	want := func(xs ...string) []string { slices.Sort(xs); return xs }

	sa, err := st.Board(ctx, s.superAdmin, BoardFilter{})
	if err != nil {
		t.Fatal(err)
	}
	if got := nos(sa); !slices.Equal(got, want(t1, t2, t3, t5)) {
		t.Fatalf("kartu Super Admin: %v", got)
	}
	if sa.Items[0].TicketNo != t1 {
		t.Fatalf("prioritas tinggi harus paling atas: %v", sa.Items[0].TicketNo)
	}
	if !slices.Contains(sa.Transitions["new"], "triage") || slices.Contains(sa.Transitions["estimating"], "awaiting_approval") {
		t.Fatalf("transisi: %v", sa.Transitions)
	}
	if len(sa.Orgs) != 2 || len(sa.Assignees) != 2 {
		t.Fatalf("pilihan filter Super Admin: orgs %v assignees %v", sa.Orgs, sa.Assignees)
	}
	var orgB string
	for _, it := range sa.Items {
		if it.TicketNo == t3 {
			orgB = it.OrgID
		}
	}
	onlyB, err := st.Board(ctx, s.superAdmin, BoardFilter{OrgID: orgB})
	if err != nil {
		t.Fatal(err)
	}
	if got := nos(onlyB); !slices.Equal(got, []string{t3}) {
		t.Fatalf("filter PT: %v", got)
	}
	byDevB, err := st.Board(ctx, s.superAdmin, BoardFilter{Assignee: s.devB.UserID})
	if err != nil {
		t.Fatal(err)
	}
	if got := nos(byDevB); !slices.Equal(got, []string{t3}) {
		t.Fatalf("filter assignee: %v", got)
	}

	// Developer: hanya PT yang ditugaskan, termasuk filter tiket saya / belum di-assign.
	dev, err := st.Board(ctx, s.dev, BoardFilter{})
	if err != nil {
		t.Fatal(err)
	}
	if got := nos(dev); !slices.Equal(got, want(t1, t2, t5)) || len(dev.Orgs) != 1 {
		t.Fatalf("developer melihat di luar aksesnya: %v %v", got, dev.Orgs)
	}
	mine, err := st.Board(ctx, s.dev, BoardFilter{Assignee: "me"})
	if err != nil {
		t.Fatal(err)
	}
	if got := nos(mine); !slices.Equal(got, want(t1, t5)) {
		t.Fatalf("tiket saya: %v", got)
	}
	none, err := st.Board(ctx, s.dev, BoardFilter{Assignee: "none", ProductID: dev.Items[0].ProductID})
	if err != nil {
		t.Fatal(err)
	}
	if got := nos(none); !slices.Equal(got, []string{t2}) {
		t.Fatalf("belum di-assign: %v", got)
	}
	if _, err := st.Board(ctx, s.adminA, BoardFilter{}); !errors.Is(err, ErrForbidden) {
		t.Fatalf("klien membuka Kanban: %v", err)
	}

	// Beban kerja.
	w, err := st.Workload(ctx, s.superAdmin, "")
	if err != nil {
		t.Fatal(err)
	}
	row := func(w *Workload, id string) *WorkloadEntry {
		for i := range w.Rows {
			if w.Rows[i].UserID == id {
				return &w.Rows[i]
			}
		}
		return nil
	}
	if w.Total != 3 || w.Unassigned.Total != 1 || w.Unassigned.ByStatus["new"] != 1 {
		t.Fatalf("total/belum di-assign: %+v", w)
	}
	if r := row(w, s.dev.UserID); r == nil || r.Total != 1 || r.ByStatus["in_progress"] != 1 || r.ByPriority["high"] != 1 {
		t.Fatalf("baris dev: %+v", r)
	}
	if r := row(w, s.devB.UserID); r == nil || r.Total != 1 {
		t.Fatalf("baris devB: %+v", r)
	}
	if r := row(w, s.superAdmin.UserID); r == nil || r.Total != 0 {
		t.Fatalf("Super Admin tanpa tiket harus tetap tampil: %+v", r)
	}
	if w.Rows[0].Total < w.Rows[len(w.Rows)-1].Total {
		t.Fatalf("urutan terberat di atas: %+v", w.Rows)
	}
	wb, err := st.Workload(ctx, s.superAdmin, orgB)
	if err != nil {
		t.Fatal(err)
	}
	if wb.Total != 1 || wb.Unassigned.Total != 0 || len(wb.OrgOptions) != 2 {
		t.Fatalf("beban kerja filter PT: %+v", wb)
	}

	wd, err := st.Workload(ctx, s.dev, "")
	if err != nil {
		t.Fatal(err)
	}
	if wd.Total != 2 || row(wd, s.devB.UserID) != nil || row(wd, s.superAdmin.UserID) != nil || len(wd.OrgOptions) != 1 {
		t.Fatalf("beban kerja developer: %+v", wd)
	}
	if _, err := st.Workload(ctx, s.memberA, ""); !errors.Is(err, ErrForbidden) {
		t.Fatalf("klien membuka beban kerja: %v", err)
	}
}
