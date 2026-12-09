package storage

import (
	"context"
	"errors"
	"io"
	"testing"
)

func TestDisk(t *testing.T) {
	ctx := context.Background()
	d := Disk{Dir: t.TempDir()}
	if err := d.Put(ctx, "2026/12/abc", []byte("halo")); err != nil {
		t.Fatal(err)
	}
	f, err := d.Open(ctx, "2026/12/abc")
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(f)
	f.Close()
	if string(b) != "halo" {
		t.Fatalf("isi %q", b)
	}
	if err := d.Delete(ctx, "2026/12/abc"); err != nil {
		t.Fatal(err)
	}
	if err := d.Delete(ctx, "2026/12/abc"); err != nil {
		t.Fatal("hapus dua kali tidak boleh error:", err)
	}
	for _, bad := range []string{"", "../x", "/etc/passwd", `a\b`, "c:x"} {
		if err := d.Put(ctx, bad, []byte("x")); !errors.Is(err, ErrBadKey) {
			t.Errorf("kunci %q harus ditolak, dapat %v", bad, err)
		}
	}
}
