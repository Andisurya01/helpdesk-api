package secretbox

import "testing"

func TestSealOpen(t *testing.T) {
	b, err := New("kunci-uji")
	if err != nil {
		t.Fatal(err)
	}
	ct, nonce, v, err := b.Seal([]byte("user: admin / pass: rahasia"), []byte("tiket-1"))
	if err != nil {
		t.Fatal(err)
	}
	got, err := b.Open(ct, nonce, []byte("tiket-1"), v)
	if err != nil || string(got) != "user: admin / pass: rahasia" {
		t.Fatalf("buka: %q %v", got, err)
	}
	if _, err := b.Open(ct, nonce, []byte("tiket-2"), v); err == nil {
		t.Fatal("ciphertext dipindah ke tiket lain harus gagal")
	}
	other, _ := New("kunci-lain")
	if _, err := other.Open(ct, nonce, []byte("tiket-1"), v); err == nil {
		t.Fatal("kunci lain harus gagal")
	}
	if b, _ := New(""); b != nil {
		t.Fatal("tanpa kunci: nil")
	}
	var none *Box
	if _, _, _, err := none.Seal([]byte("x"), nil); err != ErrNoKey {
		t.Fatalf("Seal tanpa kunci: %v", err)
	}
}
