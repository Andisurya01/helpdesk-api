package ticket

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/jackc/pgx/v5"

	"helpdesk-api/internal/secretbox"
	"helpdesk-api/internal/storage"
)

func TestNormalizeOrigin(t *testing.T) {
	ok := map[string]string{
		"https://App.Contoh.co.id/":  "https://app.contoh.co.id",
		"http://localhost:3005":      "http://localhost:3005",
		" https://contoh.id:8443 ":   "https://contoh.id:8443",
		"https://xn--contoh-9ua.com": "https://xn--contoh-9ua.com",
	}
	for in, want := range ok {
		if got, valid := normalizeOrigin(in); !valid || got != want {
			t.Errorf("normalizeOrigin(%q) = %q %v, mau %q", in, got, valid, want)
		}
	}
	for _, in := range []string{"", "contoh.id", "ftp://contoh.id", "https://contoh.id/app", "https://*.contoh.id",
		"https://contoh.id?x=1", "https://u:p@contoh.id", "null", "javascript:alert(1)"} {
		if got, valid := normalizeOrigin(in); valid {
			t.Errorf("normalizeOrigin(%q) harus ditolak, dapat %q", in, got)
		}
	}
}

func TestUserHashDanLimiter(t *testing.T) {
	// Contoh untuk dokumentasi: backend klien menghitung HMAC-SHA256 atas email huruf kecil tanpa spasi.
	h := UserHash("whs_rahasia", "  Budi@Contoh.ID ")
	if h != UserHash("whs_rahasia", "budi@contoh.id") || len(h) != 64 {
		t.Fatalf("userHash harus sama untuk email yang dinormalkan: %s", h)
	}
	if !validSignature([]byte("whs_rahasia"), "budi@contoh.id", strings.ToUpper(h)) {
		t.Fatal("hex huruf besar tetap valid")
	}
	if validSignature([]byte("whs_lain"), "budi@contoh.id", h) || validSignature(nil, "budi@contoh.id", h) ||
		validSignature([]byte("whs_rahasia"), "budi@contoh.id", "zz") {
		t.Fatal("tanda tangan salah/tanpa rahasia harus ditolak")
	}

	now := time.Date(2026, 12, 10, 9, 0, 0, 0, time.UTC)
	l := NewLimiter(2, 10*time.Minute)
	l.now = func() time.Time { return now }
	if !l.Allow("k|1") || !l.Allow("k|1") || l.Allow("k|1") {
		t.Fatal("percobaan ketiga dalam 10 menit harus ditolak")
	}
	if !l.Allow("k|2") {
		t.Fatal("IP lain punya jatah sendiri")
	}
	now = now.Add(11 * time.Minute)
	if !l.Allow("k|1") {
		t.Fatal("setelah jendela lewat, boleh lagi")
	}
}

func testBox(t *testing.T) *secretbox.Box {
	t.Helper()
	b, err := secretbox.New("kunci-enkripsi-khusus-tes")
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestWidgetKelolaKunci(t *testing.T) {
	tx := testTx(t)
	ctx := context.Background()
	s := seedData(t, tx)
	st := PgStore{DB: tx, Secrets: testBox(t)}
	var orgA string
	_ = tx.QueryRow(ctx, `SELECT organization_id FROM client_products WHERE id = $1`, s.cpA).Scan(&orgA)

	in := WidgetKeyInput{Label: "Web kasir", AllowedOrigins: []string{"https://kasir.contoh.id/", "https://KASIR.contoh.id"}}
	if _, err := st.CreateWidgetKey(ctx, s.dev, s.cpA, in); !errors.Is(err, ErrForbidden) {
		t.Fatalf("developer tidak boleh membuat kunci: %v", err)
	}
	if _, err := st.CreateWidgetKey(ctx, s.adminA, s.cpA, in); !errors.Is(err, ErrForbidden) {
		t.Fatalf("Admin Klien tidak boleh membuat kunci: %v", err)
	}
	var fe FieldErrors
	if _, err := st.CreateWidgetKey(ctx, s.superAdmin, s.cpA, WidgetKeyInput{AllowedOrigins: []string{"kasir.contoh.id"}}); !errors.As(err, &fe) || fe["allowedOrigins"] == "" {
		t.Fatalf("domain tanpa skema harus ditolak: %v", err)
	}
	if _, err := st.CreateWidgetKey(ctx, s.superAdmin, s.cpA, WidgetKeyInput{}); !errors.As(err, &fe) || fe["allowedOrigins"] == "" {
		t.Fatalf("tanpa domain harus ditolak: %v", err)
	}
	if _, err := (PgStore{DB: tx}).CreateWidgetKey(ctx, s.superAdmin, s.cpA, in); !errors.Is(err, ErrSecretsDisabled) {
		t.Fatalf("tanpa ENCRYPTION_KEY harus ErrSecretsDisabled: %v", err)
	}

	k, err := st.CreateWidgetKey(ctx, s.superAdmin, s.cpA, in)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(k.Key, "wk_") || !strings.HasPrefix(k.Secret, "whs_") || !strings.HasPrefix(k.Key, k.Prefix) {
		t.Fatalf("format kunci salah: %+v", k)
	}
	if len(k.AllowedOrigins) != 1 || k.AllowedOrigins[0] != "https://kasir.contoh.id" {
		t.Fatalf("domain harus dinormalkan dan tanpa duplikat: %v", k.AllowedOrigins)
	}
	// Kunci tersimpan sebagai hash, rahasia terenkripsi (tidak ada teks asli di database).
	var plain int
	_ = tx.QueryRow(ctx, `SELECT count(*) FROM widget_keys WHERE key_prefix = $1 OR position($2::bytea IN secret_cipher) > 0`,
		k.Key, []byte(k.Secret)).Scan(&plain)
	if plain != 0 {
		t.Fatal("kunci/rahasia tidak boleh tersimpan apa adanya")
	}

	list, err := st.WidgetKeys(ctx, s.superAdmin, orgA)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 2 {
		t.Fatalf("PT TA punya 2 Produk Klien, dapat %d", len(list))
	}
	var keys []WidgetKey
	for _, p := range list {
		if p.ClientProductID == s.cpA {
			keys = p.Keys
		}
	}
	if len(keys) != 1 || !keys[0].Signed || keys[0].Label != "Web kasir" || keys[0].CreatedBy != "sa@tes.id" {
		t.Fatalf("daftar kunci salah: %+v", keys)
	}
	if _, err := st.WidgetKeys(ctx, s.dev, orgA); !errors.Is(err, ErrForbidden) {
		t.Fatal("daftar kunci khusus Super Admin")
	}

	if err := st.UpdateWidgetKey(ctx, s.superAdmin, k.ID, WidgetKeyInput{AllowedOrigins: []string{"https://kasir.contoh.id", "http://localhost:3005"}}); err != nil {
		t.Fatal(err)
	}
	k2, err := st.RotateWidgetKey(ctx, s.superAdmin, k.ID)
	if err != nil {
		t.Fatal(err)
	}
	if k2.Key == k.Key || k2.Secret == k.Secret || len(k2.AllowedOrigins) != 2 {
		t.Fatalf("buat ulang harus kunci baru dengan domain yang sama: %+v", k2)
	}
	if err := st.UpdateWidgetKey(ctx, s.superAdmin, k.ID, in); !errors.Is(err, errWidgetKeyNotFound) {
		t.Fatalf("kunci lama sudah dicabut: %v", err)
	}
	if err := st.RevokeWidgetKey(ctx, s.superAdmin, k2.ID); err != nil {
		t.Fatal(err)
	}
	if err := st.RevokeWidgetKey(ctx, s.superAdmin, k2.ID); !errors.Is(err, errWidgetKeyNotFound) {
		t.Fatalf("cabut dua kali → tidak ditemukan: %v", err)
	}
	var audits int
	_ = tx.QueryRow(ctx, `SELECT count(*) FROM audit_logs WHERE target_type = 'widget_key' AND organization_id = $1`, orgA).Scan(&audits)
	if audits != 4 { // create, update, rotate, revoke
		t.Fatalf("audit kunci widget mau 4, dapat %d", audits)
	}
}

// multipartReport membuat isi permintaan seperti skrip widget: kolom "data" (JSON) + "screenshot".
func multipartReport(t *testing.T, r WidgetReport, shot []byte, shotName string) (*bytes.Buffer, string) {
	t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	b, _ := json.Marshal(r)
	_ = mw.WriteField("data", string(b))
	if shot != nil {
		fw, _ := mw.CreateFormFile("screenshot", shotName)
		_, _ = fw.Write(shot)
	}
	_ = mw.Close()
	return &buf, mw.FormDataContentType()
}

func TestWidgetPublik(t *testing.T) {
	tx := testTx(t)
	ctx := context.Background()
	s := seedData(t, tx)
	st := PgStore{DB: tx, Secrets: testBox(t), Files: storage.Disk{Dir: t.TempDir()}}
	const origin = "https://kasir.contoh.id"
	k, err := st.CreateWidgetKey(ctx, s.superAdmin, s.cpA, WidgetKeyInput{AllowedOrigins: []string{origin}})
	if err != nil {
		t.Fatal(err)
	}
	h := &Handler{Ext: st, WidgetLimit: NewLimiter(100, time.Hour)}
	app := fiber.New(fiber.Config{ErrorHandler: func(c *fiber.Ctx, err error) error {
		code := fiber.StatusInternalServerError
		var e *fiber.Error
		if errors.As(err, &e) {
			code = e.Code
		} else {
			t.Errorf("error tak terduga: %v", err)
		}
		return c.Status(code).JSON(fiber.Map{"error": fiber.Map{"message": err.Error()}})
	}})
	h.mountWidget(app)

	do := func(method, path, org string, body io.Reader, ctype string) (int, string, map[string]any) {
		t.Helper()
		req := httptest.NewRequest(method, path, body)
		if org != "" {
			req.Header.Set("Origin", org)
		}
		if ctype != "" {
			req.Header.Set("Content-Type", ctype)
		}
		resp, err := app.Test(req, -1)
		if err != nil {
			t.Fatal(err)
		}
		raw, _ := io.ReadAll(resp.Body)
		var m map[string]any
		_ = json.Unmarshal(raw, &m)
		return resp.StatusCode, resp.Header.Get("Access-Control-Allow-Origin"), m
	}
	report := func(key, org string, r WidgetReport, shot []byte, name string) (int, string, map[string]any) {
		t.Helper()
		b, ct := multipartReport(t, r, shot, name)
		return do("POST", "/widget/v1/reports?key="+key, org, b, ct)
	}

	// ---- config + CORS ----
	code, acao, m := do("GET", "/widget/v1/config?key="+k.Key, origin, nil, "")
	if code != 200 || acao != origin || m["product"] != "Kasir Tes" || m["defaultType"] != "bug" {
		t.Fatalf("config: %d %q %v", code, acao, m)
	}
	deniedMsg := ""
	for name, c := range map[string][2]string{
		"tanpa origin":       {k.Key, ""},
		"origin lain":        {k.Key, "https://jahat.contoh.id"},
		"origin beda skema":  {k.Key, "http://kasir.contoh.id"},
		"kunci tak dikenal":  {"wk_00000000000000000000000000000000", origin},
		"kunci kosong":       {"", origin},
		"rahasia jadi kunci": {k.Secret, origin},
	} {
		code, acao, m := do("GET", "/widget/v1/config?key="+c[0], c[1], nil, "")
		if code != 403 || acao != "" {
			t.Errorf("%s: mau 403 tanpa header CORS, dapat %d %q", name, code, acao)
		}
		msg, _ := m["error"].(map[string]any)["message"].(string)
		if deniedMsg == "" {
			deniedMsg = msg
		} else if msg != deniedMsg {
			t.Errorf("%s: pesan penolakan harus seragam (%q vs %q)", name, msg, deniedMsg)
		}
	}
	// Preflight.
	req := httptest.NewRequest("OPTIONS", "/widget/v1/reports?key="+k.Key, nil)
	req.Header.Set("Origin", origin)
	req.Header.Set("Access-Control-Request-Method", "POST")
	resp, _ := app.Test(req, -1)
	if resp.StatusCode != 204 || resp.Header.Get("Access-Control-Allow-Origin") != origin || !strings.Contains(resp.Header.Get("Access-Control-Allow-Methods"), "POST") {
		t.Fatalf("preflight: %d %v", resp.StatusCode, resp.Header)
	}
	req = httptest.NewRequest("OPTIONS", "/widget/v1/reports?key="+k.Key, nil)
	req.Header.Set("Origin", "https://jahat.contoh.id")
	if resp, _ = app.Test(req, -1); resp.StatusCode != 403 || resp.Header.Get("Access-Control-Allow-Origin") != "" {
		t.Fatalf("preflight origin lain harus 403: %d", resp.StatusCode)
	}

	// ---- laporan ----
	var errs []any
	for i := range 25 {
		errs = append(errs, fmt.Sprintf("TypeError %d", i))
	}
	base := WidgetReport{Title: "Tombol bayar tidak merespons", Description: "Klik bayar tidak terjadi apa-apa",
		PageURL: "https://kasir.contoh.id/bayar?x=1",
		ClientInfo: map[string]any{"userAgent": "Mozilla/5.0", "screen": map[string]any{"width": 1920.0, "height": 1080.0},
			"viewport": "1280×720", "consoleErrors": errs, "rahasia": "dibuang"}}

	// Validasi: email wajib, jenis hanya bug/question.
	bad := base
	bad.Type = "feature"
	code, acao, m = report(k.Key, origin, bad, nil, "")
	if code != 422 || acao != origin {
		t.Fatalf("validasi: %d %q %v", code, acao, m)
	}

	// 1. Tanda tangan valid + email Anggota PT TA yang bisa melihat produk → atas nama akun.
	signed := base
	signed.Identity = WidgetIdentity{Email: "Anggota@A.id", Name: "Anggota", UserHash: UserHash(k.Secret, "anggota@a.id")}
	code, _, m = report(k.Key, origin, signed, pngBytes(t, 4, 3), "layar.png")
	if code != 201 {
		t.Fatalf("laporan bertanda tangan: %d %v", code, m)
	}
	no1 := m["ticketNo"].(string)
	var reporter, source string
	var label *string
	var info map[string]any
	_ = tx.QueryRow(ctx, `SELECT COALESCE(reporter_id::text, ''), reporter_label, source, client_info FROM tickets WHERE ticket_no = $1`, no1).
		Scan(&reporter, &label, &source, &info)
	if reporter != s.memberA.UserID || label != nil || source != "widget" {
		t.Fatalf("tiket harus atas nama Anggota: reporter=%q label=%v source=%q", reporter, label, source)
	}
	if ce, _ := info["consoleErrors"].([]any); len(ce) != 20 || ce[19] != "TypeError 24" {
		t.Fatalf("error console dibatasi 20 terakhir: %v", info["consoleErrors"])
	}
	if info["screen"] != "1920×1080" || info["rahasia"] != nil || info["identity"] != nil {
		t.Fatalf("client_info tidak dibersihkan: %v", info)
	}
	var atts int
	_ = tx.QueryRow(ctx, `SELECT count(*) FROM attachments a JOIN tickets t ON t.id = a.ticket_id WHERE t.ticket_no = $1 AND a.uploaded_by = $2`, no1, s.memberA.UserID).Scan(&atts)
	if atts != 1 {
		t.Fatal("screenshot harus tersimpan sebagai lampiran")
	}
	d, err := st.Get(ctx, s.memberA, no1)
	if err != nil || d.Source != "widget" || d.Reporter.Name != "anggota@a.id" || d.PageURL == nil {
		t.Fatalf("detail tiket widget: %v %+v", err, d)
	}

	// 2. Tanda tangan salah → Laporan widget; Admin Klien PT TA diberi tahu, PT lain tidak.
	wrong := base
	wrong.Identity = WidgetIdentity{Email: "anggota@a.id", Name: "Penyusup", UserHash: UserHash("whs_tebakan", "anggota@a.id")}
	code, _, m = report(k.Key, origin, wrong, nil, "")
	if code != 201 {
		t.Fatalf("laporan tanda tangan salah: %d %v", code, m)
	}
	no2 := m["ticketNo"].(string)
	assertWidgetLabel(t, tx, no2, "Penyusup (anggota@a.id)", false)
	var direct, directB int
	_ = tx.QueryRow(ctx, `SELECT count(*) FROM notifications n JOIN tickets t ON t.id = n.ticket_id
		WHERE t.ticket_no = $1 AND n.user_id = $2 AND n.event_type = 'widget_report'`, no2, s.adminA.UserID).Scan(&direct)
	_ = tx.QueryRow(ctx, `SELECT count(*) FROM notifications WHERE user_id = $1`, s.adminB.UserID).Scan(&directB)
	if direct != 1 || directB != 0 {
		t.Fatalf("notifikasi Admin Klien: PT TA %d (mau 1), PT TB %d (mau 0)", direct, directB)
	}
	var devName string
	_ = tx.QueryRow(ctx, `SELECT n.payload->>'actorName' FROM notifications n JOIN tickets t ON t.id = n.ticket_id
		WHERE t.ticket_no = $1 AND n.user_id = $2 AND n.event_type = 'ticket_created'`, no2, s.dev.UserID).Scan(&devName)
	if devName != "Penyusup (anggota@a.id)" {
		t.Fatalf("notifikasi internal tiket baru harus menyebut pelapor widget, dapat %q", devName)
	}
	var memberNotif int
	_ = tx.QueryRow(ctx, `SELECT count(*) FROM notifications n JOIN tickets t ON t.id = n.ticket_id WHERE t.ticket_no = $1 AND n.user_id = $2`,
		no2, s.memberA.UserID).Scan(&memberNotif)
	if memberNotif != 0 {
		t.Fatal("pemilik email tidak boleh diberi tahu atas laporan yang tanda tangannya salah")
	}

	// 3. Tanda tangan valid tetapi email akun PT lain → tidak dicocokkan.
	other := base
	other.Identity = WidgetIdentity{Email: "admin@b.id", UserHash: UserHash(k.Secret, "admin@b.id")}
	_, _, m = report(k.Key, origin, other, nil, "")
	assertWidgetLabel(t, tx, m["ticketNo"].(string), "admin@b.id", true)

	// 4. Pemantau (tidak bisa melapor) dan tanpa tanda tangan → Laporan widget.
	viewer := base
	viewer.Identity = WidgetIdentity{Email: "pemantau@a.id", UserHash: UserHash(k.Secret, "pemantau@a.id")}
	_, _, m = report(k.Key, origin, viewer, nil, "")
	assertWidgetLabel(t, tx, m["ticketNo"].(string), "pemantau@a.id", true)
	anon := base
	anon.Type = "question"
	anon.Identity = WidgetIdentity{Email: "tamu@luar.id", Name: "Tamu"}
	_, _, m = report(k.Key, origin, anon, nil, "")
	no5 := m["ticketNo"].(string)
	assertWidgetLabel(t, tx, no5, "Tamu (tamu@luar.id)", false)

	// Isolasi: laporan widget PT TA tidak terlihat oleh PT TB; terlihat oleh Admin PT TA dengan nama pelapor.
	if _, err := st.Get(ctx, s.adminB, no5); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Admin PT lain tidak boleh melihat laporan widget: %v", err)
	}
	if d, err := st.Get(ctx, s.adminA, no5); err != nil || d.Reporter.Name != "Tamu (tamu@luar.id)" || d.Reporter.ID != nil || d.ClientInfo["identity"] == nil {
		t.Fatalf("Admin PT TA melihat laporan widget: %v %+v", err, d)
	}

	// Screenshot bukan gambar → 422.
	code, _, _ = report(k.Key, origin, anon, []byte("%PDF-1.4 bukan gambar"), "laporan.pdf")
	if code != 422 {
		t.Fatalf("screenshot PDF harus ditolak, dapat %d", code)
	}

	// last_used_at terisi.
	var used *time.Time
	_ = tx.QueryRow(ctx, `SELECT last_used_at FROM widget_keys WHERE id = $1`, k.ID).Scan(&used)
	if used == nil {
		t.Fatal("last_used_at harus terisi")
	}

	// ---- rate limit per kunci + IP ----
	h.WidgetLimit = NewLimiter(1, time.Hour)
	if code, _, _ = report(k.Key, origin, anon, nil, ""); code != 201 {
		t.Fatalf("laporan pertama dalam jendela harus diterima, dapat %d", code)
	}
	code, acao, _ = report(k.Key, origin, anon, nil, "")
	if code != 429 || acao != origin {
		t.Fatalf("laporan kedua harus 429 (dengan header CORS supaya widget bisa membaca pesannya), dapat %d %q", code, acao)
	}
	h.WidgetLimit = NewLimiter(100, time.Hour)

	// ---- kunci dicabut → penolakan seragam ----
	if err := st.RevokeWidgetKey(ctx, s.superAdmin, k.ID); err != nil {
		t.Fatal(err)
	}
	code, acao, m = report(k.Key, origin, anon, nil, "")
	msg, _ := m["error"].(map[string]any)["message"].(string)
	if code != 403 || acao != "" || msg != deniedMsg {
		t.Fatalf("kunci dicabut harus ditolak seragam: %d %q %q", code, acao, msg)
	}
	// Produk Klien nonaktif juga menolak kunci yang masih aktif.
	k3, _ := st.CreateWidgetKey(ctx, s.superAdmin, s.cpA2, WidgetKeyInput{AllowedOrigins: []string{origin}})
	mustExec(t, tx, `UPDATE client_products SET status = 'inactive' WHERE id = $1`, s.cpA2)
	if code, _, _ = do("GET", "/widget/v1/config?key="+k3.Key, origin, nil, ""); code != 403 {
		t.Fatalf("Produk Klien nonaktif harus 403, dapat %d", code)
	}
}

// assertWidgetLabel: tiket tercatat sebagai "Laporan widget" tanpa akun, dengan identitas di client_info.
func assertWidgetLabel(t *testing.T, tx pgx.Tx, no, wantLabel string, wantVerified bool) {
	t.Helper()
	var reporter *string
	var label string
	var verified bool
	err := tx.QueryRow(context.Background(), `
		SELECT reporter_id::text, reporter_label, (client_info->'identity'->>'verified')::boolean FROM tickets WHERE ticket_no = $1`, no).
		Scan(&reporter, &label, &verified)
	if err != nil {
		t.Fatalf("%s: %v", no, err)
	}
	if reporter != nil || label != wantLabel || verified != wantVerified {
		t.Fatalf("%s: mau Laporan widget %q verified=%v, dapat reporter=%v label=%q verified=%v", no, wantLabel, wantVerified, reporter, label, verified)
	}
}
