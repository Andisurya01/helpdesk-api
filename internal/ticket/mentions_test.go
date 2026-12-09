package ticket

import (
	"context"
	"testing"

	"helpdesk-api/internal/notify"
)

// Mention hanya untuk user internal yang boleh melihat tiket dan namanya tertulis "@Nama" di catatan.
func TestMentionCatatanInternal(t *testing.T) {
	tx := testTx(t)
	ctx := context.Background()
	st := PgStore{DB: tx}
	s := seedData(t, tx)
	mustExec(t, tx, `UPDATE users SET name = 'Budi Dev' WHERE id = $1`, s.dev.UserID)
	mustExec(t, tx, `UPDATE users SET name = 'Rina B' WHERE id = $1`, s.devB.UserID)

	no, err := st.Create(ctx, s.memberA, bug(s.cpA))
	if err != nil {
		t.Fatal(err)
	}
	// dev: sah. devB: tidak punya akses ke PT A. adminA: klien. superAdmin: pelaku sendiri.
	// Nama devB tertulis tapi tetap ditolak; ID asal-asalan diabaikan.
	in := MessageInput{
		Body:     "@budi dev tolong cek driver printernya. cc @Rina B",
		Internal: true,
		Mentions: []string{s.dev.UserID, s.devB.UserID, s.adminA.UserID, s.superAdmin.UserID, "bukan-uuid", s.dev.UserID},
	}
	if err := st.AddMessage(ctx, s.superAdmin, no, in); err != nil {
		t.Fatal(err)
	}
	var mentions, watcher int
	_ = tx.QueryRow(ctx, `SELECT count(*) FROM message_mentions`).Scan(&mentions)
	_ = tx.QueryRow(ctx, `SELECT count(*) FROM ticket_watchers WHERE user_id = $1 AND source = 'mention'`, s.dev.UserID).Scan(&watcher)
	if mentions != 1 || watcher != 1 {
		t.Fatalf("mau 1 mention dan developer jadi pengikut, dapat %d mention, %d pengikut", mentions, watcher)
	}
	wantNotes(t, tx, "developer di-mention", s.dev.UserID, notify.TicketCreated, notify.Mention)
	wantNotes(t, tx, "developer tanpa akses", s.devB.UserID)
	wantNotes(t, tx, "Admin Klien", s.adminA.UserID)

	// Nama tidak tertulis di catatan = bukan mention (tidak ada mention tersembunyi).
	if err := st.AddMessage(ctx, s.superAdmin, no, MessageInput{Body: "Sudah dicek", Internal: true, Mentions: []string{s.dev.UserID}}); err != nil {
		t.Fatal(err)
	}
	_ = tx.QueryRow(ctx, `SELECT count(*) FROM message_mentions`).Scan(&mentions)
	if mentions != 1 {
		t.Fatalf("mention tanpa @nama di teks seharusnya diabaikan, ada %d", mentions)
	}
	// Sebagai pengikut, developer tetap mendapat catatan internal berikutnya.
	wantNotes(t, tx, "developer pengikut", s.dev.UserID, notify.TicketCreated, notify.Mention, notify.InternalNote)

	// Mention di balasan publik diabaikan (klien tidak boleh tahu siapa yang di-mention).
	if err := st.AddMessage(ctx, s.superAdmin, no, MessageInput{Body: "Halo @Budi Dev", Mentions: []string{s.dev.UserID}}); err != nil {
		t.Fatal(err)
	}
	_ = tx.QueryRow(ctx, `SELECT count(*) FROM message_mentions`).Scan(&mentions)
	if mentions != 1 {
		t.Fatalf("balasan publik tidak boleh menyimpan mention, ada %d", mentions)
	}

	// Detail tiket untuk internal memuat siapa yang di-mention di setiap catatan.
	d, err := st.Get(ctx, s.dev, no)
	if err != nil {
		t.Fatal(err)
	}
	var found bool
	for _, m := range d.Messages {
		if m.Visibility == "internal" && len(m.Mentions) == 1 && m.Mentions[0].Name == "Budi Dev" {
			found = true
		}
		if m.Visibility == "public" && m.Mentions != nil {
			t.Fatal("balasan publik tidak boleh membawa daftar mention")
		}
	}
	if !found {
		t.Fatal("daftar mention tidak ada di detail tiket")
	}

	page, _ := notify.Store{DB: tx}.List(ctx, notify.Viewer{UserID: s.dev.UserID, Internal: true}, "", 10)
	got := ""
	for _, it := range page.Items {
		if it.EventType == notify.Mention {
			got = it.Text
		}
	}
	if got != "sa@tes.id menyebut Anda di catatan internal: “@budi dev tolong cek driver printernya. cc @Rina B”" {
		t.Fatalf("teks notifikasi mention: %q", got)
	}
}
