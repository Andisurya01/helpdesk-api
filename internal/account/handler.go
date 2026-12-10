// Package account: data pribadi user yang sedang login (profil). Berlaku untuk semua peran.
package account

import (
	"context"
	"encoding/json"
	"strings"
	"time"
	_ "time/tzdata" // daftar zona waktu ikut di binary, tidak tergantung OS server
	"unicode/utf8"

	"github.com/gofiber/fiber/v2"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"helpdesk-api/internal/auth"
	"helpdesk-api/internal/i18n"
	"helpdesk-api/internal/telegram"
	"helpdesk-api/internal/webpush"
)

type DBTX interface {
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
	Begin(ctx context.Context) (pgx.Tx, error)
}

type ProfileInput struct {
	Name string `json:"name"`
	// Locale dan Timezone boleh kosong = tidak diubah.
	Locale   string `json:"locale"`
	Timezone string `json:"timezone"`
}

// Validate mengembalikan pesan per kolom (kosong = valid).
func (in *ProfileInput) Validate() map[string]string {
	in.Name = strings.TrimSpace(in.Name)
	in.Timezone = strings.TrimSpace(in.Timezone)
	errs := map[string]string{}
	if n := utf8.RuneCountInString(in.Name); n < 2 || n > 100 {
		errs["name"] = "Nama 2–100 karakter"
	}
	if in.Locale != "" && in.Locale != "id" && in.Locale != "en" {
		errs["locale"] = "Pilih Bahasa Indonesia atau English"
	}
	if in.Timezone != "" {
		if _, err := time.LoadLocation(in.Timezone); err != nil || (in.Timezone != "UTC" && !strings.Contains(in.Timezone, "/")) {
			errs["timezone"] = "Zona waktu tidak dikenal"
		}
	}
	return errs
}

type Handler struct {
	DB             DBTX
	RequireSession fiber.Handler
	Session        func(c *fiber.Ctx) *auth.SessionUser
	// Push dan Telegram: nil bila salurannya belum dikonfigurasi.
	Push     *webpush.VAPID
	Telegram *telegram.Bot
}

func (h *Handler) Mount(app *fiber.App) {
	app.Put("/me/profile", h.RequireSession, h.updateProfile)
	h.mountChannels(app)
}

func (h *Handler) updateProfile(c *fiber.Ctx) error {
	var in ProfileInput
	if err := c.BodyParser(&in); err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "Format data tidak dikenali")
	}
	if errs := in.Validate(); len(errs) > 0 {
		return c.Status(fiber.StatusUnprocessableEntity).JSON(fiber.Map{"error": fiber.Map{
			"code": "validation_failed", "message": i18n.T(i18n.FromCtx(c), "Periksa kembali isian Anda"), "fields": i18n.Fields(i18n.FromCtx(c), errs),
		}})
	}
	su := h.Session(c)
	if err := UpdateProfile(c.UserContext(), h.DB, su.UserID, in); err != nil {
		return err
	}
	return c.SendStatus(fiber.StatusNoContent)
}

// UpdateProfile menyimpan nama, bahasa, dan zona waktu, lalu mencatat yang berubah di audit log.
func UpdateProfile(ctx context.Context, db DBTX, userID string, in ProfileInput) error {
	return pgx.BeginFunc(ctx, db, func(tx pgx.Tx) error {
		var old ProfileInput
		if err := tx.QueryRow(ctx, `SELECT name, locale, timezone FROM users WHERE id = $1 FOR UPDATE`, userID).
			Scan(&old.Name, &old.Locale, &old.Timezone); err != nil {
			return err
		}
		next := in
		if next.Locale == "" {
			next.Locale = old.Locale
		}
		if next.Timezone == "" {
			next.Timezone = old.Timezone
		}
		if next == old {
			return nil
		}
		if _, err := tx.Exec(ctx, `UPDATE users SET name = $2, locale = $3, timezone = $4, updated_at = now() WHERE id = $1`,
			userID, next.Name, next.Locale, next.Timezone); err != nil {
			return err
		}
		changes := map[string]any{}
		if old.Name != next.Name {
			changes["name"] = map[string]string{"old": old.Name, "new": next.Name}
		}
		if old.Locale != next.Locale {
			changes["locale"] = map[string]string{"old": old.Locale, "new": next.Locale}
		}
		if old.Timezone != next.Timezone {
			changes["timezone"] = map[string]string{"old": old.Timezone, "new": next.Timezone}
		}
		details, _ := json.Marshal(changes)
		_, err := tx.Exec(ctx, `
			INSERT INTO audit_logs (actor_id, organization_id, action, target_type, target_id, details)
			SELECT $1, organization_id, 'profile.update', 'user', $1, $2 FROM users WHERE id = $1`, userID, details)
		return err
	})
}
