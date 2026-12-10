// Package secretbox mengenkripsi kolom rahasia tiket dengan AES-256-GCM (PRD: Keamanan — Kolom rahasia).
// Kunci diturunkan dari ENCRYPTION_KEY; key_version disimpan per baris supaya kunci bisa dirotasi.
package secretbox

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"errors"
)

// CurrentVersion: versi kunci untuk data baru. Naikkan bersama daftar kunci lama saat rotasi.
const CurrentVersion = 1

var (
	ErrNoKey      = errors.New("secretbox: ENCRYPTION_KEY kosong")
	ErrUnknownKey = errors.New("secretbox: versi kunci tidak dikenal")
)

type Box struct {
	keys map[int]cipher.AEAD
}

// New membuat Box dari ENCRYPTION_KEY. Hasil nil bila kunci kosong: kolom rahasia tidak bisa dipakai.
func New(encryptionKey string) (*Box, error) {
	if encryptionKey == "" {
		return nil, nil
	}
	m := hmac.New(sha256.New, []byte(encryptionKey))
	m.Write([]byte("ticket-secrets-v1"))
	block, err := aes.NewCipher(m.Sum(nil))
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	return &Box{keys: map[int]cipher.AEAD{CurrentVersion: gcm}}, nil
}

// Seal mengenkripsi plaintext. aad mengikat ciphertext ke barisnya (mis. id tiket) supaya tidak bisa dipindah.
func (b *Box) Seal(plaintext, aad []byte) (ciphertext, nonce []byte, version int, err error) {
	if b == nil {
		return nil, nil, 0, ErrNoKey
	}
	gcm := b.keys[CurrentVersion]
	nonce = make([]byte, gcm.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return nil, nil, 0, err
	}
	return gcm.Seal(nil, nonce, plaintext, aad), nonce, CurrentVersion, nil
}

func (b *Box) Open(ciphertext, nonce, aad []byte, version int) ([]byte, error) {
	if b == nil {
		return nil, ErrNoKey
	}
	gcm, ok := b.keys[version]
	if !ok {
		return nil, ErrUnknownKey
	}
	return gcm.Open(nil, nonce, ciphertext, aad)
}
