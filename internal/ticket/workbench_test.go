package ticket

import (
	"context"
	"errors"
	"testing"
	"time"

	"helpdesk-api/internal/secretbox"
)

func TestKerjaDeveloper(t *testing.T) {
	tx := testTx(t)
	ctx := context.Background()
	s := seedData(t, tx)
	box, _ := secretbox.New("kunci-uji")
	st := PgStore{DB: tx, Secrets: box}

	no, _ := st.Create(ctx, s.memberA, bug(s.cpA))

	// Label: internal saja, ganti sekaligus, tercatat di riwayat internal.
	fe := one(t, tx, `INSERT INTO labels (name) VALUES ('frontend') RETURNING id`)
	be := one(t, tx, `INSERT INTO labels (name) VALUES ('backend') RETURNING id`)
	if err := st.SetLabels(ctx, s.memberA, no, []string{fe}); !errors.Is(err, ErrForbidden) {
		t.Fatalf("klien pasang label: %v", err)
	}
	field(t, st.SetLabels(ctx, s.dev, no, []string{"01a25e54-0000-7000-8000-000000000000"}), "labelIds")
	if err := st.SetLabels(ctx, s.dev, no, []string{fe, be, fe}); err != nil {
		t.Fatal(err)
	}
	if err := st.SetLabels(ctx, s.dev, no, []string{be}); err != nil {
		t.Fatal(err)
	}
	d, _ := st.Get(ctx, s.dev, no)
	if len(d.Labels) != 1 || d.Labels[0].Name != "backend" || !d.Permissions.Labels {
		t.Fatalf("label: %+v", d.Labels)
	}
	if res, _ := st.List(ctx, s.dev, Filter{View: "all", LabelID: be}); res.Total != 1 {
		t.Fatalf("filter label: %d", res.Total)
	}
	if res, _ := st.List(ctx, s.dev, Filter{View: "all", LabelID: fe}); res.Total != 0 {
		t.Fatalf("filter label lain: %d", res.Total)
	}
	if c, _ := st.Get(ctx, s.memberA, no); len(c.Labels) != 0 || len(c.TimeLogs) != 0 || c.ReporterLocale != "" {
		t.Fatal("klien tidak melihat data internal")
	}

	// Pengikut.
	if err := st.SetWatching(ctx, s.dev, no, true); err != nil {
		t.Fatal(err)
	}
	if d, _ := st.Get(ctx, s.dev, no); !d.Watching || len(d.Watchers) != 2 {
		t.Fatalf("pengikut: %v %+v", d.Watching, d.Watchers)
	}
	if err := st.SetWatching(ctx, s.dev, no, false); err != nil {
		t.Fatal(err)
	}
	if d, _ := st.Get(ctx, s.dev, no); d.Watching {
		t.Fatal("berhenti mengikuti")
	}
	if err := st.SetWatching(ctx, s.adminB, no, true); !errors.Is(err, ErrNotFound) {
		t.Fatalf("PT lain: %v", err)
	}

	// Catat waktu.
	today := time.Now().Format(time.DateOnly)
	field(t, st.AddTimeLog(ctx, s.dev, no, TimeLogInput{WorkDate: today, Minutes: 0}), "minutes")
	field(t, st.AddTimeLog(ctx, s.dev, no, TimeLogInput{WorkDate: "2099-01-01", Minutes: 30}), "workDate")
	if err := st.AddTimeLog(ctx, s.memberA, no, TimeLogInput{WorkDate: today, Minutes: 30}); !errors.Is(err, ErrForbidden) {
		t.Fatalf("klien catat waktu: %v", err)
	}
	if err := st.AddTimeLog(ctx, s.dev, no, TimeLogInput{WorkDate: today, Minutes: 90, Note: "Cek printer"}); err != nil {
		t.Fatal(err)
	}
	if err := st.AddTimeLog(ctx, s.superAdmin, no, TimeLogInput{WorkDate: today, Minutes: 30}); err != nil {
		t.Fatal(err)
	}
	d, _ = st.Get(ctx, s.dev, no)
	if d.TotalMinutes != 120 || len(d.TimeLogs) != 2 {
		t.Fatalf("total waktu: %d", d.TotalMinutes)
	}
	var saLog string
	for _, l := range d.TimeLogs {
		if l.UserID == s.superAdmin.UserID {
			saLog = l.ID
		}
	}
	if err := st.DeleteTimeLog(ctx, s.dev, no, saLog); !errors.Is(err, ErrNotFound) {
		t.Fatalf("hapus catatan orang lain: %v", err)
	}
	if err := st.DeleteTimeLog(ctx, s.superAdmin, no, saLog); err != nil {
		t.Fatal(err)
	}
}

func TestKolomRahasia(t *testing.T) {
	tx := testTx(t)
	ctx := context.Background()
	s := seedData(t, tx)
	box, _ := secretbox.New("kunci-uji")
	st := PgStore{DB: tx, Secrets: box}

	no, _ := st.Create(ctx, s.memberA, bug(s.cpA))
	field(t, st.AddSecret(ctx, s.memberA, no, SecretInput{Label: "cPanel"}), "value")
	if err := st.AddSecret(ctx, s.viewerA, no, SecretInput{Label: "cPanel", Value: "x"}); !errors.Is(err, ErrForbidden) {
		t.Fatalf("Pemantau: %v", err)
	}
	if err := (PgStore{DB: tx}).AddSecret(ctx, s.memberA, no, SecretInput{Label: "cPanel", Value: "x"}); !errors.Is(err, ErrSecretsDisabled) {
		t.Fatalf("tanpa kunci: %v", err)
	}
	if err := st.AddSecret(ctx, s.memberA, no, SecretInput{Label: "Akses cPanel", Value: "admin / Rahasia123"}); err != nil {
		t.Fatal(err)
	}
	var raw []byte
	_ = tx.QueryRow(ctx, `SELECT ciphertext FROM ticket_secrets`).Scan(&raw)
	if len(raw) == 0 || string(raw) == "admin / Rahasia123" {
		t.Fatal("rahasia harus tersimpan terenkripsi")
	}

	c, _ := st.Get(ctx, s.memberA, no)
	if len(c.Secrets) != 1 || c.Permissions.RevealSecret {
		t.Fatalf("klien: %+v", c.Secrets)
	}
	id := c.Secrets[0].ID
	// Developer yang belum di-assign tidak bisa membuka; setelah di-assign bisa; Super Admin selalu bisa.
	if _, err := st.RevealSecret(ctx, s.dev, no, id); !errors.Is(err, ErrForbidden) {
		t.Fatalf("belum di-assign: %v", err)
	}
	if _, err := st.RevealSecret(ctx, s.memberA, no, id); !errors.Is(err, ErrForbidden) {
		t.Fatalf("klien membuka: %v", err)
	}
	if err := st.Assign(ctx, s.dev, no, &s.dev.UserID); err != nil {
		t.Fatal(err)
	}
	if d, _ := st.Get(ctx, s.dev, no); !d.Permissions.RevealSecret {
		t.Fatal("assignee boleh membuka")
	}
	v, err := st.RevealSecret(ctx, s.dev, no, id)
	if err != nil || v != "admin / Rahasia123" {
		t.Fatalf("buka: %q %v", v, err)
	}
	if v, _ := st.RevealSecret(ctx, s.superAdmin, no, id); v != "admin / Rahasia123" {
		t.Fatal("Super Admin")
	}
	var audits int
	_ = tx.QueryRow(ctx, `SELECT count(*) FROM audit_logs WHERE action = 'secret.viewed' AND target_id = $1`, id).Scan(&audits)
	if audits != 2 {
		t.Fatalf("audit pembukaan: %d", audits)
	}

	// Tiket Selesai: isi dihapus, baris tetap ada.
	if err := st.ChangeStatus(ctx, s.dev, no, StatusInput{Status: "resolved"}); err != nil {
		t.Fatal(err)
	}
	d, _ := st.Get(ctx, s.dev, no)
	if len(d.Secrets) != 1 || d.Secrets[0].PurgedAt == nil || d.Permissions.AddSecret {
		t.Fatalf("setelah selesai: %+v", d.Secrets)
	}
	field(t, func() error { _, err := st.RevealSecret(ctx, s.dev, no, id); return err }(), "secret")
}

func TestTemplateBalasan(t *testing.T) {
	tx := testTx(t)
	ctx := context.Background()
	s := seedData(t, tx)
	st := PgStore{DB: tx}

	if _, err := st.CreateTemplate(ctx, s.memberA, TemplateInput{}); !errors.Is(err, ErrForbidden) {
		t.Fatalf("klien: %v", err)
	}
	_, err := st.CreateTemplate(ctx, s.dev, TemplateInput{Title: "Minta screenshot", BodyID: "x", SetsStatus: "closed"})
	field(t, err, "setsStatus")
	shared, err := st.CreateTemplate(ctx, s.dev, TemplateInput{Title: "Minta screenshot", BodyID: "Mohon kirim screenshot", BodyEN: "Please send a screenshot", SetsStatus: "need_info", Shared: true})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.CreateTemplate(ctx, s.dev, TemplateInput{Title: "Pribadi", BodyID: "a", BodyEN: "b"}); err != nil {
		t.Fatal(err)
	}
	mine, _ := st.ListTemplates(ctx, s.dev)
	other, _ := st.ListTemplates(ctx, s.devB)
	if len(mine) != 2 || len(other) != 1 || other[0].Editable {
		t.Fatalf("daftar: %d / %+v", len(mine), other)
	}
	if err := st.UpdateTemplate(ctx, s.devB, shared, TemplateInput{Title: "x", BodyID: "a", BodyEN: "b"}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("ubah milik orang lain: %v", err)
	}
	if err := st.UpdateTemplate(ctx, s.superAdmin, shared, TemplateInput{Title: "Minta tangkapan layar", BodyID: "a", BodyEN: "b", Shared: true}); err != nil {
		t.Fatal(err)
	}
	if err := st.DeleteTemplate(ctx, s.dev, shared); err != nil {
		t.Fatal(err)
	}
	if got, _ := st.ListTemplates(ctx, s.devB); len(got) != 0 {
		t.Fatal("terhapus")
	}
}
