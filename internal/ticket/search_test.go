package ticket

import (
	"context"
	"testing"
)

func TestPencarianCepat(t *testing.T) {
	tx := testTx(t)
	ctx := context.Background()
	st := PgStore{DB: tx}
	s := seedData(t, tx)

	in := bug(s.cpA)
	in.Title = "Laporan stok minus"
	noA, err := st.Create(ctx, s.memberA, in)
	if err != nil {
		t.Fatal(err)
	}
	in = bug(s.cpB)
	in.Title = "Laporan stok PT B"
	if _, err := st.Create(ctx, s.adminB, in); err != nil {
		t.Fatal(err)
	}
	if err := st.AddMessage(ctx, s.dev, noA, MessageInput{Body: "Rahasia: query gudang lambat", Internal: true}); err != nil {
		t.Fatal(err)
	}
	if err := st.AddMessage(ctx, s.memberA, noA, MessageInput{Body: "Muncul setelah retur barang"}); err != nil {
		t.Fatal(err)
	}

	count := func(a Actor, q string) *SearchResult {
		t.Helper()
		r, err := st.Search(ctx, a, q)
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	// Judul: anggota PT A hanya melihat tiket PT-nya.
	if r := count(s.memberA, "stok"); len(r.Tickets) != 1 || r.Tickets[0].TicketNo != noA || r.Tickets[0].Match != "title" {
		t.Fatalf("judul: %+v", r.Tickets)
	}
	if r := count(s.superAdmin, "stok"); len(r.Tickets) != 2 {
		t.Fatalf("Super Admin mau 2 tiket, dapat %+v", r.Tickets)
	}
	// Nomor tiket: lengkap atau hanya angkanya.
	if r := count(s.memberA, noA); len(r.Tickets) != 1 || r.Tickets[0].Match != "no" {
		t.Fatalf("nomor: %+v", r.Tickets)
	}
	if r := count(s.memberA, "0001"); len(r.Tickets) != 1 {
		t.Fatalf("angka nomor: %+v", r.Tickets)
	}
	// Isi balasan publik bisa dicari klien; catatan internal tidak.
	if r := count(s.memberA, "retur"); len(r.Tickets) != 1 || r.Tickets[0].Match != "body" {
		t.Fatalf("isi balasan: %+v", r.Tickets)
	}
	if r := count(s.memberA, "gudang"); len(r.Tickets) != 0 {
		t.Fatalf("catatan internal bocor ke pencarian klien: %+v", r.Tickets)
	}
	if r := count(s.dev, "gudang"); len(r.Tickets) != 1 {
		t.Fatalf("internal mencari catatan internal: %+v", r.Tickets)
	}
	// PT dan produk: developer hanya produk yang ditugaskan, tanpa daftar PT; Super Admin dapat PT.
	if r := count(s.dev, "Tes B"); len(r.Products) != 0 || len(r.Orgs) != 0 {
		t.Fatalf("developer melihat PT lain: %+v", r)
	}
	if r := count(s.dev, "TA"); len(r.Products) != 2 || len(r.Orgs) != 0 {
		t.Fatalf("developer cari kode PT: %+v", r)
	}
	if r := count(s.superAdmin, "PT Tes"); len(r.Orgs) != 2 {
		t.Fatalf("Super Admin cari PT: %+v", r.Orgs)
	}
	if r := count(s.adminB, "Kasir"); len(r.Products) != 1 || r.Products[0].OrgCode != "TB" {
		t.Fatalf("klien cari produk: %+v", r.Products)
	}
	if r := count(s.memberA, "a"); len(r.Tickets) != 0 {
		t.Fatal("kata satu huruf tidak dicari")
	}
}
