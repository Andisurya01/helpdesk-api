package ticket

// Knowledge base (PRD: Knowledge base). Artikel panduan/FAQ per produk (atau umum bila product_id NULL),
// publik untuk klien produk itu atau internal saja, dalam dua bahasa (pasangan terjemahan lewat translation_of_id).
//
// Izin kelola: Super Admin semua artikel; developer hanya artikel produk yang ia punya aksesnya (lewat
// visible_client_products); artikel umum hanya Super Admin. Klien hanya membaca artikel terbit + publik, umum
// atau dari produk yang ada di visible_client_products-nya. Pembaca mendapat versi bahasa sesuai profil, dengan
// fallback ke pasangan bahasa lain.

import (
	"context"
	"errors"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/gofiber/fiber/v2"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"helpdesk-api/internal/i18n"
)

var ErrKBNotFound = errors.New("artikel tidak ditemukan")

// kbAccess: produk yang bisa diakses pengguna (lewat Produk Klien yang terlihat).
const kbAccess = `k.product_id IN (
	SELECT cp.product_id FROM client_products cp WHERE cp.id IN (SELECT visible_client_products(@actor)))`

// kbManage: artikel yang boleh diubah pengguna internal.
const kbManage = `(@sa OR (k.product_id IS NOT NULL AND ` + kbAccess + `))`

// kbInternalRead: artikel yang terlihat di panel internal (semua status), termasuk artikel umum.
const kbInternalRead = `(@sa OR k.product_id IS NULL OR ` + kbAccess + `)`

// kbClientRead: klien hanya membaca artikel terbit + publik, umum atau dari produk yang Produk Kliennya aktif dan terlihat.
const kbClientRead = `(k.status = 'published' AND k.visibility = 'public' AND (k.product_id IS NULL OR k.product_id IN (
	SELECT cp.product_id FROM client_products cp WHERE cp.id IN (SELECT visible_client_products(@actor)) AND cp.status = 'active')))`

// kbReadable: penyaring untuk pembaca (portal /bantuan, saran di form tiket, Ctrl+K klien). Internal membaca
// artikel terbit, termasuk yang internal.
func kbReadable(a Actor) string {
	if a.Internal {
		return `(k.status = 'published' AND ` + kbInternalRead + `)`
	}
	return kbClientRead
}

// kbPair: kunci pasangan terjemahan (artikel sumber).
const kbPair = `COALESCE(k.translation_of_id, k.id)`

type KBInput struct {
	ProductID       string `json:"productId"`
	Visibility      string `json:"visibility"`
	Locale          string `json:"locale"`
	TranslationOfID string `json:"translationOfId"`
	Title           string `json:"title"`
	Slug            string `json:"slug"`
	Body            string `json:"body"`
}

type KBFilter struct {
	Q          string
	ProductID  string // "general" = artikel umum
	Status     string
	Locale     string
	Visibility string
}

// KBItem: baris daftar artikel di panel internal.
type KBItem struct {
	ID                string     `json:"id"`
	ProductID         *string    `json:"productId"`
	ProductName       *string    `json:"productName"`
	Visibility        string     `json:"visibility"`
	Locale            string     `json:"locale"`
	Title             string     `json:"title"`
	Slug              string     `json:"slug"`
	Status            string     `json:"status"`
	UpdatedAt         time.Time  `json:"updatedAt"`
	UpdatedBy         string     `json:"updatedBy"`
	PublishedAt       *time.Time `json:"publishedAt"`
	TranslationLocale *string    `json:"translationLocale"`
	CanEdit           bool       `json:"canEdit"`
}

// KBRef: pasangan terjemahan sebuah artikel.
type KBRef struct {
	ID     string `json:"id"`
	Locale string `json:"locale"`
	Title  string `json:"title"`
	Slug   string `json:"slug"`
	Status string `json:"status"`
}

// KBDetail: artikel lengkap untuk editor internal.
type KBDetail struct {
	KBItem
	Body            string    `json:"body"`
	TranslationOfID *string   `json:"translationOfId"`
	SourceTicketNo  *string   `json:"sourceTicketNo"`
	CreatedBy       string    `json:"createdBy"`
	CreatedAt       time.Time `json:"createdAt"`
	Translation     *KBRef    `json:"translation"`
}

// KBCard: artikel di daftar pembaca dan saran.
type KBCard struct {
	ID          string    `json:"id"`
	Slug        string    `json:"slug"`
	Locale      string    `json:"locale"`
	Title       string    `json:"title"`
	Excerpt     string    `json:"excerpt"`
	ProductID   *string   `json:"productId"`
	ProductName *string   `json:"productName"`
	UpdatedAt   time.Time `json:"updatedAt"`
}

type KBGroup struct {
	ProductID   *string  `json:"productId"` // NULL = artikel umum
	ProductName *string  `json:"productName"`
	Items       []KBCard `json:"items"`
}

type KBLang struct {
	Locale string `json:"locale"`
	Slug   string `json:"slug"`
}

// KBRead: artikel untuk pembaca.
type KBRead struct {
	ID           string    `json:"id"`
	Slug         string    `json:"slug"`
	Locale       string    `json:"locale"`
	Title        string    `json:"title"`
	Body         string    `json:"body"`
	ProductID    *string   `json:"productId"`
	ProductName  *string   `json:"productName"`
	Visibility   string    `json:"visibility"`
	UpdatedAt    time.Time `json:"updatedAt"`
	Translations []KBLang  `json:"translations"`
}

// ---------- slug dan pencarian ----------

var kbSlugRe = regexp.MustCompile(`^[a-z0-9]+(?:-[a-z0-9]+)*$`)

// kbSlugify: judul → slug huruf kecil ASCII dengan tanda hubung, maks 80 karakter.
func kbSlugify(title string) string {
	var b strings.Builder
	dash := false
	for _, r := range strings.ToLower(title) {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			b.WriteRune(r)
			dash = false
		case b.Len() > 0 && !dash:
			b.WriteByte('-')
			dash = true
		}
		if b.Len() >= 80 {
			break
		}
	}
	s := strings.Trim(b.String(), "-")
	if len(s) > 80 {
		s = strings.Trim(s[:80], "-")
	}
	if s == "" {
		s = "artikel"
	}
	return s
}

var kbStopwords = map[string]bool{
	"yang": true, "dan": true, "di": true, "ke": true, "dari": true, "tidak": true, "bisa": true, "ini": true, "itu": true,
	"untuk": true, "dengan": true, "ada": true, "saat": true, "tak": true, "the": true, "and": true, "not": true, "can": true,
	"for": true, "with": true, "is": true, "to": true, "of": true, "in": true, "on": true, "when": true, "cannot": true,
}

// kbTSQuery: teks bebas → tsquery 'simple' dengan pencocokan awalan kata. anyWord = cocok salah satu kata
// (dipakai saran dari judul tiket, kata pendek/umum dilewati); selain itu semua kata harus ada.
// Hanya huruf dan angka yang ikut, jadi aman dimasukkan ke to_tsquery.
func kbTSQuery(q string, anyWord bool) string {
	words := strings.FieldsFunc(strings.ToLower(q), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) })
	var parts []string
	for _, w := range words {
		if anyWord && (utf8.RuneCountInString(w) < 3 || kbStopwords[w]) {
			continue
		}
		if utf8.RuneCountInString(w) > 40 {
			w = string([]rune(w)[:40])
		}
		p := w + ":*"
		if !slices.Contains(parts, p) {
			parts = append(parts, p)
		}
		if len(parts) == 10 {
			break
		}
	}
	if anyWord {
		return strings.Join(parts, " | ")
	}
	return strings.Join(parts, " & ")
}

// ---------- validasi ----------

func validateKB(in *KBInput) error {
	in.Title = strings.TrimSpace(in.Title)
	in.Slug = strings.ToLower(strings.TrimSpace(in.Slug))
	in.Body = strings.TrimRight(strings.ReplaceAll(in.Body, "\r\n", "\n"), " \n\t")
	in.ProductID = strings.TrimSpace(in.ProductID)
	if in.Visibility == "" {
		in.Visibility = "public"
	}
	if in.Locale == "" {
		in.Locale = i18n.ID
	}
	e := FieldErrors{}
	switch n := utf8.RuneCountInString(in.Title); {
	case n < 3:
		e["title"] = "Judul minimal 3 karakter"
	case n > 200:
		e["title"] = "Judul maksimal 200 karakter"
	}
	if in.Slug != "" && (len(in.Slug) > 100 || !kbSlugRe.MatchString(in.Slug)) {
		e["slug"] = "Slug hanya boleh huruf kecil, angka, dan tanda hubung (maks 100 karakter)"
	}
	if utf8.RuneCountInString(in.Body) > 50000 {
		e["body"] = "Isi artikel terlalu panjang"
	}
	if in.Visibility != "public" && in.Visibility != "internal" {
		e["visibility"] = "Visibilitas tidak dikenal"
	}
	if in.Locale != i18n.ID && in.Locale != i18n.EN {
		e["locale"] = "Bahasa tidak dikenal"
	}
	if len(e) > 0 {
		return e
	}
	return nil
}

func kbArgs(a Actor, extra pgx.NamedArgs) pgx.NamedArgs { return issueArgs(a, extra) }

// kbCheckProduct: produk artikel harus produk aktif yang bisa diakses; tanpa produk (artikel umum) hanya Super Admin.
func kbCheckProduct(ctx context.Context, db DBTX, a Actor, productID string) error {
	if productID == "" {
		if a.InternalRole != "super_admin" {
			return FieldErrors{"productId": "Artikel umum (tanpa produk) hanya bisa dikelola Super Admin"}
		}
		return nil
	}
	var ok bool
	if isUUID(productID) {
		if err := db.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM products i WHERE i.id = @product AND i.archived_at IS NULL AND `+
			strings.ReplaceAll(issueVisible, "i.product_id", "i.id")+`)`, issueArgs(a, pgx.NamedArgs{"product": productID})).Scan(&ok); err != nil {
			return err
		}
	}
	if !ok {
		return FieldErrors{"productId": "Pilih produk"}
	}
	return nil
}

// kbFreeSlug: slug dasar, atau dasar-2, dasar-3, … yang belum dipakai di bahasa itu.
func kbFreeSlug(ctx context.Context, tx pgx.Tx, base, locale, exceptID string) (string, error) {
	rows, err := tx.Query(ctx, `
		SELECT slug FROM kb_articles
		WHERE locale = $1 AND (slug = $2 OR slug LIKE $3) AND id IS DISTINCT FROM $4::uuid`,
		locale, base, escapeLike(base)+`-%`, nullUUID(exceptID))
	if err != nil {
		return "", err
	}
	used, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return "", err
	}
	if !slices.Contains(used, base) {
		return base, nil
	}
	for i := 2; ; i++ {
		s := base + "-" + strconv.Itoa(i)
		if !slices.Contains(used, s) {
			return s, nil
		}
	}
}

func kbUnique(err error) error {
	var pg *pgconn.PgError
	if errors.As(err, &pg) && pg.Code == "23505" {
		if pg.ConstraintName == "kb_articles_translation_idx" {
			return FieldErrors{"translationOfId": "Artikel sumber sudah punya terjemahan"}
		}
		return FieldErrors{"slug": "Slug ini sudah dipakai artikel lain dalam bahasa yang sama"}
	}
	return err
}

func kbAudit(ctx context.Context, tx pgx.Tx, actorID, action, id string, details map[string]any) error {
	_, err := tx.Exec(ctx, `
		INSERT INTO audit_logs (actor_id, action, target_type, target_id, details) VALUES ($1, $2, 'kb_article', $3, $4)`,
		actorID, action, id, details)
	return err
}

// kbBroadcast: sinyal hub supaya halaman yang terbuka memuat ulang (tanpa polling, tanpa baris notifikasi).
// Internal: yang bisa melihat artikel itu di panel. Klien: hanya bila artikel (dulu atau sekarang) terbit + publik.
func kbBroadcast(ctx context.Context, tx pgx.Tx, productID *string, clients bool) error {
	_, err := tx.Exec(ctx, `
		SELECT pg_notify('notifications', x.id) FROM (
			SELECT u.id::text AS id FROM users u
			WHERE u.status = 'active'
			  AND ((u.user_type = 'internal' AND (u.internal_role = 'super_admin' OR $1::uuid IS NULL OR $1::uuid IN (
			            SELECT cp.product_id FROM client_products cp WHERE cp.id IN (SELECT visible_client_products(u.id)))))
			    OR ($2 AND u.user_type = 'client' AND ($1::uuid IS NULL OR $1::uuid IN (
			            SELECT cp.product_id FROM client_products cp WHERE cp.id IN (SELECT visible_client_products(u.id))))))) x`,
		productID, clients)
	return err
}

// ---------- kelola (internal) ----------

const kbItemCols = `
	k.id, k.product_id, p.name, k.visibility, k.locale, k.title, k.slug, k.status, k.updated_at,
	COALESCE(ub.name, cb.name), k.published_at,
	(SELECT t.locale FROM kb_articles t WHERE t.id = k.translation_of_id OR t.translation_of_id = k.id LIMIT 1),
	` + kbManage

const kbFrom = `
	FROM kb_articles k
	LEFT JOIN products p ON p.id = k.product_id
	JOIN users cb ON cb.id = k.created_by
	LEFT JOIN users ub ON ub.id = k.updated_by`

func (s PgStore) ListKB(ctx context.Context, a Actor, f KBFilter) ([]KBItem, error) {
	if !a.Internal {
		return nil, ErrForbidden
	}
	where := []string{kbInternalRead}
	args := kbArgs(a, nil)
	switch {
	case f.ProductID == "general":
		where = append(where, `k.product_id IS NULL`)
	case isUUID(f.ProductID):
		where = append(where, `k.product_id = @product`)
		args["product"] = f.ProductID
	}
	if f.Status == "draft" || f.Status == "published" {
		where = append(where, `k.status = @status`)
		args["status"] = f.Status
	}
	if f.Locale == i18n.ID || f.Locale == i18n.EN {
		where = append(where, `k.locale = @locale`)
		args["locale"] = f.Locale
	}
	if f.Visibility == "public" || f.Visibility == "internal" {
		where = append(where, `k.visibility = @visibility`)
		args["visibility"] = f.Visibility
	}
	if q := strings.TrimSpace(f.Q); q != "" {
		cond := `k.title ILIKE '%' || @like || '%' OR k.slug ILIKE '%' || @like || '%'`
		args["like"] = escapeLike(q)
		if tsq := kbTSQuery(q, false); tsq != "" {
			cond += ` OR k.search @@ to_tsquery('simple', @tsq)`
			args["tsq"] = tsq
		}
		where = append(where, "("+cond+")")
	}
	rows, err := s.DB.Query(ctx, `SELECT `+kbItemCols+kbFrom+` WHERE `+strings.Join(where, " AND ")+`
		ORDER BY k.updated_at DESC LIMIT 500`, args)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[KBItem])
}

func (s PgStore) GetKB(ctx context.Context, a Actor, id string) (*KBDetail, error) {
	if !a.Internal {
		return nil, ErrForbidden
	}
	if !isUUID(id) {
		return nil, ErrKBNotFound
	}
	var d KBDetail
	err := s.DB.QueryRow(ctx, `SELECT `+kbItemCols+`, k.body, k.translation_of_id, st.ticket_no, cb.name, k.created_at`+kbFrom+`
		LEFT JOIN tickets st ON st.id = k.source_ticket_id
		WHERE k.id = @id AND `+kbInternalRead, kbArgs(a, pgx.NamedArgs{"id": id})).Scan(
		&d.ID, &d.ProductID, &d.ProductName, &d.Visibility, &d.Locale, &d.Title, &d.Slug, &d.Status, &d.UpdatedAt,
		&d.UpdatedBy, &d.PublishedAt, &d.TranslationLocale, &d.CanEdit,
		&d.Body, &d.TranslationOfID, &d.SourceTicketNo, &d.CreatedBy, &d.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrKBNotFound
	}
	if err != nil {
		return nil, err
	}
	var ref KBRef
	err = s.DB.QueryRow(ctx, `
		SELECT t.id, t.locale, t.title, t.slug, t.status FROM kb_articles t
		WHERE t.id = $1 OR t.translation_of_id = $2 LIMIT 1`, d.TranslationOfID, d.ID).Scan(&ref.ID, &ref.Locale, &ref.Title, &ref.Slug, &ref.Status)
	switch {
	case err == nil:
		d.Translation = &ref
	case !errors.Is(err, pgx.ErrNoRows):
		return nil, err
	}
	return &d, nil
}

// KBProducts: pilihan produk di editor dan filter; canGeneral = boleh mengelola artikel umum.
func (s PgStore) KBProducts(ctx context.Context, a Actor) ([]Option, bool, error) {
	opts, err := s.IssueProducts(ctx, a)
	return opts, a.InternalRole == "super_admin", err
}

func (s PgStore) CreateKB(ctx context.Context, a Actor, in KBInput) (string, error) {
	if !a.Internal {
		return "", ErrForbidden
	}
	if err := validateKB(&in); err != nil {
		return "", err
	}
	var id string
	// Dalam (sub)transaksi supaya slug ganda tidak membatalkan transaksi pemanggil.
	err := pgx.BeginFunc(ctx, s.DB, func(tx pgx.Tx) error {
		var translationOf *string
		if in.TranslationOfID != "" {
			// Terjemahan mengikuti produk artikel sumbernya; sumber yang sendirinya terjemahan diganti artikel aslinya.
			var root, locale string
			var product *string
			var hasPartner bool
			err := tx.QueryRow(ctx, `
				SELECT `+kbPair+`, r.locale, r.product_id,
				       EXISTS (SELECT 1 FROM kb_articles t WHERE t.translation_of_id = r.id)
				FROM kb_articles k JOIN kb_articles r ON r.id = `+kbPair+`
				WHERE k.id = @id AND `+kbManage+` FOR UPDATE OF r`,
				kbArgs(a, pgx.NamedArgs{"id": nullUUID(validUUID(in.TranslationOfID))})).Scan(&root, &locale, &product, &hasPartner)
			if errors.Is(err, pgx.ErrNoRows) {
				return FieldErrors{"translationOfId": "Artikel sumber terjemahan tidak ditemukan"}
			}
			if err != nil {
				return err
			}
			if locale == in.Locale {
				return FieldErrors{"locale": "Bahasa harus berbeda dari pasangan terjemahannya"}
			}
			if hasPartner {
				return FieldErrors{"translationOfId": "Artikel sumber sudah punya terjemahan"}
			}
			translationOf = &root
			in.ProductID = ""
			if product != nil {
				in.ProductID = *product
			}
		}
		if err := kbCheckProduct(ctx, tx, a, in.ProductID); err != nil {
			return err
		}
		if in.Slug == "" {
			slug, err := kbFreeSlug(ctx, tx, kbSlugify(in.Title), in.Locale, "")
			if err != nil {
				return err
			}
			in.Slug = slug
		}
		if err := tx.QueryRow(ctx, `
			INSERT INTO kb_articles (product_id, visibility, locale, translation_of_id, title, slug, body, created_by, updated_by)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $8) RETURNING id`,
			nullable(in.ProductID), in.Visibility, in.Locale, translationOf, in.Title, in.Slug, in.Body, a.UserID).Scan(&id); err != nil {
			return kbUnique(err)
		}
		if err := kbAudit(ctx, tx, a.UserID, "kb_article.create", id,
			map[string]any{"title": in.Title, "locale": in.Locale, "productId": nullable(in.ProductID)}); err != nil {
			return err
		}
		return kbBroadcast(ctx, tx, nullable(in.ProductID), false)
	})
	return id, err
}

func validUUID(s string) string {
	if isUUID(s) {
		return s
	}
	return ""
}

type lockedKB struct {
	ProductID      *string
	Locale, Status string
	Visibility     string
	Title, Body    string
	PartnerID      *string
	PartnerLocale  *string
}

func lockKB(ctx context.Context, tx pgx.Tx, a Actor, id string) (lockedKB, error) {
	var l lockedKB
	if !a.Internal {
		return l, ErrForbidden
	}
	if !isUUID(id) {
		return l, ErrKBNotFound
	}
	var canEdit bool
	err := tx.QueryRow(ctx, `
		SELECT k.product_id, k.locale, k.status, k.visibility, k.title, k.body, `+kbManage+`,
		       (SELECT t.id FROM kb_articles t WHERE t.id = k.translation_of_id OR t.translation_of_id = k.id LIMIT 1),
		       (SELECT t.locale FROM kb_articles t WHERE t.id = k.translation_of_id OR t.translation_of_id = k.id LIMIT 1)
		FROM kb_articles k WHERE k.id = @id AND `+kbInternalRead+` FOR UPDATE OF k`,
		kbArgs(a, pgx.NamedArgs{"id": id})).Scan(&l.ProductID, &l.Locale, &l.Status, &l.Visibility, &l.Title, &l.Body, &canEdit,
		&l.PartnerID, &l.PartnerLocale)
	if errors.Is(err, pgx.ErrNoRows) {
		return l, ErrKBNotFound
	}
	if err == nil && !canEdit {
		// Artikel umum terlihat developer, tapi hanya Super Admin yang boleh mengubahnya.
		err = ErrForbidden
	}
	return l, err
}

func (l lockedKB) public() bool { return l.Status == "published" && l.Visibility == "public" }

func (s PgStore) UpdateKB(ctx context.Context, a Actor, id string, in KBInput) error {
	if err := validateKB(&in); err != nil {
		return err
	}
	return pgx.BeginFunc(ctx, s.DB, func(tx pgx.Tx) error {
		l, err := lockKB(ctx, tx, a, id)
		if err != nil {
			return err
		}
		if err := kbCheckProduct(ctx, tx, a, in.ProductID); err != nil {
			return err
		}
		if l.PartnerLocale != nil && *l.PartnerLocale == in.Locale {
			return FieldErrors{"locale": "Bahasa harus berbeda dari pasangan terjemahannya"}
		}
		if l.Status == "published" && strings.TrimSpace(in.Body) == "" {
			return FieldErrors{"body": "Isi artikel sebelum diterbitkan"}
		}
		if in.Slug == "" {
			if in.Slug, err = kbFreeSlug(ctx, tx, kbSlugify(in.Title), in.Locale, id); err != nil {
				return err
			}
		}
		if _, err := tx.Exec(ctx, `
			UPDATE kb_articles SET product_id = $2, visibility = $3, locale = $4, title = $5, slug = $6, body = $7,
			       updated_by = $8, updated_at = now()
			WHERE id = $1`, id, nullable(in.ProductID), in.Visibility, in.Locale, in.Title, in.Slug, in.Body, a.UserID); err != nil {
			return kbUnique(err)
		}
		// Pasangan terjemahan selalu untuk produk yang sama.
		if l.PartnerID != nil {
			if _, err := tx.Exec(ctx, `UPDATE kb_articles SET product_id = $2 WHERE id = $1 AND product_id IS DISTINCT FROM $2`,
				*l.PartnerID, nullable(in.ProductID)); err != nil {
				return err
			}
		}
		if err := kbAudit(ctx, tx, a.UserID, "kb_article.update", id,
			map[string]any{"title": in.Title, "locale": in.Locale, "productId": nullable(in.ProductID)}); err != nil {
			return err
		}
		clients := l.public() || (l.Status == "published" && in.Visibility == "public")
		if err := kbBroadcast(ctx, tx, nullable(in.ProductID), clients); err != nil {
			return err
		}
		if !ptrEq(l.ProductID, nullable(in.ProductID)) {
			return kbBroadcast(ctx, tx, l.ProductID, clients)
		}
		return nil
	})
}

func ptrEq(a, b *string) bool {
	return (a == nil && b == nil) || (a != nil && b != nil && *a == *b)
}

// SetKBStatus menerbitkan (published) atau menarik kembali ke draf.
func (s PgStore) SetKBStatus(ctx context.Context, a Actor, id string, publish bool) error {
	return pgx.BeginFunc(ctx, s.DB, func(tx pgx.Tx) error {
		l, err := lockKB(ctx, tx, a, id)
		if err != nil {
			return err
		}
		status, action := "draft", "kb_article.unpublish"
		if publish {
			status, action = "published", "kb_article.publish"
			if strings.TrimSpace(l.Body) == "" {
				return FieldErrors{"body": "Isi artikel sebelum diterbitkan"}
			}
		}
		if l.Status == status {
			return nil
		}
		if _, err := tx.Exec(ctx, `
			UPDATE kb_articles SET status = $2, updated_by = $3, updated_at = now(),
			       published_at = CASE WHEN $2 = 'published' THEN now() ELSE published_at END
			WHERE id = $1`, id, status, a.UserID); err != nil {
			return err
		}
		if err := kbAudit(ctx, tx, a.UserID, action, id, map[string]any{"title": l.Title, "locale": l.Locale}); err != nil {
			return err
		}
		return kbBroadcast(ctx, tx, l.ProductID, l.Visibility == "public")
	})
}

func (s PgStore) DeleteKB(ctx context.Context, a Actor, id string) error {
	return pgx.BeginFunc(ctx, s.DB, func(tx pgx.Tx) error {
		l, err := lockKB(ctx, tx, a, id)
		if err != nil {
			return err
		}
		// Terjemahan dari artikel ini ikut terlepas (ON DELETE SET NULL) dan menjadi artikel sendiri.
		if _, err := tx.Exec(ctx, `DELETE FROM kb_articles WHERE id = $1`, id); err != nil {
			return err
		}
		if err := kbAudit(ctx, tx, a.UserID, "kb_article.delete", id, map[string]any{"title": l.Title, "locale": l.Locale}); err != nil {
			return err
		}
		return kbBroadcast(ctx, tx, l.ProductID, l.public())
	})
}

// KBFromTicket ("Jadikan artikel"): draf dari tiket internal yang Selesai berisi judul tiket dan solusinya
// (balasan publik terakhir dari tim). Catatan internal, deskripsi klien, dan kolom rahasia tidak pernah disalin.
// Bila tiket itu sudah punya artikel yang bisa dikelola pengguna, artikel itu yang dikembalikan.
func (s PgStore) KBFromTicket(ctx context.Context, a Actor, ticketNo string) (id string, existing bool, err error) {
	if !a.Internal {
		return "", false, ErrForbidden
	}
	err = pgx.BeginFunc(ctx, s.DB, func(tx pgx.Tx) error {
		var ticketID, title, status, productID string
		err := tx.QueryRow(ctx, `
			SELECT t.id, t.title, t.status, cp.product_id FROM tickets t JOIN client_products cp ON cp.id = t.client_product_id
			WHERE t.ticket_no = @no AND `+visible, pgx.NamedArgs{"no": ticketNo, "actor": a.UserID}).Scan(&ticketID, &title, &status, &productID)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if status != "resolved" {
			return FieldErrors{"ticket": "Hanya tiket Selesai yang bisa dijadikan artikel"}
		}
		err = tx.QueryRow(ctx, `SELECT k.id FROM kb_articles k WHERE k.source_ticket_id = @ticket AND `+kbManage+`
			ORDER BY k.created_at LIMIT 1`, kbArgs(a, pgx.NamedArgs{"ticket": ticketID})).Scan(&id)
		if err == nil {
			existing = true
			return nil
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		if err := kbCheckProduct(ctx, tx, a, productID); err != nil {
			return ErrForbidden
		}
		var body, locale string
		err = tx.QueryRow(ctx, `
			SELECT m.body FROM ticket_messages m JOIN users u ON u.id = m.author_id
			WHERE m.ticket_id = $1 AND m.visibility = 'public' AND m.kind = 'message' AND m.deleted_at IS NULL
			  AND u.user_type = 'internal'
			ORDER BY m.created_at DESC LIMIT 1`, ticketID).Scan(&body)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		if err := tx.QueryRow(ctx, `SELECT locale FROM users WHERE id = $1`, a.UserID).Scan(&locale); err != nil {
			return err
		}
		if utf8.RuneCountInString(title) > 200 {
			title = string([]rune(title)[:200])
		}
		slug, err := kbFreeSlug(ctx, tx, kbSlugify(title), locale, "")
		if err != nil {
			return err
		}
		if err := tx.QueryRow(ctx, `
			INSERT INTO kb_articles (product_id, visibility, locale, title, slug, body, source_ticket_id, created_by, updated_by)
			VALUES ($1, 'public', $2, $3, $4, $5, $6, $7, $7) RETURNING id`,
			productID, locale, title, slug, strings.TrimSpace(body), ticketID, a.UserID).Scan(&id); err != nil {
			return kbUnique(err)
		}
		if err := kbAudit(ctx, tx, a.UserID, "kb_article.create", id,
			map[string]any{"title": title, "locale": locale, "productId": productID, "sourceTicket": ticketNo}); err != nil {
			return err
		}
		return kbBroadcast(ctx, tx, &productID, false)
	})
	return id, existing, err
}

// ---------- pembaca (portal, saran, Ctrl+K) ----------

// kbPreferred: dari setiap pasangan terjemahan yang terlihat, ambil satu baris (bahasa pembaca dulu).
// where berisi penyaring tambahan; matchTSQ (opsional) = pasangan yang salah satu versinya cocok dengan pencarian.
func kbPreferred(readable, where string, matchTSQ bool) string {
	match := ""
	if matchTSQ {
		match = ` AND v.pair IN (SELECT v2.pair FROM v v2 WHERE v2.search @@ to_tsquery('simple', @tsq))`
	}
	return `
		WITH v AS (
			SELECT k.id, k.slug, k.locale, k.title, k.body, k.product_id, k.updated_at, k.search, ` + kbPair + ` AS pair
			FROM kb_articles k WHERE ` + readable + where + `)
		SELECT DISTINCT ON (v.pair) v.id, v.slug, v.locale, v.title, left(regexp_replace(v.body, '\s+', ' ', 'g'), 240),
		       v.product_id, p.name, v.updated_at
		FROM v LEFT JOIN products p ON p.id = v.product_id
		WHERE true` + match + `
		ORDER BY v.pair, (v.locale = @lang) DESC`
}

// ReadKBList: artikel untuk pembaca, dikelompokkan per produk (artikel umum lebih dulu).
// clientProductID (opsional) membatasi ke artikel produk dari Produk Klien itu (tab Bantuan di detail produk).
func (s PgStore) ReadKBList(ctx context.Context, a Actor, lang, q, clientProductID string) ([]KBGroup, error) {
	args := kbArgs(a, pgx.NamedArgs{"lang": i18n.Norm(lang)})
	where := ""
	if clientProductID != "" {
		if !isUUID(clientProductID) {
			return []KBGroup{}, nil
		}
		where = ` AND k.product_id = (SELECT cp.product_id FROM client_products cp
			WHERE cp.id = @cp AND cp.id IN (SELECT visible_client_products(@actor)))`
		args["cp"] = clientProductID
	}
	tsq := kbTSQuery(q, false)
	args["tsq"] = tsq
	rows, err := s.DB.Query(ctx, `SELECT * FROM (`+kbPreferred(kbReadable(a), where, tsq != "")+`) x
		ORDER BY x.name NULLS FIRST, lower(x.title) LIMIT 500`, args)
	if err != nil {
		return nil, err
	}
	cards, err := pgx.CollectRows(rows, pgx.RowToStructByPos[KBCard])
	if err != nil {
		return nil, err
	}
	groups := []KBGroup{}
	for _, c := range cards {
		if n := len(groups); n == 0 || !ptrEq(groups[n-1].ProductID, c.ProductID) {
			groups = append(groups, KBGroup{ProductID: c.ProductID, ProductName: c.ProductName, Items: []KBCard{}})
		}
		groups[len(groups)-1].Items = append(groups[len(groups)-1].Items, c)
	}
	return groups, nil
}

// ReadKB: satu artikel lewat slug. Bila pasangan terjemahannya dalam bahasa pembaca juga terlihat, versi itu
// yang dikirim; Translations berisi versi bahasa lain yang terlihat.
func (s PgStore) ReadKB(ctx context.Context, a Actor, lang, slug string) (*KBRead, error) {
	slug = strings.ToLower(strings.TrimSpace(slug))
	if !kbSlugRe.MatchString(slug) {
		return nil, ErrKBNotFound
	}
	args := kbArgs(a, pgx.NamedArgs{"lang": i18n.Norm(lang), "slug": slug})
	rows, err := s.DB.Query(ctx, `
		SELECT k.id, k.slug, k.locale, k.title, k.body, k.product_id, p.name, k.visibility, k.updated_at
		FROM kb_articles k LEFT JOIN products p ON p.id = k.product_id
		WHERE `+kbReadable(a)+` AND `+kbPair+` = (
			SELECT `+kbPair+` FROM kb_articles k WHERE `+kbReadable(a)+` AND k.slug = @slug
			ORDER BY (k.locale = @lang) DESC, k.created_at LIMIT 1)
		ORDER BY (k.locale = @lang) DESC, (k.slug = @slug) DESC`, args)
	if err != nil {
		return nil, err
	}
	list, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (KBRead, error) {
		var x KBRead
		err := r.Scan(&x.ID, &x.Slug, &x.Locale, &x.Title, &x.Body, &x.ProductID, &x.ProductName, &x.Visibility, &x.UpdatedAt)
		return x, err
	})
	if err != nil {
		return nil, err
	}
	if len(list) == 0 {
		return nil, ErrKBNotFound
	}
	out := list[0]
	out.Translations = []KBLang{}
	for _, x := range list[1:] {
		if x.Locale != out.Locale {
			out.Translations = append(out.Translations, KBLang{Locale: x.Locale, Slug: x.Slug})
		}
	}
	return &out, nil
}

// SuggestKB: hingga 3 artikel yang cocok dengan judul tiket, untuk produk dari Produk Klien di form (plus artikel
// umum), dengan penyaring pembaca yang sama dengan /bantuan.
func (s PgStore) SuggestKB(ctx context.Context, a Actor, lang, clientProductID, q string) ([]KBCard, error) {
	tsq := kbTSQuery(q, true)
	if tsq == "" || !isUUID(clientProductID) {
		return []KBCard{}, nil
	}
	args := kbArgs(a, pgx.NamedArgs{"lang": i18n.Norm(lang), "cp": clientProductID, "tsq": tsq})
	rows, err := s.DB.Query(ctx, `
		WITH m AS (
			SELECT `+kbPair+` AS pair, max(ts_rank(k.search, to_tsquery('simple', @tsq))) AS rank
			FROM kb_articles k
			WHERE `+kbReadable(a)+` AND k.search @@ to_tsquery('simple', @tsq)
			  AND (k.product_id IS NULL OR k.product_id = (SELECT cp.product_id FROM client_products cp
			       WHERE cp.id = @cp AND cp.id IN (SELECT visible_client_products(@actor))))
			GROUP BY 1)
		SELECT x.id, x.slug, x.locale, x.title, x.excerpt, x.product_id, x.name, x.updated_at FROM (
			SELECT DISTINCT ON (k.pair) k.id, k.slug, k.locale, k.title, left(regexp_replace(k.body, '\s+', ' ', 'g'), 240) AS excerpt,
			       k.product_id, p.name, k.updated_at, m.rank
			FROM (SELECT k.*, `+kbPair+` AS pair FROM kb_articles k WHERE `+kbReadable(a)+`) k
			JOIN m ON m.pair = k.pair
			LEFT JOIN products p ON p.id = k.product_id
			ORDER BY k.pair, (k.locale = @lang) DESC) x
		ORDER BY x.rank DESC, x.updated_at DESC LIMIT 3`, args)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[KBCard])
}

// SearchArticle: hasil artikel di Ctrl+K. Klien: artikel terbit + publik (link /bantuan/slug);
// internal: semua artikel yang terlihat di panel, termasuk draf (link ke editor).
type SearchArticle struct {
	ID          string  `json:"id"`
	Slug        string  `json:"slug"`
	Locale      string  `json:"locale"`
	Title       string  `json:"title"`
	Status      string  `json:"status"`
	ProductName *string `json:"productName"`
}

func (s PgStore) SearchKB(ctx context.Context, a Actor, lang, q string) ([]SearchArticle, error) {
	q = strings.TrimSpace(q)
	tsq := kbTSQuery(q, false)
	if utf8.RuneCountInString(q) < 2 || tsq == "" {
		return []SearchArticle{}, nil
	}
	readable := kbClientRead
	if a.Internal {
		readable = kbInternalRead
	}
	rows, err := s.DB.Query(ctx, `
		SELECT x.id, x.slug, x.locale, x.title, x.status, x.name FROM (
			SELECT DISTINCT ON (k.pair) k.id, k.slug, k.locale, k.title, k.status, p.name, k.updated_at
			FROM (SELECT k.*, `+kbPair+` AS pair FROM kb_articles k WHERE `+readable+`) k
			LEFT JOIN products p ON p.id = k.product_id
			WHERE k.pair IN (SELECT `+kbPair+` FROM kb_articles k WHERE `+readable+`
			                 AND (k.search @@ to_tsquery('simple', @tsq) OR k.title ILIKE '%' || @like || '%'))
			ORDER BY k.pair, (k.locale = @lang) DESC) x
		ORDER BY x.updated_at DESC LIMIT 5`, kbArgs(a, pgx.NamedArgs{"lang": i18n.Norm(lang), "tsq": tsq, "like": escapeLike(q)}))
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[SearchArticle])
}

// ---------- handler ----------

func (h *Handler) mountKB(app *fiber.App) {
	g := app.Group("/kb", h.RequireSession)
	g.Get("/", h.kbReadList)
	g.Get("/read/:slug", h.kbRead)
	g.Get("/articles", h.kbList)
	g.Post("/articles", h.kbCreate)
	g.Get("/articles/:id", h.kbGet)
	g.Put("/articles/:id", h.kbUpdate)
	g.Delete("/articles/:id", h.kbDelete)
	g.Post("/articles/:id/publish", h.kbPublish)
	g.Post("/articles/:id/unpublish", h.kbUnpublish)
}

func (h *Handler) failKB(c *fiber.Ctx, err error) error {
	if errors.Is(err, ErrKBNotFound) {
		return fiber.NewError(fiber.StatusNotFound, "Artikel tidak ditemukan")
	}
	return h.fail(c, err)
}

// kbLang: bahasa pembaca; ?lang= (pilihan versi di halaman artikel) mengalahkan bahasa profil.
func kbLang(c *fiber.Ctx) string {
	if l := c.Query("lang"); l != "" {
		return i18n.Norm(l)
	}
	return i18n.FromCtx(c)
}

func (h *Handler) kbReadList(c *fiber.Ctx) error {
	res, err := h.Ext.ReadKBList(c.UserContext(), h.actor(c), kbLang(c), c.Query("q"), c.Query("clientProductId"))
	if err != nil {
		return h.failKB(c, err)
	}
	return noStore(c).JSON(fiber.Map{"groups": res})
}

func (h *Handler) kbRead(c *fiber.Ctx) error {
	res, err := h.Ext.ReadKB(c.UserContext(), h.actor(c), kbLang(c), c.Params("slug"))
	if err != nil {
		return h.failKB(c, err)
	}
	return noStore(c).JSON(res)
}

func (h *Handler) kbList(c *fiber.Ctx) error {
	a := h.actor(c)
	// ?only=products: hanya pilihan produk untuk editor, tanpa daftar artikel.
	list := []KBItem{}
	if c.Query("only") != "products" {
		var err error
		if list, err = h.Ext.ListKB(c.UserContext(), a, KBFilter{
			Q: c.Query("q"), ProductID: c.Query("productId"), Status: c.Query("status"), Locale: c.Query("locale"), Visibility: c.Query("visibility"),
		}); err != nil {
			return h.failKB(c, err)
		}
	}
	products, canGeneral, err := h.Ext.KBProducts(c.UserContext(), a)
	if err != nil {
		return h.failKB(c, err)
	}
	return noStore(c).JSON(fiber.Map{"items": list, "products": products, "canGeneral": canGeneral})
}

func (h *Handler) kbGet(c *fiber.Ctx) error {
	d, err := h.Ext.GetKB(c.UserContext(), h.actor(c), c.Params("id"))
	if err != nil {
		return h.failKB(c, err)
	}
	return noStore(c).JSON(d)
}

func (h *Handler) kbCreate(c *fiber.Ctx) error {
	var in KBInput
	if err := c.BodyParser(&in); err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "Format data tidak dikenali")
	}
	id, err := h.Ext.CreateKB(c.UserContext(), h.actor(c), in)
	if err != nil {
		return h.failKB(c, err)
	}
	return c.Status(fiber.StatusCreated).JSON(fiber.Map{"id": id})
}

func (h *Handler) kbUpdate(c *fiber.Ctx) error {
	var in KBInput
	if err := c.BodyParser(&in); err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "Format data tidak dikenali")
	}
	if err := h.Ext.UpdateKB(c.UserContext(), h.actor(c), c.Params("id"), in); err != nil {
		return h.failKB(c, err)
	}
	return c.SendStatus(fiber.StatusNoContent)
}

func (h *Handler) kbDelete(c *fiber.Ctx) error {
	if err := h.Ext.DeleteKB(c.UserContext(), h.actor(c), c.Params("id")); err != nil {
		return h.failKB(c, err)
	}
	return c.SendStatus(fiber.StatusNoContent)
}

func (h *Handler) kbPublish(c *fiber.Ctx) error {
	if err := h.Ext.SetKBStatus(c.UserContext(), h.actor(c), c.Params("id"), true); err != nil {
		return h.failKB(c, err)
	}
	return c.SendStatus(fiber.StatusNoContent)
}

func (h *Handler) kbUnpublish(c *fiber.Ctx) error {
	if err := h.Ext.SetKBStatus(c.UserContext(), h.actor(c), c.Params("id"), false); err != nil {
		return h.failKB(c, err)
	}
	return c.SendStatus(fiber.StatusNoContent)
}

func (h *Handler) kbFromTicket(c *fiber.Ctx) error {
	id, existing, err := h.Ext.KBFromTicket(c.UserContext(), h.actor(c), c.Params("no"))
	if err != nil {
		return h.failKB(c, err)
	}
	status := fiber.StatusCreated
	if existing {
		status = fiber.StatusOK
	}
	return c.Status(status).JSON(fiber.Map{"id": id, "existing": existing})
}
