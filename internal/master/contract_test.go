package master

import (
	"context"
	"errors"
	"testing"
	"time"
)

func f64(f float64) *float64 { return &f }
func i64(n int64) *int64     { return &n }

func TestValidasiKontrak(t *testing.T) {
	ok := ContractInput{Kind: "warranty", StartsOn: "2026-01-01", EndsOn: "2026-03-31"}
	ok.Normalize()
	if err := ok.Validate(); err != nil {
		t.Fatalf("kontrak valid ditolak: %v", err)
	}
	cases := map[string]struct {
		in  ContractInput
		key string
	}{
		"jenis":         {ContractInput{Kind: "x", StartsOn: "2026-01-01", EndsOn: "2026-02-01"}, "kind"},
		"terbalik":      {ContractInput{Kind: "warranty", StartsOn: "2026-03-01", EndsOn: "2026-02-01"}, "endsOn"},
		"tanggal":       {ContractInput{Kind: "warranty", StartsOn: "1/1/2026", EndsOn: "2026-02-01"}, "startsOn"},
		"kuota kosong":  {ContractInput{Kind: "maintenance", StartsOn: "2026-01-01", EndsOn: "2026-12-31", RevisionMode: "quota", QuotaUnit: "ticket", QuotaPeriod: "monthly"}, "quotaAmount"},
		"periode kuota": {ContractInput{Kind: "maintenance", StartsOn: "2026-01-01", EndsOn: "2026-12-31", RevisionMode: "quota", QuotaUnit: "hour", QuotaAmount: f64(5)}, "quotaPeriod"},
		"tarif":         {ContractInput{Kind: "maintenance", StartsOn: "2026-01-01", EndsOn: "2026-12-31", RevisionMode: "paid", RateUnit: "hour"}, "rateAmount"},
		"mode":          {ContractInput{Kind: "maintenance", StartsOn: "2026-01-01", EndsOn: "2026-12-31", RevisionMode: "gratis"}, "revisionMode"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			c.in.Normalize()
			field(t, c.in.Validate(), c.key)
		})
	}
	// Isian mode lain dibuang.
	free := ContractInput{Kind: "warranty", StartsOn: "2026-01-01", EndsOn: "2026-02-01", QuotaAmount: f64(3), RateAmount: i64(10)}
	free.Normalize()
	if free.QuotaAmount != nil || free.RateAmount != nil || free.RevisionMode != "free" {
		t.Fatalf("normalisasi: %+v", free)
	}
}

func TestKontrakProdukKlien(t *testing.T) {
	tx := testTx(t)
	ctx := context.Background()
	sa := superAdmin(t, tx)
	s := PgStore{DB: tx}

	var orgID, cpID string
	if err := tx.QueryRow(ctx, `INSERT INTO organizations (code, name) VALUES ('KT', 'PT Kontrak') RETURNING id`).Scan(&orgID); err != nil {
		t.Fatal(err)
	}
	if err := tx.QueryRow(ctx, `
		WITH p AS (INSERT INTO products (name, slug, kind) VALUES ('Kasir Kontrak', 'kasir-kontrak', 'own') RETURNING id)
		INSERT INTO client_products (organization_id, product_id) SELECT $1, id FROM p RETURNING id`, orgID).Scan(&cpID); err != nil {
		t.Fatal(err)
	}
	policy, err := s.CreateSLAPolicy(ctx, sa, SLAPolicyInput{Name: "Paket Kontrak Uji", Targets: targets(60, 480)})
	if err != nil {
		t.Fatal(err)
	}

	today := time.Now().In(time.FixedZone("WIB", 7*3600))
	day := func(n int) string { return today.AddDate(0, 0, n).Format(time.DateOnly) }

	// Garansi berjalan (dengan paket SLA), lalu maintenance berkuota mulai sehari setelahnya.
	warranty, err := s.CreateContract(ctx, sa, cpID, ContractInput{Kind: "warranty", StartsOn: day(-30), EndsOn: day(10), SLAPolicyID: policy})
	if err != nil {
		t.Fatal(err)
	}
	maint, err := s.CreateContract(ctx, sa, cpID, ContractInput{Kind: "maintenance", StartsOn: day(11), EndsOn: day(375),
		RevisionMode: "quota", QuotaUnit: "ticket", QuotaAmount: f64(5), QuotaPeriod: "monthly"})
	if err != nil {
		t.Fatal(err)
	}
	// Tumpang tindih ditolak.
	_, err = s.CreateContract(ctx, sa, cpID, ContractInput{Kind: "maintenance", StartsOn: day(5), EndsOn: day(20)})
	field(t, err, "startsOn")
	// Paket SLA asing ditolak.
	_, err = s.CreateContract(ctx, sa, cpID, ContractInput{Kind: "maintenance", StartsOn: day(400), EndsOn: day(500), SLAPolicyID: "01900000-0000-7000-8000-000000000000"})
	field(t, err, "slaPolicyId")

	d, err := s.GetOrg(ctx, orgID)
	if err != nil {
		t.Fatal(err)
	}
	cs := d.ClientProducts[0].Contracts
	if len(cs) != 2 || cs[0].ID != maint || cs[0].State != "upcoming" || cs[1].State != "active" || deref(cs[1].SLAPolicyName) != "Paket Kontrak Uji" {
		t.Fatalf("kontrak di detail PT: %+v", cs)
	}
	if len(d.SLAPolicies) == 0 {
		t.Fatal("pilihan paket SLA kosong")
	}

	// Paket SLA yang dipakai kontrak tidak bisa dihapus.
	field(t, s.DeleteSLAPolicy(ctx, sa, policy), "policy")

	// Ubah: perpanjang garansi menabrak maintenance.
	field(t, s.UpdateContract(ctx, sa, warranty, ContractInput{Kind: "warranty", StartsOn: day(-30), EndsOn: day(15)}), "startsOn")
	if err := s.UpdateContract(ctx, sa, warranty, ContractInput{Kind: "warranty", StartsOn: day(-30), EndsOn: day(9), SLAPolicyID: policy}); err != nil {
		t.Fatal(err)
	}

	// Kontrak yang sudah dipakai tiket tidak bisa dihapus.
	if _, err := tx.Exec(ctx, `
		INSERT INTO tickets (organization_id, client_product_id, number, ticket_no, type, priority, title, description, source, contract_id, reporter_id)
		VALUES ($1, $2, 1, 'KT-0001', 'bug', 'medium', 'Uji', 'Uji kontrak', 'internal', active_contract($2), $3)`, orgID, cpID, sa); err != nil {
		t.Fatal(err)
	}
	field(t, s.DeleteContract(ctx, sa, warranty), "contract")
	if err := s.DeleteContract(ctx, sa, maint); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteContract(ctx, sa, maint); !errors.Is(err, ErrNotFound) {
		t.Fatalf("hapus dua kali: %v", err)
	}
	var audits int
	_ = tx.QueryRow(ctx, `SELECT count(*) FROM audit_logs WHERE action LIKE 'contract.%' AND organization_id = $1`, orgID).Scan(&audits)
	if audits != 4 { // 2 buat, 1 ubah, 1 hapus
		t.Fatalf("audit kontrak: %d", audits)
	}
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

func TestPengaturanOtomatis(t *testing.T) {
	tx := testTx(t)
	ctx := context.Background()
	sa := superAdmin(t, tx)
	s := PgStore{DB: tx}
	got, err := s.GetAutoSettings(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if got.NeedInfoCloseDays != 7 || got.UATCloseDays != 5 || got.ReopenWindowDays != 14 {
		t.Fatalf("bawaan: %+v", got)
	}
	bad := got
	bad.NeedInfoReminderDays = 9
	field(t, s.UpdateAutoSettings(ctx, sa, bad), "needInfoReminderDays")
	bad = got
	bad.UATCloseDays = 500
	field(t, s.UpdateAutoSettings(ctx, sa, bad), "uatCloseDays")
	got.UATCloseDays, got.OutOfHoursReply = 3, false
	if err := s.UpdateAutoSettings(ctx, sa, got); err != nil {
		t.Fatal(err)
	}
	again, _ := s.GetAutoSettings(ctx)
	if again.UATCloseDays != 3 || again.OutOfHoursReply {
		t.Fatalf("tersimpan: %+v", again)
	}
}
