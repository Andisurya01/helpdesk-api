// Package webpush mengirim Web Push (RFC 8030) dengan isi terenkripsi aes128gcm (RFC 8291)
// dan identitas server VAPID (RFC 8292). Hanya memakai pustaka standar Go.
package webpush

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"time"
)

var b64 = base64.RawURLEncoding

// ErrGone: langganan sudah tidak berlaku (404/410) dan sebaiknya dihapus.
var ErrGone = errors.New("webpush: langganan tidak berlaku lagi")

type Subscription struct {
	Endpoint string
	P256dh   string // kunci publik browser, base64url (65 byte tak terkompresi)
	Auth     string // rahasia autentikasi browser, base64url (16 byte)
}

// VAPID: pasangan kunci server. Kunci publik dipakai browser saat berlangganan.
type VAPID struct {
	priv    *ecdsa.PrivateKey
	public  []byte
	Subject string // mailto:... atau https://...
}

// GenerateKeys membuat pasangan kunci VAPID baru (base64url): publik 65 byte, privat 32 byte.
func GenerateKeys() (public, private string, err error) {
	k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return "", "", err
	}
	pub, err := k.PublicKey.Bytes()
	if err != nil {
		return "", "", err
	}
	raw, err := k.Bytes()
	if err != nil {
		return "", "", err
	}
	return b64.EncodeToString(pub), b64.EncodeToString(raw), nil
}

// New membaca kunci VAPID. Hasil nil (tanpa error) bila kunci kosong: web push dimatikan.
func New(public, private, subject string) (*VAPID, error) {
	if public == "" || private == "" {
		return nil, nil
	}
	raw, err := b64.DecodeString(private)
	if err != nil {
		return nil, fmt.Errorf("webpush: VAPID_PRIVATE_KEY tidak valid: %w", err)
	}
	k, err := ecdsa.ParseRawPrivateKey(elliptic.P256(), raw)
	if err != nil {
		return nil, fmt.Errorf("webpush: VAPID_PRIVATE_KEY tidak valid: %w", err)
	}
	pub, err := k.PublicKey.Bytes()
	if err != nil {
		return nil, err
	}
	if b64.EncodeToString(pub) != public {
		return nil, errors.New("webpush: VAPID_PUBLIC_KEY tidak cocok dengan VAPID_PRIVATE_KEY")
	}
	if subject == "" {
		subject = "mailto:admin@localhost"
	}
	return &VAPID{priv: k, public: pub, Subject: subject}, nil
}

func (v *VAPID) PublicKey() string { return b64.EncodeToString(v.public) }

// Encrypt mengenkripsi payload untuk satu langganan (Content-Encoding: aes128gcm, satu record).
func Encrypt(sub Subscription, payload []byte) ([]byte, error) {
	uaPublic, err := b64.DecodeString(sub.P256dh)
	if err != nil {
		return nil, fmt.Errorf("webpush: p256dh: %w", err)
	}
	authSecret, err := b64.DecodeString(sub.Auth)
	if err != nil || len(authSecret) < 16 {
		return nil, errors.New("webpush: auth tidak valid")
	}
	uaKey, err := ecdh.P256().NewPublicKey(uaPublic)
	if err != nil {
		return nil, fmt.Errorf("webpush: p256dh: %w", err)
	}
	asKey, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		return nil, err
	}
	asPublic := asKey.PublicKey().Bytes()
	shared, err := asKey.ECDH(uaKey)
	if err != nil {
		return nil, err
	}
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		return nil, err
	}
	cek, nonce, err := deriveKeys(shared, authSecret, salt, uaPublic, asPublic)
	if err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(cek)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	// Satu record terakhir: isi + pembatas 0x02.
	plain := append(append([]byte{}, payload...), 0x02)
	const rs = 4096
	if len(plain)+16 > rs {
		return nil, errors.New("webpush: isi terlalu besar")
	}
	header := make([]byte, 0, 16+4+1+len(asPublic))
	header = append(header, salt...)
	header = binary.BigEndian.AppendUint32(header, rs)
	header = append(header, byte(len(asPublic)))
	header = append(header, asPublic...)
	return gcm.Seal(header, nonce, plain, nil), nil
}

// deriveKeys: RFC 8291 bagian 3.4 dan RFC 8188 bagian 2.2.
func deriveKeys(shared, authSecret, salt, uaPublic, asPublic []byte) (cek, nonce []byte, err error) {
	keyInfo := "WebPush: info\x00" + string(uaPublic) + string(asPublic)
	ikm, err := hkdf.Key(sha256.New, shared, authSecret, keyInfo, 32)
	if err != nil {
		return nil, nil, err
	}
	if cek, err = hkdf.Key(sha256.New, ikm, salt, "Content-Encoding: aes128gcm\x00", 16); err != nil {
		return nil, nil, err
	}
	nonce, err = hkdf.Key(sha256.New, ikm, salt, "Content-Encoding: nonce\x00", 12)
	return cek, nonce, err
}

// authorization: header VAPID (JWT ES256) untuk origin layanan push.
func (v *VAPID) authorization(endpoint string, now time.Time) (string, error) {
	u, err := url.Parse(endpoint)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return "", errors.New("webpush: endpoint tidak valid")
	}
	header := b64.EncodeToString([]byte(`{"typ":"JWT","alg":"ES256"}`))
	claims, _ := json.Marshal(map[string]any{"aud": u.Scheme + "://" + u.Host, "exp": now.Add(12 * time.Hour).Unix(), "sub": v.Subject})
	signing := header + "." + b64.EncodeToString(claims)
	digest := sha256.Sum256([]byte(signing))
	r, s, err := ecdsa.Sign(rand.Reader, v.priv, digest[:])
	if err != nil {
		return "", err
	}
	sig := make([]byte, 64)
	r.FillBytes(sig[:32])
	s.FillBytes(sig[32:])
	return "vapid t=" + signing + "." + b64.EncodeToString(sig) + ", k=" + v.PublicKey(), nil
}

// Send mengirim satu pesan push. ErrGone bila langganan sudah dicabut browser.
func (v *VAPID) Send(ctx context.Context, client *http.Client, sub Subscription, payload []byte, ttl time.Duration) error {
	body, err := Encrypt(sub, payload)
	if err != nil {
		return err
	}
	auth, err := v.authorization(sub.Endpoint, time.Now())
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, sub.Endpoint, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", auth)
	req.Header.Set("Content-Encoding", "aes128gcm")
	req.Header.Set("Content-Type", "application/octet-stream")
	req.Header.Set("TTL", strconv.Itoa(int(ttl.Seconds())))
	req.Header.Set("Urgency", "normal")
	res, err := client.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	switch {
	case res.StatusCode == http.StatusNotFound || res.StatusCode == http.StatusGone:
		return ErrGone
	case res.StatusCode >= 300:
		return fmt.Errorf("webpush: layanan push menolak (%d)", res.StatusCode)
	}
	return nil
}
