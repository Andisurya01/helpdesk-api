package sla

import (
	"testing"
	"time"
)

func jkt() *time.Location { l, _ := time.LoadLocation("Asia/Jakarta"); return l }

func weekdays() map[int][2]string {
	return map[int][2]string{1: {"08:00", "17:00"}, 2: {"08:00", "17:00"}, 3: {"08:00", "17:00"}, 4: {"08:00", "17:00"}, 5: {"08:00", "17:00"}}
}

func at(s string) time.Time {
	t, err := time.ParseInLocation("2006-01-02 15:04", s, jkt())
	if err != nil {
		panic(err)
	}
	return t
}

func TestAdd(t *testing.T) {
	// 2026-12-11 = Jumat, 2026-12-14 = Senin.
	c := NewCalendar(jkt(), weekdays(), "2026-12-14")
	cases := []struct {
		start string
		d     time.Duration
		atc   bool
		want  string
	}{
		{"2026-12-09 09:00", time.Hour, false, "2026-12-09 10:00"},
		{"2026-12-09 16:30", time.Hour, false, "2026-12-10 08:30"},     // lewat jam tutup
		{"2026-12-09 20:00", time.Hour, false, "2026-12-10 09:00"},     // dibuat malam hari
		{"2026-12-11 16:00", 2 * time.Hour, false, "2026-12-15 09:00"}, // Jumat → lewati akhir pekan dan libur Senin
		{"2026-12-09 09:00", 8 * time.Hour, false, "2026-12-09 17:00"}, // tepat di jam tutup
		{"2026-12-11 16:00", 2 * time.Hour, true, "2026-12-11 18:00"},  // 24 jam
	}
	for _, tc := range cases {
		if got := c.Add(at(tc.start), tc.d, tc.atc); !got.Equal(at(tc.want)) {
			t.Errorf("Add(%s, %v) = %s, mau %s", tc.start, tc.d, got.In(jkt()).Format("2006-01-02 15:04"), tc.want)
		}
	}
}

func TestElapsedKebalikanAdd(t *testing.T) {
	c := NewCalendar(jkt(), weekdays(), "2026-12-14")
	start := at("2026-12-11 15:10")
	for _, d := range []time.Duration{time.Minute, 50 * time.Minute, 3 * time.Hour, 20 * time.Hour} {
		end := c.Add(start, d, false)
		if got := c.Elapsed(start, end, false); got != d {
			t.Errorf("Elapsed(Add(%v)) = %v", d, got)
		}
	}
	if got := c.Elapsed(at("2026-12-12 10:00"), at("2026-12-13 10:00"), false); got != 0 {
		t.Errorf("akhir pekan harus 0, dapat %v", got)
	}
}

func TestOpenDanHariKerja(t *testing.T) {
	c := NewCalendar(jkt(), weekdays(), "2026-12-14")
	if !c.Open(at("2026-12-09 08:00")) || c.Open(at("2026-12-09 17:00")) || c.Open(at("2026-12-12 10:00")) || c.Open(at("2026-12-14 10:00")) {
		t.Error("Open salah")
	}
	// Jumat + 2 hari kerja (Senin libur) = Rabu.
	if got := c.AddBusinessDays(at("2026-12-11 10:00"), 2); !got.Equal(at("2026-12-16 10:00")) {
		t.Errorf("AddBusinessDays = %s", got)
	}
	// Kalender kosong = jam dinding.
	empty := NewCalendar(jkt(), nil)
	if got := empty.Add(at("2026-12-12 10:00"), time.Hour, false); !got.Equal(at("2026-12-12 11:00")) {
		t.Errorf("kalender kosong: %s", got)
	}
}
