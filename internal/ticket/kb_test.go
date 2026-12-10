package ticket

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
)

func TestKBSlugifyDanQuery(t *testing.T) {
	for in, want := range map[string]string{
		"Cara Mencetak Ulang Struk!":  "cara-mencetak-ulang-struk",
		"  Ékspor   CSV -- laporan  ": "kspor-csv-laporan",
		"???":                         "artikel",
		strings.Repeat("abc ", 40):    strings.TrimRight(strings.Repeat("abc-", 20), "-"),
	} {
		if got := kbSlugify(in); got != want {
			t.Errorf("kbSlugify(%q) = %q, mau %q", in, got, want)
		}
	}
	if got := kbTSQuery("Printer: struk & 'tidak' keluar", false); got != "printer:* & struk:* & tidak:* & keluar:*" {
		t.Errorf("semua kata: %q", got)
	}
	if got := kbTSQuery("Struk di printer tidak keluar ya", true); got != "struk:* | printer:* | keluar:*" {
		t.Errorf("salah satu kata: %q", got)
	}
	if got := kbTSQuery("!!! ()", false); got != "" {
		t.Errorf("tanpa kata: %q", got)
	}
}

func kbIDs(groups []KBGroup) []string {
	var out []string
	for _, g := range groups {
		for _, c := range g.Items {
			out = append(out, c.ID)
		}
	}
	return out
}

func isField(err error, field string) bool {
	var fe FieldErrors
	return errors.As(err, &fe) && fe[field] != ""
}

func TestKBIzinDanVisibilitas(t *testing.T) {
	tx := testTx(t)
	ctx := context.Background()
	st := PgStore{DB: tx}
	s := seedData(t, tx)
	p1 := one(t, tx, `SELECT product_id FROM client_products WHERE id = $1`, s.cpA)  // Kasir: PT A + PT B
	p2 := one(t, tx, `SELECT product_id FROM client_products WHERE id = $1`, s.cpA2) // HR: PT A saja
	// Produk ketiga hanya dipakai PT B: tidak terlihat developer PT A maupun klien PT A.
	p3 := one(t, tx, `INSERT INTO products (name, slug, kind) VALUES ('Gudang Tes', 'gudang-tes', 'own') RETURNING id`)
	orgB := one(t, tx, `SELECT organization_id FROM client_products WHERE id = $1`, s.cpB)
	mustExec(t, tx, `INSERT INTO client_products (organization_id, product_id) VALUES ($1, $2)`, orgB, p3)

	mk := func(a Actor, in KBInput, publish bool) string {
		t.Helper()
		id, err := st.CreateKB(ctx, a, in)
		if err != nil {
			t.Fatalf("buat %q: %v", in.Title, err)
		}
		if publish {
			if err := st.SetKBStatus(ctx, a, id, true); err != nil {
				t.Fatalf("terbit %q: %v", in.Title, err)
			}
		}
		return id
	}
	body := "Langkah penyelesaian zebrakuda."

	// ---------- izin kelola ----------
	if _, err := st.CreateKB(ctx, s.memberA, KBInput{ProductID: p1, Title: "Klien menulis", Body: body}); !errors.Is(err, ErrForbidden) {
		t.Fatalf("klien tidak boleh membuat artikel: %v", err)
	}
	if _, err := st.CreateKB(ctx, s.dev, KBInput{Title: "Artikel umum dev", Body: body}); !isField(err, "productId") {
		t.Fatalf("developer tidak boleh membuat artikel umum: %v", err)
	}
	if _, err := st.CreateKB(ctx, s.dev, KBInput{ProductID: p3, Title: "Produk tanpa akses", Body: body}); !isField(err, "productId") {
		t.Fatalf("developer tanpa akses produk: %v", err)
	}
	if _, err := st.CreateKB(ctx, s.devB, KBInput{ProductID: p2, Title: "Produk tanpa akses", Body: body}); !isField(err, "productId") {
		t.Fatalf("developer B tanpa akses produk HR: %v", err)
	}
	if _, err := st.CreateKB(ctx, s.dev, KBInput{ProductID: p1, Title: "Ok", Body: body, Visibility: "rahasia"}); !isField(err, "title") || !isField(err, "visibility") {
		t.Fatalf("validasi judul + visibilitas: %v", err)
	}

	gen := mk(s.superAdmin, KBInput{Title: "Cara masuk dengan Google", Body: body}, true)
	p1pub := mk(s.dev, KBInput{ProductID: p1, Title: "Struk printer tidak keluar", Body: body}, true)
	p1draft := mk(s.dev, KBInput{ProductID: p1, Title: "Draf kasir", Body: body}, false)
	p1internal := mk(s.dev, KBInput{ProductID: p1, Title: "Catatan server kasir", Body: body, Visibility: "internal"}, true)
	p2pub := mk(s.dev, KBInput{ProductID: p2, Title: "Mengatur cuti", Body: body}, true)
	p3pub := mk(s.superAdmin, KBInput{ProductID: p3, Title: "Stok opname gudang", Body: body}, true)

	// Developer melihat artikel umum di panel tapi tidak boleh mengubahnya.
	d, err := st.GetKB(ctx, s.dev, gen)
	if err != nil || d.CanEdit {
		t.Fatalf("developer membaca artikel umum: %+v %v", d, err)
	}
	if err := st.UpdateKB(ctx, s.dev, gen, KBInput{Title: "Diubah dev", Body: body}); !errors.Is(err, ErrForbidden) {
		t.Fatalf("developer mengubah artikel umum: %v", err)
	}
	if err := st.SetKBStatus(ctx, s.dev, gen, false); !errors.Is(err, ErrForbidden) {
		t.Fatalf("developer menarik artikel umum: %v", err)
	}
	if _, err := st.GetKB(ctx, s.devB, p2pub); !errors.Is(err, ErrKBNotFound) {
		t.Fatalf("developer B membaca artikel produk tanpa akses: %v", err)
	}
	if err := st.DeleteKB(ctx, s.devB, p2pub); !errors.Is(err, ErrKBNotFound) {
		t.Fatalf("developer B menghapus artikel tanpa akses: %v", err)
	}
	if _, err := st.GetKB(ctx, s.memberA, p1pub); !errors.Is(err, ErrForbidden) {
		t.Fatalf("klien membuka editor: %v", err)
	}
	if _, err := st.ListKB(ctx, s.adminA, KBFilter{}); !errors.Is(err, ErrForbidden) {
		t.Fatalf("klien membuka daftar internal: %v", err)
	}
	list, err := st.ListKB(ctx, s.dev, KBFilter{})
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, x := range list {
		ids = append(ids, x.ID)
	}
	for _, id := range []string{gen, p1pub, p1draft, p1internal, p2pub} {
		if !slices.Contains(ids, id) {
			t.Errorf("daftar developer kehilangan %s", id)
		}
	}
	if slices.Contains(ids, p3pub) {
		t.Error("daftar developer memuat artikel produk tanpa akses")
	}
	if l, _ := st.ListKB(ctx, s.dev, KBFilter{Status: "draft"}); len(l) != 1 || l[0].ID != p1draft {
		t.Errorf("filter draf: %+v", l)
	}
	if l, _ := st.ListKB(ctx, s.dev, KBFilter{ProductID: "general"}); len(l) != 1 || l[0].ID != gen {
		t.Errorf("filter artikel umum: %+v", l)
	}
	if l, _ := st.ListKB(ctx, s.superAdmin, KBFilter{Q: "opname"}); len(l) != 1 || l[0].ID != p3pub {
		t.Errorf("cari internal: %+v", l)
	}

	// ---------- visibilitas pembaca ----------
	cases := []struct {
		name string
		a    Actor
		want []string
	}{
		{"anggota PT A (hanya Kasir)", s.memberA, []string{gen, p1pub}},
		{"admin PT A (Kasir + HR)", s.adminA, []string{gen, p1pub, p2pub}},
		{"pemantau PT A", s.viewerA, []string{gen, p1pub}},
		{"admin PT B (Kasir + Gudang)", s.adminB, []string{gen, p1pub, p3pub}},
		{"developer PT A (termasuk internal)", s.dev, []string{gen, p1pub, p1internal, p2pub}},
	}
	for _, c := range cases {
		groups, err := st.ReadKBList(ctx, c.a, "id", "", "")
		if err != nil {
			t.Fatal(err)
		}
		got := kbIDs(groups)
		slices.Sort(got)
		want := slices.Clone(c.want)
		slices.Sort(want)
		if !slices.Equal(got, want) {
			t.Errorf("%s: dapat %v, mau %v", c.name, got, want)
		}
		if groups[0].ProductID != nil {
			t.Errorf("%s: artikel umum harus kelompok pertama", c.name)
		}
	}
	// Draf, internal, produk tak terlihat, dan produk PT lain tidak bisa dibuka lewat slug.
	slug := func(id string) string {
		return one(t, tx, `SELECT slug FROM kb_articles WHERE id = $1`, id)
	}
	for _, id := range []string{p1draft, p1internal, p2pub, p3pub} {
		if _, err := st.ReadKB(ctx, s.memberA, "id", slug(id)); !errors.Is(err, ErrKBNotFound) {
			t.Errorf("anggota PT A membuka %s: %v", slug(id), err)
		}
	}
	if r, err := st.ReadKB(ctx, s.adminB, "id", slug(p3pub)); err != nil || r.ID != p3pub {
		t.Errorf("admin PT B membuka artikel Gudang: %+v %v", r, err)
	}
	// Tab Bantuan di detail produk: hanya artikel produk itu, dan hanya Produk Klien yang terlihat.
	if g, _ := st.ReadKBList(ctx, s.adminA, "id", "", s.cpA2); !slices.Equal(kbIDs(g), []string{p2pub}) {
		t.Errorf("tab Bantuan HR: %v", kbIDs(g))
	}
	if g, _ := st.ReadKBList(ctx, s.adminA, "id", "", s.cpB); len(g) != 0 {
		t.Errorf("tab Bantuan Produk Klien PT lain: %v", kbIDs(g))
	}
	// Pencarian pembaca.
	if g, _ := st.ReadKBList(ctx, s.memberA, "id", "printer kel", ""); !slices.Equal(kbIDs(g), []string{p1pub}) {
		t.Errorf("cari printer: %v", kbIDs(g))
	}
	if g, _ := st.ReadKBList(ctx, s.memberA, "id", "server", ""); len(g) != 0 {
		t.Errorf("cari tidak boleh menemukan artikel internal: %v", kbIDs(g))
	}
	// Ctrl+K: klien hanya terbit + publik; internal juga draf.
	if r, _ := st.SearchKB(ctx, s.memberA, "id", "kasir"); len(r) != 0 {
		t.Errorf("Ctrl+K klien menemukan draf/internal: %+v", r)
	}
	if r, _ := st.SearchKB(ctx, s.dev, "id", "kasir"); len(r) != 2 {
		t.Errorf("Ctrl+K developer: %+v", r)
	}
	if r, _ := st.SearchKB(ctx, s.adminA, "id", "zebrakuda"); len(r) != 3 {
		t.Errorf("Ctrl+K admin PT A isi artikel: %+v", r)
	}

	// Tarik kembali → hilang dari pembaca; terbit tanpa isi ditolak.
	if err := st.SetKBStatus(ctx, s.dev, p1pub, false); err != nil {
		t.Fatal(err)
	}
	if _, err := st.ReadKB(ctx, s.memberA, "id", slug(p1pub)); !errors.Is(err, ErrKBNotFound) {
		t.Errorf("artikel ditarik masih terbaca: %v", err)
	}
	empty := mk(s.dev, KBInput{ProductID: p1, Title: "Belum ada isi"}, false)
	if err := st.SetKBStatus(ctx, s.dev, empty, true); !isField(err, "body") {
		t.Errorf("terbit tanpa isi: %v", err)
	}
	if err := st.DeleteKB(ctx, s.dev, empty); err != nil {
		t.Fatal(err)
	}

	// Audit buat/ubah/terbit/tarik/hapus.
	if err := st.UpdateKB(ctx, s.dev, p1draft, KBInput{ProductID: p1, Title: "Draf kasir v2", Body: body}); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := tx.QueryRow(ctx, `SELECT count(DISTINCT action) FROM audit_logs WHERE target_type = 'kb_article' AND actor_id = $1
		AND action IN ('kb_article.create', 'kb_article.update', 'kb_article.publish', 'kb_article.unpublish', 'kb_article.delete')`,
		s.dev.UserID).Scan(&n); err != nil || n != 5 {
		t.Errorf("audit: %d aksi, %v", n, err)
	}
	if d, _ := st.GetKB(ctx, s.dev, p1draft); d.Title != "Draf kasir v2" || d.Slug != "draf-kasir-v2" || !d.CanEdit {
		t.Errorf("setelah ubah: %+v", d)
	}
}

func TestKBBahasaSlugDanSaran(t *testing.T) {
	tx := testTx(t)
	ctx := context.Background()
	st := PgStore{DB: tx}
	s := seedData(t, tx)
	p1 := one(t, tx, `SELECT product_id FROM client_products WHERE id = $1`, s.cpA)
	p2 := one(t, tx, `SELECT product_id FROM client_products WHERE id = $1`, s.cpA2)
	pub := func(a Actor, in KBInput) string {
		t.Helper()
		id, err := st.CreateKB(ctx, a, in)
		if err == nil {
			err = st.SetKBStatus(ctx, a, id, true)
		}
		if err != nil {
			t.Fatalf("%q: %v", in.Title, err)
		}
		return id
	}
	slugOf := func(id string) string { return one(t, tx, `SELECT slug FROM kb_articles WHERE id = $1`, id) }

	// ---------- slug unik per bahasa ----------
	a1 := pub(s.dev, KBInput{ProductID: p1, Title: "Struk tidak tercetak", Body: "Periksa kabel printer struk."})
	a2 := pub(s.dev, KBInput{ProductID: p1, Title: "Struk tidak tercetak", Body: "Versi kedua."})
	if slugOf(a1) != "struk-tidak-tercetak" || slugOf(a2) != "struk-tidak-tercetak-2" {
		t.Errorf("slug otomatis: %q %q", slugOf(a1), slugOf(a2))
	}
	if _, err := st.CreateKB(ctx, s.dev, KBInput{ProductID: p1, Title: "Lain", Slug: "struk-tidak-tercetak", Body: "x"}); !isField(err, "slug") {
		t.Errorf("slug ganda di bahasa yang sama: %v", err)
	}
	if _, err := st.CreateKB(ctx, s.dev, KBInput{ProductID: p1, Title: "Lain", Slug: "Bukan Slug!", Body: "x"}); !isField(err, "slug") {
		t.Errorf("slug tidak valid: %v", err)
	}
	if err := st.UpdateKB(ctx, s.dev, a2, KBInput{ProductID: p1, Title: "Struk tidak tercetak", Slug: "struk-tidak-tercetak", Body: "x"}); !isField(err, "slug") {
		t.Errorf("ubah ke slug yang dipakai: %v", err)
	}
	if err := st.DeleteKB(ctx, s.dev, a2); err != nil {
		t.Fatal(err)
	}

	// ---------- pasangan terjemahan dan fallback bahasa ----------
	en, err := st.CreateKB(ctx, s.dev, KBInput{Locale: "en", TranslationOfID: a1, ProductID: p2, Title: "Receipt does not print", Body: "Check the receipt printer cable."})
	if err != nil {
		t.Fatal(err)
	}
	if slugOf(en) != "receipt-does-not-print" || one(t, tx, `SELECT product_id FROM kb_articles WHERE id = $1`, en) != p1 {
		t.Errorf("terjemahan mengikuti produk sumber: %q", slugOf(en))
	}
	if _, err := st.CreateKB(ctx, s.dev, KBInput{Locale: "en", TranslationOfID: a1, Title: "Second translation", Body: "x"}); !isField(err, "translationOfId") {
		t.Errorf("terjemahan kedua: %v", err)
	}
	if _, err := st.CreateKB(ctx, s.dev, KBInput{Locale: "en", TranslationOfID: en, Title: "Via translation", Body: "x"}); !isField(err, "translationOfId") {
		t.Errorf("terjemahan dari terjemahan (sumber sudah punya pasangan): %v", err)
	}
	if err := st.UpdateKB(ctx, s.dev, en, KBInput{Locale: "id", ProductID: p1, Title: "Receipt does not print", Body: "x"}); !isField(err, "locale") {
		t.Errorf("bahasa sama dengan pasangan: %v", err)
	}
	if d, _ := st.GetKB(ctx, s.dev, a1); d.Translation == nil || d.Translation.ID != en || *d.TranslationLocale != "en" {
		t.Errorf("detail sumber tanpa pasangan: %+v", d)
	}

	// en masih draf → pembaca bahasa Inggris mendapat versi Indonesia (fallback), tanpa pilihan bahasa lain.
	r, err := st.ReadKB(ctx, s.memberA, "en", "receipt-does-not-print")
	if !errors.Is(err, ErrKBNotFound) {
		t.Errorf("draf en terbaca: %+v %v", r, err)
	}
	if r, err = st.ReadKB(ctx, s.memberA, "en", "struk-tidak-tercetak"); err != nil || r.ID != a1 || len(r.Translations) != 0 {
		t.Errorf("fallback ke id: %+v %v", r, err)
	}
	if err := st.SetKBStatus(ctx, s.dev, en, true); err != nil {
		t.Fatal(err)
	}
	// Terbit → pembaca en mendapat versi en walau membuka slug Indonesia; pembaca id tetap versi id.
	if r, err = st.ReadKB(ctx, s.memberA, "en", "struk-tidak-tercetak"); err != nil || r.ID != en ||
		len(r.Translations) != 1 || r.Translations[0] != (KBLang{Locale: "id", Slug: "struk-tidak-tercetak"}) {
		t.Errorf("pilih versi en: %+v %v", r, err)
	}
	if r, err = st.ReadKB(ctx, s.memberA, "id", "receipt-does-not-print"); err != nil || r.ID != a1 {
		t.Errorf("pilih versi id: %+v %v", r, err)
	}
	// Daftar: satu baris per pasangan, versi bahasa pembaca.
	if g, _ := st.ReadKBList(ctx, s.memberA, "en", "", ""); !slices.Equal(kbIDs(g), []string{en}) {
		t.Errorf("daftar en: %v", kbIDs(g))
	}
	if g, _ := st.ReadKBList(ctx, s.memberA, "id", "receipt", ""); !slices.Equal(kbIDs(g), []string{a1}) {
		t.Errorf("cari kata dari versi en, tampil versi id: %v", kbIDs(g))
	}
	// Produk pasangan ikut pindah.
	if err := st.UpdateKB(ctx, s.dev, a1, KBInput{ProductID: p2, Title: "Struk tidak tercetak", Slug: "struk-tidak-tercetak", Body: "Periksa kabel printer struk."}); err != nil {
		t.Fatal(err)
	}
	if one(t, tx, `SELECT product_id FROM kb_articles WHERE id = $1`, en) != p2 {
		t.Error("produk terjemahan tidak ikut pindah")
	}
	if err := st.UpdateKB(ctx, s.dev, a1, KBInput{ProductID: p1, Title: "Struk tidak tercetak", Slug: "struk-tidak-tercetak", Body: "Periksa kabel printer struk."}); err != nil {
		t.Fatal(err)
	}

	// ---------- saran artikel di form tiket ----------
	for _, title := range []string{"Printer struk macet", "Mengganti kertas struk", "Struk terpotong", "Ukuran struk"} {
		pub(s.dev, KBInput{ProductID: p1, Title: title, Body: "Isi panduan struk."})
	}
	pub(s.dev, KBInput{ProductID: p2, Title: "Struk gaji karyawan", Body: "Isi panduan HR."})
	draft, _ := st.CreateKB(ctx, s.dev, KBInput{ProductID: p1, Title: "Draf printer kabel", Body: "Isi draf."})
	sug, err := st.SuggestKB(ctx, s.memberA, "id", s.cpA, "Struk di printer tidak keluar kabel")
	if err != nil {
		t.Fatal(err)
	}
	if len(sug) != 3 || sug[0].ID != a1 {
		t.Errorf("saran: %+v", sug)
	}
	for _, x := range sug {
		if x.ID == draft || *x.ProductID != p1 {
			t.Errorf("saran memuat draf atau produk lain: %+v", x)
		}
	}
	if sug, _ := st.SuggestKB(ctx, s.memberA, "en", s.cpA, "kabel printer"); len(sug) == 0 || sug[0].ID != en {
		t.Errorf("saran dalam bahasa pembaca: %+v", sug)
	}
	if sug, _ := st.SuggestKB(ctx, s.adminB, "id", s.cpA, "Struk printer"); len(sug) != 0 {
		t.Errorf("saran untuk Produk Klien PT lain: %+v", sug)
	}
	if sug, _ := st.SuggestKB(ctx, s.memberA, "id", s.cpA, "di ke ya"); len(sug) != 0 {
		t.Errorf("saran dari kata umum saja: %+v", sug)
	}

	// Hapus sumber → terjemahan menjadi artikel sendiri.
	if err := st.DeleteKB(ctx, s.dev, a1); err != nil {
		t.Fatal(err)
	}
	if d, err := st.GetKB(ctx, s.dev, en); err != nil || d.TranslationOfID != nil || d.Translation != nil {
		t.Errorf("terjemahan setelah sumber dihapus: %+v %v", d, err)
	}
}

func TestKBDariTiket(t *testing.T) {
	tx := testTx(t)
	ctx := context.Background()
	st := PgStore{DB: tx}
	s := seedData(t, tx)
	no, err := st.Create(ctx, s.memberA, bug(s.cpA))
	if err != nil {
		t.Fatal(err)
	}
	tid := one(t, tx, `SELECT id FROM tickets WHERE ticket_no = $1`, no)
	mustExec(t, tx, `UPDATE users SET locale = 'en' WHERE id = $1`, s.dev.UserID)
	msg := func(author, visibility, body, ago string) {
		mustExec(t, tx, `INSERT INTO ticket_messages (ticket_id, author_id, visibility, body, created_at)
			VALUES ($1, $2, $3, $4, now() - $5::interval)`, tid, author, visibility, body, ago)
	}
	msg(s.dev.UserID, "public", "Solusi lama", "3 hours")
	msg(s.dev.UserID, "public", "Ganti driver printer ke versi 2.1 lalu restart.", "2 hours")
	msg(s.dev.UserID, "internal", "RAHASIA-INTERNAL password server 1234", "1 hour")
	msg(s.memberA.UserID, "public", "Terima kasih, sudah jalan (data klien)", "30 minutes")
	mustExec(t, tx, `INSERT INTO ticket_messages (ticket_id, author_id, visibility, body, created_at, deleted_at)
		VALUES ($1, $2, 'public', 'Balasan yang dihapus', now() - interval '10 minutes', now())`, tid, s.dev.UserID)

	if _, _, err := st.KBFromTicket(ctx, s.dev, no); !isField(err, "ticket") {
		t.Fatalf("tiket belum Selesai: %v", err)
	}
	mustExec(t, tx, `UPDATE tickets SET status = 'resolved', resolved_at = now(), close_reason = 'developer_resolved' WHERE id = $1`, tid)
	if _, _, err := st.KBFromTicket(ctx, s.memberA, no); !errors.Is(err, ErrForbidden) {
		t.Fatalf("klien: %v", err)
	}
	if _, _, err := st.KBFromTicket(ctx, s.devB, no); !errors.Is(err, ErrNotFound) {
		t.Fatalf("developer tanpa akses: %v", err)
	}
	id, existing, err := st.KBFromTicket(ctx, s.dev, no)
	if err != nil || existing {
		t.Fatalf("jadikan artikel: %v %v", existing, err)
	}
	d, err := st.GetKB(ctx, s.dev, id)
	if err != nil {
		t.Fatal(err)
	}
	if d.Status != "draft" || d.Title != "Struk tidak tercetak" || d.Body != "Ganti driver printer ke versi 2.1 lalu restart." ||
		d.SourceTicketNo == nil || *d.SourceTicketNo != no || d.Locale != "en" || d.Visibility != "public" {
		t.Errorf("draf: %+v", d)
	}
	for _, bad := range []string{"RAHASIA", "Terima kasih", "dihapus", "Printer diam", "Bayar lalu cetak"} {
		if strings.Contains(d.Body, bad) || strings.Contains(d.Title, bad) {
			t.Errorf("draf membawa %q", bad)
		}
	}
	// Belum terbit → klien tidak melihatnya.
	if g, _ := st.ReadKBList(ctx, s.memberA, "id", "", ""); len(g) != 0 {
		t.Errorf("draf dari tiket terlihat klien: %v", kbIDs(g))
	}
	// Klik lagi → artikel yang sama.
	if id2, existing, err := st.KBFromTicket(ctx, s.dev, no); err != nil || !existing || id2 != id {
		t.Errorf("klik kedua: %s %v %v", id2, existing, err)
	}
	var n int
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM audit_logs WHERE action = 'kb_article.create' AND target_id = $1
		AND details->>'sourceTicket' = $2`, id, no).Scan(&n); err != nil || n != 1 {
		t.Errorf("audit jadikan artikel: %d %v", n, err)
	}
}
