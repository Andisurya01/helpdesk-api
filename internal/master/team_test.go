package master

import (
	"context"
	"errors"
	"testing"
)

// Tim internal dan akses developer: buat akun, beri akses PT/produk, cabut, dan aturan Super Admin terakhir.
func TestTimDanAksesDeveloper(t *testing.T) {
	tx := testTx(t)
	ctx := context.Background()
	st := PgStore{DB: tx}
	sa := superAdmin(t, tx)

	orgID, err := st.CreateOrg(ctx, sa, OrgInput{Code: "TD", Name: "PT Tes Dev"})
	if err != nil {
		t.Fatal(err)
	}
	prod, err := st.CreateProduct(ctx, sa, ProductInput{Name: "Produk Tes Dev", Kind: "own"})
	if err != nil {
		t.Fatal(err)
	}
	prod2, err := st.CreateProduct(ctx, sa, ProductInput{Name: "Produk Tes Dev Dua", Kind: "own"})
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{prod, prod2} {
		if err := st.AddClientProduct(ctx, sa, orgID, ClientProductInput{ProductID: p}); err != nil {
			t.Fatal(err)
		}
	}
	d, _ := st.GetOrg(ctx, orgID)
	cp1, cp2 := d.ClientProducts[0].ID, d.ClientProducts[1].ID

	// Akun internal baru berstatus invited; email unik di semua akun.
	dev, err := st.CreateTeamMember(ctx, sa, TeamInput{Name: "Dev Satu", Email: " Dev1@Tes.id ", Role: "developer"})
	if err != nil {
		t.Fatal(err)
	}
	_, err = st.CreateTeamMember(ctx, sa, TeamInput{Name: "Kembar", Email: "dev1@tes.id", Role: "developer"})
	field(t, err, "email")
	_, err = st.CreateTeamMember(ctx, sa, TeamInput{Name: "X", Email: "bukan-email", Role: "tamu"})
	field(t, err, "role")

	// Akses per produk, lalu duplikat ditolak.
	if err := st.GrantAccess(ctx, sa, AccessInput{UserID: dev, ClientProductID: cp1}); err != nil {
		t.Fatal(err)
	}
	field(t, st.GrantAccess(ctx, sa, AccessInput{UserID: dev, ClientProductID: cp1}), "scope")
	field(t, st.GrantAccess(ctx, sa, AccessInput{UserID: dev}), "scope")
	field(t, st.GrantAccess(ctx, sa, AccessInput{UserID: sa, OrganizationID: orgID}), "userId")

	// Developer harus aktif untuk bisa di-assign: set aktif seperti sudah pernah login.
	if _, err := tx.Exec(ctx, `UPDATE users SET status = 'active', last_login_at = now() WHERE id = $1`, dev); err != nil {
		t.Fatal(err)
	}
	var ticketID string
	if err := tx.QueryRow(ctx, `
		INSERT INTO tickets (organization_id, client_product_id, number, ticket_no, type, title, assignee_id, source, reporter_id)
		VALUES ($1, $2, 1, 'TD-0001', 'question', 'Tiket tes akses', $3, 'internal', $4) RETURNING id`, orgID, cp1, dev, sa).Scan(&ticketID); err != nil {
		t.Fatal(err)
	}

	// Akses seluruh PT menggantikan akses per produk; akses produk di PT itu lalu ditolak.
	if err := st.GrantAccess(ctx, sa, AccessInput{UserID: dev, OrganizationID: orgID}); err != nil {
		t.Fatal(err)
	}
	field(t, st.GrantAccess(ctx, sa, AccessInput{UserID: dev, ClientProductID: cp2}), "scope")
	d, _ = st.GetOrg(ctx, orgID)
	if len(d.DeveloperAccess) != 1 || d.DeveloperAccess[0].Scope != "organization" {
		t.Fatalf("akses PT mau 1 baris organization, dapat %+v", d.DeveloperAccess)
	}
	if len(d.Developers) != 1 || d.Developers[0].ID != dev {
		t.Fatalf("pilihan developer salah: %+v", d.Developers)
	}
	assignee := func() *string {
		var a *string
		if err := tx.QueryRow(ctx, `SELECT assignee_id::text FROM tickets WHERE id = $1`, ticketID).Scan(&a); err != nil {
			t.Fatal(err)
		}
		return a
	}
	if assignee() == nil {
		t.Fatal("tiket tidak boleh dilepas selama developer masih punya akses")
	}

	// Cabut akses → tiket terbuka yang tak lagi terlihat dilepas dan tercatat di riwayat.
	if err := st.RevokeAccess(ctx, sa, d.DeveloperAccess[0].ID); err != nil {
		t.Fatal(err)
	}
	if !errors.Is(st.RevokeAccess(ctx, sa, d.DeveloperAccess[0].ID), ErrNotFound) {
		t.Fatal("mencabut dua kali harus 404")
	}
	if assignee() != nil {
		t.Fatal("tiket harus dilepas setelah akses dicabut")
	}
	var events int
	_ = tx.QueryRow(ctx, `SELECT count(*) FROM ticket_events WHERE ticket_id = $1 AND event_type = 'assigned'`, ticketID).Scan(&events)
	if events != 1 {
		t.Fatalf("mau 1 event lepas assign, dapat %d", events)
	}

	// Super Admin tidak bisa menurunkan atau menonaktifkan dirinya sendiri, dan Super Admin terakhir dijaga.
	field(t, st.UpdateTeamMember(ctx, sa, sa, TeamInput{Name: "SA", Email: "sa-master@tes.id", Role: "developer", Status: "active"}), "role")
	field(t, st.UpdateTeamMember(ctx, sa, sa, TeamInput{Name: "SA", Email: "sa-master@tes.id", Role: "super_admin", Status: "inactive"}), "status")

	// Naikkan developer jadi Super Admin: semua aksesnya dicabut (tidak perlu baris).
	if err := st.GrantAccess(ctx, sa, AccessInput{UserID: dev, ClientProductID: cp2}); err != nil {
		t.Fatal(err)
	}
	if err := st.UpdateTeamMember(ctx, sa, dev, TeamInput{Name: "Dev Satu", Email: "dev1@tes.id", Role: "super_admin", Status: "active"}); err != nil {
		t.Fatal(err)
	}
	var active int
	_ = tx.QueryRow(ctx, `SELECT count(*) FROM internal_access WHERE user_id = $1 AND revoked_at IS NULL`, dev).Scan(&active)
	if active != 0 {
		t.Fatalf("akses aktif Super Admin mau 0, dapat %d", active)
	}

	// Menonaktifkan akun mencabut sesinya; Super Admin lain sekarang boleh dinonaktifkan karena masih ada satu.
	if _, err := tx.Exec(ctx, `INSERT INTO sessions (user_id, token_hash, expires_at) VALUES ($1, '\x01', now() + interval '1 day')`, dev); err != nil {
		t.Fatal(err)
	}
	if err := st.UpdateTeamMember(ctx, sa, dev, TeamInput{Name: "Dev Satu", Email: "dev1@tes.id", Role: "super_admin", Status: "inactive"}); err != nil {
		t.Fatal(err)
	}
	var live int
	_ = tx.QueryRow(ctx, `SELECT count(*) FROM sessions WHERE user_id = $1 AND revoked_at IS NULL`, dev).Scan(&live)
	if live != 0 {
		t.Fatal("sesi harus dicabut saat akun dinonaktifkan")
	}
	// Diaktifkan lagi: kembali "active" karena pernah login.
	if err := st.UpdateTeamMember(ctx, sa, dev, TeamInput{Name: "Dev Satu", Email: "dev1@tes.id", Role: "developer", Status: "active"}); err != nil {
		t.Fatal(err)
	}
	team, err := st.ListTeam(ctx, sa)
	if err != nil {
		t.Fatal(err)
	}
	var found bool
	for _, m := range team {
		if m.ID == dev {
			found = m.Status == "active" && m.Role == "developer" && !m.IsSelf
		}
		if m.ID == sa && !m.IsSelf {
			t.Fatal("isSelf Super Admin harus true")
		}
	}
	if !found {
		t.Fatal("developer harus aktif kembali dengan peran developer")
	}
	if err := st.UpdateTeamMember(ctx, sa, "00000000-0000-0000-0000-000000000000", TeamInput{Name: "X Y", Email: "x@y.id", Role: "developer", Status: "active"}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("akun tak dikenal mau ErrNotFound, dapat %v", err)
	}
}
