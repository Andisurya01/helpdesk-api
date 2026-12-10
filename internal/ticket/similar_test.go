package ticket

import (
	"context"
	"errors"
	"testing"
)

func TestDuplikatDanTerdampak(t *testing.T) {
	tx := testTx(t)
	ctx := context.Background()
	s := seedData(t, tx)
	st := PgStore{DB: tx}

	no, _ := st.Create(ctx, s.memberA, bug(s.cpA))
	// Tiket mirip di PT lain tidak boleh terlihat.
	_, _ = st.Create(ctx, s.adminB, bug(s.cpB))

	got, err := st.Similar(ctx, s.adminA, s.cpA, "struk tidak tercetak di kasir")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].TicketNo != no || got[0].Mine || got[0].Affected {
		t.Fatalf("tiket serupa: %+v", got)
	}
	if got, _ := st.Similar(ctx, s.adminA, s.cpA, "abc"); len(got) != 0 {
		t.Fatal("kata kunci terlalu pendek tidak dicari")
	}
	if got, _ := st.Similar(ctx, s.adminA, s.cpA2, "struk tidak tercetak"); len(got) != 0 {
		t.Fatal("produk lain tidak ikut")
	}

	// Saya juga mengalami: sekali saja, pelapor tidak dihitung, Pemantau tidak bisa.
	if d, _ := st.Get(ctx, s.adminA, no); !d.Permissions.Affected {
		t.Fatal("Admin Klien bisa menandai terdampak")
	}
	if err := st.MarkAffected(ctx, s.adminA, no); err != nil {
		t.Fatal(err)
	}
	if err := st.MarkAffected(ctx, s.adminA, no); err != nil {
		t.Fatal(err)
	}
	if err := st.MarkAffected(ctx, s.memberA, no); err != nil {
		t.Fatal(err)
	}
	if err := st.MarkAffected(ctx, s.viewerA, no); !errors.Is(err, ErrForbidden) {
		t.Fatalf("Pemantau: %v", err)
	}
	if err := st.MarkAffected(ctx, s.adminB, no); !errors.Is(err, ErrNotFound) {
		t.Fatalf("PT lain: %v", err)
	}
	d, _ := st.Get(ctx, s.adminA, no)
	if d.AffectedCount != 2 || !d.MeAffected || d.Permissions.Affected {
		t.Fatalf("terdampak: count=%d me=%v perm=%v", d.AffectedCount, d.MeAffected, d.Permissions.Affected)
	}
	var src string
	if err := tx.QueryRow(ctx, `SELECT w.source FROM ticket_watchers w JOIN tickets t ON t.id = w.ticket_id WHERE t.ticket_no = $1 AND w.user_id = $2`, no, s.adminA.UserID).Scan(&src); err != nil {
		t.Fatal(err)
	}
	if src != "affected" {
		t.Fatalf("pengikut: %q", src)
	}
	if got, _ := st.Similar(ctx, s.adminA, s.cpA, "struk tidak tercetak"); len(got) != 1 || !got[0].Affected || got[0].AffectedCount != 2 {
		t.Fatalf("tanda terdampak di saran: %+v", got)
	}
}

func TestPengumumanAktif(t *testing.T) {
	tx := testTx(t)
	ctx := context.Background()
	s := seedData(t, tx)
	st := PgStore{DB: tx}

	var p1 string
	_ = tx.QueryRow(ctx, `SELECT product_id FROM client_products WHERE id = $1`, s.cpA).Scan(&p1)
	// Gangguan per produk (berlaku PT A dan PT B), info khusus PT A produk lain, maintenance minggu depan, dan yang sudah lewat.
	mustExec(t, tx, `INSERT INTO announcements (kind, product_id, title_id, title_en, created_by) VALUES ('incident', $1, 'Kasir down', 'POS down', $2)`, p1, s.superAdmin.UserID)
	mustExec(t, tx, `INSERT INTO announcements (kind, client_product_id, title_id, title_en, created_by) VALUES ('info', $1, 'Info HR', 'HR info', $2)`, s.cpA2, s.superAdmin.UserID)
	mustExec(t, tx, `INSERT INTO announcements (kind, product_id, title_id, title_en, starts_at, created_by) VALUES ('maintenance', $1, 'Upgrade', 'Upgrade', now() + interval '2 days', $2)`, p1, s.superAdmin.UserID)
	mustExec(t, tx, `INSERT INTO announcements (kind, product_id, title_id, title_en, starts_at, ends_at, created_by) VALUES ('incident', $1, 'Lama', 'Old', now() - interval '2 days', now() - interval '1 day', $2)`, p1, s.superAdmin.UserID)
	mustExec(t, tx, `INSERT INTO announcements (kind, product_id, title_id, title_en, starts_at, created_by) VALUES ('info', $1, 'Nanti', 'Later', now() + interval '2 days', $2)`, p1, s.superAdmin.UserID)

	a, err := st.ActiveAnnouncements(ctx, s.adminA, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(a) != 3 || a[0].Kind != "incident" {
		t.Fatalf("PT A: %+v", a)
	}
	// Anggota hanya punya akses ke produk Kasir.
	if m, _ := st.ActiveAnnouncements(ctx, s.memberA, ""); len(m) != 2 {
		t.Fatalf("Anggota PT A: %+v", m)
	}
	if b, _ := st.ActiveAnnouncements(ctx, s.adminB, ""); len(b) != 2 {
		t.Fatalf("PT B hanya pengumuman produk: %+v", b)
	}
	if f, _ := st.ActiveAnnouncements(ctx, s.adminA, s.cpA2); len(f) != 1 || f[0].TitleID != "Info HR" {
		t.Fatalf("filter produk klien: %+v", f)
	}
	h, err := st.ClientHome(ctx, s.memberA)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range h.Products {
		if p.Outage != (p.ID == s.cpA) {
			t.Fatalf("kartu produk %s gangguan=%v", p.Name, p.Outage)
		}
	}
}
