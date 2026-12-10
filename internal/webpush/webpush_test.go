package webpush

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"io"
	"math/big"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// browser: pasangan kunci pengganti browser untuk membuka pesan.
func browser(t *testing.T) (*ecdh.PrivateKey, []byte, Subscription) {
	k, _ := ecdh.P256().GenerateKey(rand.Reader)
	auth := make([]byte, 16)
	_, _ = rand.Read(auth)
	return k, auth, Subscription{P256dh: b64.EncodeToString(k.PublicKey().Bytes()), Auth: b64.EncodeToString(auth)}
}

func decrypt(t *testing.T, ua *ecdh.PrivateKey, auth, body []byte) []byte {
	t.Helper()
	salt, rs, idlen := body[:16], binary.BigEndian.Uint32(body[16:20]), int(body[20])
	if rs != 4096 || idlen != 65 {
		t.Fatalf("header: rs=%d idlen=%d", rs, idlen)
	}
	asPublic := body[21 : 21+idlen]
	as, err := ecdh.P256().NewPublicKey(asPublic)
	if err != nil {
		t.Fatal(err)
	}
	shared, _ := ua.ECDH(as)
	cek, nonce, err := deriveKeys(shared, auth, salt, ua.PublicKey().Bytes(), asPublic)
	if err != nil {
		t.Fatal(err)
	}
	block, _ := aes.NewCipher(cek)
	gcm, _ := cipher.NewGCM(block)
	plain, err := gcm.Open(nil, nonce, body[21+idlen:], nil)
	if err != nil {
		t.Fatalf("buka: %v", err)
	}
	if plain[len(plain)-1] != 0x02 {
		t.Fatal("pembatas record terakhir harus 0x02")
	}
	return plain[:len(plain)-1]
}

func TestEnkripsiDanKirim(t *testing.T) {
	pub, priv, err := GenerateKeys()
	if err != nil {
		t.Fatal(err)
	}
	v, err := New(pub, priv, "mailto:tim@helpdesk.test")
	if err != nil || v == nil {
		t.Fatalf("New: %v", err)
	}
	if _, err := New(pub, b64.EncodeToString(make([]byte, 32)), ""); err == nil {
		t.Fatal("kunci privat nol harus ditolak")
	}
	if v, _ := New("", "", ""); v != nil {
		t.Fatal("tanpa kunci: nil")
	}

	ua, auth, sub := browser(t)
	var got []byte
	var header http.Header
	status := http.StatusCreated
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		header = r.Header.Clone()
		got, _ = io.ReadAll(r.Body)
		w.WriteHeader(status)
	}))
	defer srv.Close()
	sub.Endpoint = srv.URL + "/push/abc"

	msg := []byte(`{"title":"UJ-0001","body":"Balasan baru"}`)
	if err := v.Send(context.Background(), srv.Client(), sub, msg, time.Hour); err != nil {
		t.Fatal(err)
	}
	if string(decrypt(t, ua, auth, got)) != string(msg) {
		t.Fatal("isi tidak cocok setelah dibuka")
	}
	if header.Get("Content-Encoding") != "aes128gcm" || header.Get("TTL") != "3600" {
		t.Fatalf("header: %v", header)
	}

	// Token VAPID: ditandatangani kunci server, aud = origin endpoint.
	a := header.Get("Authorization")
	if !strings.HasPrefix(a, "vapid t=") || !strings.HasSuffix(a, ", k="+pub) {
		t.Fatalf("authorization: %s", a)
	}
	jwt := strings.TrimSuffix(strings.TrimPrefix(a, "vapid t="), ", k="+pub)
	parts := strings.Split(jwt, ".")
	claimsRaw, _ := b64.DecodeString(parts[1])
	var claims map[string]any
	_ = json.Unmarshal(claimsRaw, &claims)
	if claims["aud"] != srv.URL || claims["sub"] != "mailto:tim@helpdesk.test" {
		t.Fatalf("claims: %v", claims)
	}
	sig, _ := b64.DecodeString(parts[2])
	pubBytes, _ := b64.DecodeString(pub)
	pk, err := ecdsa.ParseUncompressedPublicKey(elliptic.P256(), pubBytes)
	if err != nil {
		t.Fatal(err)
	}
	digest := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	if !ecdsa.Verify(pk, digest[:], new(big.Int).SetBytes(sig[:32]), new(big.Int).SetBytes(sig[32:])) {
		t.Fatal("tanda tangan VAPID tidak valid")
	}

	status = http.StatusGone
	if err := v.Send(context.Background(), srv.Client(), sub, msg, time.Hour); err != ErrGone {
		t.Fatalf("410: %v", err)
	}
}
