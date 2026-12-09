package mail

import (
	"strings"
	"testing"
)

func TestTemplateEmail(t *testing.T) {
	m := Invitation("budi@pt.id", `Budi <script>`, "PT Maju", "http://web.test/undangan?t=abc&x=1", 7)
	if m.To != "budi@pt.id" || !strings.Contains(m.Subject, AppName) {
		t.Fatalf("kepala email salah: %+v", m)
	}
	// Nama dari pengguna di-escape di HTML; teks biasa memuat tautan utuh.
	if strings.Contains(m.HTML, "<script>") || !strings.Contains(m.HTML, "Budi &lt;script&gt;") {
		t.Fatal("nama tidak di-escape di HTML")
	}
	if !strings.Contains(m.Text, "http://web.test/undangan?t=abc&x=1") || !strings.Contains(m.Text, "PT Maju") || !strings.Contains(m.Text, "7 hari") {
		t.Fatalf("teks email kurang lengkap:\n%s", m.Text)
	}
	if !strings.Contains(m.HTML, `href="http://web.test/undangan?t=abc&amp;x=1"`) {
		t.Fatal("tautan HTML salah")
	}
	ml := MagicLink("budi@pt.id", "Budi", "http://web.test/masuk/tautan?t=x", 15)
	if !strings.Contains(ml.Text, "15 menit") || !strings.Contains(ml.HTML, "Masuk sekarang") {
		t.Fatalf("email magic link salah:\n%s", ml.Text)
	}
}
