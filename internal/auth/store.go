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
	Timezone     string  `json:"timezone"`
	OrgID        *string `json:"-"`
	OrgCode      *string `json:"-"`
	OrgName      *string `json:"-"`
	// ViewAs terisi bila Super Admin sedang memakai "Lihat sebagai klien": data di atas milik klien
	// yang dilihat, sedangkan sesi tetap milik Super Admin. Mode ini hanya-baca.
	ViewAs *ViewAs `json:"viewAs,omitempty"`
}

type ViewAs struct {
	ByID   string `json:"-"`
	ByName string `json:"byName"`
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
	ActorID  *string
	ViewAsID *string
	OrgID    *string
	Action   string
	Details  map[string]any
	IP       string
}

// Store adalah akses database untuk auth. Diimplementasikan PgStore; tes memakai versi palsu.
type Store interface {
	FindLoginUser(ctx context.Context, email string) (*LoginUser, error)
	FindLoginUserByID(ctx context.Context, id string) (*LoginUser, error)
	InvitationByToken(ctx context.Context, tokenHash []byte) (*Invitation, error)
	CreateLoginToken(ctx context.Context, t NewLoginToken) (sent bool, err error)
	UseLoginToken(ctx context.Context, tokenHash []byte) (userID string, err error)
	SettingInt(ctx context.Context, key string, def int) int
	CompleteLogin(ctx context.Context, p CompleteLogin) error
	SessionByToken(ctx context.Context, tokenHash []byte) (*SessionUser, error)
	TouchSession(ctx context.Context, sessionID string) error
	RevokeSession(ctx context.Context, tokenHash []byte) (userID *string, err error)
	Audit(ctx context.Context, e AuditEntry) error
	StartViewAs(ctx context.Context, sessionID, targetID string) (orgID *string, ok bool, err error)
	StopViewAs(ctx context.Context, sessionID string) error
}

// DBTX dipenuhi *pgxpool.Pool maupun pgx.Tx, jadi tes bisa berjalan di dalam transaksi yang di-rollback.
type DBTX interface {
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
	Begin(ctx context.Context) (pgx.Tx, error)
}

type PgStore struct{ DB DBTX }

func (s PgStore) FindLoginUser(ctx context.Context, email string) (*LoginUser, error) {
	return scanLoginUser(s.DB.QueryRow(ctx, loginUserSelect+` WHERE u.email = ($1::text)::citext`, email))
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
	var realID, realName string
	err := s.DB.QueryRow(ctx, `
		SELECT s.id, u.id, u.email::text, u.name, u.avatar_url, u.user_type, u.internal_role, u.client_role, u.locale, u.timezone,
		       o.id, o.code, o.name, r.id, r.name
		FROM sessions s
		JOIN users r ON r.id = s.user_id
		-- Lihat sebagai klien: hanya untuk Super Admin, dan hanya selama klien itu masih aktif.
		LEFT JOIN users v ON v.id = s.view_as_user_id AND r.internal_role = 'super_admin'
		     AND v.user_type = 'client' AND v.status = 'active'
		     AND EXISTS (SELECT 1 FROM organizations vo WHERE vo.id = v.organization_id AND vo.status = 'active')
		JOIN users u ON u.id = COALESCE(v.id, r.id)
		LEFT JOIN organizations o ON o.id = u.organization_id
		WHERE s.token_hash = $1
		  AND s.revoked_at IS NULL
		  AND s.expires_at > now()
		  AND r.status = 'active'
		  AND (o.id IS NULL OR o.status = 'active')`, tokenHash,
	).Scan(&u.SessionID, &u.UserID, &u.Email, &u.Name, &u.AvatarURL, &u.UserType, &u.InternalRole, &u.ClientRole,
		&u.Locale, &u.Timezone, &u.OrgID, &u.OrgCode, &u.OrgName, &realID, &realName)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if realID != u.UserID {
		u.ViewAs = &ViewAs{ByID: realID, ByName: realName}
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
		INSERT INTO audit_logs (actor_id, view_as_user_id, organization_id, action, details, ip)
		VALUES ($1, $2, $3, $4, $5, NULLIF($6::text, '')::inet)`,
		e.ActorID, e.ViewAsID, e.OrgID, e.Action, details, e.IP)
	return err
}

// StartViewAs memasang klien yang dilihat pada sesi. ok=false bila target bukan user klien aktif
// di PT aktif.
func (s PgStore) StartViewAs(ctx context.Context, sessionID, targetID string) (*string, bool, error) {
	var orgID string
	err := s.DB.QueryRow(ctx, `
		UPDATE sessions s SET view_as_user_id = u.id
		FROM users u JOIN organizations o ON o.id = u.organization_id
		WHERE s.id = $1 AND u.id = $2 AND u.user_type = 'client' AND u.status = 'active' AND o.status = 'active'
		RETURNING o.id::text`, sessionID, targetID).Scan(&orgID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	return &orgID, true, nil
}

func (s PgStore) StopViewAs(ctx context.Context, sessionID string) error {
	_, err := s.DB.Exec(ctx, `UPDATE sessions SET view_as_user_id = NULL WHERE id = $1`, sessionID)
	return err
}
