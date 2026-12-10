package ticket

import (
	"context"
	"errors"
	"testing"
)

func TestRilisDanChangelog(t *testing.T) {
	tx := testTx(t)
	ctx := context.Background()
	s := seedData(t, tx)
	st := PgStore{DB: tx}
	var p1, p2 string
	if err := tx.QueryRow(ctx, `SELECT (SELECT product_id FROM client_products WHERE id = $1), (SELECT product_id FROM client_products WHERE id = $2)`,
		s.cpA, s.cpA2).Scan(&p1, &p2); err != nil {
		t.Fatal(err)
	}

	// Hanya internal; produk harus terlihat; versi unik per produk.
	if _, err := st.CreateRelease(ctx, s.adminA, ReleaseInput{ProductID: p1, Version: "v1.0.0"}); !errors.Is(err, ErrForbidden) {
		t.Fatalf("klien membuat rilis: %v", err)
	}
	_, err := st.CreateRelease(ctx, s.devB, ReleaseInput{ProductID: p2, Version: "v1.0.0"})
	field(t, err, "productId")
	_, err = st.CreateRelease(ctx, s.dev, ReleaseInput{ProductID: p1, Version: "v 1"})
	field(t, err, "version")
	id, err := st.CreateRelease(ctx, s.dev, ReleaseInput{ProductID: p1, Version: "v1.4.0", NotesID: "Perbaikan struk", NotesEN: "Receipt fix"})
	if err != nil {
		t.Fatal(err)
	}
	_, err = st.CreateRelease(ctx, s.superAdmin, ReleaseInput{ProductID: p1, Version: "v1.4.0"})
	field(t, err, "version")
	hr, _ := st.CreateRelease(ctx, s.superAdmin, ReleaseInput{ProductID: p2, Version: "v2.0.0"})
	if l, err := st.ListReleases(ctx, s.devB, ReleaseFilter{}); err != nil || len(l) != 1 || l[0].ID != id {
		t.Log(err)
		t.Fatalf("devB hanya melihat rilis produk Kasir: %+v", l)
	}
	if _, err := st.GetRelease(ctx, s.devB, hr); !errors.Is(err, ErrReleaseNotFound) {
		t.Fatalf("rilis produk lain: %v", err)
	}

	noA, _ := st.Create(ctx, s.memberA, bug(s.cpA))
	noA2, _ := st.Create(ctx, s.adminA, bug(s.cpA2))
	noB, _ := st.Create(ctx, s.adminB, bug(s.cpB))
	field(t, st.AddReleaseTicket(ctx, s.dev, id, noA2), "ticketNo") // produk lain
	field(t, st.AddReleaseTicket(ctx, s.dev, id, noB), "ticketNo")  // PT yang tak terlihat dev
	if err := st.AddReleaseTicket(ctx, s.dev, id, noA); err != nil {
		t.Fatal(err)
	}
	if err := st.SetTicketRelease(ctx, s.devB, noB, id); err != nil {
		t.Fatal(err)
	}
	if err := st.SetTicketRelease(ctx, s.adminB, noB, ""); !errors.Is(err, ErrForbidden) {
		t.Fatalf("klien mengubah rilis tiket: %v", err)
	}
	if o, _ := st.ReleaseOptions(ctx, s.dev, noA); len(o) != 1 || o[0].ID != id {
		t.Fatalf("pilihan rilis: %+v", o)
	}

	// Sebelum terpasang: internal melihat rilis di detail tiket, klien tidak.
	if d, _ := st.Get(ctx, s.dev, noA); d.Release == nil || d.Release.ID != id || d.Release.DeployedAt != nil || !d.Permissions.Release {
		t.Fatalf("rilis di detail internal: %+v", d.Release)
	}
	if d, _ := st.Get(ctx, s.memberA, noA); d.Release != nil || d.Permissions.Release {
		t.Fatal("klien belum boleh melihat rilis")
	}
	if d, _ := st.GetRelease(ctx, s.dev, id); d.TicketCount != 2 || len(d.Tickets) != 1 || d.HiddenCount != 1 || len(d.Targets) != 1 {
		t.Fatalf("detail rilis dev: %+v", d)
	}

	// Pasang di PT TA.
	field2 := func(err error) { t.Helper(); field(t, err, "clientProductId") }
	_, err = st.DeployRelease(ctx, s.dev, id, s.cpB) // dev tak bisa melihat PT TB
	field2(err)
	_, err = st.DeployRelease(ctx, s.dev, id, s.cpA2) // produk lain
	field2(err)
	beforeMember := countNotif(t, tx, s.memberA.UserID, "release_deployed")
	res, err := st.DeployRelease(ctx, s.dev, id, s.cpA)
	if err != nil || res.Tickets != 1 {
		t.Fatalf("pasang: %+v %v", res, err)
	}
	_, err = st.DeployRelease(ctx, s.dev, id, s.cpA)
	field2(err)
	if countNotif(t, tx, s.memberA.UserID, "release_deployed") != beforeMember+1 || countNotif(t, tx, s.adminA.UserID, "release_deployed") != 1 {
		t.Fatal("pelapor dan Admin Klien PT TA harus mendapat notifikasi")
	}
	if countNotif(t, tx, s.adminB.UserID, "release_deployed") != 0 || countNotif(t, tx, s.viewerA.UserID, "release_deployed") != 0 {
		t.Fatal("PT lain dan klien yang bukan pelapor tidak mendapat notifikasi")
	}
	var installed, status string
	if err := tx.QueryRow(ctx, `SELECT cp.installed_version, r.status FROM client_products cp, releases r WHERE cp.id = $1 AND r.id = $2`, s.cpA, id).
		Scan(&installed, &status); err != nil || installed != "v1.4.0" || status != "released" {
		t.Fatalf("versi terpasang %q status %q %v", installed, status, err)
	}
	var auditN int
	_ = tx.QueryRow(ctx, `SELECT count(*) FROM audit_logs WHERE action = 'release.deploy' AND target_id = $1`, id).Scan(&auditN)
	if auditN != 1 {
		t.Fatalf("audit pasang: %d", auditN)
	}

	// Setelah terpasang: klien melihat versinya; tiket PT TB belum terpasang.
	if d, _ := st.Get(ctx, s.memberA, noA); d.Release == nil || d.Release.Version != "v1.4.0" || d.Release.DeployedAt == nil || d.Release.ID != "" {
		t.Fatalf("rilis di detail klien: %+v", d.Release)
	}
	if d, _ := st.Get(ctx, s.adminB, noB); d.Release != nil {
		t.Fatal("tiket PT TB belum terpasang")
	}
	found := false
	for _, e := range eventsOf(t, st, s.memberA, noA) {
		found = found || e == "deployed"
		if e == "release_changed" {
			t.Fatal("kejadian ganti rilis harus internal")
		}
	}
	if !found {
		t.Fatal("kejadian deployed harus terlihat klien")
	}

	// Tiket yang sudah di production tidak bisa dipindah; rilis terpasang tidak bisa dihapus atau diganti versinya.
	field(t, st.SetTicketRelease(ctx, s.dev, noA, ""), "ticketNo")
	field(t, st.DeleteRelease(ctx, s.dev, id), "release")
	field(t, st.UpdateRelease(ctx, s.dev, id, ReleaseInput{Version: "v1.4.1", Status: "released"}), "version")
	if err := st.UpdateRelease(ctx, s.dev, id, ReleaseInput{Version: "v1.4.0", Status: "released", NotesID: "Perbaikan struk dobel", NotesEN: "Receipt fix"}); err != nil {
		t.Fatal(err)
	}

	// Changelog: klien hanya melihat rilis terpasang di produk PT-nya, dalam bahasanya.
	cl, err := st.Changelog(ctx, s.memberA, "en", "")
	if err != nil || len(cl) != 1 || cl[0].ClientProductID != s.cpA || len(cl[0].Releases) != 1 {
		t.Fatalf("changelog anggota: %+v %v", cl, err)
	}
	if r := cl[0].Releases[0]; r.Version != "v1.4.0" || r.Notes == nil || *r.Notes != "Receipt fix" || len(r.Tickets) != 1 || r.Tickets[0].TicketNo != noA {
		t.Fatalf("entri changelog: %+v", r)
	}
	if cl, _ := st.Changelog(ctx, s.adminB, "id", ""); len(cl) != 1 || len(cl[0].Releases) != 0 {
		t.Fatalf("changelog PT TB harus kosong: %+v", cl)
	}
	if _, err := st.Changelog(ctx, s.adminB, "id", s.cpA); !errors.Is(err, ErrNotFound) {
		t.Fatalf("changelog produk PT lain: %v", err)
	}
	if cl, _ := st.Changelog(ctx, s.adminA, "id", s.cpA); len(cl) != 1 || *cl[0].Releases[0].Notes != "Perbaikan struk dobel" {
		t.Fatalf("changelog bahasa Indonesia: %+v", cl)
	}

	// Rilis yang belum terpasang boleh dihapus; tiketnya dilepas.
	empty, _ := st.CreateRelease(ctx, s.dev, ReleaseInput{ProductID: p1, Version: "v1.5.0"})
	noA3, _ := st.Create(ctx, s.memberA, bug(s.cpA))
	if err := st.SetTicketRelease(ctx, s.dev, noA3, empty); err != nil {
		t.Fatal(err)
	}
	if err := st.DeleteRelease(ctx, s.dev, empty); err != nil {
		t.Fatal(err)
	}
	if d, _ := st.Get(ctx, s.dev, noA3); d.Release != nil {
		t.Fatal("tiket harus lepas dari rilis yang dihapus")
	}
}
