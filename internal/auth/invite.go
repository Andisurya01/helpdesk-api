package auth

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"time"

	"github.com/jackc/pgx/v5"

	"helpdesk-api/internal/jobs"
	"helpdesk-api/internal/mail"
)

// Jenis pekerjaan email. Payload-nya berisi token masuk, jadi dikosongkan setelah dikirim (jobs.Worker.Secret).
const (
	JobInvitationEmail = "email.invitation"
	JobMagicLinkEmail  = "email.magic_link"
)

// ErrInviteTooSoon: undangan baru saja dikirim; cegah klik berulang yang membanjiri kotak masuk penerima.
var ErrInviteTooSoon = errors.New("undangan baru saja dikirim")

type invitationEmail struct {
	To    string `json:"to"`
	Name  string `json:"name"`
	Org   string `json:"org"`
	Token string `json:"token"`
	Days  int    `json:"days"`
	Lang  string `json:"lang"`
}

type magicLinkEmail struct {
	To      string `json:"to"`
	Name    string `json:"name"`
	Token   string `json:"token"`
	Next    string `json:"next"`
	Minutes int    `json:"minutes"`
	Lang    string `json:"lang"`
}

// Invite membuat undangan baru untuk user (undangan lama yang masih terbuka dibatalkan) dan
// mengantrekan emailnya, dalam transaksi pemanggil. Dipakai saat akun dibuat, email diganti,
// akun diaktifkan kembali sebelum pernah masuk, dan saat "Kirim ulang undangan".
// minGap > 0 menolak (ErrInviteTooSoon) bila undangan terakhir dikirim kurang dari minGap yang lalu.
func Invite(ctx context.Context, tx pgx.Tx, userID, sentBy string, minGap time.Duration) error {
	if minGap > 0 {
		var recent bool
		if err := tx.QueryRow(ctx, `
			SELECT EXISTS (SELECT 1 FROM invitations WHERE user_id = $1 AND created_at > now() - make_interval(secs => $2))`,
			userID, minGap.Seconds()).Scan(&recent); err != nil {
			return err
		}
		if recent {
			return ErrInviteTooSoon
		}
	}
	if _, err := tx.Exec(ctx, `
		UPDATE invitations SET revoked_at = now()
		WHERE user_id = $1 AND accepted_at IS NULL AND revoked_at IS NULL`, userID); err != nil {
		return err
	}
	days := settingInt(ctx, tx, "auth.invitation_days", 7)
	token := NewToken()
	var e invitationEmail
	err := tx.QueryRow(ctx, `
		WITH inv AS (
			INSERT INTO invitations (user_id, token_hash, expires_at, sent_by)
			VALUES ($1, $2, now() + make_interval(days => $3), NULLIF($4::text, '')::uuid)
		)
		SELECT u.email::text, u.name, COALESCE(o.name, ''), u.locale
		FROM users u LEFT JOIN organizations o ON o.id = u.organization_id
		WHERE u.id = $1`, userID, HashToken(token), days, sentBy).Scan(&e.To, &e.Name, &e.Org, &e.Lang)
	if err != nil {
		return err
	}
	e.Token, e.Days = token, days
	return jobs.Enqueue(ctx, tx, JobInvitationEmail, e)
}

// RevokeInvitations membatalkan undangan yang masih terbuka (mis. saat akun dinonaktifkan).
func RevokeInvitations(ctx context.Context, tx pgx.Tx, userID string) error {
	_, err := tx.Exec(ctx, `
		UPDATE invitations SET revoked_at = now()
		WHERE user_id = $1 AND accepted_at IS NULL AND revoked_at IS NULL`, userID)
	return err
}

type rowQuerier interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// settingInt membaca angka dari app_settings; nilai bawaan dipakai bila kunci tidak ada atau tidak valid.
func settingInt(ctx context.Context, db rowQuerier, key string, def int) int {
	var v int
	if err := db.QueryRow(ctx, `SELECT (value #>> '{}')::int FROM app_settings WHERE key = $1`, key).Scan(&v); err != nil || v <= 0 {
		return def
	}
	return v
}

// EmailJobs: pengerja antrean untuk email undangan dan magic link. Tautan menuju halaman web
// (bukan langsung ke API) supaya pemindai tautan di klien email tidak memakai token sekali pakai.
func EmailJobs(m mail.Mailer, webOrigin string) map[string]jobs.Handler {
	return map[string]jobs.Handler{
		JobInvitationEmail: func(ctx context.Context, p json.RawMessage) error {
			var e invitationEmail
			if err := json.Unmarshal(p, &e); err != nil {
				return err
			}
			return m.Send(ctx, mail.Invitation(e.Lang, e.To, e.Name, e.Org, webOrigin+"/undangan?t="+e.Token, e.Days))
		},
		JobMagicLinkEmail: func(ctx context.Context, p json.RawMessage) error {
			var e magicLinkEmail
			if err := json.Unmarshal(p, &e); err != nil {
				return err
			}
			u := webOrigin + "/masuk/tautan?t=" + e.Token
			if e.Next != "" {
				u += "&next=" + url.QueryEscape(e.Next)
			}
			return m.Send(ctx, mail.MagicLink(e.Lang, e.To, e.Name, u, e.Minutes))
		},
	}
}
