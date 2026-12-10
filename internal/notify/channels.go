package notify

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5"

	"helpdesk-api/internal/jobs"
	"helpdesk-api/internal/mail"
	"helpdesk-api/internal/telegram"
	"helpdesk-api/internal/webpush"
)

// Saluran tambahan di luar aplikasi dan email: diisi trigger notifications_fanout (migrasi 00013).
const (
	JobPush     = "push.send"
	JobTelegram = "telegram.send"
)

type channelJob struct {
	NotificationID string `json:"notificationId"`
}

type channelTarget struct {
	UserType string
	Locale   string
	ChatID   *string
	Event    string
	Payload  Payload
}

func loadTarget(ctx context.Context, db DB, notificationID string) (*channelTarget, error) {
	var t channelTarget
	var b []byte
	err := db.QueryRow(ctx, `
		SELECT u.user_type, u.locale, u.telegram_chat_id, n.event_type, n.payload
		FROM notifications n JOIN users u ON u.id = n.user_id
		WHERE n.id = $1 AND u.status = 'active'`, notificationID).Scan(&t.UserType, &t.Locale, &t.ChatID, &t.Event, &b)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	_ = json.Unmarshal(b, &t.Payload)
	return &t, nil
}

// PushMessage: isi notifikasi push yang dibaca service worker (public/sw.js).
type PushMessage struct {
	Title string `json:"title"`
	Body  string `json:"body"`
	URL   string `json:"url"`
	Tag   string `json:"tag,omitempty"`
}

func (t *channelTarget) message() PushMessage {
	internal := t.UserType == "internal"
	title := mail.AppName
	if t.Payload.TicketNo != "" {
		title = t.Payload.TicketNo + " · " + t.Payload.Title
	}
	return PushMessage{Title: title, Body: Describe(t.Locale, t.Event, t.Payload, internal, false),
		URL: t.Payload.Path(internal), Tag: t.Payload.TicketNo}
}

// PushJob mengirim notifikasi ke semua perangkat yang berlangganan web push milik penerima.
func PushJob(db DB, v *webpush.VAPID) jobs.Handler {
	client := &http.Client{Timeout: 15 * time.Second}
	return func(ctx context.Context, raw json.RawMessage) error {
		if v == nil {
			return nil
		}
		var j channelJob
		if err := json.Unmarshal(raw, &j); err != nil {
			return err
		}
		t, err := loadTarget(ctx, db, j.NotificationID)
		if err != nil || t == nil {
			return err
		}
		body, _ := json.Marshal(t.message())
		rows, err := db.Query(ctx, `
			SELECT s.id::text, s.endpoint, s.p256dh, s.auth
			FROM push_subscriptions s JOIN notifications n ON n.user_id = s.user_id
			WHERE n.id = $1`, j.NotificationID)
		if err != nil {
			return err
		}
		type sub struct {
			ID string
			webpush.Subscription
		}
		subs, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (sub, error) {
			var s sub
			return s, r.Scan(&s.ID, &s.Endpoint, &s.P256dh, &s.Auth)
		})
		if err != nil {
			return err
		}
		var firstErr error
		sent := 0
		for _, s := range subs {
			err := v.Send(ctx, client, s.Subscription, body, 24*time.Hour)
			switch {
			case errors.Is(err, webpush.ErrGone):
				_, _ = db.Exec(ctx, `DELETE FROM push_subscriptions WHERE id = $1`, s.ID)
			case err != nil:
				if firstErr == nil {
					firstErr = err
				}
			default:
				sent++
				_, _ = db.Exec(ctx, `UPDATE push_subscriptions SET last_used_at = now() WHERE id = $1`, s.ID)
			}
		}
		// Diulang hanya bila tidak ada satu perangkat pun yang menerima, supaya tidak ada notifikasi ganda.
		if firstErr != nil && sent == 0 {
			return firstErr
		}
		return nil
	}
}

// TelegramJob mengirim notifikasi penting ke Telegram anggota tim internal.
func TelegramJob(db DB, bot *telegram.Bot, webOrigin string) jobs.Handler {
	return func(ctx context.Context, raw json.RawMessage) error {
		if bot == nil {
			return nil
		}
		var j channelJob
		if err := json.Unmarshal(raw, &j); err != nil {
			return err
		}
		t, err := loadTarget(ctx, db, j.NotificationID)
		if err != nil || t == nil || t.UserType != "internal" || t.ChatID == nil {
			return err
		}
		m := t.message()
		err = bot.Send(ctx, *t.ChatID, m.Title+"\n"+m.Body+"\n"+webOrigin+m.URL)
		if errors.Is(err, telegram.ErrChat) {
			return nil // chat ID salah/bot diblokir: tidak ada gunanya diulang
		}
		return err
	}
}
