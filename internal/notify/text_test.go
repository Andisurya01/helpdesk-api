package notify

import "testing"

func TestDescribeDuaBahasa(t *testing.T) {
	p := Payload{TicketNo: "UJ-0001", ActorName: "Dina", ActorInternal: true, Excerpt: "Sudah diperbaiki", Status: "ready_for_uat"}
	cases := []struct {
		lang, ev string
		internal bool
		want     string
	}{
		{"id", Reply, false, "Tim Support membalas: “Sudah diperbaiki”"},
		{"en", Reply, false, "Support replied: “Sudah diperbaiki”"},
		{"en", Reply, true, "Dina replied: “Sudah diperbaiki”"},
		{"id", StatusChanged, false, "Tim Support mengubah status menjadi Silakan dicek"},
		{"en", StatusChanged, false, "Support changed the status to Please verify"},
		{"en", StatusChanged, true, "Dina changed the status to Ready for UAT"},
		{"", Assigned, true, "Dina meng-assign tiket ini kepada Anda"},
	}
	for _, c := range cases {
		if got := Describe(c.lang, c.ev, p, c.internal, false); got != c.want {
			t.Errorf("Describe(%q, %s) = %q, mau %q", c.lang, c.ev, got, c.want)
		}
	}
	if got := Describe("en", TicketCreated, p, false, true); got != "Your report was received with number UJ-0001. Support will respond soon." {
		t.Errorf("konfirmasi pelapor: %q", got)
	}
	if got := Describe("en", Reply, Payload{ActorName: "Budi"}, true, false); got != "Budi replied (attachment)" {
		t.Errorf("balasan tanpa teks: %q", got)
	}
}

func TestEventOptionsDuaBahasa(t *testing.T) {
	for _, lang := range []string{"id", "en"} {
		for _, o := range append(EventOptions(lang, true, false), EventOptions(lang, false, true)...) {
			if o.Label == "" || o.Hint == "" {
				t.Errorf("%s: label/hint kosong untuk %s", lang, o.Type)
			}
		}
	}
	if n := len(EventOptions("en", false, false)); n != 7 {
		t.Errorf("klien biasa: %d pilihan, mau 7", n)
	}
	if got := EventOptions("en", false, true)[7].Label; got != "Company activity" {
		t.Errorf("Admin Klien: %q", got)
	}
}
