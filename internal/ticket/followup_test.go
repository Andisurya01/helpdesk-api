package ticket

import (
	"context"
	"errors"
	"testing"
)

func TestBukaUlangLanjutanDanRating(t *testing.T) {
	tx := testTx(t)
	ctx := context.Background()
	s := seedData(t, tx)
	st := PgStore{DB: tx}

	no, _ := st.Create(ctx, s.memberA, bug(s.cpA))
	if err := st.ChangeStatus(ctx, s.dev, no, StatusInput{Status: "resolved"}); err != nil {
		t.Fatal(err)
	}
	d, _ := st.Get(ctx, s.memberA, no)
	if !d.Permissions.Rate || d.Permissions.FollowUp || !contains(d.Permissions.Transitions, "triage") {
		t.Fatalf("izin setelah Selesai: %+v", d.Permissions)
	}
	if v, _ := st.Get(ctx, s.viewerA, no); v.Permissions.Rate || len(v.Permissions.Transitions) > 0 {
		t.Fatal("Pemantau tidak bisa rating atau buka ulang")
	}

	// Rating: hanya pelapor; bisa diubah.
	field(t, st.Rate(ctx, s.memberA, no, RatingInput{Value: "meh"}), "value")
	if err := st.Rate(ctx, s.adminA, no, RatingInput{Value: "up"}); !errors.Is(err, ErrForbidden) {
		t.Fatalf("bukan pelapor: %v", err)
	}
	if err := st.Rate(ctx, s.memberA, no, RatingInput{Value: "down", Comment: "Lama"}); err != nil {
		t.Fatal(err)
	}
	if err := st.Rate(ctx, s.memberA, no, RatingInput{Value: "up"}); err != nil {
		t.Fatal(err)
	}
	if d, _ := st.Get(ctx, s.dev, no); d.Rating == nil || d.Rating.Value != "up" || d.Rating.Comment != nil {
		t.Fatalf("rating: %+v", d.Rating)
	}

	// Buka ulang dalam batas: wajib keterangan, kembali ke Ditinjau.
	field(t, st.ChangeStatus(ctx, s.memberA, no, StatusInput{Status: "triage"}), "note")
	if err := st.ChangeStatus(ctx, s.memberA, no, StatusInput{Status: "triage", Note: "Muncul lagi"}); err != nil {
		t.Fatal(err)
	}
	if d, _ := st.Get(ctx, s.dev, no); d.Status != "triage" || d.ResolvedAt != nil {
		t.Fatalf("dibuka ulang: %s", d.Status)
	}

	// Lewat batas: tidak bisa buka ulang, ditawari laporan lanjutan.
	if err := st.ChangeStatus(ctx, s.dev, no, StatusInput{Status: "resolved"}); err != nil {
		t.Fatal(err)
	}
	mustExec(t, tx, `UPDATE tickets SET resolved_at = now() - interval '15 days' WHERE ticket_no = $1`, no)
	d, _ = st.Get(ctx, s.memberA, no)
	if contains(d.Permissions.Transitions, "triage") || !d.Permissions.FollowUp {
		t.Fatalf("lewat batas: %+v", d.Permissions)
	}
	field(t, st.ChangeStatus(ctx, s.memberA, no, StatusInput{Status: "triage", Note: "lagi"}), "note")

	in := bug(s.cpA)
	in.FollowUpOf = no
	next, err := st.Create(ctx, s.memberA, in)
	if err != nil {
		t.Fatal(err)
	}
	n, _ := st.Get(ctx, s.memberA, next)
	if len(n.Links) != 1 || n.Links[0].Kind != "follow_up_of" || n.Links[0].TicketNo != no {
		t.Fatalf("tautan lanjutan: %+v", n.Links)
	}
	if o, _ := st.Get(ctx, s.dev, no); len(o.Links) != 1 || o.Links[0].Kind != "follow_up" {
		t.Fatalf("tautan balik: %+v", o.Links)
	}
	// Tiket asal masih terbuka atau produk lain ditolak.
	in.FollowUpOf = next
	_, err = st.Create(ctx, s.memberA, in)
	field(t, err, "followUpOf")
}

func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}
