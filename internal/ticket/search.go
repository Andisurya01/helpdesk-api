package ticket

// Pencarian cepat Ctrl+K (PRD: Pencarian dan navigasi): nomor tiket, judul, isi, nama PT, produk.
// Sama seperti daftar tiket, semuanya dibatasi visible_client_products, dan klien hanya mencari
// di balasan publik (catatan internal tidak ikut dicari).

import (
	"context"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

const searchLimit = 8

type SearchResult struct {
	Tickets  []SearchTicket  `json:"tickets"`
	Products []SearchProduct `json:"products"`
	Orgs     []ProductOrgID  `json:"orgs"`
	Articles []SearchArticle `json:"articles"`
}

type SearchTicket struct {
	TicketNo    string    `json:"ticketNo"`
	Title       string    `json:"title"`
	Status      string    `json:"status"`
	ProductName string    `json:"productName"`
	OrgCode     string    `json:"orgCode"`
	UpdatedAt   time.Time `json:"updatedAt"`
	// Match: di mana kata ditemukan (no | title | body), supaya UI bisa menjelaskan hasilnya.
	Match string `json:"match"`
}

type SearchProduct struct {
	ClientProductID string `json:"clientProductId"`
	Name            string `json:"name"`
	OrgCode         string `json:"orgCode"`
	OrgName         string `json:"orgName"`
}

func (s PgStore) Search(ctx context.Context, a Actor, q string) (*SearchResult, error) {
	res := SearchResult{Tickets: []SearchTicket{}, Products: []SearchProduct{}, Orgs: []ProductOrgID{}}
	q = strings.TrimSpace(q)
	if len([]rune(q)) < 2 {
		return &res, nil
	}
	if len(q) > 100 {
		q = q[:100]
	}
	args := pgx.NamedArgs{"actor": a.UserID, "q": escapeLike(q), "internal": a.Internal, "limit": searchLimit}

	rows, err := s.DB.Query(ctx, `
		SELECT t.ticket_no, t.title, t.status, p.name, o.code, t.updated_at,
			CASE WHEN t.ticket_no ILIKE @q || '%' THEN 'no'
			     WHEN t.title ILIKE '%' || @q || '%' THEN 'title'
			     ELSE 'body' END
		FROM tickets t
		JOIN client_products cp ON cp.id = t.client_product_id
		JOIN products p ON p.id = cp.product_id
		JOIN organizations o ON o.id = t.organization_id
		WHERE `+visible+` AND (
			t.ticket_no ILIKE @q || '%'
			OR t.ticket_no ILIKE '%-' || @q
			OR t.title ILIKE '%' || @q || '%'
			OR t.description ILIKE '%' || @q || '%'
			OR EXISTS (
				SELECT 1 FROM ticket_messages m
				WHERE m.ticket_id = t.id AND m.deleted_at IS NULL
				  AND (@internal OR m.visibility = 'public')
				  AND m.body ILIKE '%' || @q || '%'))
		ORDER BY (t.ticket_no ILIKE @q || '%' OR t.ticket_no ILIKE '%-' || @q) DESC,
		         (t.title ILIKE '%' || @q || '%') DESC,
		         t.status IN ('resolved', 'cancelled'),
		         t.updated_at DESC
		LIMIT @limit`, args)
	if err != nil {
		return nil, err
	}
	if res.Tickets, err = pgx.CollectRows(rows, pgx.RowToStructByPos[SearchTicket]); err != nil {
		return nil, err
	}

	if !a.Internal {
		// Klien: cukup tiket dan produknya sendiri.
		rows, err = s.DB.Query(ctx, `
			SELECT cp.id::text, p.name, o.code, o.name
			FROM client_products cp
			JOIN products p ON p.id = cp.product_id
			JOIN organizations o ON o.id = cp.organization_id
			WHERE cp.id IN (SELECT visible_client_products(@actor)) AND cp.status = 'active' AND p.archived_at IS NULL
			  AND p.name ILIKE '%' || @q || '%'
			ORDER BY p.name LIMIT @limit`, args)
	} else {
		rows, err = s.DB.Query(ctx, `
			SELECT cp.id::text, p.name, o.code, o.name
			FROM client_products cp
			JOIN products p ON p.id = cp.product_id
			JOIN organizations o ON o.id = cp.organization_id
			WHERE cp.id IN (SELECT visible_client_products(@actor)) AND cp.status = 'active' AND p.archived_at IS NULL
			  AND (p.name ILIKE '%' || @q || '%' OR o.name ILIKE '%' || @q || '%' OR o.code ILIKE @q || '%')
			ORDER BY (o.code ILIKE @q) DESC, o.code, p.name LIMIT @limit`, args)
	}
	if err != nil {
		return nil, err
	}
	if res.Products, err = pgx.CollectRows(rows, pgx.RowToStructByPos[SearchProduct]); err != nil {
		return nil, err
	}

	// Halaman PT hanya untuk Super Admin; developer memakai hasil produk (membuka Inbox tersaring).
	if a.Internal && a.InternalRole == "super_admin" {
		rows, err = s.DB.Query(ctx, `
			SELECT o.id::text, o.code, o.name FROM organizations o
			WHERE o.name ILIKE '%' || @q || '%' OR o.code ILIKE @q || '%'
			ORDER BY (o.code ILIKE @q) DESC, o.code LIMIT @limit`, args)
		if err != nil {
			return nil, err
		}
		if res.Orgs, err = pgx.CollectRows(rows, pgx.RowToStructByPos[ProductOrgID]); err != nil {
			return nil, err
		}
	}
	return &res, nil
}
