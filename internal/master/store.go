package master

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"helpdesk-api/internal/auth"
)

// Store: semua operasi data induk. actorID dipakai untuk audit log; izin Super Admin diperiksa di handler.
type Store interface {
	ResendInvite(ctx context.Context, actorID, onlyOrg, userType, id string) error
	ListOrgs(ctx context.Context) ([]OrgSummary, error)
	GetOrg(ctx context.Context, id string) (*OrgDetail, error)
	CreateOrg(ctx context.Context, actorID string, in OrgInput) (string, error)
	UpdateOrg(ctx context.Context, actorID, id string, in OrgInput) error
	AddClientProduct(ctx context.Context, actorID, orgID string, in ClientProductInput) error
	UpdateClientProduct(ctx context.Context, actorID, id string, in ClientProductInput) error
	CreateUser(ctx context.Context, actorID, orgID string, in UserInput) error
	UpdateUser(ctx context.Context, actorID, id string, in UserInput) error
	ListProducts(ctx context.Context) ([]Product, error)
	CreateProduct(ctx context.Context, actorID string, in ProductInput) (string, error)
	UpdateProduct(ctx context.Context, actorID, id string, in ProductInput) error
	ListTeam(ctx context.Context, actorID string) ([]TeamMember, error)
	CreateTeamMember(ctx context.Context, actorID string, in TeamInput) (string, error)
	UpdateTeamMember(ctx context.Context, actorID, id string, in TeamInput) error
	GrantAccess(ctx context.Context, actorID string, in AccessInput) error
	RevokeAccess(ctx context.Context, actorID, id string) error
}

type DBTX interface {
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
	Begin(ctx context.Context) (pgx.Tx, error)
}

type PgStore struct{ DB DBTX }

func nullable(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

// uniqueViolation mengembalikan nama constraint bila err adalah pelanggaran UNIQUE.
func uniqueViolation(err error) string {
	var pe *pgconn.PgError
	if errors.As(err, &pe) && pe.Code == "23505" {
		return pe.ConstraintName
	}
	return ""
}

func audit(ctx context.Context, tx pgx.Tx, actorID string, orgID *string, action, targetType, targetID string, details map[string]any) error {
	if details == nil {
		details = map[string]any{}
	}
	b, _ := json.Marshal(details)
	_, err := tx.Exec(ctx, `
		INSERT INTO audit_logs (actor_id, organization_id, action, target_type, target_id, details)
		VALUES ($1, $2, $3, $4, $5, $6)`, actorID, orgID, action, targetType, targetID, b)
	return err
}

// ---------- PT ----------

const orgSummaryCols = `
	o.id, o.code, o.name, o.status, o.max_users,
	(SELECT count(*) FROM users u WHERE u.organization_id = o.id AND u.status <> 'inactive'),
	(SELECT count(*) FROM client_products cp WHERE cp.organization_id = o.id AND cp.status = 'active'),
	(SELECT count(*) FROM tickets t WHERE t.organization_id = o.id AND t.status NOT IN ('resolved', 'cancelled')),
	o.created_at`

func scanOrgSummary(r pgx.Row, extra ...any) (OrgSummary, error) {
	var o OrgSummary
	err := r.Scan(append([]any{&o.ID, &o.Code, &o.Name, &o.Status, &o.MaxUsers, &o.UserCount, &o.Products, &o.OpenTickets, &o.CreatedAt}, extra...)...)
	return o, err
}

func (s PgStore) ListOrgs(ctx context.Context) ([]OrgSummary, error) {
	rows, err := s.DB.Query(ctx, `SELECT `+orgSummaryCols+` FROM organizations o ORDER BY o.code`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (OrgSummary, error) { return scanOrgSummary(r) })
}

func (s PgStore) GetOrg(ctx context.Context, id string) (*OrgDetail, error) {
	if !isUUID(id) {
		return nil, ErrNotFound
	}
	var d OrgDetail
	sum, err := scanOrgSummary(s.DB.QueryRow(ctx, `SELECT `+orgSummaryCols+`,
			o.address, o.email::text, o.phone, o.notes, o.allowed_email_domains, o.ticket_seq > 0
		FROM organizations o WHERE o.id = $1`, id),
		&d.Address, &d.Email, &d.Phone, &d.Notes, &d.AllowedEmailDomains, &d.CodeLocked)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	d.OrgSummary = sum

	rows, err := s.DB.Query(ctx, `
		SELECT cp.id, p.id, p.name, p.kind, cp.production_url, cp.staging_url, cp.installed_version,
		       to_char(cp.go_live_date, 'YYYY-MM-DD'), cp.status,
		       (SELECT count(*) FROM tickets t WHERE t.client_product_id = cp.id AND t.status NOT IN ('resolved', 'cancelled'))
		FROM client_products cp JOIN products p ON p.id = cp.product_id
		WHERE cp.organization_id = $1
		ORDER BY cp.status, p.name`, id)
	if err != nil {
		return nil, err
	}
	d.ClientProducts, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (ClientProduct, error) {
		var c ClientProduct
		err := r.Scan(&c.ID, &c.ProductID, &c.ProductName, &c.ProductKind, &c.ProductionURL, &c.StagingURL,
			&c.InstalledVersion, &c.GoLiveDate, &c.Status, &c.OpenTickets)
		return c, err
	})
	if err != nil {
		return nil, err
	}
	contracts, err := contractsByClientProduct(ctx, s.DB, id)
	if err != nil {
		return nil, err
	}
	for i := range d.ClientProducts {
		d.ClientProducts[i].Contracts = contracts[d.ClientProducts[i].ID]
		if d.ClientProducts[i].Contracts == nil {
			d.ClientProducts[i].Contracts = []Contract{}
		}
	}
	rows, _ = s.DB.Query(ctx, `SELECT id, name FROM sla_policies ORDER BY name`)
	d.SLAPolicies, err = pgx.CollectRows(rows, pgx.RowToStructByPos[NamedOption])
	if err != nil {
		return nil, err
	}

	rows, err = s.DB.Query(ctx, `
		SELECT u.id, u.name, u.email::text, u.client_role, u.status, u.last_login_at, u.google_sub IS NOT NULL,
		       coalesce(array_agg(upa.client_product_id::text ORDER BY upa.client_product_id) FILTER (WHERE upa.client_product_id IS NOT NULL), '{}')
		FROM users u LEFT JOIN user_product_access upa ON upa.user_id = u.id
		WHERE u.organization_id = $1
		GROUP BY u.id
		ORDER BY u.status = 'inactive', CASE u.client_role WHEN 'admin' THEN 0 WHEN 'member' THEN 1 ELSE 2 END, u.name`, id)
	if err != nil {
		return nil, err
	}
	d.Users, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (OrgUser, error) {
		var u OrgUser
		err := r.Scan(&u.ID, &u.Name, &u.Email, &u.Role, &u.Status, &u.LastLoginAt, &u.EmailLocked, &u.ProductIDs)
		return u, err
	})
	if err != nil {
		return nil, err
	}

	// Produk yang masih bisa dipasang: belum terpasang, tidak diarsipkan, dan custom hanya milik PT ini.
	rows, err = s.DB.Query(ctx, `
		SELECT p.id, p.name, p.kind FROM products p
		WHERE p.archived_at IS NULL
		  AND (p.kind = 'own' OR p.owner_organization_id = $1)
		  AND NOT EXISTS (SELECT 1 FROM client_products cp WHERE cp.organization_id = $1 AND cp.product_id = p.id)
		ORDER BY p.name`, id)
	if err != nil {
		return nil, err
	}
	d.AvailableProducts, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (ProductOption, error) {
		var p ProductOption
		err := r.Scan(&p.ID, &p.Name, &p.Kind)
		return p, err
	})
	if err != nil {
		return nil, err
	}
	if d.DeveloperAccess, err = listGrants(ctx, s.DB, `o.id = $1`, id); err != nil {
		return nil, err
	}
	if d.Developers, err = listDevelopers(ctx, s.DB); err != nil {
		return nil, err
	}
	return &d, nil
}

func (s PgStore) CreateOrg(ctx context.Context, actorID string, in OrgInput) (string, error) {
	in.Normalize()
	if err := in.Validate(false); err != nil {
		return "", err
	}
	var id string
	err := pgx.BeginFunc(ctx, s.DB, func(tx pgx.Tx) error {
		err := tx.QueryRow(ctx, `
			INSERT INTO organizations (code, name, address, email, phone, notes, max_users, allowed_email_domains)
			VALUES ($1, $2, $3, ($4::text)::citext, $5, $6, $7, $8) RETURNING id`,
			in.Code, in.Name, nullable(in.Address), nullable(in.Email), nullable(in.Phone), nullable(in.Notes),
			in.MaxUsers, in.AllowedEmailDomains).Scan(&id)
		if uniqueViolation(err) != "" {
			return FieldErrors{"code": "Kode " + in.Code + " sudah dipakai PT lain"}
		}
		if err != nil {
			return err
		}
		if err := audit(ctx, tx, actorID, &id, "org.create", "organization", id, map[string]any{"code": in.Code, "name": in.Name}); err != nil {
			return err
		}
		if in.FirstAdmin != nil {
			if err := createUser(ctx, tx, actorID, id, *in.FirstAdmin); err != nil {
				var fe FieldErrors
				if errors.As(err, &fe) {
					prefixed := FieldErrors{}
					for k, v := range fe {
						prefixed["firstAdmin."+k] = v
					}
					return prefixed
				}
				return err
			}
		}
		return nil
	})
	return id, err
}

type lockedOrg struct {
	code       string
	ticketSeq  int
	maxUsers   *int
	domains    []string
	activeUser int
}

// lockOrg mengunci baris PT supaya hitungan akun/Admin tidak balapan dengan perubahan lain.
func lockOrg(ctx context.Context, tx pgx.Tx, id string) (lockedOrg, error) {
	var o lockedOrg
	if !isUUID(id) {
		return o, ErrNotFound
	}
	err := tx.QueryRow(ctx, `
		SELECT code, ticket_seq, max_users, allowed_email_domains,
		       (SELECT count(*) FROM users u WHERE u.organization_id = o.id AND u.status <> 'inactive')
		FROM organizations o WHERE id = $1 FOR UPDATE`, id).Scan(&o.code, &o.ticketSeq, &o.maxUsers, &o.domains, &o.activeUser)
	if errors.Is(err, pgx.ErrNoRows) {
		return o, ErrNotFound
	}
	return o, err
}

func (s PgStore) UpdateOrg(ctx context.Context, actorID, id string, in OrgInput) error {
	in.Normalize()
	in.FirstAdmin = nil
	if err := in.Validate(true); err != nil {
		return err
	}
	return pgx.BeginFunc(ctx, s.DB, func(tx pgx.Tx) error {
		o, err := lockOrg(ctx, tx, id)
		if err != nil {
			return err
		}
		if in.Code != o.code && o.ticketSeq > 0 {
			return FieldErrors{"code": "Kode tidak bisa diubah karena PT sudah punya tiket"}
		}
		if in.MaxUsers != nil && *in.MaxUsers < o.activeUser {
			return FieldErrors{"maxUsers": fmt.Sprintf("Saat ini sudah ada %d akun aktif", o.activeUser)}
		}
		_, err = tx.Exec(ctx, `
			UPDATE organizations SET code = $2, name = $3, address = $4, email = ($5::text)::citext, phone = $6, notes = $7,
			       max_users = $8, allowed_email_domains = $9, status = $10, updated_at = now()
			WHERE id = $1`,
			id, in.Code, in.Name, nullable(in.Address), nullable(in.Email), nullable(in.Phone), nullable(in.Notes),
			in.MaxUsers, in.AllowedEmailDomains, in.Status)
		if uniqueViolation(err) != "" {
			return FieldErrors{"code": "Kode " + in.Code + " sudah dipakai PT lain"}
		}
		if err != nil {
			return err
		}
		return audit(ctx, tx, actorID, &id, "org.update", "organization", id, map[string]any{"code": in.Code, "status": in.Status})
	})
}

// ---------- Produk Klien ----------

func (s PgStore) AddClientProduct(ctx context.Context, actorID, orgID string, in ClientProductInput) error {
	in.Normalize()
	if err := in.Validate(false); err != nil {
		return err
	}
	return pgx.BeginFunc(ctx, s.DB, func(tx pgx.Tx) error {
		if _, err := lockOrg(ctx, tx, orgID); err != nil {
			return err
		}
		var kind string
		var owner *string
		err := tx.QueryRow(ctx, `SELECT kind, owner_organization_id::text FROM products WHERE id = $1 AND archived_at IS NULL`, in.ProductID).Scan(&kind, &owner)
		if errors.Is(err, pgx.ErrNoRows) {
			return FieldErrors{"productId": "Produk tidak ada atau sudah diarsipkan"}
		}
		if err != nil {
			return err
		}
		if kind == "custom" && (owner == nil || *owner != orgID) {
			return FieldErrors{"productId": "Produk custom hanya bisa dipasang di PT pemiliknya"}
		}
		var id string
		err = tx.QueryRow(ctx, `
			INSERT INTO client_products (organization_id, product_id, production_url, staging_url, installed_version, go_live_date)
			VALUES ($1, $2, $3, $4, $5, NULLIF($6, '')::date) RETURNING id`,
			orgID, in.ProductID, nullable(in.ProductionURL), nullable(in.StagingURL), nullable(in.InstalledVersion), in.GoLiveDate).Scan(&id)
		if uniqueViolation(err) != "" {
			return FieldErrors{"productId": "Produk ini sudah terpasang di PT ini"}
		}
		if err != nil {
			return err
		}
		return audit(ctx, tx, actorID, &orgID, "client_product.create", "client_product", id, map[string]any{"productId": in.ProductID})
	})
}

func (s PgStore) UpdateClientProduct(ctx context.Context, actorID, id string, in ClientProductInput) error {
	in.Normalize()
	if err := in.Validate(true); err != nil {
		return err
	}
	if !isUUID(id) {
		return ErrNotFound
	}
	return pgx.BeginFunc(ctx, s.DB, func(tx pgx.Tx) error {
		var orgID string
		err := tx.QueryRow(ctx, `
			UPDATE client_products SET production_url = $2, staging_url = $3, installed_version = $4,
			       go_live_date = NULLIF($5, '')::date, status = $6, updated_at = now()
			WHERE id = $1 RETURNING organization_id`,
			id, nullable(in.ProductionURL), nullable(in.StagingURL), nullable(in.InstalledVersion), in.GoLiveDate, in.Status).Scan(&orgID)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		return audit(ctx, tx, actorID, &orgID, "client_product.update", "client_product", id, map[string]any{"status": in.Status})
	})
}

// ---------- akun klien ----------

func (s PgStore) CreateUser(ctx context.Context, actorID, orgID string, in UserInput) error {
	in.Normalize()
	if err := in.Validate(false); err != nil {
		return err
	}
	return pgx.BeginFunc(ctx, s.DB, func(tx pgx.Tx) error { return createUser(ctx, tx, actorID, orgID, in) })
}

// createUser membuat akun klien berstatus "invited". Dipakai juga saat membuat PT dengan Admin pertama.
func createUser(ctx context.Context, tx pgx.Tx, actorID, orgID string, in UserInput) error {
	o, err := lockOrg(ctx, tx, orgID)
	if err != nil {
		return err
	}
	if e := checkAccountRules(ctx, tx, orgID, o, "", in, true); e != nil {
		return e
	}
	var id string
	err = tx.QueryRow(ctx, `
		INSERT INTO users (email, name, user_type, organization_id, client_role, status, created_by)
		VALUES (($1::text)::citext, $2, 'client', $3, $4, 'invited', $5) RETURNING id`,
		in.Email, in.Name, orgID, in.Role, actorID).Scan(&id)
	if uniqueViolation(err) != "" {
		return FieldErrors{"email": "Email ini sudah terdaftar"}
	}
	if err != nil {
		return err
	}
	if err := setProductAccess(ctx, tx, actorID, orgID, id, in); err != nil {
		return err
	}
	if err := auth.Invite(ctx, tx, id, actorID, 0); err != nil {
		return err
	}
	return audit(ctx, tx, actorID, &orgID, "user.create", "user", id, map[string]any{"email": in.Email, "role": in.Role})
}

// checkAccountRules: domain email, batas akun per PT, maksimal 2 Admin, dan PT tidak boleh kehilangan Admin terakhir.
// userID kosong = akun baru. becomesActive = akun dihitung (status bukan inactive) setelah perubahan.
func checkAccountRules(ctx context.Context, tx pgx.Tx, orgID string, o lockedOrg, userID string, in UserInput, becomesActive bool) error {
	if len(o.domains) > 0 && !emailInDomains(in.Email, o.domains) {
		return FieldErrors{"email": "Email harus memakai domain " + strings.Join(o.domains, ", ")}
	}
	var wasActive, wasAdmin bool
	if userID != "" {
		if err := tx.QueryRow(ctx, `SELECT status <> 'inactive', client_role = 'admin' FROM users WHERE id = $1`, userID).Scan(&wasActive, &wasAdmin); err != nil {
			return err
		}
	}
	if becomesActive && !wasActive && o.maxUsers != nil && o.activeUser >= *o.maxUsers {
		return FieldErrors{"form": fmt.Sprintf("Batas akun PT ini (%d) sudah tercapai. Nonaktifkan akun lain atau naikkan batasnya.", *o.maxUsers)}
	}
	var otherAdmins int
	if err := tx.QueryRow(ctx, `
		SELECT count(*) FROM users
		WHERE organization_id = $1 AND client_role = 'admin' AND status <> 'inactive' AND id::text <> $2`, orgID, userID).Scan(&otherAdmins); err != nil {
		return err
	}
	isAdmin := in.Role == "admin" && becomesActive
	if isAdmin && otherAdmins >= MaxAdmins {
		return FieldErrors{"role": fmt.Sprintf("PT ini sudah punya %d Admin Klien (batas maksimal)", MaxAdmins)}
	}
	if wasAdmin && wasActive && !isAdmin && otherAdmins == 0 {
		return FieldErrors{"role": "Ini Admin terakhir PT. Jadikan pengguna lain Admin dulu."}
	}
	return nil
}

// setProductAccess mengganti daftar Produk Klien yang boleh dilihat Anggota/Pemantau. Admin otomatis semua produk.
func setProductAccess(ctx context.Context, tx pgx.Tx, actorID, orgID, userID string, in UserInput) error {
	if _, err := tx.Exec(ctx, `DELETE FROM user_product_access WHERE user_id = $1`, userID); err != nil {
		return err
	}
	if in.Role == "admin" || len(in.ProductIDs) == 0 {
		return nil
	}
	tag, err := tx.Exec(ctx, `
		INSERT INTO user_product_access (user_id, client_product_id, granted_by)
		SELECT $1, cp.id, $3 FROM client_products cp
		WHERE cp.organization_id = $2 AND cp.id::text = ANY($4::text[])`, userID, orgID, actorID, in.ProductIDs)
	if err != nil {
		return err
	}
	if int(tag.RowsAffected()) != len(in.ProductIDs) {
		return FieldErrors{"productIds": "Ada produk yang bukan milik PT ini"}
	}
	return nil
}

func (s PgStore) UpdateUser(ctx context.Context, actorID, id string, in UserInput) error {
	return s.updateUser(ctx, actorID, "", id, in)
}

// updateUser mengubah akun klien. onlyOrg terisi = pemanggil Admin Klien, akun harus milik PT itu.
func (s PgStore) updateUser(ctx context.Context, actorID, onlyOrg, id string, in UserInput) error {
	in.Normalize()
	if err := in.Validate(true); err != nil {
		return err
	}
	if !isUUID(id) {
		return ErrNotFound
	}
	return pgx.BeginFunc(ctx, s.DB, func(tx pgx.Tx) error {
		var orgID, oldEmail, oldStatus string
		var hasGoogle bool
		err := tx.QueryRow(ctx, `
			SELECT organization_id, email::text, status, google_sub IS NOT NULL
			FROM users WHERE id = $1 AND user_type = 'client'`, id).Scan(&orgID, &oldEmail, &oldStatus, &hasGoogle)
		if errors.Is(err, pgx.ErrNoRows) || (err == nil && onlyOrg != "" && orgID != onlyOrg) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		o, err := lockOrg(ctx, tx, orgID)
		if err != nil {
			return err
		}
		if hasGoogle && in.Email != oldEmail {
			return FieldErrors{"email": "Email tidak bisa diubah karena akun sudah terhubung ke Google"}
		}
		active := in.Status == "active"
		if err := checkAccountRules(ctx, tx, orgID, o, id, in, active); err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `
			UPDATE users SET name = $2, email = ($3::text)::citext, client_role = $4, updated_at = now(),
			       status = CASE
			           WHEN NOT $5 THEN 'inactive'
			           WHEN status = 'inactive' THEN CASE WHEN last_login_at IS NULL THEN 'invited' ELSE 'active' END
			           ELSE status END,
			       deactivated_at = CASE WHEN $5 THEN NULL WHEN status = 'inactive' THEN deactivated_at ELSE now() END,
			       deactivated_by = CASE WHEN $5 THEN NULL WHEN status = 'inactive' THEN deactivated_by ELSE $6::uuid END
			WHERE id = $1`, id, in.Name, in.Email, in.Role, active, actorID)
		if uniqueViolation(err) != "" {
			return FieldErrors{"email": "Email ini sudah terdaftar"}
		}
		if err != nil {
			return err
		}
		if !active {
			// Menonaktifkan akun langsung mencabut semua sesinya (PRD: Aturan akun klien no. 7).
			if _, err := tx.Exec(ctx, `UPDATE sessions SET revoked_at = now() WHERE user_id = $1 AND revoked_at IS NULL`, id); err != nil {
				return err
			}
		}
		if err := setProductAccess(ctx, tx, actorID, orgID, id, in); err != nil {
			return err
		}
		if err := syncInvitation(ctx, tx, actorID, id, oldEmail, oldStatus); err != nil {
			return err
		}
		action := "user.update"
		if !active && oldStatus != "inactive" {
			action = "user.deactivate"
		} else if active && oldStatus == "inactive" {
			action = "user.reactivate"
		}
		return audit(ctx, tx, actorID, &orgID, action, "user", id, map[string]any{"role": in.Role, "status": in.Status})
	})
}

// ---------- produk ----------

func (s PgStore) ListProducts(ctx context.Context) ([]Product, error) {
	rows, err := s.DB.Query(ctx, `
		SELECT p.id, p.name, p.slug, p.kind, o.id, o.code, o.name, p.description, p.archived_at IS NOT NULL,
		       (SELECT count(*) FROM client_products cp WHERE cp.product_id = p.id AND cp.status = 'active'),
		       p.created_at
		FROM products p LEFT JOIN organizations o ON o.id = p.owner_organization_id
		ORDER BY p.archived_at IS NOT NULL, p.name`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (Product, error) {
		var p Product
		var oid, ocode, oname *string
		err := r.Scan(&p.ID, &p.Name, &p.Slug, &p.Kind, &oid, &ocode, &oname, &p.Description, &p.Archived, &p.OrgCount, &p.CreatedAt)
		if oid != nil {
			p.OwnerOrg = &OrgRef{ID: *oid, Code: *ocode, Name: *oname}
		}
		return p, err
	})
}

func (s PgStore) CreateProduct(ctx context.Context, actorID string, in ProductInput) (string, error) {
	in.Normalize()
	if err := in.Validate(false); err != nil {
		return "", err
	}
	var id string
	err := pgx.BeginFunc(ctx, s.DB, func(tx pgx.Tx) error {
		if in.Kind == "custom" {
			var ok bool
			if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM organizations WHERE id = $1)`, in.OwnerOrganizationID).Scan(&ok); err != nil {
				return err
			}
			if !ok {
				return FieldErrors{"ownerOrganizationId": "PT tidak ditemukan"}
			}
		}
		err := tx.QueryRow(ctx, `
			INSERT INTO products (name, slug, kind, owner_organization_id, description)
			VALUES ($1, $2, $3, $4, $5) RETURNING id`,
			in.Name, in.Slug, in.Kind, nullable(in.OwnerOrganizationID), nullable(in.Description)).Scan(&id)
		if uniqueViolation(err) != "" {
			return FieldErrors{"slug": "Slug " + in.Slug + " sudah dipakai produk lain"}
		}
		if err != nil {
			return err
		}
		return audit(ctx, tx, actorID, nullable(in.OwnerOrganizationID), "product.create", "product", id, map[string]any{"name": in.Name, "kind": in.Kind})
	})
	return id, err
}

func (s PgStore) UpdateProduct(ctx context.Context, actorID, id string, in ProductInput) error {
	in.Normalize()
	if err := in.Validate(true); err != nil {
		return err
	}
	if !isUUID(id) {
		return ErrNotFound
	}
	return pgx.BeginFunc(ctx, s.DB, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `
			UPDATE products SET name = $2, slug = $3, description = $4, updated_at = now(),
			       archived_at = CASE WHEN $5 THEN coalesce(archived_at, now()) ELSE NULL END
			WHERE id = $1`, id, in.Name, in.Slug, nullable(in.Description), in.Archived)
		if uniqueViolation(err) != "" {
			return FieldErrors{"slug": "Slug " + in.Slug + " sudah dipakai produk lain"}
		}
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return ErrNotFound
		}
		return audit(ctx, tx, actorID, nil, "product.update", "product", id, map[string]any{"name": in.Name, "archived": in.Archived})
	})
}
