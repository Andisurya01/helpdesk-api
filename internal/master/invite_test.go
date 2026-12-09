package master

import (
	"context"
	"errors"
	"testing"

	"github.com/jackc/pgx/v5"
)

// openInvites: jumlah undangan terbuka (belum dipakai, belum dibatalkan) dan email undangan yang diantrekan.
func openInvites(t *testing.T, tx pgx.Tx, email string) (open, queued int) {
	t.Helper()
	ctx := context.Background()
	if err := tx.QueryRow(ctx, `
		SELECT count(*) FROM invitations i JOIN users u ON u.id = i.user_id
		WHERE u.email = ($1::text)::citext AND i.accepted_at IS NULL AND i.revoked_at IS NULL`, email).Scan(&open); err != nil {
		t.Fatal(err)
	}
	if err := tx.QueryRow(ctx, `
		SELECT count(*) FROM jobs WHERE kind = 'email.invitation' AND payload->>'to' = $1`, email).Scan(&queued); err != nil {
		t.Fatal(err)
	}
	return
}

func TestUndanganAkun(t *testing.T) {
	tx := testTx(t)
	ctx := context.Background()
	st := PgStore{DB: tx}
	sa := superAdmin(t, tx)

	orgA, err := st.CreateOrg(ctx, sa, OrgInput{Code: "UA", Name: "PT Undang A",
		FirstAdmin: &UserInput{Name: "Admin UA", Email: "admin@ua.id"}})
	if err != nil {
		t.Fatal(err)
	}
	orgB, _ := st.CreateOrg(ctx, sa, OrgInput{Code: "UB", Name: "PT Undang B",
		FirstAdmin: &UserInput{Name: "Admin UB", Email: "admin@ub.id"}})

	// Membuat akun (termasuk Admin pertama PT) langsung mengirim undangan.
	if o, q := openInvites(t, tx, "admin@ua.id"); o != 1 || q != 1 {
		t.Fatalf("Admin pertama: mau 1 undangan dan 1 email, dapat %d dan %d", o, q)
	}
	var org, token string
	if err := tx.QueryRow(ctx, `SELECT payload->>'org', payload->>'token' FROM jobs WHERE payload->>'to' = 'admin@ua.id'`).Scan(&org, &token); err != nil {
		t.Fatal(err)
	}
	if org != "PT Undang A" || len(token) < 40 {
		t.Fatalf("isi email undangan salah: org=%q token=%d karakter", org, len(token))
	}
	var adminA, adminB string
	_ = tx.QueryRow(ctx, `SELECT id FROM users WHERE email = 'admin@ua.id'`).Scan(&adminA)
	_ = tx.QueryRow(ctx, `SELECT id FROM users WHERE email = 'admin@ub.id'`).Scan(&adminB)

	// Kirim ulang langsung ditolak (jeda 1 menit); setelah jeda, undangan lama dibatalkan dan yang baru dikirim.
	field(t, st.ResendInvite(ctx, sa, "", "client", adminA), "form")
	if _, err := tx.Exec(ctx, `UPDATE invitations SET created_at = created_at - interval '2 minutes'`); err != nil {
		t.Fatal(err)
	}
	if err := st.ResendInvite(ctx, sa, "", "client", adminA); err != nil {
		t.Fatal(err)
	}
	if o, q := openInvites(t, tx, "admin@ua.id"); o != 1 || q != 2 {
		t.Fatalf("setelah kirim ulang: mau 1 undangan terbuka dan 2 email, dapat %d dan %d", o, q)
	}

	// Admin Klien hanya bisa mengirim ulang untuk akun PT-nya; akun internal lewat jalur klien tidak ditemukan.
	if err := st.ResendInvite(ctx, adminA, orgA, "client", adminB); !errors.Is(err, ErrNotFound) {
		t.Fatalf("mau ErrNotFound untuk akun PT lain, dapat %v", err)
	}
	if err := st.ResendInvite(ctx, sa, "", "client", sa); !errors.Is(err, ErrNotFound) {
		t.Fatalf("mau ErrNotFound untuk akun internal di jalur klien, dapat %v", err)
	}
	_ = orgB

	// Ganti email akun yang belum masuk: undangan dikirim ke email baru.
	if err := st.CreateUser(ctx, sa, orgA, UserInput{Name: "Anggota UA", Email: "salah@ua.id", Role: "member"}); err != nil {
		t.Fatal(err)
	}
	var member string
	_ = tx.QueryRow(ctx, `SELECT id FROM users WHERE email = 'salah@ua.id'`).Scan(&member)
	if err := st.UpdateUser(ctx, sa, member, UserInput{Name: "Anggota UA", Email: "benar@ua.id", Role: "member", Status: "active"}); err != nil {
		t.Fatal(err)
	}
	if o, q := openInvites(t, tx, "benar@ua.id"); o != 1 || q != 1 {
		t.Fatalf("email baru: mau 1 undangan dan 1 email, dapat %d dan %d", o, q)
	}

	// Nonaktifkan = undangan dibatalkan; aktifkan kembali (belum pernah masuk) = undangan baru.
	if err := st.UpdateUser(ctx, sa, member, UserInput{Name: "Anggota UA", Email: "benar@ua.id", Role: "member", Status: "inactive"}); err != nil {
		t.Fatal(err)
	}
	if o, _ := openInvites(t, tx, "benar@ua.id"); o != 0 {
		t.Fatalf("akun nonaktif masih punya %d undangan terbuka", o)
	}
	field(t, st.ResendInvite(ctx, sa, "", "client", member), "form")
	if err := st.UpdateUser(ctx, sa, member, UserInput{Name: "Anggota UA", Email: "benar@ua.id", Role: "member", Status: "active"}); err != nil {
		t.Fatal(err)
	}
	if o, q := openInvites(t, tx, "benar@ua.id"); o != 1 || q != 2 {
		t.Fatalf("aktif kembali: mau 1 undangan terbuka dan 2 email, dapat %d dan %d", o, q)
	}

	// Anggota tim internal juga diundang.
	if _, err := st.CreateTeamMember(ctx, sa, TeamInput{Name: "Dev Undang", Email: "dev@undang.id", Role: "developer"}); err != nil {
		t.Fatal(err)
	}
	if o, q := openInvites(t, tx, "dev@undang.id"); o != 1 || q != 1 {
		t.Fatalf("anggota tim: mau 1 undangan dan 1 email, dapat %d dan %d", o, q)
	}
	var org2 string
	_ = tx.QueryRow(ctx, `SELECT payload->>'org' FROM jobs WHERE payload->>'to' = 'dev@undang.id'`).Scan(&org2)
	if org2 != "" {
		t.Fatalf("undangan internal tidak boleh menyebut PT, dapat %q", org2)
	}
}
