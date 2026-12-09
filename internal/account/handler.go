// Package account: data pribadi user yang sedang login (profil). Berlaku untuk semua peran.
package account

import (
	"context"
	"encoding/json"
	"strings"
	"unicode/utf8"

	"github.com/gofiber/fiber/v2"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"helpdesk-api/internal/auth"
)

type DBTX interface {
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
	Begin(ctx context.Context) (pgx.Tx, error)
}

type ProfileInput struct {
	Name string `json:"name"`
}

type Handler struct {
	DB             DBTX
	RequireSession fiber.Handler
	Session        func(c *fiber.Ctx) *auth.SessionUser
}

func (h *Handler) Mount(app *fiber.App) {
	app.Put("/me/profile", h.RequireSession, h.updateProfile)
}

func (h *Handler) updateProfile(c *fiber.Ctx) error {
	var in ProfileInput
	if err := c.BodyParser(&in); err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "Format data tidak dikenali")
	}
	in.Name = strings.TrimSpace(in.Name)
	if n := utf8.RuneCountInString(in.Name); n < 2 || n > 100 {
		return c.Status(fiber.StatusUnprocessableEntity).JSON(fiber.Map{"error": fiber.Map{
			"code": "validation_failed", "message": "Periksa kembali isian Anda", "fields": fiber.Map{"name": "Nama 2–100 karakter"},
		}})
	}
	su := h.Session(c)
	if err := UpdateProfile(c.UserContext(), h.DB, su.UserID, in); err != nil {
		return err
	}
	return c.SendStatus(fiber.StatusNoContent)
}

// UpdateProfile menyimpan nama dan mencatatnya di audit log (nama lama ikut dicatat).
func UpdateProfile(ctx context.Context, db DBTX, userID string, in ProfileInput) error {
	return pgx.BeginFunc(ctx, db, func(tx pgx.Tx) error {
		var old string
		if err := tx.QueryRow(ctx, `SELECT name FROM users WHERE id = $1 FOR UPDATE`, userID).Scan(&old); err != nil {
			return err
		}
		if old == in.Name {
			return nil
		}
		if _, err := tx.Exec(ctx, `UPDATE users SET name = $2, updated_at = now() WHERE id = $1`, userID, in.Name); err != nil {
			return err
		}
		details, _ := json.Marshal(map[string]any{"old": old, "new": in.Name})
		_, err := tx.Exec(ctx, `
			INSERT INTO audit_logs (actor_id, organization_id, action, target_type, target_id, details)
			SELECT $1, organization_id, 'profile.update', 'user', $1, $2 FROM users WHERE id = $1`, userID, details)
		return err
	})
}
