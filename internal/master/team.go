package master

// Tim internal (Super Admin dan Developer) serta akses developer ke PT atau Produk Klien.
// PRD: "Akses Developer" — developer diberi akses per PT (semua produknya) atau per Produk Klien,
// dan akses bisa dicabut kapan saja. Riwayat akses tetap tersimpan (revoked_at).

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"

	"helpdesk-api/internal/auth"
)

var InternalRoles = []string{"super_admin", "developer"}

type TeamInput struct {
	Name   string `json:"name"`
	Email  string `json:"email"`
	Role   string `json:"role"`
	Status string `json:"status"` // hanya saat ubah: active | inactive
}

func (in *TeamInput) Normalize() {
	in.Name = strings.TrimSpace(in.Name)
	in.Email = strings.ToLower(strings.TrimSpace(in.Email))
}

func (in TeamInput) Validate(update bool) error {
	e := FieldErrors{}
	if n := utf8.RuneCountInString(in.Name); n < 2 || n > 100 {
		e["name"] = "Nama 2–100 karakter"
	}
	if !validEmail(in.Email) {
		e["email"] = "Email tidak valid"
	}
	if !slices.Contains(InternalRoles, in.Role) {
		e["role"] = "Pilih peran"
	}
	if update && in.Status != "active" && in.Status != "inactive" {
		e["status"] = "Status tidak dikenal"
	}
	return e.orNil()
}

type AccessInput struct {
	UserID          string `json:"userId"`
	OrganizationID  string `json:"organizationId"`
	ClientProductID string `json:"clientProductId"`
}

func (in AccessInput) Validate() error {
	e := FieldErrors{}
	if !isUUID(in.UserID) {
		e["userId"] = "Pilih developer"
	}
	switch {
	case in.OrganizationID != "" && in.ClientProductID != "":
		e["scope"] = "Pilih seluruh PT atau satu produk, tidak keduanya"
	case in.OrganizationID == "" && in.ClientProductID == "":
		e["scope"] = "Pilih PT atau produk"
	case in.OrganizationID != "" && !isUUID(in.OrganizationID), in.ClientProductID != "" && !isUUID(in.ClientProductID):
		e["scope"] = "PT atau produk tidak dikenal"
	}
	return e.orNil()
}

// AccessGrant: satu baris akses aktif. Scope "organization" = semua produk PT, "product" = satu Produk Klien.
type AccessGrant struct {
	ID              string    `json:"id"`
	Scope           string    `json:"scope"`
	OrganizationID  string    `json:"organizationId"`
	OrgCode         string    `json:"orgCode"`
	OrgName         string    `json:"orgName"`
	ClientProductID *string   `json:"clientProductId"`
	ProductName     *string   `json:"productName"`
	UserID          string    `json:"userId"`
	UserName        string    `json:"userName"`
	UserEmail       string    `json:"userEmail"`
	UserStatus      string    `json:"userStatus"`
	GrantedAt       time.Time `json:"grantedAt"`
}

type TeamMember struct {
	ID          string        `json:"id"`
	Name        string        `json:"name"`
	Email       string        `json:"email"`
	Role        string        `json:"role"`
	Status      string        `json:"status"`
	LastLoginAt *time.Time    `json:"lastLoginAt"`
	EmailLocked bool          `json:"emailLocked"`
	IsSelf      bool          `json:"isSelf"`
	OpenTickets int           `json:"openTickets"`
	Access      []AccessGrant `json:"access"`
}

// DeveloperOption: developer yang bisa diberi akses (belum nonaktif).
type DeveloperOption struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Email  string `json:"email"`
	Status string `json:"status"`
}

const grantSelect = `
	SELECT ia.id, CASE WHEN ia.organization_id IS NOT NULL THEN 'organization' ELSE 'product' END,
	       o.id, o.code, o.name, cp.id, p.name, u.id, u.name, u.email::text, u.status, ia.created_at
	FROM internal_access ia
	LEFT JOIN client_products cp ON cp.id = ia.client_product_id
	LEFT JOIN products p ON p.id = cp.product_id
	JOIN organizations o ON o.id = coalesce(ia.organization_id, cp.organization_id)
	JOIN users u ON u.id = ia.user_id
	WHERE ia.revoked_at IS NULL AND `

const grantOrder = ` ORDER BY u.name, o.code, ia.organization_id IS NULL, p.name`

func listGrants(ctx context.Context, db DBTX, where string, args ...any) ([]AccessGrant, error) {
	rows, err := db.Query(ctx, grantSelect+where+grantOrder, args...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (AccessGrant, error) {
		var g AccessGrant
		err := r.Scan(&g.ID, &g.Scope, &g.OrganizationID, &g.OrgCode, &g.OrgName, &g.ClientProductID, &g.ProductName,
			&g.UserID, &g.UserName, &g.UserEmail, &g.UserStatus, &g.GrantedAt)
		return g, err
	})
}

func listDevelopers(ctx context.Context, db DBTX) ([]DeveloperOption, error) {
	rows, err := db.Query(ctx, `
		SELECT id, name, email::text, status FROM users
		WHERE user_type = 'internal' AND internal_role = 'developer' AND status <> 'inactive'
		ORDER BY name`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (DeveloperOption, error) {
		var d DeveloperOption
		err := r.Scan(&d.ID, &d.Name, &d.Email, &d.Status)
		return d, err
	})
}

func (s PgStore) ListTeam(ctx context.Context, actorID string) ([]TeamMember, error) {
	rows, err := s.DB.Query(ctx, `
		SELECT u.id, u.name, u.email::text, u.internal_role, u.status, u.last_login_at, u.google_sub IS NOT NULL,
		       u.id::text = $1,
		       (SELECT count(*) FROM tickets t WHERE t.assignee_id = u.id AND t.status NOT IN ('resolved', 'cancelled'))
		FROM users u WHERE u.user_type = 'internal'
		ORDER BY u.status = 'inactive', u.internal_role <> 'super_admin', u.name`, actorID)
	if err != nil {
		return nil, err
	}
	team, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (TeamMember, error) {
		var m TeamMember
		err := r.Scan(&m.ID, &m.Name, &m.Email, &m.Role, &m.Status, &m.LastLoginAt, &m.EmailLocked, &m.IsSelf, &m.OpenTickets)
		m.Access = []AccessGrant{}
		return m, err
	})
	if err != nil {
		return nil, err
	}
	grants, err := listGrants(ctx, s.DB, `u.user_type = 'internal'`)
	if err != nil {
		return nil, err
	}
	idx := map[string]int{}
	for i, m := range team {
		idx[m.ID] = i
	}
	for _, g := range grants {
		if i, ok := idx[g.UserID]; ok {
			team[i].Access = append(team[i].Access, g)
		}
	}
	return team, nil
}

func (s PgStore) CreateTeamMember(ctx context.Context, actorID string, in TeamInput) (string, error) {
	in.Normalize()
	if err := in.Validate(false); err != nil {
		return "", err
	}
	var id string
	err := pgx.BeginFunc(ctx, s.DB, func(tx pgx.Tx) error {
		err := tx.QueryRow(ctx, `
			INSERT INTO users (email, name, user_type, internal_role, status, created_by)
			VALUES (($1::text)::citext, $2, 'internal', $3, 'invited', $4) RETURNING id`,
			in.Email, in.Name, in.Role, actorID).Scan(&id)
		if uniqueViolation(err) != "" {
			return FieldErrors{"email": "Email ini sudah terdaftar"}
		}
		if err != nil {
			return err
		}
		if err := auth.Invite(ctx, tx, id, actorID, 0); err != nil {
			return err
		}
		return audit(ctx, tx, actorID, nil, "team.create", "user", id, map[string]any{"email": in.Email, "role": in.Role})
	})
	return id, err
}

func (s PgStore) UpdateTeamMember(ctx context.Context, actorID, id string, in TeamInput) error {
	in.Normalize()
	if err := in.Validate(true); err != nil {
		return err
	}
	if !isUUID(id) {
		return ErrNotFound
	}
	return pgx.BeginFunc(ctx, s.DB, func(tx pgx.Tx) error {
		// Kunci semua baris Super Admin supaya dua perubahan bersamaan tidak menghapus Super Admin terakhir.
		if _, err := tx.Exec(ctx, `SELECT id FROM users WHERE user_type = 'internal' AND internal_role = 'super_admin' FOR UPDATE`); err != nil {
			return err
		}
		var oldEmail, oldRole, oldStatus string
		var hasGoogle bool
		err := tx.QueryRow(ctx, `
			SELECT email::text, internal_role, status, google_sub IS NOT NULL
			FROM users WHERE id = $1 AND user_type = 'internal' FOR UPDATE`, id).Scan(&oldEmail, &oldRole, &oldStatus, &hasGoogle)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		active := in.Status == "active"
		e := FieldErrors{}
		if hasGoogle && in.Email != oldEmail {
			e["email"] = "Email tidak bisa diubah karena akun sudah terhubung ke Google"
		}
		if id == actorID && in.Role != oldRole {
			e["role"] = "Anda tidak bisa mengubah peran akun sendiri"
		}
		if id == actorID && !active {
			e["status"] = "Anda tidak bisa menonaktifkan akun sendiri"
		}
		if oldRole == "super_admin" && oldStatus != "inactive" && (in.Role != "super_admin" || !active) {
			var others int
			if err := tx.QueryRow(ctx, `
				SELECT count(*) FROM users
				WHERE user_type = 'internal' AND internal_role = 'super_admin' AND status <> 'inactive' AND id <> $1`, id).Scan(&others); err != nil {
				return err
			}
			if others == 0 {
				e["role"] = "Ini Super Admin terakhir. Jadikan akun lain Super Admin dulu."
			}
		}
		if err := e.orNil(); err != nil {
			return err
		}

		_, err = tx.Exec(ctx, `
			UPDATE users SET name = $2, email = ($3::text)::citext, internal_role = $4, updated_at = now(),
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
			if _, err := tx.Exec(ctx, `UPDATE sessions SET revoked_at = now() WHERE user_id = $1 AND revoked_at IS NULL`, id); err != nil {
				return err
			}
		}
		if in.Role == "super_admin" && oldRole != "super_admin" {
			// Super Admin melihat semua PT tanpa baris akses; penugasan lama dicabut supaya tidak muncul lagi bila diturunkan.
			if _, err := tx.Exec(ctx, `UPDATE internal_access SET revoked_at = now() WHERE user_id = $1 AND revoked_at IS NULL`, id); err != nil {
				return err
			}
		}
		if err := releaseTickets(ctx, tx, actorID, id); err != nil {
			return err
		}
		if err := syncInvitation(ctx, tx, actorID, id, oldEmail, oldStatus); err != nil {
			return err
		}
		action := "team.update"
		if !active && oldStatus != "inactive" {
			action = "team.deactivate"
		} else if active && oldStatus == "inactive" {
			action = "team.reactivate"
		}
		return audit(ctx, tx, actorID, nil, action, "user", id, map[string]any{"role": in.Role, "status": in.Status})
	})
}

// releaseTickets melepas assign tiket terbuka yang tidak lagi bisa dilihat user ini
// (akses dicabut, akun dinonaktifkan, atau peran diturunkan), dan mencatatnya di riwayat tiket.
func releaseTickets(ctx context.Context, tx pgx.Tx, actorID, userID string) error {
	_, err := tx.Exec(ctx, `
		WITH released AS (
			UPDATE tickets t SET assignee_id = NULL, updated_at = now()
			WHERE t.assignee_id = $1 AND t.status NOT IN ('resolved', 'cancelled')
			  AND t.client_product_id NOT IN (SELECT visible_client_products($1))
			RETURNING t.id)
		INSERT INTO ticket_events (ticket_id, actor_id, event_type, old_value, new_value, visible_to_client)
		SELECT id, $2, 'assigned', jsonb_build_object('assigneeId', $1::text), jsonb_build_object('assigneeId', NULL), false
		FROM released`, userID, actorID)
	return err
}

func (s PgStore) GrantAccess(ctx context.Context, actorID string, in AccessInput) error {
	if err := in.Validate(); err != nil {
		return err
	}
	return pgx.BeginFunc(ctx, s.DB, func(tx pgx.Tx) error {
		var role, status string
		err := tx.QueryRow(ctx, `SELECT internal_role, status FROM users WHERE id = $1 AND user_type = 'internal' FOR UPDATE`,
			in.UserID).Scan(&role, &status)
		if errors.Is(err, pgx.ErrNoRows) {
			return FieldErrors{"userId": "Developer tidak dikenal"}
		}
		if err != nil {
			return err
		}
		if role != "developer" {
			return FieldErrors{"userId": "Super Admin sudah melihat semua PT tanpa perlu akses"}
		}
		if status == "inactive" {
			return FieldErrors{"userId": "Akun developer ini nonaktif"}
		}

		// PT tujuan: langsung, atau PT pemilik Produk Klien.
		var orgID string
		if in.OrganizationID != "" {
			err = tx.QueryRow(ctx, `SELECT id FROM organizations WHERE id = $1`, in.OrganizationID).Scan(&orgID)
		} else {
			err = tx.QueryRow(ctx, `SELECT organization_id FROM client_products WHERE id = $1`, in.ClientProductID).Scan(&orgID)
		}
		if errors.Is(err, pgx.ErrNoRows) {
			return FieldErrors{"scope": "PT atau produk tidak ditemukan"}
		}
		if err != nil {
			return err
		}

		var hasOrg, hasProduct bool
		if err := tx.QueryRow(ctx, `
			SELECT EXISTS (SELECT 1 FROM internal_access WHERE user_id = $1 AND organization_id = $2 AND revoked_at IS NULL),
			       EXISTS (SELECT 1 FROM internal_access WHERE user_id = $1 AND client_product_id::text = $3 AND revoked_at IS NULL)`,
			in.UserID, orgID, in.ClientProductID).Scan(&hasOrg, &hasProduct); err != nil {
			return err
		}
		if hasOrg {
			return FieldErrors{"scope": "Developer ini sudah punya akses ke seluruh PT ini"}
		}
		if hasProduct {
			return FieldErrors{"scope": "Developer ini sudah punya akses ke produk ini"}
		}

		details := map[string]any{"userId": in.UserID}
		if in.OrganizationID != "" {
			// Akses seluruh PT menggantikan akses per produk di PT yang sama.
			if _, err := tx.Exec(ctx, `
				UPDATE internal_access ia SET revoked_at = now()
				FROM client_products cp
				WHERE cp.id = ia.client_product_id AND cp.organization_id = $2 AND ia.user_id = $1 AND ia.revoked_at IS NULL`,
				in.UserID, orgID); err != nil {
				return err
			}
			details["scope"] = "organization"
		} else {
			details["scope"] = "product"
			details["clientProductId"] = in.ClientProductID
		}
		var id string
		if err := tx.QueryRow(ctx, `
			INSERT INTO internal_access (user_id, organization_id, client_product_id, granted_by)
			VALUES ($1, $2, $3, $4) RETURNING id`,
			in.UserID, nullable(in.OrganizationID), nullable(in.ClientProductID), actorID).Scan(&id); err != nil {
			return err
		}
		return audit(ctx, tx, actorID, &orgID, "access.grant", "internal_access", id, details)
	})
}

func (s PgStore) RevokeAccess(ctx context.Context, actorID, id string) error {
	if !isUUID(id) {
		return ErrNotFound
	}
	return pgx.BeginFunc(ctx, s.DB, func(tx pgx.Tx) error {
		var userID, orgID string
		err := tx.QueryRow(ctx, `
			UPDATE internal_access ia SET revoked_at = now()
			WHERE ia.id = $1 AND ia.revoked_at IS NULL
			RETURNING ia.user_id,
			          coalesce(ia.organization_id, (SELECT cp.organization_id FROM client_products cp WHERE cp.id = ia.client_product_id))`,
			id).Scan(&userID, &orgID)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if err := releaseTickets(ctx, tx, actorID, userID); err != nil {
			return err
		}
		return audit(ctx, tx, actorID, &orgID, "access.revoke", "internal_access", id, map[string]any{"userId": userID})
	})
}
