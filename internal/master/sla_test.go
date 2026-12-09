package master

import (
	"context"
	"errors"
	"testing"
)

func targets(fr, res int) []SLATarget {
	out := []SLATarget{}
	for _, p := range Priorities {
		out = append(out, SLATarget{Priority: p, FirstResponseMinutes: fr, ResolutionMinutes: res})
	}
	return out
}

func TestValidasiKalender(t *testing.T) {
	ok := CalendarInput{Timezone: "Asia/Jakarta", Hours: []BusinessHour{{1, "08:00", "17:00"}, {6, "09:00", "12:00"}}}
	if err := ok.Validate(); err != nil {
		t.Fatalf("kalender valid ditolak: %v", err)
	}
	cases := map[string]struct {
		in  CalendarInput
		key string
	}{
		"zona asing":   {CalendarInput{Timezone: "Europe/Paris", Hours: ok.Hours}, "timezone"},
		"tanpa hari":   {CalendarInput{Timezone: "Asia/Jakarta"}, "hours"},
		"hari ganda":   {CalendarInput{Timezone: "Asia/Jakarta", Hours: []BusinessHour{{1, "08:00", "17:00"}, {1, "18:00", "19:00"}}}, "hours.1"},
		"jam terbalik": {CalendarInput{Timezone: "Asia/Jakarta", Hours: []BusinessHour{{2, "17:00", "08:00"}}}, "hours.2"},
		"format jam":   {CalendarInput{Timezone: "Asia/Jakarta", Hours: []BusinessHour{{3, "8", "17:00"}}}, "hours.3"},
		"hari 8":       {CalendarInput{Timezone: "Asia/Jakarta", Hours: []BusinessHour{{8, "08:00", "17:00"}}}, "hours"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) { field(t, c.in.Validate(), c.key) })
	}
}

func TestValidasiPaketSLA(t *testing.T) {
	ok := SLAPolicyInput{Name: "Standar", Targets: targets(60, 480)}
	ok.Targets[3].AroundTheClock = true // urgent
	if err := ok.Validate(); err != nil {
		t.Fatalf("paket valid ditolak: %v", err)
	}
	kurang := SLAPolicyInput{Name: "Standar", Targets: targets(60, 480)[:3]}
	field(t, kurang.Validate(), "targets")

	terbalik := SLAPolicyInput{Name: "Standar", Targets: targets(600, 60)}
	field(t, terbalik.Validate(), "targets.low")

	nol := SLAPolicyInput{Name: "Standar", Targets: targets(0, 60)}
	field(t, nol.Validate(), "targets.high")

	jam24 := SLAPolicyInput{Name: "Standar", Targets: targets(60, 480)}
	jam24.Targets[0].AroundTheClock = true // low
	field(t, jam24.Validate(), "targets.low")

	field(t, SLAPolicyInput{Name: "x", Targets: targets(1, 2)}.Validate(), "name")
}

func TestPengaturanSLA(t *testing.T) {
	tx := testTx(t)
	ctx := context.Background()
	sa := superAdmin(t, tx)
	s := PgStore{DB: tx}

	// Kalender bawaan dari migrasi: Senin–Jumat.
	got, err := s.GetSLASettings(ctx, 2026)
	if err != nil {
		t.Fatal(err)
	}
	if got.Calendar.ID == "" || got.Calendar.Timezone == "" {
		t.Fatalf("kalender utama kosong: %+v", got.Calendar)
	}

	cal := CalendarInput{Timezone: "Asia/Makassar", Hours: []BusinessHour{{1, "08:30", "16:30"}, {6, "09:00", "12:00"}}}
	if err := s.UpdateCalendar(ctx, sa, cal); err != nil {
		t.Fatal(err)
	}

	// Libur: tahun lain tidak ikut tampil, tanggal sama ditolak.
	if _, err := s.AddHoliday(ctx, sa, HolidayInput{Date: "2026-12-25", Name: " Natal "}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AddHoliday(ctx, sa, HolidayInput{Date: "2027-01-01", Name: "Tahun Baru"}); err != nil {
		t.Fatal(err)
	}
	_, err = s.AddHoliday(ctx, sa, HolidayInput{Date: "2026-12-25", Name: "Natal lagi"})
	field(t, err, "date")

	in := SLAPolicyInput{Name: "Standar Uji", Targets: targets(120, 960)}
	pid, err := s.CreateSLAPolicy(ctx, sa, in)
	if err != nil {
		t.Fatal(err)
	}
	_, err = s.CreateSLAPolicy(ctx, sa, in)
	field(t, err, "name")

	got, err = s.GetSLASettings(ctx, 2026)
	if err != nil {
		t.Fatal(err)
	}
	if got.Calendar.Timezone != "Asia/Makassar" || len(got.Calendar.Hours) != 2 || got.Calendar.Hours[0].OpensAt != "08:30" {
		t.Fatalf("kalender tidak tersimpan: %+v", got.Calendar)
	}
	var natal *Holiday
	for i, h := range got.Holidays {
		if h.Date == "2027-01-01" {
			t.Fatal("libur 2027 ikut tampil di 2026")
		}
		if h.Date == "2026-12-25" {
			natal = &got.Holidays[i]
		}
	}
	if natal == nil || natal.Name != "Natal" {
		t.Fatalf("libur Natal tidak ada atau nama tidak dirapikan: %+v", got.Holidays)
	}
	var pol *SLAPolicy
	for i := range got.Policies {
		if got.Policies[i].ID == pid {
			pol = &got.Policies[i]
		}
	}
	if pol == nil || len(pol.Targets) != 4 || pol.Targets[0].Priority != "urgent" {
		t.Fatalf("paket tidak lengkap atau urutan salah: %+v", pol)
	}

	// Ubah target, lalu hapus paket yang masih dipakai kontrak → ditolak.
	in.Targets[0].ResolutionMinutes = 2400
	if err := s.UpdateSLAPolicy(ctx, sa, pid, in); err != nil {
		t.Fatal(err)
	}
	if err := s.UpdateSLAPolicy(ctx, sa, "00000000-0000-0000-0000-000000000000", in); !errors.Is(err, ErrNotFound) {
		t.Fatalf("paket tak dikenal harus ErrNotFound, dapat %v", err)
	}

	var cpID string
	if err := tx.QueryRow(ctx, `
		WITH o AS (INSERT INTO organizations (code, name) VALUES ('SLAU', 'PT SLA Uji') RETURNING id),
		     p AS (INSERT INTO products (name, slug, kind) VALUES ('Produk SLA', 'produk-sla-uji', 'own') RETURNING id)
		INSERT INTO client_products (organization_id, product_id) SELECT o.id, p.id FROM o, p RETURNING id`).Scan(&cpID); err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(ctx, `INSERT INTO contracts (client_product_id, kind, starts_on, ends_on, sla_policy_id)
		VALUES ($1, 'warranty', '2026-01-01', '2026-12-31', $2)`, cpID, pid); err != nil {
		t.Fatal(err)
	}
	field(t, s.DeleteSLAPolicy(ctx, sa, pid), "policy")

	if _, err := tx.Exec(ctx, `DELETE FROM contracts WHERE client_product_id = $1`, cpID); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteSLAPolicy(ctx, sa, pid); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteHoliday(ctx, sa, natal.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteHoliday(ctx, sa, natal.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("hapus dua kali harus ErrNotFound, dapat %v", err)
	}

	var n int
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM audit_logs WHERE actor_id = $1 AND action LIKE 'sla.%'`, sa).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 7 { // kalender, 2 libur, buat paket, ubah paket, hapus paket, hapus libur
		t.Fatalf("audit sla = %d, mau 7", n)
	}
}
