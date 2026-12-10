package ticket

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v2"
)

func ghSign(secret string, body []byte) string {
	m := hmac.New(sha256.New, []byte(secret))
	m.Write(body)
	return "sha256=" + hex.EncodeToString(m.Sum(nil))
}

func TestTicketRefsDanTandaTangan(t *testing.T) {
	got := ticketRefs("fix PTA-0012 dan pta-0012, lihat UJ-0001;", "branch fix/TB-12345", "SHA-256 bukan tiket", "XPTA-00x1")
	if !slices.Equal(got, []string{"PTA-0012", "UJ-0001", "TB-12345"}) {
		t.Fatalf("ticketRefs = %v", got)
	}
	body := []byte(`{"zen":"halo"}`)
	sig := ghSign("rahasia", body)
	if !validGitHubSignature([]byte("rahasia"), body, sig) {
		t.Fatal("tanda tangan valid ditolak")
	}
	for _, bad := range []string{"", "sha1=" + sig[7:], ghSign("lain", body), "sha256=zz", sig[:len(sig)-2]} {
		if validGitHubSignature([]byte("rahasia"), body, bad) {
			t.Errorf("tanda tangan %q harus ditolak", bad)
		}
	}
	if validGitHubSignature(nil, body, ghSign("", body)) {
		t.Fatal("tanpa rahasia harus ditolak")
	}
	if validGitHubSignature([]byte("rahasia"), []byte(`{"zen":"ubah"}`), sig) {
		t.Fatal("isi yang diubah harus ditolak")
	}
}

func TestGitHubPengaturan(t *testing.T) {
	tx := testTx(t)
	ctx := context.Background()
	s := seedData(t, tx)
	mustExec(t, tx, `DELETE FROM app_settings WHERE key LIKE 'integration.github.%'`)
	st := PgStore{DB: tx, Secrets: testBox(t)}

	if _, err := (PgStore{DB: tx}).CreateGitHubSecret(ctx, s.superAdmin); !errors.Is(err, ErrSecretsDisabled) {
		t.Fatalf("tanpa ENCRYPTION_KEY: %v", err)
	}
	for _, a := range []Actor{s.dev, s.adminA} {
		if _, err := st.CreateGitHubSecret(ctx, a); !errors.Is(err, ErrForbidden) {
			t.Fatalf("bukan Super Admin tidak boleh membuat rahasia: %v", err)
		}
		if _, err := st.GitHubStatus(ctx, a, ""); !errors.Is(err, ErrForbidden) {
			t.Fatalf("bukan Super Admin tidak boleh melihat integrasi: %v", err)
		}
	}
	res, err := st.GitHubStatus(ctx, s.superAdmin, "http://api/webhooks/github")
	if err != nil || res.Configured || !res.EncryptionReady || res.WebhookURL != "http://api/webhooks/github" {
		t.Fatalf("status awal: %+v %v", res, err)
	}
	if err := st.DeleteGitHubSecret(ctx, s.superAdmin); !errors.Is(err, errGitHubNotConfigured) {
		t.Fatalf("hapus sebelum ada: %v", err)
	}

	secret, err := st.CreateGitHubSecret(ctx, s.superAdmin)
	if err != nil || !strings.HasPrefix(secret, "hdgh_") || len(secret) != 5+64 {
		t.Fatalf("rahasia: %q %v", secret, err)
	}
	var raw string
	_ = tx.QueryRow(ctx, `SELECT value::text FROM app_settings WHERE key = $1`, githubSecretKey).Scan(&raw)
	if strings.Contains(raw, secret) || strings.Contains(raw, secret[5:]) {
		t.Fatal("rahasia tersimpan tanpa enkripsi")
	}
	if got, err := st.githubSecret(ctx); err != nil || string(got) != secret {
		t.Fatalf("buka rahasia: %v", err)
	}
	if _, err := (PgStore{DB: tx}).githubSecret(ctx); !errors.Is(err, errGitHubNotConfigured) {
		t.Fatalf("tanpa ENCRYPTION_KEY rahasia tidak bisa dibuka: %v", err)
	}
	res, _ = st.GitHubStatus(ctx, s.superAdmin, "")
	if !res.Configured || res.SecretCreatedAt == nil || res.SecretCreatedBy != "sa@tes.id" {
		t.Fatalf("status setelah dibuat: %+v", res)
	}
	again, err := st.CreateGitHubSecret(ctx, s.superAdmin)
	if err != nil || again == secret {
		t.Fatalf("buat ulang harus menghasilkan rahasia baru: %v", err)
	}
	if err := st.DeleteGitHubSecret(ctx, s.superAdmin); err != nil {
		t.Fatal(err)
	}
	if res, _ = st.GitHubStatus(ctx, s.superAdmin, ""); res.Configured {
		t.Fatal("rahasia sudah dihapus")
	}
	var actions []string
	rows, _ := tx.Query(ctx, `SELECT action || ':' || details::text FROM audit_logs WHERE action LIKE 'integration.github_secret.%' AND actor_id = $1 ORDER BY id`, s.superAdmin.UserID)
	for rows.Next() {
		var a string
		_ = rows.Scan(&a)
		if strings.Contains(a, "hdgh_") {
			t.Fatal("audit tidak boleh memuat rahasia")
		}
		actions = append(actions, strings.SplitN(a, ":", 2)[0])
	}
	rows.Close()
	want := []string{"integration.github_secret.create", "integration.github_secret.create", "integration.github_secret.delete"}
	if !slices.Equal(actions, want) {
		t.Fatalf("audit = %v", actions)
	}
}

func TestGitHubWebhook(t *testing.T) {
	tx := testTx(t)
	ctx := context.Background()
	s := seedData(t, tx)
	mustExec(t, tx, `DELETE FROM app_settings WHERE key LIKE 'integration.github.%'`)
	st := PgStore{DB: tx, Secrets: testBox(t)}
	noA, err := st.Create(ctx, s.memberA, bug(s.cpA))
	if err != nil {
		t.Fatal(err)
	}
	noB, err := st.Create(ctx, s.adminB, bug(s.cpB))
	if err != nil {
		t.Fatal(err)
	}

	h := &Handler{Ext: st}
	// BodyLimit server sungguhan (MAX_UPLOAD_MB) jauh di atas MaxWebhookBytes; di sini ditiru supaya batas webhook teruji.
	app := fiber.New(fiber.Config{BodyLimit: 2 * MaxWebhookBytes, ErrorHandler: func(c *fiber.Ctx, err error) error {
		code := fiber.StatusInternalServerError
		var e *fiber.Error
		if errors.As(err, &e) {
			code = e.Code
		} else {
			t.Errorf("error tak terduga: %v", err)
		}
		return c.Status(code).JSON(fiber.Map{"error": fiber.Map{"message": err.Error()}})
	}})
	h.mountGitHubWebhook(app)

	secret := ""
	send := func(event string, payload any, sig string) (int, map[string]any) {
		t.Helper()
		var body []byte
		if b, ok := payload.([]byte); ok {
			body = b
		} else {
			body, _ = json.Marshal(payload)
		}
		req := httptest.NewRequest("POST", "/webhooks/github", bytes.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-GitHub-Event", event)
		req.Header.Set("X-GitHub-Delivery", "guid-"+event)
		if sig == "auto" {
			sig = ghSign(secret, body)
		}
		if sig != "" {
			req.Header.Set("X-Hub-Signature-256", sig)
		}
		resp, err := app.Test(req, -1)
		if err != nil {
			t.Fatal(err)
		}
		raw, _ := io.ReadAll(resp.Body)
		var m map[string]any
		_ = json.Unmarshal(raw, &m)
		return resp.StatusCode, m
	}
	ping := map[string]any{"zen": "Keep it simple.", "hook_id": 1}

	// Rahasia belum dibuat → ditolak.
	if code, _ := send("ping", ping, ghSign("apa-saja", []byte("{}"))); code != fiber.StatusServiceUnavailable {
		t.Fatalf("tanpa rahasia: %d", code)
	}
	if secret, err = st.CreateGitHubSecret(ctx, s.superAdmin); err != nil {
		t.Fatal(err)
	}

	// Tanda tangan tidak ada / salah.
	if code, _ := send("ping", ping, ""); code != fiber.StatusUnauthorized {
		t.Fatalf("tanpa tanda tangan: %d", code)
	}
	if code, _ := send("ping", ping, ghSign("rahasia-lain", []byte(`{"zen":"Keep it simple.","hook_id":1}`))); code != fiber.StatusUnauthorized {
		t.Fatalf("tanda tangan salah: %d", code)
	}
	if res, _ := st.GitHubStatus(ctx, s.superAdmin, ""); res.LastDelivery == nil || res.LastDelivery.Result != "invalid_signature" {
		t.Fatalf("pengiriman terakhir harus invalid_signature: %+v", res.LastDelivery)
	}
	if code, _ := send("ping", ping, "auto"); code != fiber.StatusOK {
		t.Fatalf("ping: %d", code)
	}
	if code, _ := send("issues", map[string]any{"action": "opened"}, "auto"); code != fiber.StatusNoContent {
		t.Fatalf("event lain: %d", code)
	}
	if code, _ := send("push", []byte(`{"ref":`), "auto"); code != fiber.StatusBadRequest {
		t.Fatalf("payload rusak: %d", code)
	}
	if code, _ := send("push", bytes.Repeat([]byte(" "), MaxWebhookBytes+1), "auto"); code != fiber.StatusRequestEntityTooLarge {
		t.Fatalf("payload terlalu besar: %d", code)
	}

	var notifBefore int
	_ = tx.QueryRow(ctx, `SELECT count(*) FROM notifications`).Scan(&notifBefore)
	var jobsBefore int
	_ = tx.QueryRow(ctx, `SELECT count(*) FROM jobs`).Scan(&jobsBefore)

	repo := map[string]any{"full_name": "andi/kasir", "html_url": "https://github.com/andi/kasir"}
	commit := func(sha, msg string) map[string]any {
		return map[string]any{"id": sha, "message": msg, "url": "https://github.com/andi/kasir/commit/" + sha,
			"author": map[string]any{"name": "Andi", "username": "andi"}}
	}
	sha1 := strings.Repeat("a1", 20)
	push := map[string]any{"ref": "refs/heads/main", "repository": repo, "commits": []any{
		commit(sha1, "fix "+strings.ToLower(noA)+" dan "+noB+": struk zebrakuda\n\nDetail panjang"),
		commit(strings.Repeat("b2", 20), "refactor TA-9999 yang tidak ada"),
		commit(strings.Repeat("c3", 20), "chore: tanpa nomor tiket"),
		commit("bukan-sha", "fix "+noA),
	}}
	code, m := send("push", push, "auto")
	if code != fiber.StatusOK || m["recorded"] != float64(2) {
		t.Fatalf("push: %d %v", code, m)
	}
	if tk, _ := m["tickets"].([]any); len(tk) != 2 || tk[0] != noA || tk[1] != noB {
		t.Fatalf("tiket yang tercatat: %v", m["tickets"])
	}
	// Push ulang (mis. commit yang sama masuk lagi lewat merge/force push): tidak dobel.
	if code, m = send("push", push, "auto"); code != fiber.StatusOK || m["recorded"] != float64(0) {
		t.Fatalf("push ulang: %d %v", code, m)
	}

	pr := func(action string, merged bool) map[string]any {
		return map[string]any{"action": action, "repository": repo, "pull_request": map[string]any{
			"number": 7, "title": "Perbaikan cetak struk", "body": "Menutup " + noA, "html_url": "https://github.com/andi/kasir/pull/7",
			"merged": merged, "head": map[string]any{"ref": "fix/" + noA}, "user": map[string]any{"login": "andi"},
			"merged_by": map[string]any{"login": "budi"}}}
	}
	if code, m = send("pull_request", pr("opened", false), "auto"); code != fiber.StatusOK || m["recorded"] != float64(1) {
		t.Fatalf("PR dibuka: %d %v", code, m)
	}
	if code, m = send("pull_request", pr("opened", false), "auto"); m["recorded"] != float64(0) {
		t.Fatalf("kiriman ulang PR dibuka tidak boleh dobel: %d %v", code, m)
	}
	if code, m = send("pull_request", pr("synchronize", false), "auto"); code != fiber.StatusOK || m["result"] != "ignored" {
		t.Fatalf("aksi PR lain diabaikan: %d %v", code, m)
	}
	if code, m = send("pull_request", pr("closed", false), "auto"); m["result"] != "ignored" {
		t.Fatalf("PR ditutup tanpa merge diabaikan: %d %v", code, m)
	}
	if code, m = send("pull_request", pr("closed", true), "auto"); code != fiber.StatusOK || m["recorded"] != float64(1) {
		t.Fatalf("PR merged: %d %v", code, m)
	}
	if res, _ := st.GitHubStatus(ctx, s.superAdmin, ""); res.LastDelivery == nil || res.LastDelivery.Result != "ok" ||
		res.LastDelivery.Event != "pull_request" || res.LastDelivery.Repo != "andi/kasir" || res.LastDelivery.Recorded != 1 {
		t.Fatalf("pengiriman terakhir: %+v", res.LastDelivery)
	}

	var refs int
	_ = tx.QueryRow(ctx, `SELECT count(*) FROM git_references r JOIN tickets t ON t.id = r.ticket_id WHERE t.ticket_no = $1`, noA).Scan(&refs)
	if refs != 2 {
		t.Fatalf("rujukan %s = %d, mau 2 (1 commit + 1 PR)", noA, refs)
	}
	var notifAfter, jobsAfter int
	_ = tx.QueryRow(ctx, `SELECT count(*) FROM notifications`).Scan(&notifAfter)
	_ = tx.QueryRow(ctx, `SELECT count(*) FROM jobs`).Scan(&jobsAfter)
	if notifAfter != notifBefore || jobsAfter != jobsBefore {
		t.Fatalf("git tidak membuat notifikasi/email: notif %d→%d, jobs %d→%d", notifBefore, notifAfter, jobsBefore, jobsAfter)
	}

	// Internal: pesan git + panel Git.
	d, err := st.Get(ctx, s.dev, noA)
	if err != nil {
		t.Fatal(err)
	}
	var gits []GitInfo
	for _, msg := range d.Messages {
		if msg.Kind == "git" {
			if msg.Git == nil || msg.Visibility != "internal" || msg.Author != nil {
				t.Fatalf("pesan git: %+v", msg)
			}
			gits = append(gits, *msg.Git)
		}
	}
	if len(gits) != 3 || gits[0].Type != "commit" || gits[0].Ref != sha1 || gits[0].Title != "fix "+strings.ToLower(noA)+" dan "+noB+": struk zebrakuda" ||
		gits[0].Branch != "main" || gits[0].Author != "Andi" || gits[1].Action != "opened" || gits[2].Action != "merged" || gits[2].Author != "budi" {
		t.Fatalf("timeline git: %+v", gits)
	}
	if len(d.GitRefs) != 2 {
		t.Fatalf("panel Git: %+v", d.GitRefs)
	}
	for _, g := range d.GitRefs {
		if g.Type == "pull_request" && (g.Ref != "7" || g.State != "merged" || g.URL != "https://github.com/andi/kasir/pull/7") {
			t.Fatalf("PR di panel: %+v", g)
		}
	}
	if res, _ := st.Search(ctx, s.dev, "zebrakuda"); len(res.Tickets) != 1 {
		t.Fatalf("internal boleh menemukan lewat pesan git: %+v", res.Tickets)
	}

	// Klien: tidak pernah melihat pesan maupun rujukan git (termasuk pencarian Ctrl+K).
	for _, a := range []Actor{s.memberA, s.adminA, s.viewerA} {
		d, err := st.Get(ctx, a, noA)
		if err != nil {
			t.Fatal(err)
		}
		b, _ := json.Marshal(d)
		if d.GitRefs != nil || strings.Contains(string(b), `"git"`) || strings.Contains(string(b), "zebrakuda") || strings.Contains(string(b), "andi/kasir") {
			t.Fatalf("git bocor ke klien: %s", b)
		}
		if res, _ := st.Search(ctx, a, "zebrakuda"); len(res.Tickets) != 0 {
			t.Fatalf("pencarian klien menemukan pesan git: %+v", res.Tickets)
		}
	}
	// Developer tanpa akses ke PT B tidak melihat tiket B sama sekali.
	if _, err := st.Get(ctx, s.dev, noB); !errors.Is(err, ErrNotFound) {
		t.Fatalf("developer PT A membuka tiket PT B: %v", err)
	}
}
