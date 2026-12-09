package db

// Tes integrasi aturan skema. Butuh TEST_DATABASE_URL yang sudah dimigrasi
// (go run ./cmd/migrate up dengan DATABASE_URL = TEST_DATABASE_URL); dilewati bila kosong.
// Setiap tes berjalan dalam transaksi yang di-rollback, jadi database tetap bersih.

import (
	"context"
	"errors"
	"os"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/joho/godotenv"
)

func testTx(t *testing.T) pgx.Tx {
	t.Helper()
	_ = godotenv.Load("../../.env")
	url := os.Getenv("TEST_DATABASE_URL")
	if url == "" {
		t.Skip("TEST_DATABASE_URL kosong, tes integrasi dilewati")
	}
	ctx := context.Background()
	pool, err := Open(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = tx.Rollback(context.Background()) })
	return tx
}

func pgCode(err error) string {
	var pe *pgconn.PgError
	if errors.As(err, &pe) {
		return pe.Code
	}
	return ""
}

// savepoint menjalankan fn dan mengembalikan error-nya tanpa membatalkan transaksi tes.
func savepoint(t *testing.T, tx pgx.Tx, fn func(pgx.Tx) error) error {
	t.Helper()
	ctx := context.Background()
	sp, err := tx.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	err = fn(sp)
	_ = sp.Rollback(ctx)
	return err
}

func seedOrg(t *testing.T, tx pgx.Tx, code string) (orgID, cpID string) {
	t.Helper()
	ctx := context.Background()
	if err := tx.QueryRow(ctx, `INSERT INTO organizations (code, name) VALUES ($1, $1) RETURNING id`, code).Scan(&orgID); err != nil {
		t.Fatal(err)
	}
	var productID string
	if err := tx.QueryRow(ctx, `INSERT INTO products (name, slug, kind) VALUES ('Kasir', lower($1) || '-kasir', 'own') RETURNING id`, code).Scan(&productID); err != nil {
		t.Fatal(err)
	}
	if err := tx.QueryRow(ctx, `INSERT INTO client_products (organization_id, product_id) VALUES ($1, $2) RETURNING id`, orgID, productID).Scan(&cpID); err != nil {
		t.Fatal(err)
	}
	return orgID, cpID
}

func TestNomorTiketPerPT(t *testing.T) {
	tx := testTx(t)
	ctx := context.Background()
	orgA, _ := seedOrg(t, tx, "TSA")
	orgB, _ := seedOrg(t, tx, "TSB")

	next := func(org string) (string, int) {
		var code string
		var n int
		if err := tx.QueryRow(ctx, `UPDATE organizations SET ticket_seq = ticket_seq + 1 WHERE id = $1 RETURNING code, ticket_seq`, org).Scan(&code, &n); err != nil {
			t.Fatal(err)
		}
		return code, n
	}
	if _, n := next(orgA); n != 1 {
		t.Fatalf("tiket pertama PT A = %d, mau 1", n)
	}
	if _, n := next(orgA); n != 2 {
		t.Fatalf("tiket kedua PT A = %d, mau 2", n)
	}
	if _, n := next(orgB); n != 1 {
		t.Fatalf("tiket pertama PT B = %d, mau 1 (penomoran harus terpisah per PT)", n)
	}
}

func TestUserHarusKonsistenDenganTipenya(t *testing.T) {
	tx := testTx(t)
	orgID, _ := seedOrg(t, tx, "TSU")
	err := savepoint(t, tx, func(sp pgx.Tx) error {
		_, err := sp.Exec(context.Background(),
			`INSERT INTO users (email, name, user_type, client_role) VALUES ('x@contoh.id', 'X', 'client', 'admin')`)
		return err
	})
	if pgCode(err) != "23514" {
		t.Fatalf("klien tanpa organisasi harus ditolak CHECK, dapat %v", err)
	}
	if err := savepoint(t, tx, func(sp pgx.Tx) error {
		_, err := sp.Exec(context.Background(),
			`INSERT INTO users (email, name, user_type, organization_id, client_role) VALUES ('y@contoh.id', 'Y', 'client', $1, 'admin')`, orgID)
		return err
	}); err != nil {
		t.Fatalf("klien yang valid ditolak: %v", err)
	}
}

func TestKontrakTidakBolehTumpangTindih(t *testing.T) {
	tx := testTx(t)
	ctx := context.Background()
	_, cpID := seedOrg(t, tx, "TSK")
	if _, err := tx.Exec(ctx, `INSERT INTO contracts (client_product_id, kind, starts_on, ends_on) VALUES ($1, 'maintenance', '2026-01-01', '2026-12-31')`, cpID); err != nil {
		t.Fatal(err)
	}
	err := savepoint(t, tx, func(sp pgx.Tx) error {
		_, err := sp.Exec(ctx, `INSERT INTO contracts (client_product_id, kind, starts_on, ends_on) VALUES ($1, 'maintenance', '2026-12-01', '2027-11-30')`, cpID)
		return err
	})
	if pgCode(err) != "23P01" {
		t.Fatalf("kontrak tumpang tindih harus ditolak (exclusion), dapat %v", err)
	}
	if err := savepoint(t, tx, func(sp pgx.Tx) error {
		_, err := sp.Exec(ctx, `INSERT INTO contracts (client_product_id, kind, starts_on, ends_on) VALUES ($1, 'maintenance', '2027-01-01', '2027-12-31')`, cpID)
		return err
	}); err != nil {
		t.Fatalf("kontrak lanjutan yang tidak tumpang tindih ditolak: %v", err)
	}
	err = savepoint(t, tx, func(sp pgx.Tx) error {
		_, err := sp.Exec(ctx, `INSERT INTO contracts (client_product_id, kind, starts_on, ends_on, revision_mode) VALUES ($1, 'maintenance', '2028-01-01', '2028-12-31', 'quota')`, cpID)
		return err
	})
	if pgCode(err) != "23514" {
		t.Fatalf("mode kuota tanpa unit/jumlah harus ditolak, dapat %v", err)
	}
}

func TestAuditLogHanyaBolehDitambah(t *testing.T) {
	tx := testTx(t)
	ctx := context.Background()
	var id string
	if err := tx.QueryRow(ctx, `INSERT INTO audit_logs (action) VALUES ('tes') RETURNING id`).Scan(&id); err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{`UPDATE audit_logs SET action = 'ubah' WHERE id = $1`, `DELETE FROM audit_logs WHERE id = $1`} {
		err := savepoint(t, tx, func(sp pgx.Tx) error {
			_, err := sp.Exec(ctx, q, id)
			return err
		})
		if err == nil {
			t.Fatalf("%q seharusnya ditolak", q)
		}
	}
}

func TestNomorTiketUnikPerPT(t *testing.T) {
	tx := testTx(t)
	ctx := context.Background()
	orgID, cpID := seedOrg(t, tx, "TST")
	ins := `INSERT INTO tickets (organization_id, client_product_id, number, ticket_no, type, title, reporter_label)
	        VALUES ($1, $2, $3, $4, 'bug', 'Judul tes', 'tes')`
	if _, err := tx.Exec(ctx, ins, orgID, cpID, 1, "TST-0001"); err != nil {
		t.Fatal(err)
	}
	err := savepoint(t, tx, func(sp pgx.Tx) error {
		_, err := sp.Exec(ctx, ins, orgID, cpID, 1, "TST-0001B")
		return err
	})
	if pgCode(err) != "23505" {
		t.Fatalf("nomor tiket ganda dalam satu PT harus ditolak, dapat %v", err)
	}
	err = savepoint(t, tx, func(sp pgx.Tx) error {
		_, err := sp.Exec(ctx, `UPDATE tickets SET status = 'resolved' WHERE organization_id = $1`, orgID)
		return err
	})
	if pgCode(err) != "23514" {
		t.Fatalf("tiket selesai tanpa alasan penutupan harus ditolak, dapat %v", err)
	}
}
