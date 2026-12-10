package ticket

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"helpdesk-api/internal/notify"
	"helpdesk-api/internal/sweep"
)

func TestRingkasanEmail(t *testing.T) {
	tx := testTx(t)
	ctx := context.Background()
	s := seedData(t, tx)
	st := PgStore{DB: tx}
	withContract(t, tx, s.cpA, "free")
	ns := notify.Store{DB: tx}

	// Jam kirim 0 supaya tes tidak bergantung jam saat berjalan; devB mematikan ringkasan.
	for _, a := range []Actor{s.dev, s.superAdmin, s.adminA, s.adminB, s.memberA} {
		v := notify.Viewer{UserID: a.UserID, Internal: a.Internal, ClientAdmin: a.ClientRole == "admin"}
		err := ns.SetDigest(ctx, v, notify.DigestInput{Enabled: true, SendHour: 0})
		if a == s.memberA {
			if err != notify.ErrDigestUnavailable {
				t.Fatalf("anggota klien: err = %v, mau ErrDigestUnavailable", err)
			}
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	if err := ns.SetDigest(ctx, notify.Viewer{UserID: s.devB.UserID, Internal: true}, notify.DigestInput{Enabled: false, SendHour: 0}); err != nil {
		t.Fatal(err)
	}
	if err := ns.SetDigest(ctx, notify.Viewer{UserID: s.dev.UserID, Internal: true}, notify.DigestInput{Enabled: true, SendHour: 24}); err != notify.ErrDigestHour {
		t.Fatalf("jam 24: err = %v", err)
	}

	baru, _ := st.Create(ctx, s.memberA, bug(s.cpA))    // baru + menunggu developer
	tugas, _ := st.Create(ctx, s.memberA, bug(s.cpA))   // di-assign ke dev, SLA terlewati
	tunggu, _ := st.Create(ctx, s.memberA, bug(s.cpA))  // menunggu klien
	selesai, _ := st.Create(ctx, s.memberA, bug(s.cpA)) // selesai minggu ini
	lain, _ := st.Create(ctx, s.adminB, bug(s.cpB))     // PT lain
	mustExec(t, tx, `UPDATE tickets SET assignee_id = $2, status = 'in_progress' WHERE ticket_no = $1`, tugas, s.dev.UserID)
	mustExec(t, tx, `UPDATE ticket_sla SET resolution_breached = true WHERE ticket_id = (SELECT id FROM tickets WHERE ticket_no = $1)`, tugas)
	mustExec(t, tx, `UPDATE tickets SET assignee_id = $2, status = 'need_info', waiting_since = now() WHERE ticket_no = $1`, tunggu, s.dev.UserID)
	mustExec(t, tx, `UPDATE tickets SET assignee_id = $2, status = 'resolved', close_reason = 'developer_resolved', resolved_at = now() - interval '2 days'
		WHERE ticket_no = $1`, selesai, s.dev.UserID)
	for i, cp := range []string{s.cpA, s.cpB} {
		mustExec(t, tx, `
			WITH r AS (INSERT INTO releases (product_id, version, status, created_by)
			           SELECT product_id, $3, 'released', $2 FROM client_products WHERE id = $1::uuid RETURNING id)
			INSERT INTO release_deployments (release_id, client_product_id, deployed_by) SELECT id, $1::uuid, $2 FROM r`,
			cp, s.superAdmin.UserID, []string{"9.1.0", "9.2.0"}[i])
	}

	now := time.Now()
	for range 2 {
		if err := sweep.Digests(ctx, tx, now); err != nil {
			t.Fatal(err)
		}
	}
	digestOf := func(a Actor) (notify.Digest, int) {
		t.Helper()
		rows, err := tx.Query(ctx, `SELECT payload->'digest' FROM jobs WHERE kind = $1 AND payload->>'userId' = $2`, notify.JobDigest, a.UserID)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		var d notify.Digest
		n := 0
		for rows.Next() {
			var raw []byte
			if err := rows.Scan(&raw); err != nil {
				t.Fatal(err)
			}
			_ = json.Unmarshal(raw, &d)
			n++
		}
		return d, n
	}
	section := func(d notify.Digest, key string) []string {
		for _, sec := range d.Sections {
			if sec.Key == key {
				var nos []string
				for _, it := range sec.Items {
					nos = append(nos, it.No)
				}
				return nos
			}
		}
		t.Fatalf("bagian %s tidak ada", key)
		return nil
	}
	same := func(label string, got []string, want ...string) {
		t.Helper()
		slices.Sort(got)
		slices.Sort(want)
		if strings.Join(got, ",") != strings.Join(want, ",") {
			t.Errorf("%s = %v, mau %v", label, got, want)
		}
	}

	dev, n := digestOf(s.dev)
	if n != 1 || dev.Kind != notify.DigestDaily {
		t.Fatalf("dev: %d email, jenis %q; mau tepat 1 harian", n, dev.Kind)
	}
	same("dev baru", section(dev, notify.SecNew), baru, tugas, tunggu, selesai) // tanpa tiket PT lain
	same("dev menunggu", section(dev, notify.SecWaiting), baru)
	same("dev SLA", section(dev, notify.SecSLA), tugas)
	same("dev di-assign", section(dev, notify.SecAssigned), tugas, tunggu)
	if f := dev.Sections[2].Items[0].Flag; f != "breached" {
		t.Errorf("tanda SLA = %q", f)
	}
	sa, n := digestOf(s.superAdmin)
	if n != 1 || !strings.Contains(strings.Join(section(sa, notify.SecNew), ","), lain) {
		t.Errorf("Super Admin melihat semua PT: %d email, baru %v", n, section(sa, notify.SecNew))
	}
	if _, n := digestOf(s.devB); n != 0 {
		t.Errorf("devB mematikan ringkasan tapi dapat %d email", n)
	}
	if _, n := digestOf(s.memberA); n != 0 {
		t.Errorf("anggota klien dapat %d email", n)
	}

	adm, n := digestOf(s.adminA)
	if n != 1 || adm.Kind != notify.DigestWeekly {
		t.Fatalf("Admin Klien: %d email, jenis %q", n, adm.Kind)
	}
	same("klien menunggu", section(adm, notify.SecAction), tunggu)
	same("klien selesai", section(adm, notify.SecResolved), selesai)
	if rel := section(adm, notify.SecReleases); len(rel) != 1 || adm.Sections[2].Items[0].Href != "/produk/"+s.cpA {
		t.Errorf("rilis klien = %+v", adm.Sections[2])
	}
	// adminB: tiketnya masih baru, tidak ada rilis terpasang di minggu ini selain cpB → hanya rilis.
	admB, _ := digestOf(s.adminB)
	same("adminB menunggu", section(admB, notify.SecAction))
	if len(section(admB, notify.SecReleases)) != 1 {
		t.Errorf("adminB rilis: %+v", admB.Sections[2])
	}

	// Periode tercatat; periode berikutnya mengirim lagi.
	var period time.Time
	var sent *time.Time
	if err := tx.QueryRow(ctx, `SELECT last_period, last_sent_at FROM email_digests WHERE user_id = $1`, s.dev.UserID).Scan(&period, &sent); err != nil || sent == nil {
		t.Fatalf("email_digests dev: %v, last_sent_at %v", err, sent)
	}
	mustExec(t, tx, `UPDATE email_digests SET last_period = last_period - 1 WHERE user_id = $1`, s.dev.UserID)
	if err := sweep.Digests(ctx, tx, now); err != nil {
		t.Fatal(err)
	}
	if _, n := digestOf(s.dev); n != 2 {
		t.Errorf("periode berikutnya: %d email, mau 2", n)
	}

	// Periode kosong: tercatat tanpa email.
	mustExec(t, tx, `UPDATE tickets SET status = 'cancelled', close_reason = 'invalid' WHERE ticket_no = $1`, tunggu)
	mustExec(t, tx, `DELETE FROM release_deployments WHERE client_product_id = $1`, s.cpA)
	mustExec(t, tx, `UPDATE tickets SET resolved_at = now() - interval '9 days' WHERE ticket_no = $1`, selesai)
	mustExec(t, tx, `UPDATE email_digests SET last_period = last_period - 7 WHERE user_id = $1`, s.adminA.UserID)
	if err := sweep.Digests(ctx, tx, now); err != nil {
		t.Fatal(err)
	}
	if _, n := digestOf(s.adminA); n != 1 {
		t.Errorf("periode kosong tetap mengirim: %d email", n)
	}
	var caught bool
	if err := tx.QueryRow(ctx, `SELECT last_period >= date_trunc('week', now() AT TIME ZONE 'Asia/Jakarta')::date FROM email_digests WHERE user_id = $1`, s.adminA.UserID).Scan(&caught); err != nil || !caught {
		t.Errorf("periode kosong tidak tercatat: %v", err)
	}

	// Email dalam bahasa penerima.
	m := notify.DigestMail("en", "dev@tes.id", "Dev", dev, "https://hd.test")
	for _, want := range []string{"daily summary", "Assigned to you (2)", "SLA missed", "https://hd.test/internal/tiket/" + tugas, "In progress"} {
		if !strings.Contains(m.Text, want) || !strings.Contains(m.HTML, want) {
			t.Errorf("email en tidak memuat %q:\n%s", want, m.Text)
		}
	}
	if m := notify.DigestMail("id", "a@a.id", "A", adm, ""); !strings.Contains(m.Subject, "Ringkasan mingguan") || !strings.Contains(m.Text, "Menunggu jawaban Anda") {
		t.Errorf("email id klien:\n%s\n%s", m.Subject, m.Text)
	}
}
