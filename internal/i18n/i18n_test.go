package i18n

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

func TestNorm(t *testing.T) {
	for in, want := range map[string]string{"en": EN, "en-US": EN, "EN": EN, "id": ID, "id-ID": ID, "": ID, "fr": ID} {
		if got := Norm(in); got != want {
			t.Errorf("Norm(%q) = %q, mau %q", in, got, want)
		}
	}
}

func TestTerjemahan(t *testing.T) {
	cases := map[string]string{
		"Periksa kembali isian Anda":                "Please check your input",
		"Maksimal 10 file sekali kirim":             "At most 10 files per send",
		"foto.png lebih dari 25 MB":                 "foto.png is larger than 25 MB",
		"Email harus memakai domain a.co.id, b.com": "Email must use the domain a.co.id, b.com",
		"teks tanpa terjemahan":                     "teks tanpa terjemahan",
	}
	for in, want := range cases {
		if got := T(EN, in); got != want {
			t.Errorf("T(en, %q) = %q, mau %q", in, got, want)
		}
	}
	if got := T(ID, "Periksa kembali isian Anda"); got != "Periksa kembali isian Anda" {
		t.Errorf("bahasa Indonesia harus apa adanya, dapat %q", got)
	}
}

// Setiap pesan error untuk pengguna di kode harus punya terjemahan Inggris.
// Dicari dari pola penulisan pesan: e["kolom"] = "...", FieldErrors{"kolom": "..."}, fiber.NewError(kode, "...").
func TestSemuaPesanErrorTerjemahkan(t *testing.T) {
	pats := []*regexp.Regexp{
		regexp.MustCompile(`\b(?:e|errs)\["[\w.]+"\]\s*=\s*"([^"]+)"`),
		regexp.MustCompile(`FieldErrors\{"[\w.]+":\s*(?:fmt\.Sprintf\()?"([^"]+)"`),
		regexp.MustCompile(`FieldErrors\{"[\w.]+":\s*\w+(?:\.\w+)? \+ "([^"]+)"`),
		regexp.MustCompile(`NewError\([^,]+,\s*"([^"]+)"`),
		regexp.MustCompile(`"message":\s*"([^"]+)"`),
	}
	// Contoh isian untuk pesan dengan %d / %s / sambungan string.
	fill := strings.NewReplacer("%d", "3", "%s", "laporan.pdf")
	root := filepath.Join("..")
	found := 0
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return err
		}
		b, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		for _, line := range strings.Split(string(b), "\n") {
			for i, p := range pats {
				for _, m := range p.FindAllStringSubmatch(line, -1) {
					s := fill.Replace(m[1])
					switch {
					case i == 2: // nama + " kosong" / nama + ": tipe file ..."
						s = "laporan.pdf" + s
					case strings.HasSuffix(s, " "): // "Kode " + kode + " sudah dipakai ..."
						rest := regexp.MustCompile(`\+ "([^"]+)"`).FindStringSubmatch(line[strings.Index(line, m[0])+len(m[0]):])
						if rest == nil {
							s += "a.co.id"
						} else {
							s += "X" + rest[1]
						}
					}
					found++
					if T(EN, s) == s {
						t.Errorf("%s: belum ada terjemahan untuk %q", path, s)
					}
				}
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("%d pesan diperiksa", found)
	if found < 50 {
		t.Fatalf("hanya %d pesan ditemukan; pola pencarian mungkin rusak", found)
	}
}
