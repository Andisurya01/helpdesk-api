package ticket

// Tes integrasi modul tiket di database tes (TEST_DATABASE_URL, sudah dimigrasi). Dilewati bila kosong.
// Semua berjalan dalam satu transaksi yang di-rollback, jadi database tes tetap bersih.

import (
	"context"
	"errors"
	"os"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/joho/godotenv"

	"helpdesk-api/internal/db"
)

func testTx(t *testing.T) pgx.Tx {
	t.Helper()
	_ = godotenv.Load("../../.env")
	url := os.Getenv("TEST_DATABASE_URL")
	if url == "" {
		t.Skip("TEST_DATABASE_URL kosong, tes integrasi dilewati")
	}
	ctx := context.Background()
	pool, err := db.Open(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = tx.Rollback(context.Background()) })
	return tx
}

type seed struct {
	cpA, cpA2, cpB                                          string
	superAdmin, dev, devB, adminA, memberA, viewerA, adminB Actor
}

func one(t *testing.T, tx pgx.Tx, sql string, args ...any) string {
	t.Helper()
	var id string
	if err := tx.QueryRow(context.Background(), sql, args...).Scan(&id); err != nil {
		t.Fatalf("seed gagal: %v\n%s", err, sql)
	}
	return id
}

// seedData: PT TA punya dua produk (A, A2), PT TB punya produk A juga.
func seedData(t *testing.T, tx pgx.Tx) seed {
	var s seed
	// Balasan otomatis luar jam kerja bergantung jam saat tes berjalan; dimatikan di sini, diuji tersendiri di sla_test.go.
	if _, err := tx.Exec(context.Background(), `UPDATE app_settings SET value = 'false' WHERE key = 'auto.out_of_hours_reply'`); err != nil {
		t.Fatal(err)
	}
	orgA := one(t, tx, `INSERT INTO organizations (code, name) VALUES ('TA', 'PT Tes A') RETURNING id`)
	orgB := one(t, tx, `INSERT INTO organizations (code, name) VALUES ('TB', 'PT Tes B') RETURNING id`)
	p1 := one(t, tx, `INSERT INTO products (name, slug, kind) VALUES ('Kasir Tes', 'kasir-tes', 'own') RETURNING id`)
	p2 := one(t, tx, `INSERT INTO products (name, slug, kind) VALUES ('HR Tes', 'hr-tes', 'own') RETURNING id`)
	s.cpA = one(t, tx, `INSERT INTO client_products (organization_id, product_id) VALUES ($1, $2) RETURNING id`, orgA, p1)
	s.cpA2 = one(t, tx, `INSERT INTO client_products (organization_id, product_id) VALUES ($1, $2) RETURNING id`, orgA, p2)
	s.cpB = one(t, tx, `INSERT INTO client_products (organization_id, product_id) VALUES ($1, $2) RETURNING id`, orgB, p1)

	internal := func(email, role string) Actor {
		id := one(t, tx, `INSERT INTO users (email, name, user_type, internal_role, status) VALUES ($1::text, $1::text, 'internal', $2, 'active') RETURNING id`, email, role)
		return Actor{UserID: id, Internal: true, InternalRole: role}
	}
	client := func(email, org, role string) Actor {
		id := one(t, tx, `INSERT INTO users (email, name, user_type, organization_id, client_role, status) VALUES ($1::text, $1::text, 'client', $2, $3, 'active') RETURNING id`, email, org, role)
		return Actor{UserID: id, ClientRole: role}
	}
	s.superAdmin = internal("sa@tes.id", "super_admin")
	s.dev = internal("dev@tes.id", "developer")
	s.devB = internal("devb@tes.id", "developer")
	s.adminA = client("admin@a.id", orgA, "admin")
	s.memberA = client("anggota@a.id", orgA, "member")
	s.viewerA = client("pemantau@a.id", orgA, "viewer")
	s.adminB = client("admin@b.id", orgB, "admin")

	mustExec(t, tx, `INSERT INTO internal_access (user_id, organization_id) VALUES ($1, $2)`, s.dev.UserID, orgA)
	mustExec(t, tx, `INSERT INTO internal_access (user_id, client_product_id) VALUES ($1, $2)`, s.devB.UserID, s.cpB)
	mustExec(t, tx, `INSERT INTO user_product_access (user_id, client_product_id) VALUES ($1, $3), ($2, $3)`, s.memberA.UserID, s.viewerA.UserID, s.cpA)
	return s
}

func mustExec(t *testing.T, tx pgx.Tx, sql string, args ...any) {
	t.Helper()
	if _, err := tx.Exec(context.Background(), sql, args...); err != nil {
		t.Fatalf("%v\n%s", err, sql)
	}
}

func bug(cp string) CreateInput {
	return CreateInput{ClientProductID: cp, Type: "bug", Title: "Struk tidak tercetak", Description: "Printer diam",
		Steps: "Bayar lalu cetak", Expected: "Struk keluar", Actual: "Tidak ada apa-apa", Environment: "production"}
}

func TestIsolasiDanNomorTiket(t *testing.T) {
	tx := testTx(t)
	ctx := context.Background()
	st := PgStore{DB: tx}
	s := seedData(t, tx)

	// Nomor urut per PT.
	no1, err := st.Create(ctx, s.memberA, bug(s.cpA))
	if err != nil || no1 != "TA-0001" {
		t.Fatalf("tiket pertama: %q %v", no1, err)
	}
	no2, _ := st.Create(ctx, s.adminA, bug(s.cpA2))
	noB, _ := st.Create(ctx, s.adminB, bug(s.cpB))
	if no2 != "TA-0002" || noB != "TB-0001" {
		t.Fatalf("nomor salah: %s %s", no2, noB)
	}

	// Anggota hanya bisa membuat tiket di produk yang diberikan; pemantau tidak bisa membuat sama sekali.
	var fe FieldErrors
	if _, err := st.Create(ctx, s.memberA, bug(s.cpA2)); !errors.As(err, &fe) {
		t.Fatalf("anggota tanpa akses produk A2 harus ditolak: %v", err)
	}
	if _, err := st.Create(ctx, s.memberA, bug(s.cpB)); !errors.As(err, &fe) {
		t.Fatalf("produk PT lain harus ditolak: %v", err)
	}
	if _, err := st.Create(ctx, s.viewerA, bug(s.cpA)); !errors.Is(err, ErrForbidden) {
		t.Fatalf("pemantau tidak boleh membuat tiket: %v", err)
	}

	// Siapa melihat apa.
	visibleNos := func(a Actor) map[string]bool {
		res, err := st.List(ctx, a, Filter{View: "all"})
		if err != nil {
			t.Fatal(err)
		}
		m := map[string]bool{}
		for _, it := range res.Items {
			m[it.TicketNo] = true
		}
		return m
	}
	checks := []struct {
		name string
		a    Actor
		want []string
	}{
		{"super admin semua", s.superAdmin, []string{"TA-0001", "TA-0002", "TB-0001"}},
		{"developer PT A", s.dev, []string{"TA-0001", "TA-0002"}},
		{"developer produk PT B", s.devB, []string{"TB-0001"}},
		{"admin A semua tiket PT A", s.adminA, []string{"TA-0001", "TA-0002"}},
		{"anggota A hanya produk A", s.memberA, []string{"TA-0001"}},
		{"pemantau A hanya produk A", s.viewerA, []string{"TA-0001"}},
		{"admin B hanya PT B", s.adminB, []string{"TB-0001"}},
	}
	for _, c := range checks {
		got := visibleNos(c.a)
		if len(got) != len(c.want) {
			t.Errorf("%s: dapat %v", c.name, got)
			continue
		}
		for _, no := range c.want {
			if !got[no] {
				t.Errorf("%s: %s tidak terlihat (dapat %v)", c.name, no, got)
			}
		}
	}

	// Tiket PT lain = tidak ditemukan, termasuk untuk perubahan.
	if _, err := st.Get(ctx, s.adminB, "TA-0001"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("admin B membuka tiket PT A: %v", err)
	}
	if err := st.AddMessage(ctx, s.adminB, "TA-0001", MessageInput{Body: "halo", Internal: false}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("admin B membalas tiket PT A: %v", err)
	}
	if _, err := st.Get(ctx, s.memberA, "TA-0002"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("anggota membuka tiket produk yang tidak diberikan: %v", err)
	}

	// Akses developer yang dicabut langsung berlaku.
	mustExec(t, tx, `UPDATE internal_access SET revoked_at = now() WHERE user_id = $1`, s.devB.UserID)
	if _, err := st.Get(ctx, s.devB, "TB-0001"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("akses dicabut tapi masih terlihat: %v", err)
	}
}

func TestAlurPercakapanDanStatus(t *testing.T) {
	tx := testTx(t)
	ctx := context.Background()
	st := PgStore{DB: tx}
	s := seedData(t, tx)

	no, err := st.Create(ctx, s.memberA, bug(s.cpA))
	if err != nil {
		t.Fatal(err)
	}

	// Developer menulis catatan internal dan balasan publik, lalu meminta info.
	if err := st.AddMessage(ctx, s.dev, no, MessageInput{Body: "Cek log printer dulu", Internal: true}); err != nil {
		t.Fatal(err)
	}
	if err := st.AddMessage(ctx, s.memberA, no, MessageInput{Body: "rahasia", Internal: true}); !errors.Is(err, ErrForbidden) {
		t.Fatalf("klien tidak boleh menulis catatan internal: %v", err)
	}
	if err := st.ChangeStatus(ctx, s.dev, no, StatusInput{Status: "need_info", Note: "Printer merek apa?"}); err != nil {
		t.Fatal(err)
	}
	d, _ := st.Get(ctx, s.memberA, no)
	if d.Status != "need_info" || d.WaitingSince == nil {
		t.Fatalf("status/waiting salah: %s %v", d.Status, d.WaitingSince)
	}
	if len(d.Messages) != 1 || d.Messages[0].Author.Name != "Tim Support" || d.Messages[0].Author.ID != nil {
		t.Fatalf("klien hanya melihat balasan publik atas nama Tim Support: %+v", d.Messages)
	}
	if dd, _ := st.Get(ctx, s.dev, no); len(dd.Messages) != 2 {
		t.Fatalf("developer melihat catatan internal juga: %d pesan", len(dd.Messages))
	}

	// Pemantau tidak bisa membalas; jawaban anggota mengembalikan giliran ke tim.
	if err := st.AddMessage(ctx, s.viewerA, no, MessageInput{Body: "ikut", Internal: false}); !errors.Is(err, ErrForbidden) {
		t.Fatalf("pemantau membalas: %v", err)
	}
	if err := st.AddMessage(ctx, s.memberA, no, MessageInput{Body: "Epson TM-T82", Internal: false}); err != nil {
		t.Fatal(err)
	}
	if d, _ = st.Get(ctx, s.memberA, no); d.Status != "triage" || d.WaitingSince != nil {
		t.Fatalf("setelah dijawab harus ditinjau: %s", d.Status)
	}

	// Klien tidak bisa memindah ke Dikerjakan; developer bisa.
	if err := st.ChangeStatus(ctx, s.memberA, no, StatusInput{Status: "in_progress"}); !errors.Is(err, ErrTransition) {
		t.Fatalf("klien memindah status: %v", err)
	}
	for _, to := range []string{"in_progress", "ready_for_uat"} {
		if err := st.ChangeStatus(ctx, s.dev, no, StatusInput{Status: to}); err != nil {
			t.Fatalf("%s: %v", to, err)
		}
	}

	// "Masih bermasalah" wajib keterangan.
	var fe FieldErrors
	if err := st.ChangeStatus(ctx, s.memberA, no, StatusInput{Status: "in_progress"}); !errors.As(err, &fe) || fe["note"] == "" {
		t.Fatalf("keterangan wajib: %v", err)
	}
	if err := st.ChangeStatus(ctx, s.memberA, no, StatusInput{Status: "resolved"}); err != nil {
		t.Fatal(err)
	}
	d, _ = st.Get(ctx, s.memberA, no)
	if d.Status != "resolved" || d.CloseReason == nil || *d.CloseReason != "client_confirmed" || d.ResolvedAt == nil {
		t.Fatalf("tutup oleh klien salah: %+v", d)
	}
	// Fase 2: tiket Selesai hanya bisa dibuka kembali (dengan keterangan) atau diberi rating.
	if d.Permissions.Reply || len(d.Permissions.Transitions) != 1 || d.Permissions.Transitions[0] != "triage" || !d.Permissions.Rate {
		t.Fatalf("aksi klien di tiket selesai: %+v", d.Permissions)
	}

	// Riwayat: klien hanya melihat event yang ditandai untuk klien.
	for _, e := range d.Events {
		if e.Type == "assigned" {
			t.Fatal("event assign tidak boleh terlihat klien")
		}
	}

	// Developer membuka ulang.
	if err := st.ChangeStatus(ctx, s.dev, no, StatusInput{Status: "in_progress"}); err != nil {
		t.Fatal(err)
	}
	var reopen int
	var closeReason *string
	_ = tx.QueryRow(ctx, `SELECT reopen_count, close_reason FROM tickets WHERE ticket_no = $1`, no).Scan(&reopen, &closeReason)
	if reopen != 1 || closeReason != nil {
		t.Fatalf("buka ulang: reopen %d reason %v", reopen, closeReason)
	}
}

func TestAssignDanPrioritas(t *testing.T) {
	tx := testTx(t)
	ctx := context.Background()
	st := PgStore{DB: tx}
	s := seedData(t, tx)
	no, _ := st.Create(ctx, s.memberA, bug(s.cpA))

	opts, err := st.Assignees(ctx, s.dev, no)
	if err != nil {
		t.Fatal(err)
	}
	names := map[string]bool{}
	for _, o := range opts {
		names[o.Name] = true
	}
	if !names["dev@tes.id"] || !names["sa@tes.id"] || names["devb@tes.id"] {
		t.Fatalf("calon assignee salah: %v", names)
	}

	if err := st.Assign(ctx, s.dev, no, &s.devB.UserID); err == nil {
		t.Fatal("developer tanpa akses ke produk tidak boleh di-assign")
	}
	if err := st.Assign(ctx, s.memberA, no, &s.dev.UserID); !errors.Is(err, ErrForbidden) {
		t.Fatalf("klien meng-assign: %v", err)
	}
	if err := st.Assign(ctx, s.dev, no, &s.dev.UserID); err != nil {
		t.Fatal(err)
	}
	if err := st.SetPriority(ctx, s.dev, no, "urgent"); err != nil {
		t.Fatal(err)
	}

	c, err := st.Counts(ctx, s.dev)
	if err != nil {
		t.Fatal(err)
	}
	if c.Open != 1 || c.Mine != 1 || c.Urgent != 1 || c.Unassigned != 0 {
		t.Fatalf("hitungan developer: %+v", c)
	}
	mine, _ := st.List(ctx, s.dev, Filter{Assigned: "me"})
	if mine.Total != 1 || mine.Items[0].Assignee == nil {
		t.Fatalf("filter milik saya: %+v", mine)
	}
	cl, _ := st.List(ctx, s.memberA, Filter{})
	if cl.Items[0].Assignee != nil {
		t.Fatal("klien tidak melihat siapa developer-nya")
	}
	search, _ := st.List(ctx, s.memberA, Filter{Q: "struk"})
	none, _ := st.List(ctx, s.memberA, Filter{Q: "100%_"})
	if search.Total != 1 || none.Total != 0 {
		t.Fatalf("pencarian: %d %d", search.Total, none.Total)
	}
}
