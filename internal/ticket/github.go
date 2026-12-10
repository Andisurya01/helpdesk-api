package ticket

// Integrasi GitHub (Fase 4 Tahap 3): commit/PR yang menyebut nomor tiket (mis. "fix PTA-0012") tercatat di tiket
// sebagai catatan internal (ticket_messages kind 'git') + rujukan di git_references.
//
// Rahasia webhook dibuat di Pengaturan → Integrasi (Super Admin), disimpan terenkripsi (secretbox) di app_settings,
// dan hanya tampil sekali. POST /webhooks/github tidak memakai sesi: izinnya = tanda tangan X-Hub-Signature-256.
// Klien tidak pernah melihat pesan maupun rujukan git (visibility 'internal' + disaring lagi di Get).

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/gofiber/fiber/v2"
	"github.com/jackc/pgx/v5"
)

const (
	githubSecretKey   = "integration.github.secret"
	githubDeliveryKey = "integration.github.last_delivery"
	// MaxWebhookBytes: batas isi satu kiriman webhook. Lebih dari ini ditolak 413.
	MaxWebhookBytes = 5 << 20
	// maxGitCommits: commit yang diperiksa per push (GitHub mengirim maksimal 2048).
	maxGitCommits = 500
	// maxTicketRefs: nomor tiket yang diperiksa per teks.
	maxTicketRefs = 50
)

var (
	errGitHubNotConfigured = errors.New("integrasi github belum diatur")
	errGitHubBadPayload    = errors.New("isi webhook tidak dikenali")
	// KODE-NNNN: kode PT 2–6 huruf/angka (lihat organizations.code) + nomor urut minimal 4 digit.
	ticketRefRe = regexp.MustCompile(`(?i)\b([A-Z0-9]{2,6}-\d{4,7})\b`)
	shaRe       = regexp.MustCompile(`^[0-9a-f]{7,64}$`)
)

// GitInfo disimpan sebagai JSON di ticket_messages.body untuk pesan kind 'git'; web menampilkannya dari Message.Git.
type GitInfo struct {
	Provider string `json:"provider"` // github
	Repo     string `json:"repo"`     // owner/nama
	RepoURL  string `json:"repoUrl,omitempty"`
	Type     string `json:"type"` // commit | pull_request
	Ref      string `json:"ref"`  // sha lengkap | nomor PR
	URL      string `json:"url,omitempty"`
	Title    string `json:"title"`             // baris pertama pesan commit / judul PR
	Message  string `json:"message,omitempty"` // pesan commit lengkap (dipotong)
	Author   string `json:"author,omitempty"`
	Branch   string `json:"branch,omitempty"`
	Action   string `json:"action,omitempty"` // PR: opened | reopened | merged
}

// GitRef: satu baris panel "Git" di detail tiket internal.
type GitRef struct {
	Provider   string    `json:"provider"`
	Repository string    `json:"repository"`
	Type       string    `json:"type"` // commit | pull_request
	Ref        string    `json:"ref"`
	URL        string    `json:"url"`
	Title      string    `json:"title"`
	State      string    `json:"state,omitempty"` // PR: aksi terakhir yang tercatat
	CreatedAt  time.Time `json:"createdAt"`
}

// GitHubDelivery: info pengiriman terakhir yang tampil di Pengaturan → Integrasi.
type GitHubDelivery struct {
	At         time.Time `json:"at"`
	Event      string    `json:"event"`
	DeliveryID string    `json:"deliveryId,omitempty"`
	// Result: ok | ignored | invalid_signature | too_large | bad_payload | error
	Result   string   `json:"result"`
	Repo     string   `json:"repo,omitempty"`
	Recorded int      `json:"recorded"`
	Tickets  []string `json:"tickets,omitempty"`
}

type GitHubIntegration struct {
	WebhookURL      string          `json:"webhookUrl"`
	Configured      bool            `json:"configured"`
	EncryptionReady bool            `json:"encryptionReady"`
	SecretCreatedAt *time.Time      `json:"secretCreatedAt"`
	SecretCreatedBy string          `json:"secretCreatedBy"`
	LastDelivery    *GitHubDelivery `json:"lastDelivery"`
}

// GitHubResult: jawaban webhook push/pull_request.
type GitHubResult struct {
	Result   string   `json:"result"` // ok | ignored
	Repo     string   `json:"-"`
	Recorded int      `json:"recorded"`
	Tickets  []string `json:"tickets"`
}

type storedGitHubSecret struct {
	Cipher    []byte    `json:"cipher"`
	Nonce     []byte    `json:"nonce"`
	Version   int       `json:"version"`
	CreatedAt time.Time `json:"createdAt"`
	CreatedBy string    `json:"createdBy"`
}

// ticketRefs: nomor tiket (huruf besar, unik, urut kemunculan) yang disebut di teks-teks ini.
func ticketRefs(texts ...string) []string {
	var out []string
	seen := map[string]bool{}
	for _, t := range texts {
		for _, m := range ticketRefRe.FindAllStringSubmatch(t, maxTicketRefs) {
			no := strings.ToUpper(m[1])
			if !seen[no] {
				seen[no] = true
				out = append(out, no)
			}
		}
	}
	return out
}

func validGitHubSignature(secret, body []byte, header string) bool {
	sig, ok := strings.CutPrefix(strings.TrimSpace(header), "sha256=")
	if !ok || len(secret) == 0 {
		return false
	}
	got, err := hex.DecodeString(sig)
	if err != nil || len(got) != sha256.Size {
		return false
	}
	m := hmac.New(sha256.New, secret)
	m.Write(body)
	return hmac.Equal(m.Sum(nil), got)
}

func clip(s string, n int) string {
	s = strings.TrimSpace(strings.ToValidUTF8(s, ""))
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	return strings.TrimSpace(string([]rune(s)[:n])) + "…"
}

// httpsURL: tautan dari payload hanya dipakai bila https (tidak ada javascript: dsb. di halaman tiket).
func httpsURL(s string) string {
	s = strings.TrimSpace(s)
	if !strings.HasPrefix(s, "https://") || len(s) > 2000 {
		return ""
	}
	return s
}

func firstLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexAny(s, "\r\n"); i >= 0 {
		return s[:i]
	}
	return s
}

// ---------- pengaturan (Super Admin) ----------

func (s PgStore) loadGitHubSecret(ctx context.Context) (*storedGitHubSecret, error) {
	var raw []byte
	err := s.DB.QueryRow(ctx, `SELECT value FROM app_settings WHERE key = $1`, githubSecretKey).Scan(&raw)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var st storedGitHubSecret
	if err := json.Unmarshal(raw, &st); err != nil || len(st.Cipher) == 0 {
		return nil, nil
	}
	return &st, nil
}

// githubSecret: rahasia webhook yang sudah dibuka. errGitHubNotConfigured bila belum dibuat atau ENCRYPTION_KEY kosong.
func (s PgStore) githubSecret(ctx context.Context) ([]byte, error) {
	st, err := s.loadGitHubSecret(ctx)
	if err != nil {
		return nil, err
	}
	if st == nil || s.Secrets == nil {
		return nil, errGitHubNotConfigured
	}
	b, err := s.Secrets.Open(st.Cipher, st.Nonce, []byte(githubSecretKey), st.Version)
	if err != nil {
		// Mis. ENCRYPTION_KEY diganti: rahasia lama tidak bisa dibuka, perlu dibuat ulang.
		return nil, errGitHubNotConfigured
	}
	return b, nil
}

// GitHubStatus: isi halaman Pengaturan → Integrasi. webhookURL diisi pemanggil (alamat publik API).
func (s PgStore) GitHubStatus(ctx context.Context, a Actor, webhookURL string) (*GitHubIntegration, error) {
	if err := s.requireSuperAdmin(a); err != nil {
		return nil, err
	}
	out := &GitHubIntegration{WebhookURL: webhookURL, EncryptionReady: s.Secrets != nil}
	st, err := s.loadGitHubSecret(ctx)
	if err != nil {
		return nil, err
	}
	if st != nil {
		out.Configured = true
		out.SecretCreatedAt = &st.CreatedAt
		if isUUID(st.CreatedBy) {
			_ = s.DB.QueryRow(ctx, `SELECT name FROM users WHERE id = $1`, st.CreatedBy).Scan(&out.SecretCreatedBy)
		}
	}
	var raw []byte
	err = s.DB.QueryRow(ctx, `SELECT value FROM app_settings WHERE key = $1`, githubDeliveryKey).Scan(&raw)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return nil, err
	}
	if len(raw) > 0 {
		var d GitHubDelivery
		if json.Unmarshal(raw, &d) == nil {
			out.LastDelivery = &d
		}
	}
	return out, nil
}

// CreateGitHubSecret membuat (atau membuat ulang) rahasia webhook. Rahasia dikembalikan sekali ini saja.
func (s PgStore) CreateGitHubSecret(ctx context.Context, a Actor) (string, error) {
	if err := s.requireSuperAdmin(a); err != nil {
		return "", err
	}
	if s.Secrets == nil {
		return "", ErrSecretsDisabled
	}
	secret := randomToken("hdgh_", 32)
	cipher, nonce, version, err := s.Secrets.Seal([]byte(secret), []byte(githubSecretKey))
	if err != nil {
		return "", err
	}
	val, _ := json.Marshal(storedGitHubSecret{Cipher: cipher, Nonce: nonce, Version: version, CreatedAt: time.Now().UTC(), CreatedBy: a.UserID})
	err = pgx.BeginFunc(ctx, s.DB, func(tx pgx.Tx) error {
		var replaced bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM app_settings WHERE key = $1)`, githubSecretKey).Scan(&replaced); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO app_settings (key, value, updated_at) VALUES ($1, $2, now())
			ON CONFLICT (key) DO UPDATE SET value = EXCLUDED.value, updated_at = now()`, githubSecretKey, val); err != nil {
			return err
		}
		return integrationAudit(ctx, tx, a.UserID, "integration.github_secret.create", map[string]any{"replaced": replaced})
	})
	if err != nil {
		return "", err
	}
	return secret, nil
}

// DeleteGitHubSecret menghapus rahasia: webhook berikutnya ditolak sampai rahasia baru dibuat.
func (s PgStore) DeleteGitHubSecret(ctx context.Context, a Actor) error {
	if err := s.requireSuperAdmin(a); err != nil {
		return err
	}
	return pgx.BeginFunc(ctx, s.DB, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `DELETE FROM app_settings WHERE key = $1`, githubSecretKey)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return errGitHubNotConfigured
		}
		return integrationAudit(ctx, tx, a.UserID, "integration.github_secret.delete", nil)
	})
}

func integrationAudit(ctx context.Context, tx pgx.Tx, actorID, action string, details map[string]any) error {
	if details == nil {
		details = map[string]any{}
	}
	details["provider"] = "github"
	b, _ := json.Marshal(details)
	// target_id bertipe uuid; pengaturan global tidak punya id, jadi dipakai uuid nol (sama dengan settings.update).
	_, err := tx.Exec(ctx, `
		INSERT INTO audit_logs (actor_id, action, target_type, target_id, details)
		VALUES ($1, $2, 'app_settings', '00000000-0000-0000-0000-000000000000', $3)`, actorID, action, b)
	return err
}

func (s PgStore) recordGitHubDelivery(ctx context.Context, d GitHubDelivery) error {
	val, _ := json.Marshal(d)
	_, err := s.DB.Exec(ctx, `
		INSERT INTO app_settings (key, value, updated_at) VALUES ($1, $2, now())
		ON CONFLICT (key) DO UPDATE SET value = EXCLUDED.value, updated_at = now()`, githubDeliveryKey, val)
	return err
}

// ---------- isi webhook ----------

type ghRepo struct {
	FullName string `json:"full_name"`
	HTMLURL  string `json:"html_url"`
}

type ghPush struct {
	Ref        string `json:"ref"`
	Repository ghRepo `json:"repository"`
	Commits    []struct {
		ID      string `json:"id"`
		Message string `json:"message"`
		URL     string `json:"url"`
		Author  struct {
			Name     string `json:"name"`
			Username string `json:"username"`
		} `json:"author"`
	} `json:"commits"`
}

type ghPullRequest struct {
	Action      string `json:"action"`
	Repository  ghRepo `json:"repository"`
	PullRequest struct {
		Number  int    `json:"number"`
		Title   string `json:"title"`
		Body    string `json:"body"`
		HTMLURL string `json:"html_url"`
		Merged  bool   `json:"merged"`
		Head    struct {
			Ref string `json:"ref"`
		} `json:"head"`
		User struct {
			Login string `json:"login"`
		} `json:"user"`
		MergedBy *struct {
			Login string `json:"login"`
		} `json:"merged_by"`
	} `json:"pull_request"`
}

type gitItem struct {
	info GitInfo
	text []string // teks tempat nomor tiket dicari
}

// ApplyGitHubEvent mencatat push/pull_request ke tiket yang disebut. Event lain tidak dipanggil ke sini.
func (s PgStore) ApplyGitHubEvent(ctx context.Context, event string, payload []byte) (*GitHubResult, error) {
	var items []gitItem
	var repo string
	switch event {
	case "push":
		var p ghPush
		if err := json.Unmarshal(payload, &p); err != nil || p.Repository.FullName == "" {
			return nil, errGitHubBadPayload
		}
		repo = clip(p.Repository.FullName, 200)
		branch := clip(strings.TrimPrefix(strings.TrimPrefix(p.Ref, "refs/heads/"), "refs/tags/"), 255)
		for i, c := range p.Commits {
			if i >= maxGitCommits {
				break
			}
			sha := strings.ToLower(strings.TrimSpace(c.ID))
			if !shaRe.MatchString(sha) {
				continue
			}
			author := c.Author.Name
			if author == "" {
				author = c.Author.Username
			}
			items = append(items, gitItem{text: []string{c.Message}, info: GitInfo{
				Provider: "github", Repo: repo, RepoURL: httpsURL(p.Repository.HTMLURL), Type: "commit", Ref: sha,
				URL: httpsURL(c.URL), Title: clip(firstLine(c.Message), 300), Message: clip(c.Message, 4000),
				Author: clip(author, 100), Branch: branch,
			}})
		}
	case "pull_request":
		var p ghPullRequest
		if err := json.Unmarshal(payload, &p); err != nil || p.Repository.FullName == "" || p.PullRequest.Number <= 0 {
			return nil, errGitHubBadPayload
		}
		repo = clip(p.Repository.FullName, 200)
		action := ""
		author := p.PullRequest.User.Login
		switch {
		case p.Action == "opened" || p.Action == "reopened":
			action = p.Action
		case p.Action == "closed" && p.PullRequest.Merged:
			action = "merged"
			if p.PullRequest.MergedBy != nil && p.PullRequest.MergedBy.Login != "" {
				author = p.PullRequest.MergedBy.Login
			}
		}
		if action == "" {
			return &GitHubResult{Result: "ignored", Repo: repo, Tickets: []string{}}, nil
		}
		pr := p.PullRequest
		items = append(items, gitItem{text: []string{pr.Title, pr.Body, pr.Head.Ref}, info: GitInfo{
			Provider: "github", Repo: repo, RepoURL: httpsURL(p.Repository.HTMLURL), Type: "pull_request",
			Ref: strconv.Itoa(pr.Number), URL: httpsURL(pr.HTMLURL), Title: clip(pr.Title, 300),
			Author: clip(author, 100), Branch: clip(pr.Head.Ref, 255), Action: action,
		}})
	default:
		return &GitHubResult{Result: "ignored", Tickets: []string{}}, nil
	}

	res := &GitHubResult{Result: "ok", Repo: repo, Tickets: []string{}}
	err := pgx.BeginFunc(ctx, s.DB, func(tx pgx.Tx) error {
		var nos []string
		for _, it := range items {
			nos = append(nos, ticketRefs(it.text...)...)
		}
		if len(nos) == 0 {
			return nil
		}
		rows, err := tx.Query(ctx, `SELECT ticket_no, id::text FROM tickets WHERE ticket_no = ANY($1)`, nos)
		if err != nil {
			return err
		}
		ids := map[string]string{}
		for rows.Next() {
			var no, id string
			if err := rows.Scan(&no, &id); err != nil {
				rows.Close()
				return err
			}
			ids[no] = id
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
		touched := map[string]bool{}
		var touchedIDs []string
		for _, it := range items {
			for _, no := range ticketRefs(it.text...) {
				id, ok := ids[no]
				if !ok {
					continue // nomor tidak ada (atau salah ketik): diabaikan
				}
				added, err := recordGitRef(ctx, tx, id, it.info)
				if err != nil {
					return err
				}
				if !added {
					continue
				}
				res.Recorded++
				if !touched[no] {
					touched[no] = true
					res.Tickets = append(res.Tickets, no)
					touchedIDs = append(touchedIDs, id)
				}
			}
		}
		if len(touchedIDs) == 0 {
			return nil
		}
		// Sinyal hub untuk tim internal yang bisa melihat tiketnya: halaman yang terbuka memuat ulang (tanpa polling,
		// tanpa baris notifikasi/email). Klien tidak diberi sinyal karena tidak ada yang berubah bagi mereka.
		_, err = tx.Exec(ctx, `
			SELECT pg_notify('notifications', x.id) FROM (
				SELECT DISTINCT u.id::text AS id FROM users u JOIN tickets t ON t.id = ANY($1::uuid[])
				WHERE u.user_type = 'internal' AND u.status = 'active'
				  AND t.client_product_id IN (SELECT visible_client_products(u.id))) x`, touchedIDs)
		return err
	})
	if err != nil {
		return nil, err
	}
	return res, nil
}

// gitBodyJSON: isi pesan git sebagai jsonb, hanya untuk baris kind 'git' (pesan lain bukan JSON).
const gitBodyJSON = `(CASE WHEN m.kind = 'git' THEN m.body::jsonb END)`

// recordGitRef menyimpan rujukan + pesan timeline. false bila sudah pernah tercatat (push ulang / kiriman ulang).
func recordGitRef(ctx context.Context, tx pgx.Tx, ticketID string, info GitInfo) (bool, error) {
	var url, title *string
	if info.URL != "" {
		url = &info.URL
	}
	if info.Title != "" {
		title = &info.Title
	}
	if info.Type == "commit" {
		tag, err := tx.Exec(ctx, `
			INSERT INTO git_references (ticket_id, provider, repository, ref_type, ref, url, title)
			VALUES ($1, $2, $3, 'commit', $4, $5, $6) ON CONFLICT DO NOTHING`,
			ticketID, info.Provider, info.Repo, info.Ref, url, title)
		if err != nil || tag.RowsAffected() == 0 {
			return false, err
		}
	} else {
		// PR: satu rujukan per nomor PR (judul/tautan diperbarui); pesan baru hanya bila aksinya berbeda dari
		// aksi terakhir yang tercatat (opened → merged tercatat dua kali, kiriman ulang "merged" tidak).
		if _, err := tx.Exec(ctx, `
			INSERT INTO git_references (ticket_id, provider, repository, ref_type, ref, url, title)
			VALUES ($1, $2, $3, 'pull_request', $4, $5, $6)
			ON CONFLICT (ticket_id, provider, repository, ref) DO UPDATE
			SET title = COALESCE(EXCLUDED.title, git_references.title), url = COALESCE(EXCLUDED.url, git_references.url)`,
			ticketID, info.Provider, info.Repo, info.Ref, url, title); err != nil {
			return false, err
		}
		var last string
		err := tx.QueryRow(ctx, `
			SELECT COALESCE(b->>'action', '') FROM (
				SELECT `+gitBodyJSON+` AS b, m.created_at, m.id FROM ticket_messages m
				WHERE m.ticket_id = $1 AND m.kind = 'git' AND m.deleted_at IS NULL) x
			WHERE b->>'type' = 'pull_request' AND b->>'provider' = $2 AND b->>'repo' = $3 AND b->>'ref' = $4
			ORDER BY created_at DESC, id DESC LIMIT 1`, ticketID, info.Provider, info.Repo, info.Ref).Scan(&last)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return false, err
		}
		if last == info.Action {
			return false, nil
		}
	}
	body, _ := json.Marshal(info)
	_, err := tx.Exec(ctx, `INSERT INTO ticket_messages (ticket_id, visibility, kind, body) VALUES ($1, 'internal', 'git', $2)`,
		ticketID, string(body))
	return err == nil, err
}

// loadGitRefs: panel Git di detail tiket (internal saja; pemanggil wajib memeriksa a.Internal).
func loadGitRefs(ctx context.Context, db DBTX, ticketID string) ([]GitRef, error) {
	rows, err := db.Query(ctx, `
		SELECT r.provider, r.repository, r.ref_type, r.ref, COALESCE(r.url, ''), COALESCE(r.title, ''),
		       COALESCE(CASE WHEN r.ref_type = 'pull_request' THEN (
		           SELECT b->>'action' FROM (
		               SELECT `+gitBodyJSON+` AS b, m.created_at, m.id FROM ticket_messages m
		               WHERE m.ticket_id = r.ticket_id AND m.kind = 'git' AND m.deleted_at IS NULL) x
		           WHERE b->>'type' = 'pull_request' AND b->>'provider' = r.provider AND b->>'repo' = r.repository AND b->>'ref' = r.ref
		           ORDER BY created_at DESC, id DESC LIMIT 1) END, ''),
		       r.created_at
		FROM git_references r WHERE r.ticket_id = $1
		ORDER BY r.created_at DESC, r.id DESC`, ticketID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (GitRef, error) {
		var g GitRef
		err := r.Scan(&g.Provider, &g.Repository, &g.Type, &g.Ref, &g.URL, &g.Title, &g.State, &g.CreatedAt)
		return g, err
	})
}

// parseGitMessage: isi Message.Git dari body JSON; Body diganti judulnya supaya tetap terbaca di mana pun.
func parseGitMessage(m *Message) {
	var g GitInfo
	if json.Unmarshal([]byte(m.Body), &g) != nil {
		return
	}
	m.Git = &g
	m.Body = g.Title
}

// ---------- rute ----------

func (h *Handler) mountGitHub(app *fiber.App) {
	app.Get("/admin/integrations/github", h.RequireSession, h.githubStatus)
	app.Post("/admin/integrations/github/secret", h.RequireSession, h.createGitHubSecret)
	app.Delete("/admin/integrations/github/secret", h.RequireSession, h.deleteGitHubSecret)
	h.mountGitHubWebhook(app)
}

// mountGitHubWebhook: tanpa sesi dan tanpa Origin guard (GitHub tidak mengirim cookie/Origin).
func (h *Handler) mountGitHubWebhook(app *fiber.App) {
	app.Post("/webhooks/github", h.githubWebhook)
}

func (h *Handler) githubFail(c *fiber.Ctx, err error) error {
	switch {
	case errors.Is(err, ErrForbidden):
		return fiber.NewError(fiber.StatusForbidden, "Halaman ini khusus Super Admin")
	case errors.Is(err, ErrSecretsDisabled):
		return fiber.NewError(fiber.StatusServiceUnavailable, "Rahasia webhook belum bisa dibuat karena ENCRYPTION_KEY belum diisi")
	case errors.Is(err, errGitHubNotConfigured):
		return fiber.NewError(fiber.StatusNotFound, "Rahasia webhook belum dibuat")
	}
	return h.fail(c, err)
}

func (h *Handler) githubWebhookURL() string {
	return strings.TrimRight(h.Signer.BaseURL, "/") + "/webhooks/github"
}

func (h *Handler) githubStatus(c *fiber.Ctx) error {
	res, err := h.Ext.GitHubStatus(c.UserContext(), h.actor(c), h.githubWebhookURL())
	if err != nil {
		return h.githubFail(c, err)
	}
	return noStore(c).JSON(res)
}

func (h *Handler) createGitHubSecret(c *fiber.Ctx) error {
	secret, err := h.Ext.CreateGitHubSecret(c.UserContext(), h.actor(c))
	if err != nil {
		return h.githubFail(c, err)
	}
	return noStore(c).Status(fiber.StatusCreated).JSON(fiber.Map{"secret": secret, "webhookUrl": h.githubWebhookURL()})
}

func (h *Handler) deleteGitHubSecret(c *fiber.Ctx) error {
	if err := h.Ext.DeleteGitHubSecret(c.UserContext(), h.actor(c)); err != nil {
		return h.githubFail(c, err)
	}
	return c.SendStatus(fiber.StatusNoContent)
}

func (h *Handler) githubWebhook(c *fiber.Ctx) error {
	ctx := c.UserContext()
	d := GitHubDelivery{At: time.Now().UTC(), Event: clip(c.Get("X-GitHub-Event"), 60), DeliveryID: clip(c.Get("X-GitHub-Delivery"), 100)}
	note := func(result string) {
		d.Result = result
		_ = h.Ext.recordGitHubDelivery(ctx, d) // info diagnosis saja; gagal menyimpan tidak menggagalkan webhook
	}
	secret, err := h.Ext.githubSecret(ctx)
	if errors.Is(err, errGitHubNotConfigured) {
		return fiber.NewError(fiber.StatusServiceUnavailable, "Integrasi GitHub belum diatur")
	}
	if err != nil {
		return err
	}
	body := c.BodyRaw() // tanda tangan dihitung atas byte asli
	if len(body) > MaxWebhookBytes {
		note("too_large")
		return fiber.NewError(fiber.StatusRequestEntityTooLarge, "Isi webhook terlalu besar")
	}
	if !validGitHubSignature(secret, body, c.Get("X-Hub-Signature-256")) {
		note("invalid_signature")
		return fiber.NewError(fiber.StatusUnauthorized, "Tanda tangan webhook tidak valid")
	}
	switch d.Event {
	case "ping":
		note("ok")
		return c.JSON(fiber.Map{"ok": true})
	case "push", "pull_request":
		res, err := h.Ext.ApplyGitHubEvent(ctx, d.Event, body)
		if errors.Is(err, errGitHubBadPayload) {
			note("bad_payload")
			return fiber.NewError(fiber.StatusBadRequest, "Isi webhook tidak dikenali")
		}
		if err != nil {
			note("error")
			return err
		}
		d.Repo, d.Recorded, d.Tickets = res.Repo, res.Recorded, res.Tickets
		note(res.Result)
		return c.JSON(res)
	}
	note("ignored")
	return c.SendStatus(fiber.StatusNoContent)
}
