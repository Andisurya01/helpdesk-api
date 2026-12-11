package auth

import (
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"log/slog"
	"net/url"
	"strings"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/gofiber/fiber/v2/middleware/limiter"
	"github.com/jackc/pgx/v5/pgconn"
	"golang.org/x/oauth2"
	"helpdesk-api/internal/i18n"
)

const (
	SessionCookie = "hd_session"
	oauthCookie   = "hd_oauth"
	localsKey     = "auth.session"
)

type Handler struct {
	Service   *Service
	Provider  IdentityProvider
	Log       *slog.Logger
	WebOrigin string
	// CookieDomain kosong = hanya host API. Di production diisi domain induk (mis. .contoh.id)
	// supaya server Next.js di subdomain lain ikut menerima cookie sesi.
	CookieDomain string
	CookieSecure bool
	// DevLogin membuka /auth/dev/login (masuk tanpa Google). Hanya untuk APP_ENV=development.
	DevLogin bool
	// MagicLink membuka /auth/magic (masuk lewat tautan email, cadangan bagi yang tidak memakai Google).
	MagicLink bool
}

// Mount memasang rute /auth/* dan pemeriksa Origin untuk semua request yang mengubah data.
func (h *Handler) Mount(app *fiber.App) {
	app.Use(h.originGuard)

	g := app.Group("/auth", limiter.New(limiter.Config{
		// /auth/me dipanggil server Next di setiap halaman untuk semua pengguna, dari satu IP: bukan percobaan login.
		Next:       func(c *fiber.Ctx) bool { return c.Path() == "/auth/me" },
		Max:        30,
		Expiration: time.Minute,
		LimitReached: func(c *fiber.Ctx) error {
			return fiber.NewError(fiber.StatusTooManyRequests, "Terlalu banyak percobaan, coba lagi sebentar lagi")
		},
	}))
	g.Get("/google/login", h.googleLogin)
	g.Get("/google/callback", h.googleCallback)
	g.Post("/logout", h.logout)
	g.Get("/me", h.RequireSession, h.me)
	g.Post("/view-as", h.RequireSession, h.startViewAs)
	g.Delete("/view-as", h.RequireSession, h.stopViewAs)
	h.mountLinks(g)
	if h.DevLogin {
		g.Get("/dev/login", h.devLogin)
	}
}

// ---------- login Google ----------

type oauthState struct {
	State    string `json:"s"`
	Nonce    string `json:"n"`
	Verifier string `json:"v"`
	Next     string `json:"x"`
}

func (h *Handler) googleLogin(c *fiber.Ctx) error {
	if !h.Provider.Configured() {
		return h.toLogin(c, "google_not_configured")
	}
	st := oauthState{State: NewToken(), Nonce: NewToken(), Verifier: oauth2.GenerateVerifier(), Next: SafeNext(c.Query("next"))}
	authURL, err := h.Provider.AuthCodeURL(c.UserContext(), st.State, st.Nonce, st.Verifier)
	if err != nil {
		h.Log.Error("login google: gagal menyiapkan", "err", err)
		return h.toLogin(c, "failed")
	}
	raw, _ := json.Marshal(st)
	c.Cookie(&fiber.Cookie{
		Name:     oauthCookie,
		Value:    base64.RawURLEncoding.EncodeToString(raw),
		Path:     "/auth/google",
		MaxAge:   600,
		HTTPOnly: true,
		Secure:   h.CookieSecure,
		SameSite: fiber.CookieSameSiteLaxMode,
	})
	return c.Redirect(authURL, fiber.StatusFound)
}

func (h *Handler) googleCallback(c *fiber.Ctx) error {
	st, ok := readOAuthState(c.Cookies(oauthCookie))
	c.Cookie(&fiber.Cookie{Name: oauthCookie, Path: "/auth/google", MaxAge: -1, Expires: time.Unix(0, 0), HTTPOnly: true, Secure: h.CookieSecure})
	if c.Query("error") != "" {
		return h.toLogin(c, "cancelled")
	}
	if !ok || subtle.ConstantTimeCompare([]byte(st.State), []byte(c.Query("state"))) != 1 {
		return h.toLogin(c, "state")
	}
	id, err := h.Provider.Exchange(c.UserContext(), c.Query("code"), st.Verifier, st.Nonce)
	if err != nil {
		h.Log.Warn("login google: verifikasi gagal", "err", err)
		return h.toLogin(c, "failed")
	}
	return h.finishLogin(c, id, "google", st.Next)
}

func readOAuthState(v string) (oauthState, bool) {
	var st oauthState
	raw, err := base64.RawURLEncoding.DecodeString(v)
	if err != nil || json.Unmarshal(raw, &st) != nil || st.State == "" {
		return oauthState{}, false
	}
	return st, true
}

// devLogin: masuk sebagai user terdaftar tanpa Google, untuk mencoba aplikasi secara lokal.
func (h *Handler) devLogin(c *fiber.Ctx) error {
	id := Identity{Email: c.Query("email"), EmailVerified: true}
	return h.finishLogin(c, id, "dev", SafeNext(c.Query("next")))
}

func (h *Handler) finishLogin(c *fiber.Ctx, id Identity, method, next string) error {
	res, err := h.Service.Login(c.UserContext(), id, h.meta(c, method))
	if err != nil {
		var le *LoginError
		if errors.As(err, &le) {
			return h.toLogin(c, le.Code)
		}
		h.Log.Error("login: gagal", "err", err)
		return h.toLogin(c, "failed")
	}
	h.setSessionCookie(c, res.Token, h.Service.SessionTTL)
	if next == "" {
		next = DefaultHome(res.User.UserType)
	}
	return c.Redirect(h.WebOrigin+next, fiber.StatusFound)
}

func (h *Handler) toLogin(c *fiber.Ctx, code string) error {
	return c.Redirect(h.WebOrigin+"/masuk?error="+url.QueryEscape(code), fiber.StatusFound)
}

// ---------- sesi ----------

func (h *Handler) setSessionCookie(c *fiber.Ctx, token string, ttl time.Duration) {
	c.Cookie(&fiber.Cookie{
		Name:     SessionCookie,
		Value:    token,
		Path:     "/",
		Domain:   h.CookieDomain,
		MaxAge:   int(ttl.Seconds()),
		HTTPOnly: true,
		Secure:   h.CookieSecure,
		SameSite: fiber.CookieSameSiteLaxMode,
	})
}

func (h *Handler) clearSessionCookie(c *fiber.Ctx) {
	c.Cookie(&fiber.Cookie{
		Name: SessionCookie, Path: "/", Domain: h.CookieDomain, MaxAge: -1, Expires: time.Unix(0, 0),
		HTTPOnly: true, Secure: h.CookieSecure, SameSite: fiber.CookieSameSiteLaxMode,
	})
}

// RequireSession menolak request tanpa sesi yang sah (401) dan menyimpan identitasnya untuk handler berikutnya.
func (h *Handler) RequireSession(c *fiber.Ctx) error {
	token := c.Cookies(SessionCookie)
	if token == "" {
		return fiber.NewError(fiber.StatusUnauthorized, "Silakan masuk terlebih dahulu")
	}
	su, err := h.Service.Store.SessionByToken(c.UserContext(), HashToken(token))
	if err != nil {
		return err
	}
	if su == nil {
		h.clearSessionCookie(c)
		return fiber.NewError(fiber.StatusUnauthorized, "Sesi berakhir, silakan masuk kembali")
	}
	if err := h.Service.Store.TouchSession(c.UserContext(), su.SessionID); err != nil {
		h.Log.Warn("sesi: gagal mencatat aktivitas", "err", err)
	}
	c.Locals(localsKey, su)
	c.Locals(i18n.LocalsKey, su.Locale)
	if su.ViewAs != nil && !readOnlyAllowed(c) {
		return fiber.NewError(fiber.StatusForbidden, "Mode lihat sebagai klien hanya untuk melihat. Keluar dari mode ini untuk mengubah data.")
	}
	return c.Next()
}

// readOnlyAllowed: selama "Lihat sebagai klien", hanya request baca dan keluar dari mode itu yang diterima.
func readOnlyAllowed(c *fiber.Ctx) bool {
	switch c.Method() {
	case fiber.MethodGet, fiber.MethodHead, fiber.MethodOptions:
		return true
	}
	return c.Method() == fiber.MethodDelete && c.Path() == "/auth/view-as"
}

type viewAsInput struct {
	UserID string `json:"userId"`
}

// startViewAs: Super Admin membuka portal persis seperti user klien tertentu (PRD: Lihat sebagai klien).
func (h *Handler) startViewAs(c *fiber.Ctx) error {
	su := Current(c)
	if su.UserType != "internal" || deref(su.InternalRole) != "super_admin" {
		return fiber.NewError(fiber.StatusForbidden, "Hanya Super Admin yang bisa melihat sebagai klien")
	}
	var in viewAsInput
	if err := c.BodyParser(&in); err != nil || in.UserID == "" {
		return fiber.NewError(fiber.StatusBadRequest, "Pilih user klien")
	}
	orgID, ok, err := h.Service.Store.StartViewAs(c.UserContext(), su.SessionID, in.UserID)
	if err != nil {
		if isInvalidUUID(err) {
			return fiber.NewError(fiber.StatusNotFound, "User klien tidak ditemukan atau tidak aktif")
		}
		return err
	}
	if !ok {
		return fiber.NewError(fiber.StatusNotFound, "User klien tidak ditemukan atau tidak aktif")
	}
	if err := h.Service.Store.Audit(c.UserContext(), AuditEntry{ActorID: &su.UserID, ViewAsID: &in.UserID, OrgID: orgID,
		Action: "user.view_as", IP: c.IP()}); err != nil {
		return err
	}
	return c.SendStatus(fiber.StatusNoContent)
}

func (h *Handler) stopViewAs(c *fiber.Ctx) error {
	su := Current(c)
	if su.ViewAs == nil {
		return c.SendStatus(fiber.StatusNoContent)
	}
	if err := h.Service.Store.StopViewAs(c.UserContext(), su.SessionID); err != nil {
		return err
	}
	_ = h.Service.Store.Audit(c.UserContext(), AuditEntry{ActorID: &su.ViewAs.ByID, ViewAsID: &su.UserID, OrgID: su.OrgID,
		Action: "user.view_as_end", IP: c.IP()})
	return c.SendStatus(fiber.StatusNoContent)
}

// isInvalidUUID: id dari klien bukan UUID (Postgres 22P02).
func isInvalidUUID(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "22P02"
}

// Current mengembalikan user yang sedang login. Hanya dipanggil di rute yang memakai RequireSession.
func Current(c *fiber.Ctx) *SessionUser {
	su, _ := c.Locals(localsKey).(*SessionUser)
	return su
}

type meResponse struct {
	User         *SessionUser `json:"user"`
	Organization *meOrg       `json:"organization"`
}

type meOrg struct {
	ID   string `json:"id"`
	Code string `json:"code"`
	Name string `json:"name"`
}

func (h *Handler) me(c *fiber.Ctx) error {
	su := Current(c)
	res := meResponse{User: su}
	if su.OrgID != nil {
		res.Organization = &meOrg{ID: *su.OrgID, Code: deref(su.OrgCode), Name: deref(su.OrgName)}
	}
	c.Set(fiber.HeaderCacheControl, "no-store")
	return c.JSON(res)
}

func (h *Handler) logout(c *fiber.Ctx) error {
	if token := c.Cookies(SessionCookie); token != "" {
		userID, err := h.Service.Store.RevokeSession(c.UserContext(), HashToken(token))
		if err != nil {
			return err
		}
		if userID != nil {
			_ = h.Service.Store.Audit(c.UserContext(), AuditEntry{ActorID: userID, Action: "auth.logout", IP: c.IP()})
		}
	}
	h.clearSessionCookie(c)
	return c.SendStatus(fiber.StatusNoContent)
}

// IsPublicEndpoint: rute yang tidak memakai cookie sesi dan memeriksa izinnya sendiri, jadi tidak terikat WEB_ORIGIN:
// widget (/widget/, dipanggil dari situs klien: kunci + allowed_origins) dan webhook (/webhooks/, server ke server:
// tanda tangan). CORS global dan originGuard sama-sama melewatinya.
func IsPublicEndpoint(path string) bool {
	return strings.HasPrefix(path, "/widget/") || strings.HasPrefix(path, "/webhooks/")
}

// originGuard: request yang mengubah data (POST/PUT/PATCH/DELETE) harus datang dari aplikasi web kita.
// Bersama cookie SameSite=Lax, ini menutup CSRF.
func (h *Handler) originGuard(c *fiber.Ctx) error {
	switch c.Method() {
	case fiber.MethodGet, fiber.MethodHead, fiber.MethodOptions:
		return c.Next()
	}
	if IsPublicEndpoint(c.Path()) {
		return c.Next()
	}
	if c.Get(fiber.HeaderOrigin) != h.WebOrigin {
		return fiber.NewError(fiber.StatusForbidden, "Asal permintaan tidak diizinkan")
	}
	return c.Next()
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}
