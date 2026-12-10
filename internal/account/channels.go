package account

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/jackc/pgx/v5"

	"helpdesk-api/internal/i18n"
	"helpdesk-api/internal/mail"
	"helpdesk-api/internal/telegram"
	"helpdesk-api/internal/webpush"
)

// Saluran notifikasi pribadi: web push per perangkat dan Telegram (khusus internal).

type Channels struct {
	Push struct {
		Available bool   `json:"available"`
		PublicKey string `json:"publicKey,omitempty"`
		Devices   int    `json:"devices"`
	} `json:"push"`
	Telegram struct {
		Available bool    `json:"available"`
		ChatID    *string `json:"chatId"`
	} `json:"telegram"`
}

type PushInput struct {
	Endpoint string `json:"endpoint"`
	Keys     struct {
		P256dh string `json:"p256dh"`
		Auth   string `json:"auth"`
	} `json:"keys"`
}

// Validate: bentuk langganan dari PushManager.subscribe().toJSON().
func (in *PushInput) Validate() bool {
	u, err := url.Parse(in.Endpoint)
	if err != nil || u.Scheme != "https" || u.Host == "" || len(in.Endpoint) > 1000 {
		return false
	}
	p, err1 := base64.RawURLEncoding.DecodeString(strings.TrimRight(in.Keys.P256dh, "="))
	a, err2 := base64.RawURLEncoding.DecodeString(strings.TrimRight(in.Keys.Auth, "="))
	return err1 == nil && err2 == nil && len(p) == 65 && len(a) >= 16
}

const maxDevices = 10

// SaveSubscription menyimpan (atau memindahkan ke user ini) satu langganan push. Paling banyak
// maxDevices perangkat per user; yang paling lama tidak dipakai dihapus.
func SaveSubscription(ctx context.Context, db DBTX, userID string, in PushInput, userAgent string) error {
	return pgx.BeginFunc(ctx, db, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `
			INSERT INTO push_subscriptions (user_id, endpoint, p256dh, auth, user_agent)
			VALUES ($1, $2, $3, $4, NULLIF($5, ''))
			ON CONFLICT (endpoint) DO UPDATE
			SET user_id = EXCLUDED.user_id, p256dh = EXCLUDED.p256dh, auth = EXCLUDED.auth,
			    user_agent = EXCLUDED.user_agent, created_at = now()`,
			userID, in.Endpoint, strings.TrimRight(in.Keys.P256dh, "="), strings.TrimRight(in.Keys.Auth, "="), truncate(userAgent, 300)); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `
			DELETE FROM push_subscriptions WHERE id IN (
				SELECT id FROM push_subscriptions WHERE user_id = $1
				ORDER BY COALESCE(last_used_at, created_at) DESC OFFSET $2)`, userID, maxDevices)
		return err
	})
}

func RemoveSubscription(ctx context.Context, db DBTX, userID, endpoint string) error {
	_, err := db.Exec(ctx, `DELETE FROM push_subscriptions WHERE user_id = $1 AND endpoint = $2`, userID, endpoint)
	return err
}

var chatIDPattern = regexp.MustCompile(`^-?\d{3,20}$`)

// SetTelegram menyimpan chat ID Telegram (kosong = putuskan). Hanya user internal (dijaga juga oleh constraint).
func SetTelegram(ctx context.Context, db DBTX, userID string, chatID string) error {
	_, err := db.Exec(ctx, `UPDATE users SET telegram_chat_id = NULLIF($2, ''), updated_at = now()
		WHERE id = $1 AND user_type = 'internal'`, userID, chatID)
	return err
}

func (h *Handler) mountChannels(app *fiber.App) {
	app.Get("/me/channels", h.RequireSession, h.channels)
	app.Post("/me/push", h.RequireSession, h.subscribe)
	app.Delete("/me/push", h.RequireSession, h.unsubscribe)
	app.Post("/me/push/test", h.RequireSession, h.testPush)
	app.Put("/me/telegram", h.RequireSession, h.setTelegram)
}

func (h *Handler) channels(c *fiber.Ctx) error {
	su := h.Session(c)
	var out Channels
	if err := h.DB.QueryRow(c.UserContext(), `
		SELECT u.telegram_chat_id, (SELECT count(*) FROM push_subscriptions WHERE user_id = u.id)
		FROM users u WHERE u.id = $1`, su.UserID).Scan(&out.Telegram.ChatID, &out.Push.Devices); err != nil {
		return err
	}
	if h.Push != nil {
		out.Push.Available, out.Push.PublicKey = true, h.Push.PublicKey()
	}
	out.Telegram.Available = h.Telegram != nil && su.UserType == "internal"
	c.Set(fiber.HeaderCacheControl, "no-store")
	return c.JSON(out)
}

func (h *Handler) subscribe(c *fiber.Ctx) error {
	if h.Push == nil {
		return fiber.NewError(fiber.StatusServiceUnavailable, "Notifikasi push belum diaktifkan di server")
	}
	var in PushInput
	if err := c.BodyParser(&in); err != nil || !in.Validate() {
		return fiber.NewError(fiber.StatusBadRequest, "Data langganan push tidak valid")
	}
	if err := SaveSubscription(c.UserContext(), h.DB, h.Session(c).UserID, in, c.Get(fiber.HeaderUserAgent)); err != nil {
		return err
	}
	return c.SendStatus(fiber.StatusNoContent)
}

func (h *Handler) unsubscribe(c *fiber.Ctx) error {
	var in PushInput
	if err := c.BodyParser(&in); err != nil || in.Endpoint == "" {
		return fiber.NewError(fiber.StatusBadRequest, "Data langganan push tidak valid")
	}
	if err := RemoveSubscription(c.UserContext(), h.DB, h.Session(c).UserID, in.Endpoint); err != nil {
		return err
	}
	return c.SendStatus(fiber.StatusNoContent)
}

// testPush mengirim satu notifikasi uji ke perangkat yang meminta.
func (h *Handler) testPush(c *fiber.Ctx) error {
	if h.Push == nil {
		return fiber.NewError(fiber.StatusServiceUnavailable, "Notifikasi push belum diaktifkan di server")
	}
	var in PushInput
	if err := c.BodyParser(&in); err != nil || in.Endpoint == "" {
		return fiber.NewError(fiber.StatusBadRequest, "Data langganan push tidak valid")
	}
	su := h.Session(c)
	var sub webpush.Subscription
	err := h.DB.QueryRow(c.UserContext(), `SELECT endpoint, p256dh, auth FROM push_subscriptions WHERE user_id = $1 AND endpoint = $2`,
		su.UserID, in.Endpoint).Scan(&sub.Endpoint, &sub.P256dh, &sub.Auth)
	if errors.Is(err, pgx.ErrNoRows) {
		return fiber.NewError(fiber.StatusNotFound, "Perangkat ini belum berlangganan notifikasi")
	}
	if err != nil {
		return err
	}
	lang := i18n.FromCtx(c)
	body, _ := json.Marshal(map[string]string{"title": mail.AppName, "body": i18n.T(lang, "Notifikasi di perangkat ini sudah aktif."), "url": "/"})
	ctx, cancel := context.WithTimeout(c.UserContext(), 15*time.Second)
	defer cancel()
	if err := h.Push.Send(ctx, &http.Client{}, sub, body, time.Hour); err != nil {
		if errors.Is(err, webpush.ErrGone) {
			_ = RemoveSubscription(c.UserContext(), h.DB, su.UserID, in.Endpoint)
			return fiber.NewError(fiber.StatusGone, "Langganan di perangkat ini sudah tidak berlaku. Aktifkan ulang.")
		}
		return fiber.NewError(fiber.StatusBadGateway, "Layanan push browser tidak bisa dihubungi, coba lagi nanti")
	}
	return c.SendStatus(fiber.StatusNoContent)
}

type telegramInput struct {
	ChatID string `json:"chatId"`
}

func (h *Handler) setTelegram(c *fiber.Ctx) error {
	su := h.Session(c)
	if su.UserType != "internal" {
		return fiber.NewError(fiber.StatusForbidden, "Telegram hanya untuk tim internal")
	}
	var in telegramInput
	if err := c.BodyParser(&in); err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "Format data tidak dikenali")
	}
	in.ChatID = strings.TrimSpace(in.ChatID)
	lang := i18n.FromCtx(c)
	fieldErr := func(msg string) error {
		return c.Status(fiber.StatusUnprocessableEntity).JSON(fiber.Map{"error": fiber.Map{
			"code": "validation_failed", "message": i18n.T(lang, "Periksa kembali isian Anda"),
			"fields": i18n.Fields(lang, map[string]string{"chatId": msg}),
		}})
	}
	if in.ChatID != "" {
		if h.Telegram == nil {
			return fiber.NewError(fiber.StatusServiceUnavailable, "Bot Telegram belum diaktifkan di server")
		}
		if !chatIDPattern.MatchString(in.ChatID) {
			return fieldErr("Chat ID berupa angka, mis. 123456789")
		}
		// Kirim pesan uji dulu: chat ID yang salah langsung ketahuan.
		ctx, cancel := context.WithTimeout(c.UserContext(), 15*time.Second)
		defer cancel()
		err := h.Telegram.Send(ctx, in.ChatID, i18n.T(lang, "Telegram terhubung. Notifikasi penting tiket akan dikirim ke sini."))
		if errors.Is(err, telegram.ErrChat) {
			return fieldErr("Chat tidak ditemukan. Buka bot di Telegram dan kirim /start dulu.")
		}
		if err != nil {
			return fiber.NewError(fiber.StatusBadGateway, "Telegram tidak bisa dihubungi, coba lagi nanti")
		}
	}
	if err := SetTelegram(c.UserContext(), h.DB, su.UserID, in.ChatID); err != nil {
		return err
	}
	return c.SendStatus(fiber.StatusNoContent)
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n]
}
