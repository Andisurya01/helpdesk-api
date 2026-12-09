package ticket

import (
	"context"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"

	"helpdesk-api/internal/mail"
	"helpdesk-api/internal/notify"
)

type captureMailer struct{ sent []mail.Message }

func (m *captureMailer) Send(_ context.Context, msg mail.Message) error {
	m.sent = append(m.sent, msg)
	return nil
}

// notes: jenis notifikasi milik user (urut waktu), opsional hanya untuk satu jenis.
func notes(t *testing.T, tx pgx.Tx, userID string) []string {
	t.Helper()
	rows, err := tx.Query(context.Background(), `SELECT event_type FROM notifications WHERE user_id = $1 ORDER BY id`, userID)
	if err != nil {
		t.Fatal(err)
	}
	got, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func wantNotes(t *testing.T, tx pgx.Tx, who string, userID string, want ...string) {
	t.Helper()
	got := notes(t, tx, userID)
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("notifikasi %s: mau %v, dapat %v", who, want, got)
	}
}

func TestNotifikasiTiket(t *testing.T) {
	tx := testTx(t)
	ctx := context.Background()
	st := PgStore{DB: tx}
	ns := notify.Store{DB: tx}
	s := seedData(t, tx)

	// Tiket baru: konfirmasi ke pelapor klien, dan tim internal yang bisa melihat produknya.
	no, err := st.Create(ctx, s.memberA, bug(s.cpA))
	if err != nil {
		t.Fatal(err)
	}
	wantNotes(t, tx, "pelapor", s.memberA.UserID, notify.TicketCreated)
	wantNotes(t, tx, "super admin", s.superAdmin.UserID, notify.TicketCreated)
	wantNotes(t, tx, "developer PT A", s.dev.UserID, notify.TicketCreated)
	wantNotes(t, tx, "developer PT B", s.devB.UserID)
	wantNotes(t, tx, "Admin Klien A (bukan pelapor)", s.adminA.UserID)

	// Status Baru → Ditinjau: label klien sama ("Diterima"), jadi pelapor tidak diberi tahu.
	if err := st.ChangeStatus(ctx, s.dev, no, StatusInput{Status: "triage"}); err != nil {
		t.Fatal(err)
	}
	wantNotes(t, tx, "pelapor setelah triage", s.memberA.UserID, notify.TicketCreated)

	// Assign: developer yang di-assign diberi tahu.
	if err := st.Assign(ctx, s.superAdmin, no, &s.dev.UserID); err != nil {
		t.Fatal(err)
	}
	wantNotes(t, tx, "developer di-assign", s.dev.UserID, notify.TicketCreated, notify.Assigned)

	// Balasan publik: pelapor dan assignee; Admin Klien hanya bila mengaktifkan "Aktivitas PT" (bawaan mati).
	if err := st.AddMessage(ctx, s.superAdmin, no, MessageInput{Body: "Mohon kirim foto printernya", Internal: false}); err != nil {
		t.Fatal(err)
	}
	wantNotes(t, tx, "pelapor setelah balasan", s.memberA.UserID, notify.TicketCreated, notify.Reply)
	wantNotes(t, tx, "assignee setelah balasan", s.dev.UserID, notify.TicketCreated, notify.Assigned, notify.Reply)
	wantNotes(t, tx, "Admin Klien bawaan", s.adminA.UserID)
	adminA := notify.Viewer{UserID: s.adminA.UserID, ClientAdmin: true}
	if err := ns.SetPreferences(ctx, adminA, []notify.PreferenceInput{{Type: notify.OrgActivity, Channels: notify.Channels{InApp: true}}}); err != nil {
		t.Fatal(err)
	}
	// Pelapor mematikan email balasan: notifikasi tetap ada di lonceng tanpa email.
	member := notify.Viewer{UserID: s.memberA.UserID}
	if err := ns.SetPreferences(ctx, member, []notify.PreferenceInput{{Type: notify.Reply, Channels: notify.Channels{InApp: true}}}); err != nil {
		t.Fatal(err)
	}
	if err := ns.SetPreferences(ctx, member, []notify.PreferenceInput{{Type: notify.Assigned, Channels: notify.Channels{InApp: true}}}); err == nil {
		t.Fatal("klien tidak boleh mengatur jenis notifikasi internal")
	}
	if err := st.AddMessage(ctx, s.dev, no, MessageInput{Body: "Sudah kami cek, ini dari driver printer", Internal: false}); err != nil {
		t.Fatal(err)
	}
	wantNotes(t, tx, "Admin Klien setelah mengaktifkan Aktivitas PT", s.adminA.UserID, notify.OrgActivity)
	var emailPending bool
	_ = tx.QueryRow(ctx, `SELECT email_pending FROM notifications WHERE user_id = $1 ORDER BY id DESC LIMIT 1`, s.memberA.UserID).Scan(&emailPending)
	if emailPending {
		t.Fatal("email balasan sudah dimatikan pelapor")
	}

	// Catatan internal tidak pernah sampai ke klien (pelapor juga pengikut tiket).
	if err := st.AddMessage(ctx, s.superAdmin, no, MessageInput{Body: "Kemungkinan driver lama", Internal: true}); err != nil {
		t.Fatal(err)
	}
	wantNotes(t, tx, "pelapor setelah catatan internal", s.memberA.UserID, notify.TicketCreated, notify.Reply, notify.Reply)
	wantNotes(t, tx, "assignee setelah catatan internal", s.dev.UserID,
		notify.TicketCreated, notify.Assigned, notify.Reply, notify.InternalNote)

	// Status Ditinjau → Dikerjakan: pelapor diberi tahu dengan label klien; nama internal tampil "Tim Support".
	if err := st.ChangeStatus(ctx, s.superAdmin, no, StatusInput{Status: "in_progress"}); err != nil {
		t.Fatal(err)
	}
	page, err := ns.List(ctx, member, "", 20)
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Items) != 4 || page.Unread != 4 {
		t.Fatalf("lonceng pelapor: %d item, %d belum dibaca", len(page.Items), page.Unread)
	}
	top := page.Items[0]
	if top.Text != "Tim Support mengubah status menjadi Sedang dikerjakan" || top.Href != "/tiket/"+no {
		t.Fatalf("teks notifikasi status: %q %q", top.Text, top.Href)
	}
	if last := page.Items[3]; !strings.HasPrefix(last.Text, "Laporan Anda sudah diterima dengan nomor "+no) {
		t.Fatalf("konfirmasi laporan: %q", last.Text)
	}
	devPage, _ := ns.List(ctx, notify.Viewer{UserID: s.dev.UserID, Internal: true}, "", 2)
	if !devPage.More || len(devPage.Items) != 2 || devPage.Items[0].Href != "/internal/tiket/"+no {
		t.Fatalf("halaman notifikasi developer: %+v", devPage)
	}
	if !strings.Contains(devPage.Items[1].Text, "catatan internal") {
		t.Fatalf("developer melihat nama asli pelaku: %q", devPage.Items[1].Text)
	}

	// Isolasi: PT lain dan developer tanpa akses tidak menerima apa pun.
	wantNotes(t, tx, "Admin Klien B", s.adminB.UserID)
	wantNotes(t, tx, "developer PT B akhir", s.devB.UserID)

	// Email digabung: satu pekerjaan per user per tiket, berisi semua kejadian yang emailnya aktif.
	var jobsForMember int
	_ = tx.QueryRow(ctx, `SELECT count(*) FROM jobs WHERE kind = $1 AND payload->>'userId' = $2`, notify.JobEmail, s.memberA.UserID).Scan(&jobsForMember)
	if jobsForMember != 1 {
		t.Fatalf("mau 1 email gabungan untuk pelapor, dapat %d pekerjaan", jobsForMember)
	}
	var payload []byte
	_ = tx.QueryRow(ctx, `SELECT payload FROM jobs WHERE kind = $1 AND payload->>'userId' = $2`, notify.JobEmail, s.memberA.UserID).Scan(&payload)
	m := &captureMailer{}
	if err := notify.EmailJob(tx, m, "http://web.test")(ctx, payload); err != nil {
		t.Fatal(err)
	}
	if len(m.sent) != 1 {
		t.Fatalf("mau 1 email, dapat %d", len(m.sent))
	}
	e := m.sent[0]
	if e.To != "anggota@a.id" || !strings.Contains(e.Subject, no) || !strings.Contains(e.Text, "http://web.test/tiket/"+no) {
		t.Fatalf("email salah: %s / %s\n%s", e.To, e.Subject, e.Text)
	}
	// Konfirmasi, balasan pertama, dan status masuk; balasan kedua tidak (email balasan sudah dimatikan);
	// catatan internal tidak pernah.
	if !strings.Contains(e.Text, "Laporan Anda sudah diterima") || !strings.Contains(e.Text, "foto printer") ||
		!strings.Contains(e.Text, "Sedang dikerjakan") || strings.Contains(e.Text, "driver printer") || strings.Contains(e.Text, "driver lama") {
		t.Fatalf("isi email gabungan salah:\n%s", e.Text)
	}
	if err := notify.EmailJob(tx, m, "http://web.test")(ctx, payload); err != nil || len(m.sent) != 1 {
		t.Fatalf("menjalankan ulang tidak boleh mengirim email lagi: %v, %d email", err, len(m.sent))
	}

	// Membuka tiket menandai notifikasinya dibaca; akses dicabut = notifikasi lama tidak tampil lagi.
	if err := ns.MarkTicketRead(ctx, s.memberA.UserID, no); err != nil {
		t.Fatal(err)
	}
	if n, _ := ns.Unread(ctx, member); n != 0 {
		t.Fatalf("masih %d belum dibaca setelah tiket dibuka", n)
	}
	mustExec(t, tx, `DELETE FROM user_product_access WHERE user_id = $1`, s.memberA.UserID)
	if p, _ := ns.List(ctx, member, "", 20); len(p.Items) != 0 {
		t.Fatalf("notifikasi tiket yang tidak lagi boleh dilihat masih tampil: %d", len(p.Items))
	}
}
