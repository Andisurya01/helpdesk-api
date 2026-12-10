package ticket

import (
	"context"
	"errors"
	"testing"
)

func boolp(b bool) *bool { return &b }

func TestEstimasiDanPersetujuan(t *testing.T) {
	tx := testTx(t)
	ctx := context.Background()
	s := seedData(t, tx)
	st := PgStore{DB: tx}
	withContract(t, tx, s.cpA, "quota") // kuota 5 tiket per bulan

	toEstimating := func() string {
		t.Helper()
		in := bug(s.cpA)
		in.Type = "revision"
		no, err := st.Create(ctx, s.memberA, in)
		if err != nil {
			t.Fatal(err)
		}
		if err := st.ChangeStatus(ctx, s.dev, no, StatusInput{Status: "estimating"}); err != nil {
			t.Fatal(err)
		}
		return no
	}
	no := toEstimating()

	// Mode kuota: tidak boleh melewati estimasi, dan tombolnya tidak ditawarkan.
	err := st.ChangeStatus(ctx, s.dev, no, StatusInput{Status: "in_progress", Note: "langsung saja"})
	field(t, err, "note")
	d, _ := st.Get(ctx, s.dev, no)
	if !d.Permissions.Estimate || d.Permissions.SkipEstimate || d.RevisionMode != "quota" {
		t.Fatalf("izin estimasi: %+v mode=%s", d.Permissions, d.RevisionMode)
	}
	for _, to := range d.Permissions.Transitions {
		if to == "in_progress" {
			t.Fatal("Dikerjakan tidak boleh ditawarkan dari Estimasi pada mode kuota")
		}
	}

	// Validasi dan izin.
	field(t, st.SubmitEstimate(ctx, s.dev, no, EstimateInput{Hours: 0}), "hours")
	if err := st.SubmitEstimate(ctx, s.adminA, no, EstimateInput{Hours: 2}); !errors.Is(err, ErrForbidden) {
		t.Fatalf("klien tidak boleh mengestimasi: %v", err)
	}
	if err := st.SubmitEstimate(ctx, s.dev, no, EstimateInput{Hours: 2.5, Note: "Ubah tata letak struk"}); err != nil {
		t.Fatal(err)
	}
	d, _ = st.Get(ctx, s.adminA, no)
	if d.Status != "awaiting_approval" || d.Estimate == nil || d.Estimate.Hours != 2.5 || !d.Estimate.CountsAgainstQuota || d.Estimate.OverQuota {
		t.Fatalf("estimasi tersimpan: %s %+v", d.Status, d.Estimate)
	}
	if !d.Permissions.Approve || d.Estimate.EstimatedBy == nil || d.Estimate.EstimatedBy.Name != "Tim Support" {
		t.Fatalf("Admin Klien: approve=%v oleh=%+v", d.Permissions.Approve, d.Estimate.EstimatedBy)
	}
	if countNotif(t, tx, s.adminA.UserID, "status_changed") == 0 {
		t.Fatal("Admin Klien diberi tahu estimasi menunggu persetujuan")
	}
	if m, _ := st.Get(ctx, s.memberA, no); m.Permissions.Approve {
		t.Fatal("anggota tidak boleh menyetujui")
	}
	if err := st.Decide(ctx, s.memberA, no, ApprovalInput{Decision: "approve"}); !errors.Is(err, ErrForbidden) {
		t.Fatalf("anggota menyetujui: %v", err)
	}
	if err := st.Decide(ctx, s.dev, no, ApprovalInput{Decision: "approve"}); !errors.Is(err, ErrForbidden) {
		t.Fatalf("developer menyetujui: %v", err)
	}
	field(t, st.Decide(ctx, s.adminA, no, ApprovalInput{Decision: "reject"}), "note")

	if err := st.Decide(ctx, s.adminA, no, ApprovalInput{Decision: "approve"}); err != nil {
		t.Fatal(err)
	}
	d, _ = st.Get(ctx, s.adminA, no)
	if d.Status != "in_progress" || d.Estimate.Decision == nil || *d.Estimate.Decision != "approved" || d.Estimate.DecidedBy == nil {
		t.Fatalf("setelah disetujui: %s %+v", d.Status, d.Estimate)
	}
	if d.Contract == nil || d.Contract.QuotaUsed == nil || *d.Contract.QuotaUsed != 1 {
		t.Fatalf("kuota terpakai: %+v", d.Contract)
	}
	if err := st.Decide(ctx, s.adminA, no, ApprovalInput{Decision: "approve"}); !errors.Is(err, ErrTransition) {
		t.Fatalf("keputusan ganda: %v", err)
	}

	// Kuota 5: setujui sampai 4 → peringatan "hampir habis" sekali; ke-5 → "habis".
	approve := func(note string) string {
		t.Helper()
		n := toEstimating()
		if err := st.SubmitEstimate(ctx, s.dev, n, EstimateInput{Hours: 1, Note: note}); err != nil {
			t.Fatal(err)
		}
		if err := st.Decide(ctx, s.adminA, n, ApprovalInput{Decision: "approve"}); err != nil {
			t.Fatal(err)
		}
		return n
	}
	approve("")
	approve("")
	if n := countNotif(t, tx, s.adminA.UserID, "quota_low"); n != 0 {
		t.Fatalf("belum waktunya peringatan kuota: %d", n)
	}
	approve("") // 4 dari 5
	if n := countNotif(t, tx, s.adminA.UserID, "quota_low"); n != 1 {
		t.Fatalf("peringatan kuota 80%%: %d", n)
	}
	approve("") // 5 dari 5
	if n := countNotif(t, tx, s.superAdmin.UserID, "quota_low"); n != 2 {
		t.Fatalf("kuota habis ke Super Admin: %d", n)
	}

	// Kuota habis: estimasi baru wajib catatan, tercatat di luar kuota; boleh juga tidak memotong kuota.
	over := toEstimating()
	field(t, st.SubmitEstimate(ctx, s.dev, over, EstimateInput{Hours: 1}), "note")
	if err := st.SubmitEstimate(ctx, s.dev, over, EstimateInput{Hours: 1, Note: "Di luar kuota, dikenakan biaya"}); err != nil {
		t.Fatal(err)
	}
	if d, _ := st.Get(ctx, s.dev, over); !d.Estimate.OverQuota {
		t.Fatal("estimasi harus ditandai di luar kuota")
	}
	// Revisi estimasi: kembali ke Estimasi, kirim ulang tanpa memotong kuota.
	if err := st.ChangeStatus(ctx, s.dev, over, StatusInput{Status: "estimating"}); err != nil {
		t.Fatal(err)
	}
	if err := st.SubmitEstimate(ctx, s.dev, over, EstimateInput{Hours: 1, CountsAgainstQuota: boolp(false)}); err != nil {
		t.Fatal(err)
	}
	if d, _ := st.Get(ctx, s.dev, over); d.Estimate.OverQuota || d.Estimate.CountsAgainstQuota || d.Estimate.Decision != nil {
		t.Fatalf("estimasi ulang: %+v", d.Estimate)
	}
	// Tolak: Dibatalkan dengan alasan rejected, catatan jadi balasan publik.
	if err := st.Decide(ctx, s.adminA, over, ApprovalInput{Decision: "reject", Note: "Tunda dulu"}); err != nil {
		t.Fatal(err)
	}
	d, _ = st.Get(ctx, s.memberA, over)
	if d.Status != "cancelled" || d.CloseReason == nil || *d.CloseReason != "rejected" || len(d.Messages) == 0 {
		t.Fatalf("ditolak: %s %v", d.Status, d.CloseReason)
	}
}

func TestLewatiEstimasiModeGratis(t *testing.T) {
	tx := testTx(t)
	ctx := context.Background()
	s := seedData(t, tx)
	st := PgStore{DB: tx}
	withContract(t, tx, s.cpA, "free")
	no, _ := st.Create(ctx, s.memberA, bug(s.cpA))
	if err := st.ChangeStatus(ctx, s.dev, no, StatusInput{Status: "estimating"}); err != nil {
		t.Fatal(err)
	}
	if d, _ := st.Get(ctx, s.dev, no); !d.Permissions.SkipEstimate {
		t.Fatal("mode gratis boleh melewati estimasi")
	}
	field(t, st.ChangeStatus(ctx, s.dev, no, StatusInput{Status: "in_progress"}), "note")
	if err := st.ChangeStatus(ctx, s.dev, no, StatusInput{Status: "in_progress", Note: "Perubahan kecil, gratis"}); err != nil {
		t.Fatal(err)
	}
}

// Kontrak berbayar: biaya wajib. Tes terpisah karena seedData memakai kode PT yang sama (transaksi kedua akan menunggu).
func TestEstimasiBerbayar(t *testing.T) {
	ctx := context.Background()
	tx2 := testTx(t)
	s2 := seedData(t, tx2)
	st2 := PgStore{DB: tx2}
	withContract(t, tx2, s2.cpA, "paid")
	no2, _ := st2.Create(ctx, s2.memberA, bug(s2.cpA))
	_ = st2.ChangeStatus(ctx, s2.dev, no2, StatusInput{Status: "estimating"})
	field(t, st2.SubmitEstimate(ctx, s2.dev, no2, EstimateInput{Hours: 3}), "amount")
	amount := int64(450000)
	if err := st2.SubmitEstimate(ctx, s2.dev, no2, EstimateInput{Hours: 3, Amount: &amount}); err != nil {
		t.Fatal(err)
	}
}

func field(t *testing.T, err error, key string) {
	t.Helper()
	var fe FieldErrors
	if !errors.As(err, &fe) || fe[key] == "" {
		t.Fatalf("mau error di %q, dapat %v", key, err)
	}
}
