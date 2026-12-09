package auth

import (
	"context"
	"fmt"
	"strings"
	"time"
)

// Identity adalah data yang sudah diverifikasi dari penyedia login (Google, atau login dev).
type Identity struct {
	Sub           string // kosong pada login dev
	Email         string
	EmailVerified bool
	Name          string
	Picture       string
}

// LoginError membawa kode yang ditampilkan halaman /masuk (?error=kode).
type LoginError struct{ Code string }

func (e *LoginError) Error() string { return "login ditolak: " + e.Code }

// Kode alasan login ditolak. Halaman web menerjemahkannya ke pesan yang ramah.
const (
	ErrCodeEmailUnverified = "email_unverified"
	ErrCodeNotRegistered   = "not_registered"
	ErrCodeInactive        = "inactive"
	ErrCodeInviteExpired   = "invite_expired"
	ErrCodeOrgLocked       = "org_locked"
	ErrCodeGoogleMismatch  = "google_mismatch"
	ErrCodeInviteUsed      = "invite_used"
	ErrCodeLinkInvalid     = "link_invalid"
)

type Service struct {
	Store      Store
	SessionTTL time.Duration
	Now        func() time.Time
}

type LoginMeta struct {
	IP        string
	UserAgent string
	Method    string // google | dev | invitation | magic_link
}

type LoginResult struct {
	Token string
	User  *LoginUser
}

// Login memeriksa aturan PRD lalu membuat sesi:
//   - hanya email yang sudah terdaftar (dibuat Super Admin atau Admin Klien) yang boleh masuk;
//   - email harus terverifikasi oleh Google;
//   - akun yang dinonaktifkan atau PT yang dikunci tidak bisa masuk;
//   - login pertama mengikat akun Google (sub); setelah itu akun Google lain dengan email sama ditolak.
func (s *Service) Login(ctx context.Context, id Identity, meta LoginMeta) (*LoginResult, error) {
	email := strings.TrimSpace(strings.ToLower(id.Email))
	if email == "" || !id.EmailVerified {
		return nil, s.reject(ctx, nil, ErrCodeEmailUnverified, email, meta)
	}
	u, err := s.Store.FindLoginUser(ctx, email)
	if err != nil {
		return nil, fmt.Errorf("cari user: %w", err)
	}
	if code := loginBlock(u); code != "" {
		return nil, s.reject(ctx, u, code, email, meta)
	}
	if id.Sub != "" && u.GoogleSub != nil && *u.GoogleSub != id.Sub {
		return nil, s.reject(ctx, u, ErrCodeGoogleMismatch, email, meta)
	}
	return s.startSession(ctx, u, id, email, meta)
}

// loginBlock: alasan user tidak boleh masuk (kosong = boleh). Berlaku untuk semua cara masuk.
func loginBlock(u *LoginUser) string {
	switch {
	case u == nil:
		return ErrCodeNotRegistered
	case u.Status == "inactive":
		return ErrCodeInactive
	case u.Status == "invited" && !u.InviteValid:
		return ErrCodeInviteExpired
	case u.UserType == UserClient && (u.OrgStatus == nil || *u.OrgStatus != "active"):
		return ErrCodeOrgLocked
	}
	return ""
}

// startSession memeriksa aturan lalu membuat sesi. Login pertama mengaktifkan akun dan menandai undangan terpakai.
func (s *Service) startSession(ctx context.Context, u *LoginUser, id Identity, email string, meta LoginMeta) (*LoginResult, error) {
	if code := loginBlock(u); code != "" {
		return nil, s.reject(ctx, u, code, email, meta)
	}
	token := NewToken()
	if err := s.Store.CompleteLogin(ctx, CompleteLogin{
		UserID:    u.ID,
		GoogleSub: id.Sub,
		AvatarURL: id.Picture,
		TokenHash: HashToken(token),
		IP:        meta.IP,
		UserAgent: truncate(meta.UserAgent, 300),
		ExpiresAt: s.now().Add(s.SessionTTL),
	}); err != nil {
		return nil, fmt.Errorf("buat sesi: %w", err)
	}
	_ = s.Store.Audit(ctx, AuditEntry{
		ActorID: &u.ID, OrgID: u.OrgID, Action: "auth.login", IP: meta.IP,
		Details: map[string]any{"method": meta.Method, "first_login": u.Status == "invited"},
	})
	return &LoginResult{Token: token, User: u}, nil
}

func (s *Service) reject(ctx context.Context, u *LoginUser, code, email string, meta LoginMeta) error {
	e := AuditEntry{Action: "auth.login_rejected", IP: meta.IP, Details: map[string]any{"reason": code, "email": email, "method": meta.Method}}
	if u != nil {
		e.ActorID, e.OrgID = &u.ID, u.OrgID
	}
	_ = s.Store.Audit(ctx, e)
	return &LoginError{Code: code}
}

func (s *Service) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n]
}
