package ticket

// Kelola kunci widget lapor masalah (Fase 4 Tahap 1), khusus Super Admin.
//
// Satu Produk Klien boleh punya beberapa kunci (mis. web dan aplikasi admin). Kunci publik (wk_...) ditaruh
// di HTML produk klien, jadi bukan rahasia; tetap disimpan sebagai hash SHA-256 dan hanya tampil sekali.
// Rahasia tanda tangan (whs_...) dipakai backend produk klien untuk menghitung userHash, disimpan terenkripsi
// (secretbox, AAD = id kunci) karena server perlu membacanya kembali. Juga hanya tampil sekali.

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/url"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/gofiber/fiber/v2"
	"github.com/jackc/pgx/v5"
)

var errWidgetKeyNotFound = errors.New("kunci widget tidak ditemukan")

// MaxWidgetOrigins: batas jumlah domain per kunci.
const MaxWidgetOrigins = 20

type WidgetKey struct {
	ID             string     `json:"id"`
	Prefix         string     `json:"prefix"`
	Label          string     `json:"label"`
	AllowedOrigins []string   `json:"allowedOrigins"`
	Signed         bool       `json:"signed"` // punya rahasia tanda tangan
	CreatedAt      time.Time  `json:"createdAt"`
	CreatedBy      string     `json:"createdBy"`
	RevokedAt      *time.Time `json:"revokedAt"`
	LastUsedAt     *time.Time `json:"lastUsedAt"`
}

// WidgetProductKeys: kunci satu Produk Klien (tab Kunci widget di detail PT).
type WidgetProductKeys struct {
	ClientProductID string      `json:"clientProductId"`
	ProductName     string      `json:"productName"`
	Status          string      `json:"status"`
	Keys            []WidgetKey `json:"keys"`
}

// NewWidgetKey: hasil buat/buat ulang. Key dan Secret hanya dikirim sekali ini.
type NewWidgetKey struct {
	WidgetKey
	Key    string `json:"key"`
	Secret string `json:"secret"`
}

type WidgetKeyInput struct {
	Label          string   `json:"label"`
	AllowedOrigins []string `json:"allowedOrigins"`
}

// normalizeOrigin: "https://App.Contoh.co.id/" → "https://app.contoh.co.id". Hanya skema + host (+ port).
func normalizeOrigin(s string) (string, bool) {
	s = strings.TrimRight(strings.TrimSpace(s), "/")
	u, err := url.Parse(s)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil ||
		u.Path != "" || u.RawQuery != "" || u.Fragment != "" || strings.Contains(u.Host, "*") || u.Hostname() == "" {
		return "", false
	}
	return strings.ToLower(u.Scheme + "://" + u.Host), true
}

func (in *WidgetKeyInput) normalize() error {
	e := FieldErrors{}
	in.Label = strings.TrimSpace(in.Label)
	if utf8.RuneCountInString(in.Label) > 80 {
		e["label"] = "Label maksimal 80 karakter"
	}
	var out []string
	for _, raw := range in.AllowedOrigins {
		if strings.TrimSpace(raw) == "" {
			continue
		}
		o, ok := normalizeOrigin(raw)
		if !ok {
			e["allowedOrigins"] = "Domain tidak valid: " + strings.TrimSpace(raw)
			break
		}
		if !slices.Contains(out, o) {
			out = append(out, o)
		}
	}
	switch {
	case e["allowedOrigins"] != "":
	case len(out) == 0:
		e["allowedOrigins"] = "Isi minimal satu domain, mis. https://app.contoh.co.id"
	case len(out) > MaxWidgetOrigins:
		e["allowedOrigins"] = "Terlalu banyak domain untuk satu kunci"
	}
	in.AllowedOrigins = out
	if len(e) > 0 {
		return e
	}
	return nil
}

func randomToken(prefix string, n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return prefix + hex.EncodeToString(b)
}

func hashWidgetKey(key string) []byte {
	h := sha256.Sum256([]byte(key))
	return h[:]
}

func (s PgStore) requireSuperAdmin(a Actor) error {
	if !a.Internal || a.InternalRole != "super_admin" {
		return ErrForbidden
	}
	return nil
}

// WidgetKeys: semua Produk Klien PT beserta kuncinya (yang dicabut ikut tampil sebagai riwayat).
func (s PgStore) WidgetKeys(ctx context.Context, a Actor, orgID string) ([]WidgetProductKeys, error) {
	if err := s.requireSuperAdmin(a); err != nil {
		return nil, err
	}
	if !isUUID(orgID) {
		return nil, errWidgetKeyNotFound
	}
	rows, err := s.DB.Query(ctx, `
		SELECT cp.id, p.name, cp.status FROM client_products cp JOIN products p ON p.id = cp.product_id
		WHERE cp.organization_id = $1 ORDER BY cp.status, p.name`, orgID)
	if err != nil {
		return nil, err
	}
	out, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (WidgetProductKeys, error) {
		var p WidgetProductKeys
		err := r.Scan(&p.ClientProductID, &p.ProductName, &p.Status)
		p.Keys = []WidgetKey{}
		return p, err
	})
	if err != nil {
		return nil, err
	}
	rows, err = s.DB.Query(ctx, `
		SELECT k.client_product_id, `+widgetKeyCols+`
		FROM widget_keys k JOIN client_products cp ON cp.id = k.client_product_id LEFT JOIN users u ON u.id = k.created_by
		WHERE cp.organization_id = $1
		ORDER BY k.revoked_at IS NOT NULL, k.created_at DESC`, orgID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var cpID string
		k, err := scanWidgetKey(rows, &cpID)
		if err != nil {
			return nil, err
		}
		for i := range out {
			if out[i].ClientProductID == cpID {
				out[i].Keys = append(out[i].Keys, k)
			}
		}
	}
	return out, rows.Err()
}

const widgetKeyCols = `k.id, k.key_prefix, COALESCE(k.label, ''), k.allowed_origins, k.secret_cipher IS NOT NULL,
	k.created_at, COALESCE(u.name, ''), k.revoked_at, k.last_used_at`

func scanWidgetKey(r pgx.Row, extra ...any) (WidgetKey, error) {
	var k WidgetKey
	err := r.Scan(append(extra, &k.ID, &k.Prefix, &k.Label, &k.AllowedOrigins, &k.Signed, &k.CreatedAt, &k.CreatedBy, &k.RevokedAt, &k.LastUsedAt)...)
	if k.AllowedOrigins == nil {
		k.AllowedOrigins = []string{}
	}
	return k, err
}

// CreateWidgetKey membuat kunci + rahasia baru untuk Produk Klien yang aktif.
func (s PgStore) CreateWidgetKey(ctx context.Context, a Actor, clientProductID string, in WidgetKeyInput) (*NewWidgetKey, error) {
	if err := s.requireSuperAdmin(a); err != nil {
		return nil, err
	}
	if err := in.normalize(); err != nil {
		return nil, err
	}
	if s.Secrets == nil {
		return nil, ErrSecretsDisabled
	}
	if !isUUID(clientProductID) {
		return nil, errWidgetKeyNotFound
	}
	var out *NewWidgetKey
	err := pgx.BeginFunc(ctx, s.DB, func(tx pgx.Tx) error {
		var orgID string
		err := tx.QueryRow(ctx, `SELECT organization_id FROM client_products WHERE id = $1 AND status = 'active'`, clientProductID).Scan(&orgID)
		if errors.Is(err, pgx.ErrNoRows) {
			return errWidgetKeyNotFound
		}
		if err != nil {
			return err
		}
		out, err = s.insertWidgetKey(ctx, tx, a, clientProductID, in)
		if err != nil {
			return err
		}
		return widgetAudit(ctx, tx, a.UserID, orgID, "widget_key.create", out.ID, map[string]any{
			"clientProductId": clientProductID, "prefix": out.Prefix, "allowedOrigins": out.AllowedOrigins})
	})
	return out, err
}

func (s PgStore) insertWidgetKey(ctx context.Context, tx pgx.Tx, a Actor, clientProductID string, in WidgetKeyInput) (*NewWidgetKey, error) {
	key := randomToken("wk_", 16)
	secret := randomToken("whs_", 32)
	k := NewWidgetKey{Key: key, Secret: secret}
	k.Prefix = key[:11]
	var label *string
	if in.Label != "" {
		label = &in.Label
	}
	err := tx.QueryRow(ctx, `
		INSERT INTO widget_keys (client_product_id, key_prefix, key_hash, allowed_origins, label, created_by)
		VALUES ($1, $2, $3, $4, $5, $6) RETURNING id, created_at`,
		clientProductID, k.Prefix, hashWidgetKey(key), in.AllowedOrigins, label, a.UserID).Scan(&k.ID, &k.CreatedAt)
	if err != nil {
		return nil, err
	}
	cipher, nonce, version, err := s.Secrets.Seal([]byte(secret), []byte(k.ID))
	if err != nil {
		return nil, err
	}
	if _, err := tx.Exec(ctx, `UPDATE widget_keys SET secret_cipher = $2, secret_nonce = $3, secret_key_version = $4 WHERE id = $1`,
		k.ID, cipher, nonce, version); err != nil {
		return nil, err
	}
	k.Label, k.AllowedOrigins, k.Signed = in.Label, in.AllowedOrigins, true
	return &k, nil
}

// lockWidgetKey mengunci kunci yang masih aktif; mengembalikan PT dan Produk Kliennya.
func lockWidgetKey(ctx context.Context, tx pgx.Tx, id string) (orgID, clientProductID string, err error) {
	if !isUUID(id) {
		return "", "", errWidgetKeyNotFound
	}
	err = tx.QueryRow(ctx, `
		SELECT cp.organization_id, k.client_product_id FROM widget_keys k JOIN client_products cp ON cp.id = k.client_product_id
		WHERE k.id = $1 AND k.revoked_at IS NULL FOR UPDATE OF k`, id).Scan(&orgID, &clientProductID)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", "", errWidgetKeyNotFound
	}
	return orgID, clientProductID, err
}

// UpdateWidgetKey mengubah label dan domain yang diizinkan (kunci aktif saja).
func (s PgStore) UpdateWidgetKey(ctx context.Context, a Actor, id string, in WidgetKeyInput) error {
	if err := s.requireSuperAdmin(a); err != nil {
		return err
	}
	if err := in.normalize(); err != nil {
		return err
	}
	return pgx.BeginFunc(ctx, s.DB, func(tx pgx.Tx) error {
		orgID, _, err := lockWidgetKey(ctx, tx, id)
		if err != nil {
			return err
		}
		var label *string
		if in.Label != "" {
			label = &in.Label
		}
		if _, err := tx.Exec(ctx, `UPDATE widget_keys SET label = $2, allowed_origins = $3 WHERE id = $1`, id, label, in.AllowedOrigins); err != nil {
			return err
		}
		return widgetAudit(ctx, tx, a.UserID, orgID, "widget_key.update", id, map[string]any{"allowedOrigins": in.AllowedOrigins})
	})
}

// RevokeWidgetKey mencabut kunci. Laporan berikutnya lewat kunci ini ditolak.
func (s PgStore) RevokeWidgetKey(ctx context.Context, a Actor, id string) error {
	if err := s.requireSuperAdmin(a); err != nil {
		return err
	}
	return pgx.BeginFunc(ctx, s.DB, func(tx pgx.Tx) error {
		orgID, _, err := lockWidgetKey(ctx, tx, id)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE widget_keys SET revoked_at = now() WHERE id = $1`, id); err != nil {
			return err
		}
		return widgetAudit(ctx, tx, a.UserID, orgID, "widget_key.revoke", id, nil)
	})
}

// RotateWidgetKey = cabut kunci lama + buat kunci baru dengan label dan domain yang sama.
func (s PgStore) RotateWidgetKey(ctx context.Context, a Actor, id string) (*NewWidgetKey, error) {
	if err := s.requireSuperAdmin(a); err != nil {
		return nil, err
	}
	if s.Secrets == nil {
		return nil, ErrSecretsDisabled
	}
	var out *NewWidgetKey
	err := pgx.BeginFunc(ctx, s.DB, func(tx pgx.Tx) error {
		orgID, cpID, err := lockWidgetKey(ctx, tx, id)
		if err != nil {
			return err
		}
		var in WidgetKeyInput
		if err := tx.QueryRow(ctx, `SELECT COALESCE(label, ''), allowed_origins FROM widget_keys WHERE id = $1`, id).
			Scan(&in.Label, &in.AllowedOrigins); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE widget_keys SET revoked_at = now() WHERE id = $1`, id); err != nil {
			return err
		}
		if out, err = s.insertWidgetKey(ctx, tx, a, cpID, in); err != nil {
			return err
		}
		return widgetAudit(ctx, tx, a.UserID, orgID, "widget_key.rotate", out.ID, map[string]any{"replaces": id, "prefix": out.Prefix})
	})
	return out, err
}

func widgetAudit(ctx context.Context, tx pgx.Tx, actorID, orgID, action, keyID string, details map[string]any) error {
	if details == nil {
		details = map[string]any{}
	}
	b, _ := json.Marshal(details)
	_, err := tx.Exec(ctx, `
		INSERT INTO audit_logs (actor_id, organization_id, action, target_type, target_id, details)
		VALUES ($1, $2, $3, 'widget_key', $4, $5)`, actorID, orgID, action, keyID, b)
	return err
}

// ---------- rute (Super Admin) ----------

func (h *Handler) mountWidgetKeys(app *fiber.App) {
	app.Get("/admin/organizations/:id/widget-keys", h.RequireSession, h.listWidgetKeys)
	app.Post("/admin/client-products/:id/widget-keys", h.RequireSession, h.createWidgetKey)
	app.Put("/admin/widget-keys/:id", h.RequireSession, h.updateWidgetKey)
	app.Post("/admin/widget-keys/:id/revoke", h.RequireSession, h.revokeWidgetKey)
	app.Post("/admin/widget-keys/:id/rotate", h.RequireSession, h.rotateWidgetKey)
}

func (h *Handler) widgetKeyFail(c *fiber.Ctx, err error) error {
	switch {
	case errors.Is(err, errWidgetKeyNotFound):
		return fiber.NewError(fiber.StatusNotFound, "Kunci widget tidak ditemukan atau sudah dicabut")
	case errors.Is(err, ErrForbidden):
		return fiber.NewError(fiber.StatusForbidden, "Halaman ini khusus Super Admin")
	case errors.Is(err, ErrSecretsDisabled):
		return fiber.NewError(fiber.StatusServiceUnavailable, "Kunci widget belum bisa dibuat karena ENCRYPTION_KEY belum diisi")
	}
	return h.fail(c, err)
}

func (h *Handler) listWidgetKeys(c *fiber.Ctx) error {
	res, err := h.Ext.WidgetKeys(c.UserContext(), h.actor(c), c.Params("id"))
	if err != nil {
		return h.widgetKeyFail(c, err)
	}
	return noStore(c).JSON(fiber.Map{"items": res})
}

func (h *Handler) createWidgetKey(c *fiber.Ctx) error {
	var in WidgetKeyInput
	if err := c.BodyParser(&in); err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "Format data tidak dikenali")
	}
	res, err := h.Ext.CreateWidgetKey(c.UserContext(), h.actor(c), c.Params("id"), in)
	if err != nil {
		return h.widgetKeyFail(c, err)
	}
	return noStore(c).Status(fiber.StatusCreated).JSON(res)
}

func (h *Handler) updateWidgetKey(c *fiber.Ctx) error {
	var in WidgetKeyInput
	if err := c.BodyParser(&in); err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "Format data tidak dikenali")
	}
	if err := h.Ext.UpdateWidgetKey(c.UserContext(), h.actor(c), c.Params("id"), in); err != nil {
		return h.widgetKeyFail(c, err)
	}
	return c.SendStatus(fiber.StatusNoContent)
}

func (h *Handler) revokeWidgetKey(c *fiber.Ctx) error {
	if err := h.Ext.RevokeWidgetKey(c.UserContext(), h.actor(c), c.Params("id")); err != nil {
		return h.widgetKeyFail(c, err)
	}
	return c.SendStatus(fiber.StatusNoContent)
}

func (h *Handler) rotateWidgetKey(c *fiber.Ctx) error {
	res, err := h.Ext.RotateWidgetKey(c.UserContext(), h.actor(c), c.Params("id"))
	if err != nil {
		return h.widgetKeyFail(c, err)
	}
	return noStore(c).Status(fiber.StatusCreated).JSON(res)
}
