package ticket

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/png"
	"io"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/gofiber/fiber/v2"

	"helpdesk-api/internal/storage"
)

func pngBytes(t *testing.T, w, h int) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := png.Encode(&b, image.NewRGBA(image.Rect(0, 0, w, h))); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func TestPrepareFiles(t *testing.T) {
	img := pngBytes(t, 4, 3)
	ok, err := prepareFiles([]NewFile{{Name: `C:\Users\x\layar.PNG`, Data: img}, {Name: "log.txt", Data: []byte("baris 1\n")}}, 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	if ok[0].name != "layar.PNG" || ok[0].mime != "image/png" || *ok[0].w != 4 || *ok[0].h != 3 {
		t.Fatalf("file gambar salah: %+v", ok[0])
	}
	bad := []struct {
		name  string
		files []NewFile
	}{
		{"html menyamar png", []NewFile{{Name: "x.png", Data: []byte("<html><script>alert(1)</script></html>")}}},
		{"svg", []NewFile{{Name: "x.svg", Data: []byte("<svg xmlns='http://www.w3.org/2000/svg'/>")}}},
		{"exe", []NewFile{{Name: "setup.exe", Data: []byte("MZ\x90\x00")}}},
		{"kosong", []NewFile{{Name: "a.txt"}}},
		{"terlalu besar", []NewFile{{Name: "a.txt", Data: bytes.Repeat([]byte("a"), 2<<20)}}},
		{"terlalu banyak", make([]NewFile, MaxFilesPerSend+1)},
	}
	for _, c := range bad {
		var fe FieldErrors
		if _, err := prepareFiles(c.files, 1<<20); !errors.As(err, &fe) || fe["files"] == "" {
			t.Errorf("%s: mau error kolom files, dapat %v", c.name, err)
		}
	}
}

// Lampiran ikut isolasi PT dan visibilitas pesan; file catatan internal tidak terlihat klien.
func TestLampiranTiket(t *testing.T) {
	tx := testTx(t)
	ctx := context.Background()
	s := seedData(t, tx)
	dir := t.TempDir()
	st := PgStore{DB: tx, Files: storage.Disk{Dir: dir}}

	no, err := st.Create(ctx, s.memberA, bug(s.cpA), NewFile{Name: "struk.png", Data: pngBytes(t, 8, 8)})
	if err != nil {
		t.Fatal(err)
	}
	if err := st.AddMessage(ctx, s.dev, no, MessageInput{Body: "Log server", Internal: true}, NewFile{Name: "server.log", Data: []byte("ERROR printer\n")}); err != nil {
		t.Fatal(err)
	}
	// Balasan hanya lampiran (tanpa teks) boleh.
	if err := st.AddMessage(ctx, s.memberA, no, MessageInput{Body: "  ", Internal: false}, NewFile{Name: "lagi.png", Data: pngBytes(t, 2, 2)}); err != nil {
		t.Fatal(err)
	}
	// File tidak valid membatalkan seluruh balasan.
	if err := st.AddMessage(ctx, s.memberA, no, MessageInput{Body: "ini virus", Internal: false}, NewFile{Name: "a.exe", Data: []byte("MZ")}); err == nil {
		t.Fatal("file .exe harus ditolak")
	}

	dDev, err := st.Get(ctx, s.dev, no)
	if err != nil {
		t.Fatal(err)
	}
	dClient, err := st.Get(ctx, s.memberA, no)
	if err != nil {
		t.Fatal(err)
	}
	count := func(d *Detail) (initial, inMessages int) {
		for _, m := range d.Messages {
			inMessages += len(m.Attachments)
		}
		return len(d.Attachments), inMessages
	}
	if i, m := count(dDev); i != 1 || m != 2 {
		t.Fatalf("developer mau 1 lampiran awal + 2 di pesan, dapat %d + %d", i, m)
	}
	if i, m := count(dClient); i != 1 || m != 1 {
		t.Fatalf("klien mau 1 lampiran awal + 1 di pesan (catatan internal tersembunyi), dapat %d + %d", i, m)
	}
	if _, err := st.Get(ctx, s.adminB, no); !errors.Is(err, ErrNotFound) {
		t.Fatal("PT lain tidak boleh melihat tiket beserta lampirannya")
	}
	if dClient.Attachments[0].Width == nil || *dClient.Attachments[0].Width != 8 {
		t.Fatal("ukuran gambar harus tercatat")
	}

	// File benar-benar ada di storage, dan bisa dibaca lewat AttachmentFile.
	f, err := st.AttachmentFile(ctx, dClient.Attachments[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(dir + "/" + f.StorageKey); err != nil {
		t.Fatal("file lampiran tidak tersimpan:", err)
	}
	// Transaksi gagal (tiket PT lain) tidak meninggalkan file.
	before := countFiles(t, dir)
	if _, err := st.Create(ctx, s.memberA, bug(s.cpB), NewFile{Name: "x.png", Data: pngBytes(t, 1, 1)}); err == nil {
		t.Fatal("produk PT lain harus ditolak")
	}
	if countFiles(t, dir) != before {
		t.Fatal("file yatim tertinggal setelah transaksi gagal")
	}
}

func countFiles(t *testing.T, dir string) int {
	t.Helper()
	n := 0
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		if e.IsDir() {
			n += countFiles(t, dir+"/"+e.Name())
		} else {
			n++
		}
	}
	return n
}

// URL bertanda tangan: berlaku sampai kedaluwarsa, tidak bisa dipakai untuk lampiran lain.
func TestSignerDanUnduh(t *testing.T) {
	now := time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)
	sg := Signer{Key: []byte("rahasia"), BaseURL: "http://api", TTL: time.Hour, Now: func() time.Time { return now }}
	id := "01a25988-d4c8-7839-85b8-1d1b7b121428"
	u := sg.URL(id)
	q := u[strings.Index(u, "?")+1:]
	params := map[string]string{}
	for _, kv := range strings.Split(q, "&") {
		p := strings.SplitN(kv, "=", 2)
		params[p[0]] = p[1]
	}
	if !sg.Valid(id, params["exp"], params["sig"]) {
		t.Fatal("URL baru harus berlaku")
	}
	if sg.Valid("01a25988-d4c8-7839-85b8-1d1b7b121429", params["exp"], params["sig"]) {
		t.Fatal("tanda tangan tidak boleh berlaku untuk lampiran lain")
	}
	later := sg
	later.Now = func() time.Time { return now.Add(2 * time.Hour) }
	if later.Valid(id, params["exp"], params["sig"]) {
		t.Fatal("URL kedaluwarsa harus ditolak")
	}

	// Unduh lewat handler: tanda tangan salah → 403; benar → isi file dengan header aman.
	dir := t.TempDir()
	disk := storage.Disk{Dir: dir}
	_ = disk.Put(context.Background(), "k/1", []byte("<html>bukan gambar</html>"))
	h := &Handler{Store: &fileStub{f: &StoredFile{StorageKey: "k/1", FileName: "catatan.txt", MimeType: "text/plain", Size: 25}},
		RequireSession: func(c *fiber.Ctx) error { return c.Next() }, Signer: sg, Files: disk}
	app := fiber.New()
	h.Mount(app)
	resp, _ := app.Test(httptest.NewRequest("GET", "/attachments/"+id+"?exp=1&sig=x", nil), -1)
	if resp.StatusCode != 403 {
		t.Fatalf("tanda tangan salah mau 403, dapat %d", resp.StatusCode)
	}
	resp, _ = app.Test(httptest.NewRequest("GET", u[len("http://api"):], nil), -1)
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != 200 || string(body) != "<html>bukan gambar</html>" {
		t.Fatalf("unduh gagal: %d %q", resp.StatusCode, body)
	}
	if resp.Header.Get("X-Content-Type-Options") != "nosniff" || !strings.HasPrefix(resp.Header.Get("Content-Disposition"), "attachment") {
		t.Fatalf("header tidak aman: %v", resp.Header)
	}
}

type fileStub struct {
	Store
	f *StoredFile
}

func (s *fileStub) AttachmentFile(context.Context, string) (*StoredFile, error) { return s.f, nil }
