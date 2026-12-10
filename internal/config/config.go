// Package config membaca konfigurasi aplikasi dari environment (dan file .env saat lokal).
package config

import (
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/joho/godotenv"
)

type Config struct {
	AppEnv      string // development | test | production
	Port        int
	DatabaseURL string
	WebOrigin   string // origin helpdesk-web, untuk CORS dan redirect setelah login

	SessionTTL time.Duration
	// CookieDomain kosong = cookie hanya untuk host API (cukup untuk lokal: cookie localhost berlaku di semua port).
	CookieDomain string
	// DevLogin membuka /auth/dev/login (masuk tanpa Google). Hanya bisa aktif di development.
	DevLogin bool
	// MagicLink: masuk lewat tautan email sebagai cadangan Google (PRD hal terbuka no. 4). Bawaan aktif.
	MagicLink bool

	EmailDriver string // log | smtp
	SMTPHost    string
	SMTPPort    int
	SMTPUser    string
	SMTPPass    string
	EmailFrom   string

	GoogleClientID     string
	GoogleClientSecret string
	GoogleRedirectURL  string

	StorageDir string
	// MaxUploadMB: ukuran maksimal per lampiran (MB).
	MaxUploadMB int
	// PublicURL: alamat API yang dilihat browser, untuk URL unduhan lampiran.
	PublicURL string

	// EncryptionKey: 32 byte dalam base64, untuk kolom rahasia tiket (AES-256-GCM).
	EncryptionKey string

	// Web push (VAPID). Kosong = web push mati. Buat pasangan kunci dengan: go run ./cmd/vapid
	VAPIDPublicKey  string
	VAPIDPrivateKey string
	VAPIDSubject    string
	// TelegramBotToken: token bot dari @BotFather. Kosong = Telegram mati.
	TelegramBotToken string
}

func (c Config) IsProduction() bool { return c.AppEnv == "production" }

// Load membaca .env bila ada (tidak menimpa variabel yang sudah diset), lalu memvalidasi.
func Load() (Config, error) {
	_ = godotenv.Load()

	c := Config{
		AppEnv:             get("APP_ENV", "development"),
		DatabaseURL:        os.Getenv("DATABASE_URL"),
		WebOrigin:          get("WEB_ORIGIN", "http://localhost:3005"),
		EmailDriver:        get("EMAIL_DRIVER", "log"),
		SMTPHost:           get("SMTP_HOST", "smtp.gmail.com"),
		SMTPUser:           os.Getenv("SMTP_USER"),
		SMTPPass:           os.Getenv("SMTP_PASS"),
		EmailFrom:          os.Getenv("EMAIL_FROM"),
		GoogleClientID:     os.Getenv("GOOGLE_CLIENT_ID"),
		GoogleClientSecret: os.Getenv("GOOGLE_CLIENT_SECRET"),
		GoogleRedirectURL:  get("GOOGLE_REDIRECT_URL", "http://localhost:8095/auth/google/callback"),
		StorageDir:         get("STORAGE_DIR", "storage"),
		PublicURL:          os.Getenv("API_PUBLIC_URL"),
		EncryptionKey:      os.Getenv("ENCRYPTION_KEY"),
		VAPIDPublicKey:     os.Getenv("VAPID_PUBLIC_KEY"),
		VAPIDPrivateKey:    os.Getenv("VAPID_PRIVATE_KEY"),
		VAPIDSubject:       os.Getenv("VAPID_SUBJECT"),
		TelegramBotToken:   os.Getenv("TELEGRAM_BOT_TOKEN"),
		CookieDomain:       os.Getenv("COOKIE_DOMAIN"),
		DevLogin:           os.Getenv("DEV_LOGIN") == "true",
		MagicLink:          get("MAGIC_LINK", "true") != "false",
	}

	var errs []error
	var err error
	if c.Port, err = getInt("APP_PORT", 8095); err != nil {
		errs = append(errs, err)
	}
	if c.SMTPPort, err = getInt("SMTP_PORT", 587); err != nil {
		errs = append(errs, err)
	}
	ttlHours, err := getInt("SESSION_TTL_HOURS", 24*14)
	if err != nil {
		errs = append(errs, err)
	}
	c.SessionTTL = time.Duration(ttlHours) * time.Hour
	if c.MaxUploadMB, err = getInt("MAX_UPLOAD_MB", 20); err != nil {
		errs = append(errs, err)
	} else if c.MaxUploadMB < 1 || c.MaxUploadMB > 200 {
		errs = append(errs, fmt.Errorf("MAX_UPLOAD_MB harus 1–200, dapat %d", c.MaxUploadMB))
	}
	if c.PublicURL == "" {
		c.PublicURL = fmt.Sprintf("http://localhost:%d", c.Port)
	}

	if c.DatabaseURL == "" {
		errs = append(errs, errors.New("DATABASE_URL wajib diisi"))
	}
	switch c.AppEnv {
	case "development", "test", "production":
	default:
		errs = append(errs, fmt.Errorf("APP_ENV tidak dikenal: %q", c.AppEnv))
	}
	switch c.EmailDriver {
	case "log":
	case "smtp":
		if c.SMTPUser == "" || c.SMTPPass == "" || c.EmailFrom == "" {
			errs = append(errs, errors.New("EMAIL_DRIVER=smtp butuh SMTP_USER, SMTP_PASS, dan EMAIL_FROM"))
		}
	default:
		errs = append(errs, fmt.Errorf("EMAIL_DRIVER tidak dikenal: %q", c.EmailDriver))
	}
	if c.DevLogin && c.AppEnv != "development" {
		errs = append(errs, errors.New("DEV_LOGIN=true hanya boleh di APP_ENV=development"))
	}
	if c.IsProduction() && (c.GoogleClientID == "" || c.GoogleClientSecret == "") {
		errs = append(errs, errors.New("GOOGLE_CLIENT_ID dan GOOGLE_CLIENT_SECRET wajib diisi di production"))
	}
	if c.IsProduction() && c.EncryptionKey == "" {
		errs = append(errs, errors.New("ENCRYPTION_KEY wajib diisi di production"))
	}
	c.WebOrigin = strings.TrimRight(c.WebOrigin, "/")

	return c, errors.Join(errs...)
}

func get(key, def string) string {
	if v, ok := os.LookupEnv(key); ok && v != "" {
		return v
	}
	return def
}

func getInt(key string, def int) (int, error) {
	v := os.Getenv(key)
	if v == "" {
		return def, nil
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		return 0, fmt.Errorf("%s harus angka: %q", key, v)
	}
	return n, nil
}
