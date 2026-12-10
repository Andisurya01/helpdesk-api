package ticket

// Rilis dan changelog (PRD: Rilis dan changelog). Rilis dibuat per produk dengan nomor versi dan berisi tiket.
// Saat rilis dipasang ke production sebuah PT, tiket PT itu di rilis tersebut ditandai Sudah di Production,
// versi terpasang Produk Klien diperbarui, dan pelapor serta Admin Klien mendapat notifikasi.
// Klien hanya melihat rilis lewat changelog: rilis yang sudah terpasang di Produk Klien-nya.

import (
	"context"
	"errors"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/gofiber/fiber/v2"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"helpdesk-api/internal/i18n"
	"helpdesk-api/internal/notify"
)

var ErrReleaseNotFound = errors.New("rilis tidak ditemukan")

type Release struct {
	ID          string    `json:"id"`
	ProductID   string    `json:"productId"`
	ProductName string    `json:"productName"`
	Version     string    `json:"version"`
	NotesID     *string   `json:"notesId"`
	NotesEN     *string   `json:"notesEn"`
	Status      string    `json:"status"` // planned | staging | released
	CreatedBy   string    `json:"createdBy"`
	CreatedAt   time.Time `json:"createdAt"`
	UpdatedAt   time.Time `json:"updatedAt"`
	TicketCount int       `json:"ticketCount"`
	// DeployCount: jumlah Produk Klien (semua PT) tempat rilis ini terpasang.
	DeployCount int `json:"deployCount"`
}

// ReleaseTicket: tiket di rilis yang terlihat pembaca.
type ReleaseTicket struct {
	TicketNo   string     `json:"ticketNo"`
	Title      string     `json:"title"`
	Status     string     `json:"status"`
	OrgCode    string     `json:"orgCode"`
	DeployedAt *time.Time `json:"deployedAt"`
}

// ReleaseTarget: Produk Klien (PT) dari produk rilis yang terlihat pembaca, beserta status pemasangannya.
type ReleaseTarget struct {
	ClientProductID  string     `json:"clientProductId"`
	OrgCode          string     `json:"orgCode"`
	OrgName          string     `json:"orgName"`
	InstalledVersion *string    `json:"installedVersion"`
	DeployedAt       *time.Time `json:"deployedAt"`
	DeployedBy       *string    `json:"deployedBy"`
	TicketCount      int        `json:"ticketCount"`
}

type ReleaseDetail struct {
	Release
	Tickets     []ReleaseTicket `json:"tickets"`
	HiddenCount int             `json:"hiddenCount"`
	Targets     []ReleaseTarget `json:"targets"`
}

type ReleaseInput struct {
	ProductID string `json:"productId"`
	Version   string `json:"version"`
	NotesID   string `json:"notesId"`
	NotesEN   string `json:"notesEn"`
	Status    string `json:"status"`
}

type ReleaseFilter struct {
	Status    string
	ProductID string
	Q         string
}

// ReleaseRef: rilis tiket ini di detail tiket. Klien hanya menerimanya setelah terpasang di PT-nya.
type ReleaseRef struct {
	ID         string     `json:"id"`
	Version    string     `json:"version"`
	Status     string     `json:"status"`
	DeployedAt *time.Time `json:"deployedAt"`
}

// releaseVisible: rilis produk yang punya minimal satu Produk Klien yang bisa diakses pembaca (Super Admin: semua).
var releaseVisible = strings.ReplaceAll(issueVisible, "i.product_id", "r.product_id")

const releaseCols = `
	r.id, r.product_id, p.name, r.version, r.notes_id, r.notes_en, r.status, u.name, r.created_at, r.updated_at,
	(SELECT count(*) FROM tickets t WHERE t.release_id = r.id)::int,
	(SELECT count(*) FROM release_deployments d WHERE d.release_id = r.id)::int
	FROM releases r
	JOIN products p ON p.id = r.product_id
	JOIN users u ON u.id = r.created_by`

func scanRelease(r pgx.Row) (Release, error) {
	var x Release
	err := r.Scan(&x.ID, &x.ProductID, &x.ProductName, &x.Version, &x.NotesID, &x.NotesEN, &x.Status, &x.CreatedBy,
		&x.CreatedAt, &x.UpdatedAt, &x.TicketCount, &x.DeployCount)
	return x, err
}

func (s PgStore) ListReleases(ctx context.Context, a Actor, f ReleaseFilter) ([]Release, error) {
	if !a.Internal {
		return nil, ErrForbidden
	}
	where := []string{releaseVisible}
	args := issueArgs(a, nil)
	if f.Status == "planned" || f.Status == "staging" || f.Status == "released" {
		where = append(where, "r.status = @status")
		args["status"] = f.Status
	}
	if isUUID(f.ProductID) {
		where = append(where, "r.product_id = @product")
		args["product"] = f.ProductID
	}
	if q := strings.TrimSpace(f.Q); q != "" {
		where = append(where, "(r.version ILIKE @q OR p.name ILIKE @q)")
		args["q"] = "%" + escapeLike(q) + "%"
	}
	rows, err := s.DB.Query(ctx, `SELECT `+releaseCols+` WHERE `+strings.Join(where, " AND ")+`
		ORDER BY r.created_at DESC LIMIT 200`, args)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (Release, error) { return scanRelease(r) })
}

func (s PgStore) GetRelease(ctx context.Context, a Actor, id string) (*ReleaseDetail, error) {
	if !a.Internal {
		return nil, ErrForbidden
	}
	if !isUUID(id) {
		return nil, ErrReleaseNotFound
	}
	x, err := scanRelease(s.DB.QueryRow(ctx, `SELECT `+releaseCols+` WHERE r.id = @id AND `+releaseVisible, issueArgs(a, pgx.NamedArgs{"id": id})))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrReleaseNotFound
	}
	if err != nil {
		return nil, err
	}
	d := ReleaseDetail{Release: x}
	args := pgx.NamedArgs{"id": id, "actor": a.UserID, "product": x.ProductID}
	rows, err := s.DB.Query(ctx, `
		SELECT t.ticket_no, t.title, t.status, o.code, t.deployed_at
		FROM tickets t JOIN organizations o ON o.id = t.organization_id
		WHERE t.release_id = @id AND `+visible+`
		ORDER BY o.code, t.created_at`, args)
	if err != nil {
		return nil, err
	}
	if d.Tickets, err = pgx.CollectRows(rows, pgx.RowToStructByPos[ReleaseTicket]); err != nil {
		return nil, err
	}
	d.HiddenCount = x.TicketCount - len(d.Tickets)
	rows, err = s.DB.Query(ctx, `
		SELECT cp.id, o.code, o.name, cp.installed_version, d.deployed_at, du.name,
		       (SELECT count(*) FROM tickets t WHERE t.release_id = @id AND t.client_product_id = cp.id)::int
		FROM client_products cp
		JOIN organizations o ON o.id = cp.organization_id
		LEFT JOIN release_deployments d ON d.release_id = @id AND d.client_product_id = cp.id
		LEFT JOIN users du ON du.id = d.deployed_by
		WHERE cp.product_id = @product AND cp.id IN (SELECT visible_client_products(@actor))
		  AND (cp.status = 'active' OR d.release_id IS NOT NULL)
		ORDER BY o.code`, args)
	if err != nil {
		return nil, err
	}
	if d.Targets, err = pgx.CollectRows(rows, pgx.RowToStructByPos[ReleaseTarget]); err != nil {
		return nil, err
	}
	return &d, nil
}

func validateRelease(in *ReleaseInput) error {
	in.Version = strings.TrimSpace(in.Version)
	in.NotesID = strings.TrimSpace(in.NotesID)
	in.NotesEN = strings.TrimSpace(in.NotesEN)
	if in.Status == "" {
		in.Status = "planned"
	}
	switch n := utf8.RuneCountInString(in.Version); {
	case n == 0:
		return FieldErrors{"version": "Isi nomor versi"}
	case n > 40 || strings.ContainsAny(in.Version, " \t\n"):
		return FieldErrors{"version": "Versi maksimal 40 karakter tanpa spasi, mis. v1.4.0"}
	}
	if utf8.RuneCountInString(in.NotesID) > 20000 || utf8.RuneCountInString(in.NotesEN) > 20000 {
		return FieldErrors{"notesId": "Catatan rilis terlalu panjang"}
	}
	if in.Status != "planned" && in.Status != "staging" && in.Status != "released" {
		return FieldErrors{"status": "Status rilis tidak dikenal"}
	}
	return nil
}

func uniqueVersion(err error) error {
	var pg *pgconn.PgError
	if errors.As(err, &pg) && pg.Code == "23505" {
		return FieldErrors{"version": "Versi ini sudah ada untuk produk ini"}
	}
	return err
}

func (s PgStore) ReleaseProducts(ctx context.Context, a Actor) ([]Option, error) {
	return s.IssueProducts(ctx, a)
}

func (s PgStore) CreateRelease(ctx context.Context, a Actor, in ReleaseInput) (string, error) {
	if !a.Internal {
		return "", ErrForbidden
	}
	if err := validateRelease(&in); err != nil {
		return "", err
	}
	var ok bool
	if isUUID(in.ProductID) {
		if err := s.DB.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM products i WHERE i.id = @product AND i.archived_at IS NULL AND `+
			strings.ReplaceAll(issueVisible, "i.product_id", "i.id")+`)`, issueArgs(a, pgx.NamedArgs{"product": in.ProductID})).Scan(&ok); err != nil {
			return "", err
		}
	}
	if !ok {
		return "", FieldErrors{"productId": "Pilih produk"}
	}
	// Dalam (sub)transaksi supaya versi ganda tidak membatalkan transaksi pemanggil.
	var id string
	err := pgx.BeginFunc(ctx, s.DB, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, `
			INSERT INTO releases (product_id, version, notes_id, notes_en, status, created_by)
			VALUES ($1, $2, $3, $4, $5, $6) RETURNING id`,
			in.ProductID, in.Version, nullable(in.NotesID), nullable(in.NotesEN), in.Status, a.UserID).Scan(&id)
	})
	return id, uniqueVersion(err)
}

type lockedRelease struct {
	ProductID, Version, Status string
	Deployed                   bool
}

func lockRelease(ctx context.Context, tx pgx.Tx, a Actor, id string) (lockedRelease, error) {
	var l lockedRelease
	if !a.Internal {
		return l, ErrForbidden
	}
	if !isUUID(id) {
		return l, ErrReleaseNotFound
	}
	err := tx.QueryRow(ctx, `
		SELECT r.product_id, r.version, r.status, EXISTS (SELECT 1 FROM release_deployments d WHERE d.release_id = r.id)
		FROM releases r WHERE r.id = @id AND `+releaseVisible+` FOR UPDATE`,
		issueArgs(a, pgx.NamedArgs{"id": id})).Scan(&l.ProductID, &l.Version, &l.Status, &l.Deployed)
	if errors.Is(err, pgx.ErrNoRows) {
		err = ErrReleaseNotFound
	}
	return l, err
}

// UpdateRelease mengubah versi, catatan, dan status. Versi dan status tidak bisa diubah lagi setelah terpasang di PT mana pun.
func (s PgStore) UpdateRelease(ctx context.Context, a Actor, id string, in ReleaseInput) error {
	if err := validateRelease(&in); err != nil {
		return err
	}
	return pgx.BeginFunc(ctx, s.DB, func(tx pgx.Tx) error {
		l, err := lockRelease(ctx, tx, a, id)
		if err != nil {
			return err
		}
		if l.Deployed && (in.Version != l.Version || in.Status != "released") {
			return FieldErrors{"version": "Rilis sudah terpasang di PT. Versi dan status tidak bisa diubah lagi."}
		}
		_, err = tx.Exec(ctx, `
			UPDATE releases SET version = $2, notes_id = $3, notes_en = $4, status = $5, updated_at = now() WHERE id = $1`,
			id, in.Version, nullable(in.NotesID), nullable(in.NotesEN), in.Status)
		return uniqueVersion(err)
	})
}

// DeleteRelease: hanya rilis yang belum terpasang; tiketnya dilepas dari rilis.
func (s PgStore) DeleteRelease(ctx context.Context, a Actor, id string) error {
	return pgx.BeginFunc(ctx, s.DB, func(tx pgx.Tx) error {
		l, err := lockRelease(ctx, tx, a, id)
		if err != nil {
			return err
		}
		if l.Deployed {
			return FieldErrors{"release": "Rilis yang sudah terpasang tidak bisa dihapus"}
		}
		rows, err := tx.Query(ctx, `SELECT id FROM tickets WHERE release_id = $1 ORDER BY id FOR UPDATE`, id)
		if err != nil {
			return err
		}
		ids, err := pgx.CollectRows(rows, pgx.RowTo[string])
		if err != nil {
			return err
		}
		for _, tid := range ids {
			if err := setTicketRelease(ctx, tx, a.UserID, tid, ""); err != nil {
				return err
			}
		}
		if _, err := tx.Exec(ctx, `DELETE FROM releases WHERE id = $1`, id); err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `
			INSERT INTO audit_logs (actor_id, action, target_type, target_id, details)
			VALUES ($1, 'release.delete', 'release', $2, jsonb_build_object('version', $3::text))`, a.UserID, id, l.Version)
		return err
	})
}

// AddReleaseTicket memasukkan tiket ke rilis (dari halaman rilis).
func (s PgStore) AddReleaseTicket(ctx context.Context, a Actor, id, ticketNo string) error {
	return pgx.BeginFunc(ctx, s.DB, func(tx pgx.Tx) error {
		if _, err := lockRelease(ctx, tx, a, id); err != nil {
			return err
		}
		t, err := lockTicket(ctx, tx, a, strings.TrimSpace(ticketNo))
		if errors.Is(err, ErrNotFound) {
			return FieldErrors{"ticketNo": "Tiket tidak ditemukan"}
		}
		if err != nil {
			return err
		}
		return assignRelease(ctx, tx, a.UserID, t, id)
	})
}

// RemoveReleaseTicket melepas tiket dari rilis.
func (s PgStore) RemoveReleaseTicket(ctx context.Context, a Actor, id, ticketNo string) error {
	return pgx.BeginFunc(ctx, s.DB, func(tx pgx.Tx) error {
		if _, err := lockRelease(ctx, tx, a, id); err != nil {
			return err
		}
		t, err := lockTicket(ctx, tx, a, ticketNo)
		if err != nil {
			return err
		}
		var cur *string
		if err := tx.QueryRow(ctx, `SELECT release_id::text FROM tickets WHERE id = $1`, t.ID).Scan(&cur); err != nil {
			return err
		}
		if cur == nil || *cur != id {
			return ErrNotFound
		}
		return assignRelease(ctx, tx, a.UserID, t, "")
	})
}

// SetTicketRelease: dari detail tiket; releaseID kosong = lepas dari rilis.
func (s PgStore) SetTicketRelease(ctx context.Context, a Actor, ticketNo, releaseID string) error {
	if !a.Internal {
		return ErrForbidden
	}
	return pgx.BeginFunc(ctx, s.DB, func(tx pgx.Tx) error {
		t, err := lockTicket(ctx, tx, a, ticketNo)
		if err != nil {
			return err
		}
		if releaseID != "" {
			if _, err := lockRelease(ctx, tx, a, releaseID); errors.Is(err, ErrReleaseNotFound) {
				return FieldErrors{"releaseId": "Rilis tidak ditemukan"}
			} else if err != nil {
				return err
			}
		}
		return assignRelease(ctx, tx, a.UserID, t, releaseID)
	})
}

// assignRelease memeriksa aturan lalu mengisi tickets.release_id. Tiket yang sudah di production tidak bisa dipindah.
func assignRelease(ctx context.Context, tx pgx.Tx, actorID string, t locked, releaseID string) error {
	var cur *string
	var deployed, sameProduct bool
	if err := tx.QueryRow(ctx, `
		SELECT t.release_id::text, t.deployed_at IS NOT NULL,
		       $2::uuid IS NULL OR cp.product_id = (SELECT product_id FROM releases WHERE id = $2::uuid)
		FROM tickets t JOIN client_products cp ON cp.id = t.client_product_id WHERE t.id = $1`,
		t.ID, nullable(releaseID)).Scan(&cur, &deployed, &sameProduct); err != nil {
		return err
	}
	switch {
	case cur == nil && releaseID == "", cur != nil && *cur == releaseID:
		return nil
	case deployed:
		return FieldErrors{"ticketNo": "Tiket sudah terpasang di production lewat rilisnya, tidak bisa dipindah"}
	case !sameProduct:
		return FieldErrors{"ticketNo": "Tiket harus dari produk yang sama dengan rilis"}
	}
	return setTicketRelease(ctx, tx, actorID, t.ID, releaseID)
}

// setTicketRelease mengisi/mengosongkan tickets.release_id dan mencatat kejadian internal.
func setTicketRelease(ctx context.Context, tx pgx.Tx, actorID, ticketID, releaseID string) error {
	var oldVersion, newVersion *string
	if err := tx.QueryRow(ctx, `
		SELECT r.version, (SELECT version FROM releases WHERE id = $2::uuid)
		FROM tickets t LEFT JOIN releases r ON r.id = t.release_id WHERE t.id = $1`,
		ticketID, nullable(releaseID)).Scan(&oldVersion, &newVersion); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `UPDATE tickets SET release_id = $2, updated_at = now() WHERE id = $1`, ticketID, nullable(releaseID)); err != nil {
		return err
	}
	var old, nw map[string]any
	if oldVersion != nil {
		old = map[string]any{"version": *oldVersion}
	}
	if newVersion != nil {
		nw = map[string]any{"version": *newVersion}
	}
	return addEvent(ctx, tx, ticketID, actorID, "release_changed", old, nw, false)
}

type DeployResult struct {
	Tickets int `json:"tickets"`
}

// DeployRelease menandai rilis terpasang di production satu Produk Klien.
func (s PgStore) DeployRelease(ctx context.Context, a Actor, id, clientProductID string) (DeployResult, error) {
	var res DeployResult
	err := pgx.BeginFunc(ctx, s.DB, func(tx pgx.Tx) error {
		l, err := lockRelease(ctx, tx, a, id)
		if err != nil {
			return err
		}
		var orgID, product string
		if isUUID(clientProductID) {
			err = tx.QueryRow(ctx, `
				SELECT cp.organization_id, p.name FROM client_products cp JOIN products p ON p.id = cp.product_id
				WHERE cp.id = @cp AND cp.product_id = @product AND cp.id IN (SELECT visible_client_products(@actor))
				FOR UPDATE OF cp`,
				pgx.NamedArgs{"cp": clientProductID, "product": l.ProductID, "actor": a.UserID}).Scan(&orgID, &product)
		}
		if !isUUID(clientProductID) || errors.Is(err, pgx.ErrNoRows) {
			return FieldErrors{"clientProductId": "Pilih PT tempat rilis dipasang"}
		}
		if err != nil {
			return err
		}
		tag, err := tx.Exec(ctx, `
			INSERT INTO release_deployments (release_id, client_product_id, deployed_by) VALUES ($1, $2, $3)
			ON CONFLICT DO NOTHING`, id, clientProductID, a.UserID)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return FieldErrors{"clientProductId": "Rilis ini sudah terpasang di PT tersebut"}
		}
		if _, err := tx.Exec(ctx, `UPDATE releases SET status = 'released', updated_at = now() WHERE id = $1 AND status <> 'released'`, id); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE client_products SET installed_version = $2, updated_at = now() WHERE id = $1`,
			clientProductID, l.Version); err != nil {
			return err
		}
		rows, err := tx.Query(ctx, `
			UPDATE tickets SET deployed_at = now(), updated_at = now()
			WHERE release_id = $1 AND client_product_id = $2 AND deployed_at IS NULL
			RETURNING id::text, reporter_id::text`, id, clientProductID)
		if err != nil {
			return err
		}
		type tk struct {
			ID       string
			Reporter *string
		}
		list, err := pgx.CollectRows(rows, pgx.RowToStructByPos[tk])
		if err != nil {
			return err
		}
		users := []string{}
		for _, t := range list {
			if err := addEvent(ctx, tx, t.ID, a.UserID, "deployed", nil, map[string]any{"version": l.Version}, true); err != nil {
				return err
			}
			if t.Reporter != nil {
				users = append(users, *t.Reporter)
			}
		}
		res.Tickets = len(list)
		admins, err := tx.Query(ctx, `SELECT id::text FROM users WHERE organization_id = $1 AND client_role = 'admin' AND status = 'active'`, orgID)
		if err != nil {
			return err
		}
		adminIDs, err := pgx.CollectRows(admins, pgx.RowTo[string])
		if err != nil {
			return err
		}
		// Hanya user klien yang masih bisa melihat Produk Klien ini (pelapor internal tidak perlu kabar rilis).
		recipients := []string{}
		for _, u := range append(users, adminIDs...) {
			var ok bool
			if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM users WHERE id = $1 AND user_type = 'client')
				AND $2::uuid IN (SELECT visible_client_products($1))`, u, clientProductID).Scan(&ok); err != nil {
				return err
			}
			if ok {
				recipients = append(recipients, u)
			}
		}
		if err := notify.Direct(ctx, tx, notify.ReleaseDeployed, "", recipients, notify.Payload{
			Title: l.Version, Org: product, Href: "/produk/" + clientProductID,
		}); err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `
			INSERT INTO audit_logs (actor_id, organization_id, action, target_type, target_id, details)
			VALUES ($1, $2, 'release.deploy', 'release', $3, jsonb_build_object('version', $4::text, 'clientProductId', $5::text, 'tickets', $6::int))`,
			a.UserID, orgID, id, l.Version, clientProductID, len(list))
		return err
	})
	return res, err
}

// loadRelease mengisi d.Release. Klien hanya melihatnya setelah tiketnya terpasang di production.
func loadRelease(ctx context.Context, db DBTX, a Actor, d *Detail) error {
	var ref ReleaseRef
	err := db.QueryRow(ctx, `
		SELECT r.id, r.version, r.status, t.deployed_at FROM tickets t JOIN releases r ON r.id = t.release_id WHERE t.id = $1`, d.ID).
		Scan(&ref.ID, &ref.Version, &ref.Status, &ref.DeployedAt)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
	case err != nil:
		return err
	case a.Internal || ref.DeployedAt != nil:
		if !a.Internal {
			ref.ID, ref.Status = "", ""
		}
		d.Release = &ref
	}
	if a.Internal {
		d.Permissions.Release = true
	}
	return nil
}

// ReleaseOptions: rilis produk tiket ini yang belum terpasang di PT tiket (pilihan di detail tiket internal).
func (s PgStore) ReleaseOptions(ctx context.Context, a Actor, ticketNo string) ([]Option, error) {
	if !a.Internal {
		return nil, ErrForbidden
	}
	rows, err := s.DB.Query(ctx, `
		SELECT r.id, r.version FROM tickets t
		JOIN client_products cp ON cp.id = t.client_product_id
		JOIN releases r ON r.product_id = cp.product_id
		WHERE t.ticket_no = @no AND `+visible+`
		  AND NOT EXISTS (SELECT 1 FROM release_deployments d WHERE d.release_id = r.id AND d.client_product_id = cp.id)
		ORDER BY r.created_at DESC LIMIT 50`, pgx.NamedArgs{"no": ticketNo, "actor": a.UserID})
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[Option])
}

// ---------- changelog ----------

// ChangelogProduct: Produk Klien yang terlihat pembaca beserta rilis yang sudah terpasang di sana.
type ChangelogProduct struct {
	ClientProductID  string           `json:"clientProductId"`
	ProductName      string           `json:"productName"`
	OrgCode          string           `json:"orgCode"`
	OrgName          string           `json:"orgName"`
	InstalledVersion *string          `json:"installedVersion"`
	GoLiveDate       *string          `json:"goLiveDate"`
	ProductionURL    *string          `json:"productionUrl"`
	Releases         []ChangelogEntry `json:"releases"`
}

type ChangelogEntry struct {
	Version    string      `json:"version"`
	Notes      *string     `json:"notes"`
	DeployedAt time.Time   `json:"deployedAt"`
	Tickets    []TicketRef `json:"tickets"`
}

// Changelog: Produk Klien yang terlihat pembaca (atau satu, bila clientProductID diisi). Catatan rilis memakai
// bahasa lang, jatuh ke bahasa lain bila kosong. Tiket yang ditampilkan hanya tiket PT itu yang terlihat pembaca.
func (s PgStore) Changelog(ctx context.Context, a Actor, lang, clientProductID string) ([]ChangelogProduct, error) {
	args := pgx.NamedArgs{"actor": a.UserID}
	filter := ""
	if clientProductID != "" {
		if !isUUID(clientProductID) {
			return nil, ErrNotFound
		}
		filter = " AND cp.id = @cp"
		args["cp"] = clientProductID
	}
	rows, err := s.DB.Query(ctx, `
		SELECT cp.id, p.name, o.code, o.name, cp.installed_version, cp.go_live_date::text, cp.production_url
		FROM client_products cp
		JOIN products p ON p.id = cp.product_id
		JOIN organizations o ON o.id = cp.organization_id
		WHERE cp.id IN (SELECT visible_client_products(@actor))`+filter+`
		ORDER BY o.code, p.name`, args)
	if err != nil {
		return nil, err
	}
	out, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (ChangelogProduct, error) {
		var c ChangelogProduct
		err := r.Scan(&c.ClientProductID, &c.ProductName, &c.OrgCode, &c.OrgName, &c.InstalledVersion, &c.GoLiveDate, &c.ProductionURL)
		c.Releases = []ChangelogEntry{}
		return c, err
	})
	if err != nil {
		return nil, err
	}
	if clientProductID != "" && len(out) == 0 {
		return nil, ErrNotFound
	}
	primary, fallback := "r.notes_id", "r.notes_en"
	if i18n.Norm(lang) == i18n.EN {
		primary, fallback = fallback, primary
	}
	for i := range out {
		rows, err := s.DB.Query(ctx, `
			SELECT r.id, r.version, COALESCE(NULLIF(`+primary+`, ''), `+fallback+`), d.deployed_at
			FROM release_deployments d JOIN releases r ON r.id = d.release_id
			WHERE d.client_product_id = $1
			ORDER BY d.deployed_at DESC LIMIT 100`, out[i].ClientProductID)
		if err != nil {
			return nil, err
		}
		type rel struct {
			ID      string
			Version string
			Notes   *string
			At      time.Time
		}
		list, err := pgx.CollectRows(rows, pgx.RowToStructByPos[rel])
		if err != nil {
			return nil, err
		}
		for _, r := range list {
			trows, err := s.DB.Query(ctx, `
				SELECT t.ticket_no, t.title, t.status FROM tickets t
				WHERE t.release_id = @rel AND t.client_product_id = @cp AND `+visible+` ORDER BY t.created_at`,
				pgx.NamedArgs{"rel": r.ID, "cp": out[i].ClientProductID, "actor": a.UserID})
			if err != nil {
				return nil, err
			}
			tickets, err := pgx.CollectRows(trows, pgx.RowToStructByPos[TicketRef])
			if err != nil {
				return nil, err
			}
			out[i].Releases = append(out[i].Releases, ChangelogEntry{Version: r.Version, Notes: r.Notes, DeployedAt: r.At, Tickets: tickets})
		}
	}
	return out, nil
}

// ---------- handler ----------

func (h *Handler) mountReleases(app *fiber.App) {
	g := app.Group("/releases", h.RequireSession)
	g.Get("/", h.listReleases)
	g.Post("/", h.createRelease)
	g.Get("/:id", h.getRelease)
	g.Put("/:id", h.updateRelease)
	g.Delete("/:id", h.deleteRelease)
	g.Post("/:id/tickets", h.addReleaseTicket)
	g.Delete("/:id/tickets/:no", h.removeReleaseTicket)
	g.Post("/:id/deploy", h.deployRelease)
	app.Get("/changelog", h.RequireSession, h.changelog)
}

func (h *Handler) failRelease(c *fiber.Ctx, err error) error {
	if errors.Is(err, ErrReleaseNotFound) {
		return fiber.NewError(fiber.StatusNotFound, "Rilis tidak ditemukan")
	}
	return h.fail(c, err)
}

func (h *Handler) listReleases(c *fiber.Ctx) error {
	a := h.actor(c)
	list, err := h.Ext.ListReleases(c.UserContext(), a,
		ReleaseFilter{Status: c.Query("status"), ProductID: c.Query("productId"), Q: c.Query("q")})
	if err != nil {
		return h.failRelease(c, err)
	}
	products, err := h.Ext.ReleaseProducts(c.UserContext(), a)
	if err != nil {
		return h.failRelease(c, err)
	}
	return noStore(c).JSON(fiber.Map{"items": list, "products": products})
}

func (h *Handler) getRelease(c *fiber.Ctx) error {
	d, err := h.Ext.GetRelease(c.UserContext(), h.actor(c), c.Params("id"))
	if err != nil {
		return h.failRelease(c, err)
	}
	return noStore(c).JSON(d)
}

func (h *Handler) createRelease(c *fiber.Ctx) error {
	var in ReleaseInput
	if err := c.BodyParser(&in); err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "Format data tidak dikenali")
	}
	id, err := h.Ext.CreateRelease(c.UserContext(), h.actor(c), in)
	if err != nil {
		return h.failRelease(c, err)
	}
	return c.Status(fiber.StatusCreated).JSON(fiber.Map{"id": id})
}

func (h *Handler) updateRelease(c *fiber.Ctx) error {
	var in ReleaseInput
	if err := c.BodyParser(&in); err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "Format data tidak dikenali")
	}
	if err := h.Ext.UpdateRelease(c.UserContext(), h.actor(c), c.Params("id"), in); err != nil {
		return h.failRelease(c, err)
	}
	return c.SendStatus(fiber.StatusNoContent)
}

func (h *Handler) deleteRelease(c *fiber.Ctx) error {
	if err := h.Ext.DeleteRelease(c.UserContext(), h.actor(c), c.Params("id")); err != nil {
		return h.failRelease(c, err)
	}
	return c.SendStatus(fiber.StatusNoContent)
}

func (h *Handler) addReleaseTicket(c *fiber.Ctx) error {
	var in struct {
		TicketNo string `json:"ticketNo"`
	}
	if err := c.BodyParser(&in); err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "Format data tidak dikenali")
	}
	if err := h.Ext.AddReleaseTicket(c.UserContext(), h.actor(c), c.Params("id"), in.TicketNo); err != nil {
		return h.failRelease(c, err)
	}
	return c.SendStatus(fiber.StatusNoContent)
}

func (h *Handler) removeReleaseTicket(c *fiber.Ctx) error {
	if err := h.Ext.RemoveReleaseTicket(c.UserContext(), h.actor(c), c.Params("id"), c.Params("no")); err != nil {
		return h.failRelease(c, err)
	}
	return c.SendStatus(fiber.StatusNoContent)
}

func (h *Handler) deployRelease(c *fiber.Ctx) error {
	var in struct {
		ClientProductID string `json:"clientProductId"`
	}
	if err := c.BodyParser(&in); err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "Format data tidak dikenali")
	}
	res, err := h.Ext.DeployRelease(c.UserContext(), h.actor(c), c.Params("id"), in.ClientProductID)
	if err != nil {
		return h.failRelease(c, err)
	}
	return c.JSON(res)
}

func (h *Handler) ticketRelease(c *fiber.Ctx) error {
	var in struct {
		ReleaseID string `json:"releaseId"`
	}
	if err := c.BodyParser(&in); err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "Format data tidak dikenali")
	}
	if err := h.Ext.SetTicketRelease(c.UserContext(), h.actor(c), c.Params("no"), in.ReleaseID); err != nil {
		return h.failRelease(c, err)
	}
	return c.SendStatus(fiber.StatusNoContent)
}

func (h *Handler) ticketReleaseOptions(c *fiber.Ctx) error {
	list, err := h.Ext.ReleaseOptions(c.UserContext(), h.actor(c), c.Params("no"))
	if err != nil {
		return h.fail(c, err)
	}
	return noStore(c).JSON(fiber.Map{"items": list})
}

func (h *Handler) changelog(c *fiber.Ctx) error {
	list, err := h.Ext.Changelog(c.UserContext(), h.actor(c), i18n.FromCtx(c), c.Query("clientProductId"))
	if errors.Is(err, ErrNotFound) {
		return fiber.NewError(fiber.StatusNotFound, "Produk tidak ditemukan")
	}
	if err != nil {
		return err
	}
	return noStore(c).JSON(fiber.Map{"items": list})
}
