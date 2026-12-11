package master

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"
)

// Admin Klien melihat kontrak PT-nya sendiri: aktif dengan sisa hari, kuota, dan target; riwayat tanpa target.
func TestKontrakPortal(t *testing.T) {
	tx := testTx(t)
	ctx := context.Background()
	s := PgStore{DB: tx}
	sa := superAdmin(t, tx)

	prod, err := s.CreateProduct(ctx, sa, ProductInput{Name: "Produk Kontrak Portal", Kind: "own"})
	if err != nil {
		t.Fatal(err)
	}
	newOrg := func(code string) (string, string) {
		id, err := s.CreateOrg(ctx, sa, OrgInput{Code: code, Name: "PT " + code,
			FirstAdmin: &UserInput{Name: "Admin", Email: "admin@" + strings.ToLower(code) + ".id"}})
		if err != nil {
			t.Fatal(err)
		}
		if err := s.AddClientProduct(ctx, sa, id, ClientProductInput{ProductID: prod}); err != nil {
			t.Fatal(err)
		}
		var cp string
		if err := tx.QueryRow(ctx, `SELECT id FROM client_products WHERE organization_id = $1`, id).Scan(&cp); err != nil {
			t.Fatal(err)
		}
		return id, cp
	}
	orgA, cpA := newOrg("KPA")
	orgB, cpB := newOrg("KPB")

	policy, err := s.CreateSLAPolicy(ctx, sa, SLAPolicyInput{Name: "Paket Portal", Targets: targets(60, 480)})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.UpdateCalendar(ctx, sa, CalendarInput{Timezone: "Asia/Jakarta", Hours: []BusinessHour{{1, "08:00", "17:00"}}}); err != nil {
		t.Fatal(err)
	}
	var today time.Time
	if err := tx.QueryRow(ctx, `SELECT app_today()::timestamp`).Scan(&today); err != nil {
		t.Fatal(err)
	}
	day := func(n int) string { return today.AddDate(0, 0, n).Format(time.DateOnly) }
	for _, in := range []ContractInput{
		{Kind: "warranty", StartsOn: day(-60), EndsOn: day(-31), SLAPolicyID: policy},
		{Kind: "maintenance", StartsOn: day(-30), EndsOn: day(12), SLAPolicyID: policy, RevisionMode: "quota",
			QuotaUnit: "ticket", QuotaAmount: f64(5), QuotaPeriod: "monthly", Notes: "RAHASIA internal"},
	} {
		if _, err := s.CreateContract(ctx, sa, cpA, in); err != nil {
			t.Fatal(err)
		}
	}

	// Revisi disetujui: 2 di PT A, 1 di PT B. Kuota tiap kontrak hanya menghitung tiketnya sendiri.
	if _, err := s.CreateContract(ctx, sa, cpB, ContractInput{Kind: "maintenance", StartsOn: day(-30), EndsOn: day(0),
		RevisionMode: "quota", QuotaUnit: "ticket", QuotaAmount: f64(3), QuotaPeriod: "contract"}); err != nil {
		t.Fatal(err)
	}
	for i, x := range []struct{ org, cp, no string }{{orgB, cpB, "KPB-0001"}, {orgA, cpA, "KPA-0001"}, {orgA, cpA, "KPA-0002"}} {
		if _, err := tx.Exec(ctx, `
			INSERT INTO tickets (organization_id, client_product_id, number, ticket_no, type, priority, title, description, source,
			                     contract_id, reporter_id, counts_against_quota, approval_decision, approved_at)
			VALUES ($1, $2, $3, $4, 'revision', 'medium', 'Uji', 'Uji kuota', 'internal', active_contract($2), $5, true, 'approved', now())`,
			x.org, x.cp, i+1, x.no, sa); err != nil {
			t.Fatal(err)
		}
	}

	v, err := s.OrgContracts(ctx, orgA)
	if err != nil {
		t.Fatal(err)
	}
	if len(v.Products) != 1 || len(v.Products[0].Contracts) != 2 {
		t.Fatalf("kontrak PT A: %+v", v)
	}
	active, ended := v.Products[0].Contracts[0], v.Products[0].Contracts[1]
	if active.State != "active" || active.DaysLeft == nil || *active.DaysLeft != 12 || active.QuotaUsed == nil || *active.QuotaUsed != 2 ||
		len(active.Targets) != len(Priorities) || active.Targets[0].Priority != "urgent" {
		t.Fatalf("kontrak aktif: %+v", active)
	}
	if ended.State != "ended" || ended.DaysLeft != nil || len(ended.Targets) != 0 {
		t.Fatalf("kontrak lama: %+v", ended)
	}
	if v.WorkHours == nil || len(v.WorkHours.Hours) != 1 || v.WorkHours.Hours[0].OpensAt != "08:00" {
		t.Fatalf("jam kerja: %+v", v.WorkHours)
	}
	if raw, _ := json.Marshal(v); strings.Contains(string(raw), "RAHASIA") {
		t.Fatal("catatan internal kontrak bocor ke klien")
	}

	// PT lain hanya melihat kontraknya sendiri; kontrak yang berakhir hari ini masih aktif dengan sisa 0 hari.
	vb, err := s.OrgContracts(ctx, orgB)
	if err != nil {
		t.Fatal(err)
	}
	if len(vb.Products) != 1 || len(vb.Products[0].Contracts) != 1 {
		t.Fatalf("kontrak PT B: %+v", vb)
	}
	if b := vb.Products[0].Contracts[0]; b.DaysLeft == nil || *b.DaysLeft != 0 || b.QuotaUsed == nil || *b.QuotaUsed != 1 || len(b.Targets) != 0 {
		t.Fatalf("kontrak aktif PT B: %+v", b)
	}
}
