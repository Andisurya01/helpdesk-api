package auth

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

const (
	UserInternal = "internal"
	UserClient   = "client"
)

// LoginUser adalah data user yang dibutuhkan untuk memutuskan boleh tidaknya login.
type LoginUser struct {
	ID        string
	Email     string
	Name      string
	UserType  string
	Status    string // invited | active | inactive
	GoogleSub *string
	OrgID     *string
	OrgStatus *string // active | locked | inactive (hanya klien)
	// InviteValid: user berstatus invited boleh masuk bila undangannya masih berlaku,
	// atau bila dibuat tanpa undangan (Super Admin pertama dari CLI).
	InviteValid bool
}

// SessionUser adalah identitas yang menempel di setiap request yang sudah login.
type SessionUser struct {
	SessionID    string  `json:"-"`
	UserID       string  `json:"id"`
	Email        string  `json:"email"`
	Name         string  `json:"name"`
	AvatarURL    *string `json:"avatarUrl"`
	UserType     string  `json:"userType"`
	InternalRole *string `json:"internalRole"`
	ClientRole   *string `json:"clientRole"`
	Locale       string  `json:"locale"`
	OrgID        *string `json:"-"`
	OrgCode      *string `json:"-"`
	OrgName      *string `json:"-"`
}

type CompleteLogin struct {
	UserID    string
	GoogleSub string // kosong pada login dev
	AvatarURL string
	TokenHash []byte
	IP        string
	UserAgent string
	ExpiresAt time.Time
}

type AuditEntry struct {
	ActorID *string
	OrgID   *string
	Action  string
	Details map[string]any
	IP      string
}

// Store adalah akses database untuk auth. Diimplementasikan PgStore; tes memakai versi palsu.
type Store interface {
	FindLoginUser(ctx context.Context, email string) (*LoginUser, error)
	CompleteLogin(ctx context.Context, p CompleteLogin) error
	SessionByToken(ctx context.Context, tokenHash []byte) (*SessionUser, error)
	TouchSession(ctx context.Context, sessionID string) error
	RevokeSession(ctx context.Context, tokenHash []byte) (userID *string, err error)
	Audit(ctx context.Context, e AuditEntry) error
}

// DBTX dipenuhi *pgxpool.Pool maupun pgx.Tx, jadi tes bisa berjalan di dalam transaksi yang di-rollback.
type DBTX interface {
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
	Begin(ctx context.Context) (pgx.Tx, error)
}

type PgStore struct{ DB DBTX }

func (s PgStore) FindLoginUser(ctx context.Context, email string) (*LoginUser, error) {
	var u LoginUser
	err := s.DB.QueryRow(ctx, `
		SELECT u.id, u.email::text, u.name, u.user_type, u.status, u.google_sub, u.organization_id, o.status,
		       NOT EXISTS (SELECT 1 FROM invitations i WHERE i.user_id = u.id)
		       OR EXISTS (SELECT 1 FROM invitations i
		                  WHERE i.user_id = u.id AND i.accepted_at IS NULL AND i.revoked_at IS NULL AND i.expires_at > now())
		FROM users u
		LEFT JOIN organizations o ON o.id = u.organization_id
		WHERE u.email = ($1::text)::citext`, email,
	).Scan(&u.ID, &u.Email, &u.Name, &u.UserType, &u.Status, &u.GoogleSub, &u.OrgID, &u.OrgStatus, &u.InviteValid)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &u, nil
}

// CompleteLogin mengaktifkan user (bila masih invited), mengikat akun Google, dan membuat sesi dalam satu transaksi.
func (s PgStore) CompleteLogin(ctx context.Context, p CompleteLogin) error {
	return pgx.BeginFunc(ctx, s.DB, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `
			UPDATE users
			SET status = 'active',
			    google_sub = COALESCE(google_sub, NULLIF($2::text, '')),
			    avatar_url = COALESCE(NULLIF($3::text, ''), avatar_url),
			    last_login_at = now(),
			    updated_at = now()
			WHERE id = $1`, p.UserID, p.GoogleSub, p.AvatarURL); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `
			UPDATE invitations SET accepted_at = now()
			WHERE user_id = $1 AND accepted_at IS NULL AND revoked_at IS NULL AND expires_at > now()`, p.UserID); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `
			INSERT INTO sessions (user_id, token_hash, ip, user_agent, expires_at)
			VALUES ($1, $2, NULLIF($3::text, '')::inet, NULLIF($4::text, ''), $5)`,
			p.UserID, p.TokenHash, p.IP, p.UserAgent, p.ExpiresAt)
		return err
	})
}

func (s PgStore) SessionByToken(ctx context.Context, tokenHash []byte) (*SessionUser, error) {
	var u SessionUser
	err := s.DB.QueryRow(ctx, `
		SELECT s.id, u.id, u.email::text, u.name, u.avatar_url, u.user_type, u.internal_role, u.client_role, u.locale,
		       o.id, o.code, o.name
		FROM sessions s
		JOIN users u ON u.id = s.user_id
		LEFT JOIN organizations o ON o.id = u.organization_id
		WHERE s.token_hash = $1
		  AND s.revoked_at IS NULL
		  AND s.expires_at > now()
		  AND u.status = 'active'
		  AND (o.id IS NULL OR o.status = 'active')`, tokenHash,
	).Scan(&u.SessionID, &u.UserID, &u.Email, &u.Name, &u.AvatarURL, &u.UserType, &u.InternalRole, &u.ClientRole,
		&u.Locale, &u.OrgID, &u.OrgCode, &u.OrgName)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &u, nil
}

// TouchSession mencatat aktivitas terakhir, paling sering sekali per 5 menit per sesi.
func (s PgStore) TouchSession(ctx context.Context, sessionID string) error {
	_, err := s.DB.Exec(ctx, `
		UPDATE sessions SET last_seen_at = now()
		WHERE id = $1 AND last_seen_at < now() - interval '5 minutes'`, sessionID)
	return err
}

func (s PgStore) RevokeSession(ctx context.Context, tokenHash []byte) (*string, error) {
	var userID string
	err := s.DB.QueryRow(ctx, `
		UPDATE sessions SET revoked_at = now()
		WHERE token_hash = $1 AND revoked_at IS NULL
		RETURNING user_id`, tokenHash).Scan(&userID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &userID, nil
}

func (s PgStore) Audit(ctx context.Context, e AuditEntry) error {
	details, err := json.Marshal(e.Details)
	if err != nil {
		return err
	}
	if e.Details == nil {
		details = []byte("{}")
	}
	_, err = s.DB.Exec(ctx, `
		INSERT INTO audit_logs (actor_id, organization_id, action, details, ip)
		VALUES ($1, $2, $3, $4, NULLIF($5::text, '')::inet)`,
		e.ActorID, e.OrgID, e.Action, details, e.IP)
	return err
}
