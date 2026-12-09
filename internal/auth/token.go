// Package auth menangani login (Google OIDC), sesi server-side, dan identitas pengguna per request.
//
// Sesi disimpan di tabel sessions; browser hanya memegang token acak di cookie httpOnly.
// Database hanya menyimpan hash SHA-256 token, jadi bocornya isi tabel tidak membuka sesi siapa pun.
package auth

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"strings"
)

// NewToken menghasilkan 32 byte acak dalam base64url (43 karakter).
func NewToken() string {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		panic("auth: sumber acak gagal: " + err.Error())
	}
	return base64.RawURLEncoding.EncodeToString(b)
}

// HashToken adalah nilai yang disimpan dan dicari di database.
func HashToken(token string) []byte {
	h := sha256.Sum256([]byte(token))
	return h[:]
}

// SafeNext memastikan alamat tujuan setelah login adalah path relatif di aplikasi web,
// supaya parameter ?next= tidak bisa dipakai untuk mengalihkan ke situs lain (open redirect).
func SafeNext(next string) string {
	if next == "" || len(next) > 512 {
		return ""
	}
	if !strings.HasPrefix(next, "/") || strings.HasPrefix(next, "//") || strings.ContainsAny(next, "\\\r\n\t") {
		return ""
	}
	if strings.HasPrefix(next, "/masuk") {
		return ""
	}
	return next
}

// DefaultHome adalah halaman awal per tipe pengguna.
func DefaultHome(userType string) string {
	if userType == UserInternal {
		return "/internal"
	}
	return "/"
}
