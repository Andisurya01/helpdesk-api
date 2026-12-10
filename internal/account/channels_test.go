package account

import (
	"context"
	"crypto/ecdh"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/joho/godotenv"

	"helpdesk-api/internal/db"
	"helpdesk-api/internal/notify"
	"helpdesk-api/internal/telegram"
	"helpdesk-api/internal/webpush"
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

func browserSub(t *testing.T, endpoint string) PushInput {
	t.Helper()
	k, _ := ecdh.P256().GenerateKey(rand.Reader)
	auth := make([]byte, 16)
	_, _ = rand.Read(auth)
	var in PushInput
	in.Endpoint = endpoint
	in.Keys.P256dh = base64.RawURLEncoding.EncodeToString(k.PublicKey().Bytes())
	in.Keys.Auth = base64.RawURLEncoding.EncodeToString(auth)
	return in
}

// Langganan push, trigger antrean push/Telegram, dan job pengirimnya.
func TestSaluranPushDanTelegram(t *testing.T) {
	tx := testTx(t)
	ctx := context.Background()
	id := func(q string, args ...any) string {
		t.Helper()
		var v string
		if err := tx.QueryRow(ctx, q, args...).Scan(&v); err != nil {
			t.Fatal(err)
		}
		return v
	}
	orgID := id(`INSERT INTO organizations (code, name) VALUES ('TPS', 'PT Push') RETURNING id`)
	client := id(`INSERT INTO users (email, name, user_type, organization_id, client_role, status)
		VALUES ('klien@push.test', 'Klien', 'client', $1, 'member', 'active') RETURNING id`, orgID)
	dev := id(`INSERT INTO users (email, name, user_type, internal_role, status)
		VALUES ('dev@push.test', 'Dev', 'internal', 'developer', 'active') RETURNING id`)

	// Validasi bentuk langganan.
	bad := browserSub(t, "http://push.test/x")
	if bad.Validate() {
		t.Fatal("endpoint http harus ditolak")
	}
	sub := browserSub(t, "https://push.test/a")
	if !sub.Validate() {
		t.Fatal("langganan valid ditolak")
	}

	// Upsert: endpoint yang sama pindah ke user terakhir; batas perangkat per user.
	if err := SaveSubscription(ctx, tx, client, sub, "Tes"); err != nil {
		t.Fatal(err)
	}
	if err := SaveSubscription(ctx, tx, dev, sub, "Tes"); err != nil {
		t.Fatal(err)
	}
	for i := range maxDevices + 2 {
		if err := SaveSubscription(ctx, tx, client, browserSub(t, "https://push.test/c"+string(rune('a'+i))), ""); err != nil {
			t.Fatal(err)
		}
	}
	count := func(q string, args ...any) int {
		t.Helper()
		var n int
		if err := tx.QueryRow(ctx, q, args...).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	if n := count(`SELECT count(*) FROM push_subscriptions WHERE user_id = $1`, client); n != maxDevices {
		t.Fatalf("perangkat klien = %d, mau %d", n, maxDevices)
	}
	if n := count(`SELECT count(*) FROM push_subscriptions WHERE user_id = $1 AND endpoint = 'https://push.test/a'`, dev); n != 1 {
		t.Fatal("endpoint harus pindah ke user terakhir")
	}

	// Telegram hanya untuk internal.
	if err := SetTelegram(ctx, tx, client, "12345"); err != nil {
		t.Fatal(err)
	}
	if err := SetTelegram(ctx, tx, dev, "12345"); err != nil {
		t.Fatal(err)
	}
	if n := count(`SELECT count(*) FROM users WHERE telegram_chat_id IS NOT NULL AND id IN ($1, $2)`, client, dev); n != 1 {
		t.Fatalf("chat id tersimpan = %d, mau 1 (internal saja)", n)
	}

	// Trigger: notifikasi in-app → job push (punya langganan) dan Telegram (internal + kejadian penting).
	notif := func(user, ev string, payload string) string {
		return id(`INSERT INTO notifications (user_id, event_type, payload, in_app) VALUES ($1, $2, $3, true) RETURNING id`, user, ev, payload)
	}
	jobs := func(kind, nid string) int {
		return count(`SELECT count(*) FROM jobs WHERE kind = $1 AND payload->>'notificationId' = $2`, kind, nid)
	}
	n1 := notif(dev, "mention", `{"ticketNo":"TPS-0001","title":"Login gagal","actorName":"Budi"}`)
	if jobs(notify.JobPush, n1) != 1 || jobs(notify.JobTelegram, n1) != 1 {
		t.Fatal("mention ke developer: harus antre push dan Telegram")
	}
	n2 := notif(dev, "status_changed", `{"ticketNo":"TPS-0001","title":"Login gagal"}`)
	if jobs(notify.JobPush, n2) != 1 || jobs(notify.JobTelegram, n2) != 0 {
		t.Fatal("perubahan status: push saja")
	}
	n3 := notif(dev, "ticket_created", `{"ticketNo":"TPS-0002","title":"x"}`)
	if jobs(notify.JobTelegram, n3) != 0 {
		t.Fatal("tiket baru non-darurat: tanpa Telegram")
	}

	// Job push: isi terenkripsi terkirim; endpoint 410 dihapus.
	pub, priv, _ := webpush.GenerateKeys()
	v, _ := webpush.New(pub, priv, "")
	var hits int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		if strings.HasSuffix(r.URL.Path, "/gone") {
			w.WriteHeader(http.StatusGone)
			return
		}
		w.WriteHeader(http.StatusCreated)
	}))
	defer srv.Close()
	if _, err := tx.Exec(ctx, `UPDATE push_subscriptions SET endpoint = $2 WHERE user_id = $1`, dev, srv.URL+"/ok"); err != nil {
		t.Fatal(err)
	}
	if err := SaveSubscription(ctx, tx, dev, browserSub(t, srv.URL+"/gone"), ""); err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(map[string]string{"notificationId": n1})
	if err := notify.PushJob(tx, v)(ctx, raw); err != nil {
		t.Fatal(err)
	}
	if hits != 2 || count(`SELECT count(*) FROM push_subscriptions WHERE user_id = $1`, dev) != 1 ||
		count(`SELECT count(*) FROM push_subscriptions WHERE user_id = $1 AND last_used_at IS NOT NULL`, dev) != 1 {
		t.Fatalf("job push: hits=%d", hits)
	}

	// Job Telegram: teks berisi nomor tiket dan tautan.
	var text string
	tg := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		text = r.Form.Get("text")
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer tg.Close()
	bot := telegram.New("1:x")
	bot.BaseURL, bot.Client = tg.URL, tg.Client()
	if err := notify.TelegramJob(tx, bot, "https://helpdesk.test")(ctx, raw); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(text, "TPS-0001 · Login gagal") || !strings.Contains(text, "https://helpdesk.test/internal/tiket/TPS-0001") {
		t.Fatalf("teks Telegram: %q", text)
	}
}
