package auth

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/jackc/pgx/v5"

	"helpdesk-api/internal/jobs"
)

// ---------- undangan dan magic link: aturan ----------

// Invitation: data undangan untuk halaman /undangan di web.
type Invitation struct {
	UserID string `json:"-"`
	Email  string `json:"email"`
	Name   string `json:"name"`
	Org    string `json:"organization"` // kosong = akun internal
	State  string `json:"state"`        // valid | expired | accepted | revoked
}

// NewLoginToken: permintaan magic link yang lolos aturan, disimpan bersama antrean emailnya.
type NewLoginToken struct {
	UserID    string
	TokenHash []byte
	IP        string
	ExpiresAt time.Time
	Email     magicLinkEmail
}

// Batas permintaan magic link per akun (PRD: Keamanan, rate limit). Lebih dari ini, permintaan
// diabaikan diam-diam supaya penyerang tidak bisa membanjiri kotak masuk seseorang.
const (
	magicLinkMaxPerWindow = 3
	magicLinkWindow       = 15 * time.Minute
)

// InvitationInfo membaca undangan dari token tanpa memakainya (halaman web hanya menampilkan).
func (s *Service) InvitationInfo(ctx context.Context, token string) (*Invitation, error) {
	if token == "" {
		return nil, nil
	}
	return s.Store.InvitationByToken(ctx, HashToken(token))
}

// LoginWithInvitation: membuka tautan undangan membuktikan pemilik email, jadi langsung masuk.
func (s *Service) LoginWithInvitation(ctx context.Context, token string, meta LoginMeta) (*LoginResult, error) {
	inv, err := s.InvitationInfo(ctx, token)
	if err != nil {
		return nil, err
	}
	if inv == nil {
		return nil, s.reject(ctx, nil, ErrCodeLinkInvalid, "", meta)
	}
	if inv.State != "valid" {
		u, _ := s.Store.FindLoginUserByID(ctx, inv.UserID)
		code := ErrCodeInviteExpired
		if inv.State == "accepted" {
			code = ErrCodeInviteUsed
		}
		return nil, s.reject(ctx, u, code, inv.Email, meta)
	}
	u, err := s.Store.FindLoginUserByID(ctx, inv.UserID)
	if err != nil {
		return nil, err
	}
	return s.startSession(ctx, u, Identity{Email: inv.Email}, inv.Email, meta)
}

// RequestMagicLink mengirim tautan masuk sekali pakai bila email terdaftar dan boleh masuk.
// Hasilnya selalu sama bagi pemanggil (tanpa error untuk email tak dikenal) supaya tidak bisa
// dipakai menebak email siapa yang terdaftar. Alasan penolakan dicatat di audit.
func (s *Service) RequestMagicLink(ctx context.Context, email, next string, meta LoginMeta) error {
	email = strings.TrimSpace(strings.ToLower(email))
	if email == "" || len(email) > 254 || !strings.Contains(email, "@") {
		return nil
	}
	u, err := s.Store.FindLoginUser(ctx, email)
	if err != nil {
		return fmt.Errorf("cari user: %w", err)
	}
	if code := loginBlock(u); code != "" {
		_ = s.reject(ctx, u, code, email, meta)
		return nil
	}
	minutes := s.Store.SettingInt(ctx, "auth.magic_link_minutes", 15)
	token := NewToken()
	sent, err := s.Store.CreateLoginToken(ctx, NewLoginToken{
		UserID: u.ID, TokenHash: HashToken(token), IP: meta.IP,
		ExpiresAt: s.now().Add(time.Duration(minutes) * time.Minute),
		Email:     magicLinkEmail{To: u.Email, Name: u.Name, Token: token, Next: SafeNext(next), Minutes: minutes},
	})
	if err != nil {
		return err
	}
	action := "auth.magic_link_sent"
	if !sent {
		action = "auth.magic_link_throttled"
	}
	_ = s.Store.Audit(ctx, AuditEntry{ActorID: &u.ID, OrgID: u.OrgID, Action: action, IP: meta.IP})
	return nil
}

// LoginWithMagicLink memakai token (sekali pakai) lalu menjalankan aturan login yang sama dengan Google.
func (s *Service) LoginWithMagicLink(ctx context.Context, token string, meta LoginMeta) (*LoginResult, error) {
	if token == "" {
		return nil, s.reject(ctx, nil, ErrCodeLinkInvalid, "", meta)
	}
	userID, err := s.Store.UseLoginToken(ctx, HashToken(token))
	if err != nil {
		return nil, err
	}
	if userID == "" {
		return nil, s.reject(ctx, nil, ErrCodeLinkInvalid, "", meta)
	}
	u, err := s.Store.FindLoginUserByID(ctx, userID)
	if err != nil {
		return nil, err
	}
	if u == nil {
		return nil, s.reject(ctx, nil, ErrCodeLinkInvalid, "", meta)
	}
	return s.startSession(ctx, u, Identity{Email: u.Email}, u.Email, meta)
}

// ---------- database ----------

const loginUserSelect = `
	SELECT u.id, u.email::text, u.name, u.user_type, u.status, u.google_sub, u.organization_id, o.status,
	       NOT EXISTS (SELECT 1 FROM invitations i WHERE i.user_id = u.id)
	       OR EXISTS (SELECT 1 FROM invitations i
	                  WHERE i.user_id = u.id AND i.accepted_at IS NULL AND i.revoked_at IS NULL AND i.expires_at > now())
	FROM users u
	LEFT JOIN organizations o ON o.id = u.organization_id`

func scanLoginUser(row pgx.Row) (*LoginUser, error) {
	var u LoginUser
	err := row.Scan(&u.ID, &u.Email, &u.Name, &u.UserType, &u.Status, &u.GoogleSub, &u.OrgID, &u.OrgStatus, &u.InviteValid)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &u, nil
}

func (s PgStore) FindLoginUserByID(ctx context.Context, id string) (*LoginUser, error) {
	return scanLoginUser(s.DB.QueryRow(ctx, loginUserSelect+` WHERE u.id = $1`, id))
}

func (s PgStore) InvitationByToken(ctx context.Context, tokenHash []byte) (*Invitation, error) {
	var inv Invitation
	err := s.DB.QueryRow(ctx, `
		SELECT u.id, u.email::text, u.name, COALESCE(o.name, ''),
		       CASE WHEN i.accepted_at IS NOT NULL THEN 'accepted'
		            WHEN i.revoked_at IS NOT NULL THEN 'revoked'
		            WHEN i.expires_at <= now() THEN 'expired'
		            ELSE 'valid' END
		FROM invitations i
		JOIN users u ON u.id = i.user_id
		LEFT JOIN organizations o ON o.id = u.organization_id
		WHERE i.token_hash = $1`, tokenHash).Scan(&inv.UserID, &inv.Email, &inv.Name, &inv.Org, &inv.State)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &inv, nil
}

// CreateLoginToken menyimpan token dan mengantrekan emailnya dalam satu transaksi.
// false = batas permintaan per akun tercapai (tidak ada yang disimpan).
func (s PgStore) CreateLoginToken(ctx context.Context, t NewLoginToken) (bool, error) {
	sent := false
	err := pgx.BeginFunc(ctx, s.DB, func(tx pgx.Tx) error {
		// Kunci baris user supaya permintaan bersamaan tidak melewati batas.
		// Bahasa email mengikuti profil penerima.
		if err := tx.QueryRow(ctx, `SELECT locale FROM users WHERE id = $1 FOR UPDATE`, t.UserID).Scan(&t.Email.Lang); err != nil {
			return err
		}
		var n int
		if err := tx.QueryRow(ctx, `
			SELECT count(*) FROM login_tokens WHERE user_id = $1 AND created_at > now() - make_interval(secs => $2)`,
			t.UserID, magicLinkWindow.Seconds()).Scan(&n); err != nil {
			return err
		}
		if n >= magicLinkMaxPerWindow {
			return nil
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO login_tokens (user_id, token_hash, expires_at, request_ip)
			VALUES ($1, $2, $3, NULLIF($4::text, '')::inet)`, t.UserID, t.TokenHash, t.ExpiresAt, t.IP); err != nil {
			return err
		}
		sent = true
		return jobs.Enqueue(ctx, tx, JobMagicLinkEmail, t.Email)
	})
	return sent, err
}

// UseLoginToken memakai token sekali pakai; "" bila tidak ada, sudah dipakai, atau kedaluwarsa.
func (s PgStore) UseLoginToken(ctx context.Context, tokenHash []byte) (string, error) {
	var userID string
	err := s.DB.QueryRow(ctx, `
		UPDATE login_tokens SET used_at = now()
		WHERE token_hash = $1 AND used_at IS NULL AND expires_at > now()
		RETURNING user_id`, tokenHash).Scan(&userID)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	return userID, err
}

func (s PgStore) SettingInt(ctx context.Context, key string, def int) int {
	return settingInt(ctx, s.DB, key, def)
}

// ---------- HTTP ----------

func (h *Handler) mountLinks(g fiber.Router) {
	g.Get("/invitation", h.invitationInfo)
	g.Post("/invitation/accept", h.acceptInvitation)
	if h.MagicLink {
		g.Post("/magic", h.requestMagicLink)
		g.Post("/magic/verify", h.verifyMagicLink)
	}
}

func (h *Handler) invitationInfo(c *fiber.Ctx) error {
	inv, err := h.Service.InvitationInfo(c.UserContext(), c.Query("t"))
	if err != nil {
		return err
	}
	if inv == nil {
		return fiber.NewError(fiber.StatusNotFound, "Undangan tidak ditemukan")
	}
	return c.JSON(inv)
}

// acceptInvitation dan verifyMagicLink menerima form POST biasa dari halaman web, lalu
// mengalihkan browser ke aplikasi (atau ke /masuk dengan kode error) seperti login Google.
func (h *Handler) acceptInvitation(c *fiber.Ctx) error {
	res, err := h.Service.LoginWithInvitation(c.UserContext(), c.FormValue("t"), h.meta(c, "invitation"))
	return h.finishLinkLogin(c, res, err, "")
}

func (h *Handler) verifyMagicLink(c *fiber.Ctx) error {
	res, err := h.Service.LoginWithMagicLink(c.UserContext(), c.FormValue("t"), h.meta(c, "magic_link"))
	return h.finishLinkLogin(c, res, err, SafeNext(c.FormValue("next")))
}

func (h *Handler) requestMagicLink(c *fiber.Ctx) error {
	var in struct {
		Email string `json:"email"`
		Next  string `json:"next"`
	}
	if err := c.BodyParser(&in); err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "Data tidak valid")
	}
	if err := h.Service.RequestMagicLink(c.UserContext(), in.Email, in.Next, h.meta(c, "magic_link")); err != nil {
		return err
	}
	return c.SendStatus(fiber.StatusNoContent)
}

func (h *Handler) meta(c *fiber.Ctx, method string) LoginMeta {
	return LoginMeta{IP: c.IP(), UserAgent: c.Get(fiber.HeaderUserAgent), Method: method}
}

func (h *Handler) finishLinkLogin(c *fiber.Ctx, res *LoginResult, err error, next string) error {
	if err != nil {
		var le *LoginError
		if errors.As(err, &le) {
			return h.toLogin(c, le.Code)
		}
		h.Log.Error("login tautan: gagal", "err", err)
		return h.toLogin(c, "failed")
	}
	h.setSessionCookie(c, res.Token, h.Service.SessionTTL)
	if next == "" {
		next = DefaultHome(res.User.UserType)
	}
	// 303: browser mengikuti dengan GET setelah form POST.
	return c.Redirect(h.WebOrigin+next, fiber.StatusSeeOther)
}
