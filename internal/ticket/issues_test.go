package ticket

import (
	"context"
	"errors"
	"testing"
)

func TestIssueInduk(t *testing.T) {
	tx := testTx(t)
	ctx := context.Background()
	s := seedData(t, tx)
	st := PgStore{DB: tx}
	var p1, p2 string
	if err := tx.QueryRow(ctx, `SELECT (SELECT product_id FROM client_products WHERE id = $1), (SELECT product_id FROM client_products WHERE id = $2)`,
		s.cpA, s.cpA2).Scan(&p1, &p2); err != nil {
		t.Fatal(err)
	}

	// Hanya internal; produk harus terlihat.
	if _, err := st.CreateIssue(ctx, s.adminA, IssueInput{ProductID: p1, Title: "Struk dobel"}); !errors.Is(err, ErrForbidden) {
		t.Fatalf("klien membuat issue: %v", err)
	}
	_, err := st.CreateIssue(ctx, s.devB, IssueInput{ProductID: p2, Title: "Gaji salah"})
	field(t, err, "productId")
	_, err = st.CreateIssue(ctx, s.dev, IssueInput{ProductID: p1, Title: "x"})
	field(t, err, "title")
	id, err := st.CreateIssue(ctx, s.dev, IssueInput{ProductID: p1, Title: "Struk tercetak dobel"})
	if err != nil {
		t.Fatal(err)
	}
	other, _ := st.CreateIssue(ctx, s.superAdmin, IssueInput{ProductID: p2, Title: "Issue HR"})
	if p, _ := st.IssueProducts(ctx, s.devB); len(p) != 1 || p[0].ID != p1 {
		t.Fatalf("produk issue devB: %+v", p)
	}
	if l, _ := st.ListIssues(ctx, s.devB, IssueFilter{}); len(l) != 1 || l[0].ID != id {
		t.Fatalf("devB hanya melihat issue produk Kasir: %+v", l)
	}

	noA, _ := st.Create(ctx, s.memberA, bug(s.cpA))
	noB, _ := st.Create(ctx, s.adminB, bug(s.cpB))
	noA2, _ := st.Create(ctx, s.adminA, bug(s.cpA2))
	noDone, _ := st.Create(ctx, s.adminA, bug(s.cpA))
	field(t, st.LinkIssue(ctx, s.dev, id, noA2), "ticketNo")
	field(t, st.LinkIssue(ctx, s.dev, id, noB), "ticketNo") // dev tidak punya akses PT TB
	for _, c := range []struct {
		a  Actor
		no string
	}{{s.dev, noA}, {s.devB, noB}, {s.dev, noDone}} {
		if err := st.LinkIssue(ctx, c.a, id, c.no); err != nil {
			t.Fatal(err)
		}
	}
	if err := st.LinkIssue(ctx, s.dev, id, noA); err != nil {
		t.Fatalf("tautkan ulang harus diam: %v", err)
	}
	if err := st.ChangeStatus(ctx, s.dev, noDone, StatusInput{Status: "resolved"}); err != nil {
		t.Fatal(err)
	}

	// Detail tiket: issue hanya untuk internal.
	if d, _ := st.Get(ctx, s.dev, noA); d.Issue == nil || d.Issue.ID != id || !d.Permissions.Issue {
		t.Fatalf("issue di detail internal: %+v", d.Issue)
	}
	if d, _ := st.Get(ctx, s.memberA, noA); d.Issue != nil || d.Permissions.Issue || d.Permissions.Merge {
		t.Fatal("klien tidak boleh melihat issue")
	}
	for _, e := range eventsOf(t, st, s.memberA, noA) {
		if e == "issue_linked" {
			t.Fatal("kejadian issue harus internal")
		}
	}
	if d, _ := st.GetIssue(ctx, s.dev, id); d.TicketCount != 3 || len(d.Tickets) != 2 || d.HiddenCount != 1 || d.OpenCount != 2 {
		t.Fatalf("detail issue dev: count %d visible %d hidden %d open %d", d.TicketCount, len(d.Tickets), d.HiddenCount, d.OpenCount)
	}

	// Selesaikan: ditolak bila ada tiket PT yang tak terlihat; Super Admin memindah tiket terbuka ke Siap UAT.
	_, err = st.ResolveIssue(ctx, s.dev, id, ResolveIssueInput{})
	field(t, err, "issue")
	before := countNotif(t, tx, s.adminB.UserID, "status_changed")
	n, err := st.ResolveIssue(ctx, s.superAdmin, id, ResolveIssueInput{Note: "Perbaikan sudah dipasang"})
	if err != nil || n != 2 {
		t.Fatalf("resolve: %d %v", n, err)
	}
	for no, want := range map[string]string{noA: "ready_for_uat", noB: "ready_for_uat", noDone: "resolved"} {
		if d, _ := st.Get(ctx, s.superAdmin, no); d.Status != want {
			t.Fatalf("%s: mau %s, dapat %s", no, want, d.Status)
		}
	}
	if countNotif(t, tx, s.adminB.UserID, "status_changed") != before+1 {
		t.Fatal("pelapor PT TB harus dapat notifikasi")
	}
	if d, _ := st.Get(ctx, s.adminB, noB); d.Messages[len(d.Messages)-1].Body != "Perbaikan sudah dipasang" {
		t.Fatal("catatan publik tidak terkirim")
	}
	_, err = st.ResolveIssue(ctx, s.superAdmin, id, ResolveIssueInput{})
	field(t, err, "issue")
	noC, _ := st.Create(ctx, s.memberA, bug(s.cpA))
	field(t, st.LinkIssue(ctx, s.dev, id, noC), "issue")

	// Buka ulang, lepas, hapus.
	if err := st.ReopenIssue(ctx, s.dev, id); err != nil {
		t.Fatal(err)
	}
	if err := st.LinkIssue(ctx, s.dev, id, noC); err != nil {
		t.Fatal(err)
	}
	field(t, st.DeleteIssue(ctx, s.superAdmin, id), "issue")
	if err := st.UnlinkIssue(ctx, s.dev, id, noC); err != nil {
		t.Fatal(err)
	}
	if !contains(eventsOf(t, st, s.dev, noC), "issue_unlinked") {
		t.Fatal("kejadian lepas issue tidak tercatat")
	}
	if err := st.UnlinkIssue(ctx, s.dev, id, noC); !errors.Is(err, ErrNotFound) {
		t.Fatalf("lepas dua kali: %v", err)
	}
	if err := st.DeleteIssue(ctx, s.superAdmin, other); err != nil {
		t.Fatal(err)
	}
	if _, err := st.GetIssue(ctx, s.superAdmin, other); !errors.Is(err, ErrIssueNotFound) {
		t.Fatalf("issue terhapus: %v", err)
	}
}

func TestTerkaitDanGabung(t *testing.T) {
	tx := testTx(t)
	ctx := context.Background()
	s := seedData(t, tx)
	st := PgStore{DB: tx}

	main, _ := st.Create(ctx, s.adminA, bug(s.cpA))
	dup, _ := st.Create(ctx, s.memberA, bug(s.cpA))
	other, _ := st.Create(ctx, s.adminA, bug(s.cpA2))

	// Terkait.
	if err := st.AddRelated(ctx, s.memberA, main, dup); !errors.Is(err, ErrForbidden) {
		t.Fatalf("klien menautkan: %v", err)
	}
	field(t, st.AddRelated(ctx, s.dev, main, main), "ticketNo")
	field(t, st.AddRelated(ctx, s.dev, main, "ZZ-9999"), "ticketNo")
	if err := st.AddRelated(ctx, s.dev, main, other); err != nil {
		t.Fatal(err)
	}
	if err := st.AddRelated(ctx, s.dev, other, main); err != nil {
		t.Fatalf("tautan terbalik harus diam: %v", err)
	}
	if d, _ := st.Get(ctx, s.dev, other); len(d.Links) != 1 || d.Links[0].Kind != "related" || d.Links[0].TicketNo != main {
		t.Fatalf("tautan terkait: %+v", d.Links)
	}
	if err := st.RemoveRelated(ctx, s.dev, other, main); err != nil {
		t.Fatal(err)
	}
	if d, _ := st.Get(ctx, s.dev, main); len(d.Links) != 0 || !contains(eventsOf(t, st, s.dev, main), "unlinked") {
		t.Fatalf("lepas terkait: %+v", d.Links)
	}

	// Gabung.
	field(t, st.Merge(ctx, s.dev, dup, MergeInput{Into: other}), "into")
	field(t, st.Merge(ctx, s.dev, dup, MergeInput{}), "into")
	if err := st.Merge(ctx, s.dev, dup, MergeInput{Into: main, Note: "Sama dengan laporan sebelumnya"}); err != nil {
		t.Fatal(err)
	}
	d, _ := st.Get(ctx, s.memberA, dup)
	if d.Status != "cancelled" || d.CloseReason == nil || *d.CloseReason != "duplicate" || d.MergedInto == nil || d.MergedInto.TicketNo != main {
		t.Fatalf("tiket sumber: %s %v %+v", d.Status, d.CloseReason, d.MergedInto)
	}
	if !contains(eventsOf(t, st, s.memberA, dup), "merged_into") {
		t.Fatal("kejadian gabung harus terlihat klien")
	}
	m, _ := st.Get(ctx, s.memberA, main)
	if len(m.MergedFrom) != 1 || m.MergedFrom[0].TicketNo != dup || !m.Watching {
		t.Fatalf("tiket utama: %+v watching=%v", m.MergedFrom, m.Watching)
	}
	var src string
	if err := tx.QueryRow(ctx, `SELECT w.source FROM ticket_watchers w JOIN tickets t ON t.id = w.ticket_id WHERE t.ticket_no = $1 AND w.user_id = $2`,
		main, s.memberA.UserID).Scan(&src); err != nil || src != "merged" {
		t.Fatalf("sumber pengikut: %q %v", src, err)
	}
	var audits int
	_ = tx.QueryRow(ctx, `SELECT count(*) FROM audit_logs WHERE action = 'ticket.merge' AND details->>'into' = $1`, main).Scan(&audits)
	if audits != 1 {
		t.Fatal("audit ticket.merge tidak tercatat")
	}
	if err := st.Merge(ctx, s.dev, dup, MergeInput{Into: main}); !errors.Is(err, ErrTransition) {
		t.Fatalf("gabung tiket yang sudah ditutup: %v", err)
	}
	third, _ := st.Create(ctx, s.adminA, bug(s.cpA))
	field(t, st.Merge(ctx, s.dev, third, MergeInput{Into: dup}), "into")
}

func eventsOf(t *testing.T, st PgStore, a Actor, no string) []string {
	t.Helper()
	d, err := st.Get(context.Background(), a, no)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, e := range d.Events {
		out = append(out, e.Type)
	}
	return out
}
