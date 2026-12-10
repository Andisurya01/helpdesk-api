package ticket

// Lampiran tiket (PRD: Isi tiket → Lampiran; Keamanan → Lampiran).
// - File dikirim bersama tiket baru atau balasan dalam satu permintaan multipart, jadi tidak ada file yatim.
// - Tipe dicek dari isi file (bukan hanya ekstensi) dan dibatasi ke daftar aman. SVG dan HTML tidak diterima.
// - File hanya bisa diunduh lewat URL bertanda tangan (HMAC) yang berlaku singkat. URL itu hanya
//   dibagikan di detail tiket, yang sudah difilter dengan visible_client_products, jadi isolasi PT terjaga.

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"image"
	_ "image/gif"  // DecodeConfig untuk GIF
	_ "image/jpeg" // DecodeConfig untuk JPEG
	_ "image/png"  // DecodeConfig untuk PNG
	"net/http"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// MaxFilesPerSend: jumlah file per tiket baru atau per balasan.
const MaxFilesPerSend = 5

// NewFile: file mentah dari request, sebelum divalidasi.
type NewFile struct {
	Name string
	Data []byte
	// Annotated: gambar hasil coretan (panah, kotak, teks, blur) di browser.
	Annotated bool
}

type Attachment struct {
	ID        string  `json:"id"`
	MessageID *string `json:"-"`
	FileName  string  `json:"fileName"`
	MimeType  string  `json:"mimeType"`
	Size      int64   `json:"size"`
	Width     *int    `json:"width"`
	Height    *int    `json:"height"`
	Annotated bool    `json:"annotated"`
	URL       string  `json:"url"`
}

// tipe yang diterima: ekstensi → MIME yang disimpan. Isi file juga dicek supaya tidak bisa menyamar.
var allowedTypes = map[string]string{
	".png": "image/png", ".jpg": "image/jpeg", ".jpeg": "image/jpeg", ".gif": "image/gif", ".webp": "image/webp",
	".mp4": "video/mp4", ".webm": "video/webm", ".mov": "video/quicktime",
	".pdf":  "application/pdf",
	".doc":  "application/msword",
	".docx": "application/vnd.openxmlformats-officedocument.wordprocessingml.document",
	".xls":  "application/vnd.ms-excel",
	".xlsx": "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet",
	".ppt":  "application/vnd.ms-powerpoint",
	".pptx": "application/vnd.openxmlformats-officedocument.presentationml.presentation",
	".txt":  "text/plain", ".log": "text/plain", ".csv": "text/csv",
	".zip": "application/zip",
}

// sniffOK: hasil http.DetectContentType yang cocok dengan ekstensi.
func sniffOK(ext, sniffed string) bool {
	switch ext {
	case ".png", ".jpg", ".jpeg", ".gif", ".webp", ".pdf":
		return sniffed == allowedTypes[ext]
	case ".mp4", ".mov":
		return sniffed == "video/mp4" || sniffed == "application/octet-stream"
	case ".webm":
		return sniffed == "video/webm"
	case ".docx", ".xlsx", ".pptx", ".zip":
		return sniffed == "application/zip"
	case ".doc", ".xls", ".ppt":
		return sniffed == "application/octet-stream" || sniffed == "application/vnd.ms-excel" || strings.HasPrefix(sniffed, "application/")
	case ".txt", ".log", ".csv":
		return strings.HasPrefix(sniffed, "text/plain")
	}
	return false
}

// InlineTypes boleh ditampilkan langsung di browser; selain ini selalu diunduh.
var inlineTypes = map[string]bool{
	"image/png": true, "image/jpeg": true, "image/gif": true, "image/webp": true,
	"video/mp4": true, "video/webm": true, "application/pdf": true,
}

type preparedFile struct {
	name, mime string
	data       []byte
	w, h       *int
	annotated  bool
}

// prepareFiles memvalidasi semua file sekaligus. Error dikembalikan di kolom "files".
func prepareFiles(files []NewFile, maxBytes int64) ([]preparedFile, error) {
	if len(files) > MaxFilesPerSend {
		return nil, FieldErrors{"files": fmt.Sprintf("Maksimal %d file sekali kirim", MaxFilesPerSend)}
	}
	out := make([]preparedFile, 0, len(files))
	for _, f := range files {
		name := cleanFileName(f.Name)
		if len(f.Data) == 0 {
			return nil, FieldErrors{"files": name + " kosong"}
		}
		if int64(len(f.Data)) > maxBytes {
			return nil, FieldErrors{"files": fmt.Sprintf("%s lebih dari %d MB", name, maxBytes/(1<<20))}
		}
		ext := strings.ToLower(filepath.Ext(name))
		mime, ok := allowedTypes[ext]
		if !ok || !sniffOK(ext, http.DetectContentType(f.Data)) {
			return nil, FieldErrors{"files": name + ": tipe file tidak diterima. Pakai gambar, video, PDF, dokumen Office, teks, atau ZIP."}
		}
		p := preparedFile{name: name, mime: mime, data: f.Data, annotated: f.Annotated && strings.HasPrefix(mime, "image/")}
		if strings.HasPrefix(mime, "image/") {
			if cfg, _, err := image.DecodeConfig(bytes.NewReader(f.Data)); err == nil {
				p.w, p.h = &cfg.Width, &cfg.Height
			}
		}
		out = append(out, p)
	}
	return out, nil
}

// cleanFileName: hanya nama dasar, tanpa karakter kontrol, maksimal 200 karakter. Kosong → "lampiran".
func cleanFileName(name string) string {
	name = filepath.Base(strings.ReplaceAll(name, `\`, "/"))
	name = strings.Map(func(r rune) rune {
		if r < 32 || r == 127 || r == '"' {
			return -1
		}
		return r
	}, strings.TrimSpace(name))
	if name == "" || name == "." || name == "/" {
		name = "lampiran"
	}
	for utf8.RuneCountInString(name) > 200 {
		r := []rune(name)
		name = string(r[len(r)-200:])
	}
	return name
}

// saveFiles menulis file ke storage lalu mencatatnya dalam transaksi yang sama dengan tiket/pesan.
// Bila transaksi gagal, pemanggil menghapus file yang sudah tertulis lewat cleanup.
func (s PgStore) saveFiles(ctx context.Context, tx pgx.Tx, files []preparedFile, ticketID string, messageID *string, uploader, visibility string) (cleanup func(), err error) {
	var written []string
	cleanup = func() {
		for _, k := range written {
			_ = s.Files.Delete(context.Background(), k)
		}
	}
	if len(files) == 0 {
		return cleanup, nil
	}
	if s.Files == nil {
		return cleanup, fmt.Errorf("penyimpanan lampiran belum dikonfigurasi")
	}
	now := time.Now().UTC()
	for _, f := range files {
		key := fmt.Sprintf("%04d/%02d/%s", now.Year(), int(now.Month()), uuid.NewString())
		if err := s.Files.Put(ctx, key, f.data); err != nil {
			return cleanup, err
		}
		written = append(written, key)
		if _, err := tx.Exec(ctx, `
			INSERT INTO attachments (ticket_id, message_id, uploaded_by, storage_key, file_name, mime_type, size_bytes, width, height, visibility, annotated)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11)`,
			ticketID, messageID, nullable(uploader), key, f.name, f.mime, len(f.data), f.w, f.h, visibility, f.annotated); err != nil {
			return cleanup, err
		}
	}
	return cleanup, nil
}

// attachmentsFor: lampiran tiket yang boleh dilihat (klien hanya yang public).
func attachmentsFor(ctx context.Context, db DBTX, ticketID string, internal bool) ([]Attachment, error) {
	rows, err := db.Query(ctx, `
		SELECT id, message_id, file_name, mime_type, size_bytes, width, height, annotated
		FROM attachments
		WHERE ticket_id = $1 AND deleted_at IS NULL AND ($2 OR visibility = 'public')
		ORDER BY created_at, id`, ticketID, internal)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (Attachment, error) {
		var a Attachment
		err := r.Scan(&a.ID, &a.MessageID, &a.FileName, &a.MimeType, &a.Size, &a.Width, &a.Height, &a.Annotated)
		return a, err
	})
}

// StoredFile: data untuk menyajikan satu lampiran saat diunduh.
type StoredFile struct {
	StorageKey, FileName, MimeType string
	Size                           int64
}

// AttachmentFile dipanggil setelah tanda tangan URL diperiksa. Lampiran yang dihapus dianggap tidak ada.
func (s PgStore) AttachmentFile(ctx context.Context, id string) (*StoredFile, error) {
	var f StoredFile
	err := s.DB.QueryRow(ctx, `
		SELECT storage_key, file_name, mime_type, size_bytes FROM attachments WHERE id = $1 AND deleted_at IS NULL`, id).
		Scan(&f.StorageKey, &f.FileName, &f.MimeType, &f.Size)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	return &f, err
}

// ---------- URL bertanda tangan ----------

// Signer membuat dan memeriksa URL unduhan lampiran.
type Signer struct {
	Key     []byte
	BaseURL string // alamat publik API, mis. http://localhost:8095
	TTL     time.Duration
	Now     func() time.Time
}

func (s Signer) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

func (s Signer) mac(id string, exp int64) string {
	m := hmac.New(sha256.New, s.Key)
	fmt.Fprintf(m, "attachment:%s:%d", id, exp)
	return base64.RawURLEncoding.EncodeToString(m.Sum(nil))
}

func (s Signer) URL(id string) string {
	exp := s.now().Add(s.TTL).Unix()
	return fmt.Sprintf("%s/attachments/%s?exp=%d&sig=%s", strings.TrimRight(s.BaseURL, "/"), id, exp, s.mac(id, exp))
}

func (s Signer) Valid(id, expStr, sig string) bool {
	exp, err := strconv.ParseInt(expStr, 10, 64)
	if err != nil || s.now().Unix() > exp {
		return false
	}
	return hmac.Equal([]byte(sig), []byte(s.mac(id, exp)))
}

// signAll mengisi URL semua lampiran di detail tiket.
func (s Signer) signAll(d *Detail) {
	for i := range d.Attachments {
		d.Attachments[i].URL = s.URL(d.Attachments[i].ID)
	}
	for i := range d.Messages {
		for j := range d.Messages[i].Attachments {
			d.Messages[i].Attachments[j].URL = s.URL(d.Messages[i].Attachments[j].ID)
		}
	}
}
