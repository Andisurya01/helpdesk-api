package ticket

// Endpoint publik widget lapor masalah (Fase 4 Tahap 1), tanpa sesi:
//
//	GET  /widget/v1/config?key=wk_...           → nama produk, jenis laporan, bahasa, batas screenshot
//	POST /widget/v1/reports?key=wk_...          → multipart: "data" (JSON WidgetReport) + "screenshot" opsional
//	OPTIONS keduanya (preflight)
//
// Kunci juga boleh dikirim di kolom form "key", tetapi preflight hanya bisa membaca query string.
// CORS ketat: header Origin wajib persis ada di allowed_origins kunci. Kunci tidak dikenal, dicabut, produk
// nonaktif, atau origin tidak diizinkan dijawab sama (403, tanpa header CORS) supaya alasannya tidak bocor.
//
// Identitas: backend produk klien menghitung userHash = hex(HMAC-SHA256(rahasia, lower(trim(email)))).
// Tanda tangan valid + email = akun aktif PT itu (Admin/Anggota) yang bisa melihat Produk Klien ini → tiket
// atas nama akun itu. Selain itu → "Laporan widget" (reporter_label) dan Admin Klien PT diberi notifikasi.

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/mail"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/gofiber/fiber/v2"
	"github.com/jackc/pgx/v5"

	"helpdesk-api/internal/i18n"
	"helpdesk-api/internal/notify"
	"helpdesk-api/internal/sla"
)

// WidgetTypes: jenis laporan yang boleh dari widget; yang pertama bawaan.
var WidgetTypes = []string{"bug", "question"}

// errWidgetDenied: semua alasan penolakan kunci/origin, dijawab seragam.
var errWidgetDenied = errors.New("widget ditolak")

// widgetKeyInfo: kunci aktif yang cocok dengan origin permintaan.
type widgetKeyInfo struct {
	ID, ClientProductID, OrgID, ProductName string
	Origins                                 []string
	Secret                                  []byte // nil = tanpa rahasia (laporan selalu dianggap tanpa tanda tangan)
}

// widgetKey mencari kunci aktif dari hash-nya dan memastikan origin diizinkan.
func (s PgStore) widgetKey(ctx context.Context, key, origin string) (*widgetKeyInfo, error) {
	origin, ok := normalizeOrigin(origin)
	if !ok || !strings.HasPrefix(key, "wk_") || len(key) > 100 {
		return nil, errWidgetDenied
	}
	var k widgetKeyInfo
	var cipher, nonce []byte
	var version *int
	err := s.DB.QueryRow(ctx, `
		SELECT k.id, k.client_product_id, cp.organization_id, p.name, k.allowed_origins,
		       k.secret_cipher, k.secret_nonce, k.secret_key_version
		FROM widget_keys k
		JOIN client_products cp ON cp.id = k.client_product_id
		JOIN products p ON p.id = cp.product_id
		JOIN organizations o ON o.id = cp.organization_id
		WHERE k.key_hash = $1 AND k.revoked_at IS NULL
		  AND cp.status = 'active' AND p.archived_at IS NULL AND o.status = 'active'`, hashWidgetKey(key)).
		Scan(&k.ID, &k.ClientProductID, &k.OrgID, &k.ProductName, &k.Origins, &cipher, &nonce, &version)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, errWidgetDenied
	}
	if err != nil {
		return nil, err
	}
	if !slices.Contains(k.Origins, origin) {
		return nil, errWidgetDenied
	}
	if cipher != nil && version != nil {
		// Rahasia yang tidak bisa dibuka (mis. ENCRYPTION_KEY diganti) → laporan dianggap tanpa tanda tangan.
		if secret, err := s.Secrets.Open(cipher, nonce, []byte(k.ID), *version); err == nil {
			k.Secret = secret
		}
	}
	return &k, nil
}

// WidgetIdentity: identitas user aplikasi klien, dari form widget atau HelpdeskWidget.identify().
type WidgetIdentity struct {
	Email    string `json:"email"`
	Name     string `json:"name"`
	UserHash string `json:"userHash"`
}

// WidgetReport: isi kolom "data" pada POST /widget/v1/reports.
type WidgetReport struct {
	Title       string         `json:"title"`
	Description string         `json:"description"`
	Type        string         `json:"type"`
	PageURL     string         `json:"pageUrl"`
	ClientInfo  map[string]any `json:"clientInfo"`
	Identity    WidgetIdentity `json:"identity"`
}

// UserHash menghitung tanda tangan identitas, sama seperti yang harus dilakukan backend produk klien.
func UserHash(secret, email string) string {
	m := hmac.New(sha256.New, []byte(secret))
	m.Write([]byte(strings.ToLower(strings.TrimSpace(email))))
	return hex.EncodeToString(m.Sum(nil))
}

func validSignature(secret []byte, email, userHash string) bool {
	if secret == nil || email == "" || userHash == "" {
		return false
	}
	got, err := hex.DecodeString(strings.TrimSpace(userHash))
	if err != nil {
		return false
	}
	want, _ := hex.DecodeString(UserHash(string(secret), email))
	return hmac.Equal(got, want)
}

func truncate(s string, n int) string {
	s = strings.TrimSpace(s)
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	return string([]rune(s)[:n])
}

// cleanClientInfo hanya menyimpan kolom yang dikenal, dengan batas panjang (data dari browser publik).
func cleanClientInfo(in map[string]any) map[string]any {
	out := map[string]any{}
	str := func(key string, n int) {
		if v, ok := in[key].(string); ok && strings.TrimSpace(v) != "" {
			out[key] = truncate(v, n)
		}
	}
	str("userAgent", 500)
	str("language", 35)
	str("timezone", 64)
	str("platform", 64)
	size := func(key string) {
		switch v := in[key].(type) {
		case string:
			if strings.TrimSpace(v) != "" {
				out[key] = truncate(v, 30)
			}
		case map[string]any:
			w, okW := v["width"].(float64)
			h, okH := v["height"].(float64)
			if okW && okH && w > 0 && h > 0 && w < 100000 && h < 100000 {
				out[key] = fmt.Sprintf("%d×%d", int(w), int(h))
			}
		}
	}
	size("screen")
	size("viewport")
	if list, ok := in["consoleErrors"].([]any); ok {
		var errs []string
		for _, e := range list {
			if s, ok := e.(string); ok && strings.TrimSpace(s) != "" {
				errs = append(errs, truncate(s, 500))
			}
		}
		if len(errs) > 20 {
			errs = errs[len(errs)-20:]
		}
		if len(errs) > 0 {
			out["consoleErrors"] = errs
		}
	}
	return out
}

// widgetInput: laporan yang sudah dibersihkan dan divalidasi.
type widgetInput struct {
	in       CreateInput
	email    string
	name     string
	userHash string
	info     map[string]any
}

func (r WidgetReport) validate() (*widgetInput, error) {
	e := FieldErrors{}
	w := widgetInput{
		in: CreateInput{Type: r.Type, Priority: "medium", Title: strings.TrimSpace(r.Title), Description: strings.TrimSpace(r.Description),
			PageURL: truncate(r.PageURL, 500)},
		email:    strings.ToLower(strings.TrimSpace(r.Identity.Email)),
		name:     truncate(r.Identity.Name, 100),
		userHash: strings.TrimSpace(r.Identity.UserHash),
		info:     cleanClientInfo(r.ClientInfo),
	}
	if w.in.Type == "" {
		w.in.Type = WidgetTypes[0]
	}
	if !slices.Contains(WidgetTypes, w.in.Type) {
		e["type"] = "Pilih jenis laporan"
	}
	if n := utf8.RuneCountInString(w.in.Title); n < 3 || n > 200 {
		e["title"] = "Judul 3–200 karakter"
	}
	if w.in.Description == "" {
		e["description"] = "Ceritakan apa yang terjadi"
	} else if utf8.RuneCountInString(w.in.Description) > 20000 {
		e["description"] = "Deskripsi terlalu panjang"
	}
	if w.email == "" {
		e["email"] = "Isi email Anda supaya tim bisa menghubungi"
	} else if a, err := mail.ParseAddress(w.email); err != nil || a.Address != w.email || len(w.email) > 254 {
		e["email"] = "Email tidak valid"
	}
	if len(e) > 0 {
		return nil, e
	}
	return &w, nil
}

// WidgetResult: hasil laporan widget (dipakai tes dan respons).
type WidgetResult struct {
	TicketNo string `json:"ticketNo"`
	// Matched: tiket tercatat atas nama akun portal (tanda tangan valid + email cocok).
	Matched bool `json:"-"`
}

// CreateFromWidget membuat tiket dari laporan widget lewat jalur yang sama dengan form portal:
// nomor per PT, SLA, notifikasi internal tiket baru, lampiran.
func (s PgStore) CreateFromWidget(ctx context.Context, k *widgetKeyInfo, w *widgetInput, files ...NewFile) (*WidgetResult, error) {
	prepared, err := prepareFiles(files, s.maxBytes())
	var fe FieldErrors
	if errors.As(err, &fe) {
		return nil, FieldErrors{"screenshot": fe["files"]}
	}
	if err != nil {
		return nil, err
	}
	for _, f := range prepared {
		if !strings.HasPrefix(f.mime, "image/") {
			return nil, FieldErrors{"screenshot": "Screenshot harus berupa gambar"}
		}
	}
	signed := validSignature(k.Secret, w.email, w.userHash)
	w.in.ClientProductID = k.ClientProductID
	res := &WidgetResult{}
	cleanup := func() {}
	err = pgx.BeginFunc(ctx, s.DB, func(tx pgx.Tx) error {
		var reporterID *string
		if signed {
			// Hanya Admin/Anggota aktif di PT pemilik kunci yang bisa melihat Produk Klien ini (Pemantau tidak bisa melapor).
			var id string
			err := tx.QueryRow(ctx, `
				SELECT id FROM users
				WHERE email = ($1::text)::citext AND user_type = 'client' AND organization_id = $2 AND status = 'active'
				  AND client_role IN ('admin', 'member') AND $3::uuid IN (SELECT visible_client_products(id))`,
				w.email, k.OrgID, k.ClientProductID).Scan(&id)
			switch {
			case err == nil:
				reporterID = &id
			case !errors.Is(err, pgx.ErrNoRows):
				return err
			}
		}
		info := w.info
		var label *string
		if reporterID == nil {
			l := w.email
			if w.name != "" {
				l = w.name + " (" + w.email + ")"
			}
			label = &l
			info["identity"] = map[string]any{"email": w.email, "name": w.name, "verified": signed}
		}
		clientInfo, _ := json.Marshal(info)

		id, no, err := insertTicket(ctx, tx, newTicket{OrgID: k.OrgID, In: w.in, ClientInfo: clientInfo, Source: "widget",
			ReporterID: reporterID, ReporterLabel: label})
		if err != nil {
			return err
		}
		res.TicketNo, res.Matched = no, reporterID != nil
		actor := deref(reporterID)
		if cleanup, err = s.saveFiles(ctx, tx, prepared, id, nil, actor, "public"); err != nil {
			return err
		}
		if err := addEvent(ctx, tx, id, actor, "created", nil, map[string]any{"status": "new", "source": "widget"}, true); err != nil {
			return err
		}
		outOfHours, err := sla.Start(ctx, tx, id, time.Now())
		if err != nil {
			return err
		}
		if outOfHours && reporterID != nil {
			if err := outOfHoursReply(ctx, tx, id, actor); err != nil {
				return err
			}
		}
		if _, err := tx.Exec(ctx, `UPDATE widget_keys SET last_used_at = now() WHERE id = $1`, k.ID); err != nil {
			return err
		}
		if err := notify.Emit(ctx, tx, notify.Event{Type: notify.TicketCreated, TicketID: id, ActorID: actor}); err != nil {
			return err
		}
		if reporterID != nil {
			return nil
		}
		// Laporan tanpa akun: Admin Klien PT yang menindaklanjuti (pelapor tidak dikirimi email).
		admins, err := notify.ClientAdmins(ctx, tx, id)
		if err != nil {
			return err
		}
		return notify.Direct(ctx, tx, notify.WidgetReport, id, admins, notify.Payload{ActorName: *label})
	})
	if err != nil {
		cleanup()
		return nil, err
	}
	return res, nil
}

// ---------- rate limit ----------

// Limiter: batas percobaan per kunci+IP di memori (satu instance API). Cukup sampai API dijalankan lebih dari satu.
type Limiter struct {
	Max    int
	Window time.Duration
	mu     sync.Mutex
	hits   map[string][]time.Time
	now    func() time.Time
}

func NewLimiter(max int, window time.Duration) *Limiter {
	return &Limiter{Max: max, Window: window, hits: map[string][]time.Time{}, now: time.Now}
}

// Allow mencatat satu percobaan dan mengembalikan false bila batas dalam jendela waktu sudah tercapai.
func (l *Limiter) Allow(key string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	cutoff := now.Add(-l.Window)
	list := l.hits[key]
	i := 0
	for i < len(list) && !list[i].After(cutoff) {
		i++
	}
	list = list[i:]
	if len(list) >= l.Max {
		l.hits[key] = list
		return false
	}
	l.hits[key] = append(list, now)
	if len(l.hits) > 10000 { // bersihkan kunci yang sudah lewat jendela
		for k, v := range l.hits {
			if len(v) == 0 || !v[len(v)-1].After(cutoff) {
				delete(l.hits, k)
			}
		}
	}
	return true
}

// ---------- rute publik ----------

func (h *Handler) mountWidget(app *fiber.App) {
	if h.WidgetLimit == nil {
		h.WidgetLimit = NewLimiter(10, 10*time.Minute)
	}
	g := app.Group("/widget/v1", h.widgetCORS)
	g.Get("/config", h.widgetConfig)
	g.Post("/reports", h.widgetReport)
	g.Options("/*", func(c *fiber.Ctx) error { return c.SendStatus(fiber.StatusNoContent) })
}

func widgetDenied() error {
	return fiber.NewError(fiber.StatusForbidden, "Widget tidak aktif untuk situs ini")
}

// widgetCORS memeriksa kunci + origin sebelum handler apa pun, lalu memasang header CORS untuk origin itu saja.
func (h *Handler) widgetCORS(c *fiber.Ctx) error {
	c.Vary(fiber.HeaderOrigin)
	c.Set(fiber.HeaderCacheControl, "no-store")
	if l := c.Query("lang"); l != "" {
		c.Locals(i18n.LocalsKey, i18n.Norm(l))
	}
	key := c.Query("key")
	if key == "" && c.Method() == fiber.MethodPost {
		key = c.FormValue("key")
	}
	origin := c.Get(fiber.HeaderOrigin)
	k, err := h.Ext.widgetKey(c.UserContext(), key, origin)
	if errors.Is(err, errWidgetDenied) {
		return widgetDenied()
	}
	if err != nil {
		return err
	}
	c.Set(fiber.HeaderAccessControlAllowOrigin, origin)
	if c.Method() == fiber.MethodOptions {
		c.Set(fiber.HeaderAccessControlAllowMethods, "GET, POST, OPTIONS")
		c.Set(fiber.HeaderAccessControlAllowHeaders, "Content-Type, Accept-Language")
		c.Set(fiber.HeaderAccessControlMaxAge, "600")
	}
	c.Locals("widgetKey", k)
	return c.Next()
}

func (h *Handler) widgetConfig(c *fiber.Ctx) error {
	k := c.Locals("widgetKey").(*widgetKeyInfo)
	return c.JSON(fiber.Map{
		"product":         k.ProductName,
		"types":           WidgetTypes,
		"defaultType":     WidgetTypes[0],
		"lang":            i18n.FromCtx(c),
		"maxScreenshotMB": h.Ext.maxBytes() >> 20,
	})
}

func (h *Handler) widgetReport(c *fiber.Ctx) error {
	k := c.Locals("widgetKey").(*widgetKeyInfo)
	if !h.WidgetLimit.Allow(k.ID + "|" + c.IP()) {
		return fiber.NewError(fiber.StatusTooManyRequests, "Terlalu banyak laporan dari perangkat ini. Coba lagi beberapa menit lagi.")
	}
	bad := fiber.NewError(fiber.StatusBadRequest, "Format data tidak dikenali")
	form, err := c.MultipartForm()
	if err != nil {
		return bad
	}
	var r WidgetReport
	v := form.Value["data"]
	if len(v) == 0 || json.Unmarshal([]byte(v[0]), &r) != nil {
		return bad
	}
	w, err := r.validate()
	if err != nil {
		return h.fail(c, err)
	}
	var files []NewFile
	if fhs := form.File["screenshot"]; len(fhs) > 0 {
		if len(fhs) > 1 {
			return h.fail(c, FieldErrors{"screenshot": "Hanya satu screenshot per laporan"})
		}
		f, err := fhs[0].Open()
		if err != nil {
			return bad
		}
		data, err := io.ReadAll(io.LimitReader(f, h.Ext.maxBytes()+1))
		f.Close()
		if err != nil {
			return bad
		}
		annotated := len(form.Value["annotated"]) > 0 && form.Value["annotated"][0] == "1"
		files = append(files, NewFile{Name: fhs[0].Filename, Data: data, Annotated: annotated})
	}
	res, err := h.Ext.CreateFromWidget(c.UserContext(), k, w, files...)
	if err != nil {
		return h.fail(c, err)
	}
	return c.Status(fiber.StatusCreated).JSON(res)
}
