// Package i18n menerjemahkan teks untuk pengguna (pesan error, notifikasi, email) ke bahasa pilihan user.
//
// Teks sumber di kode tetap Bahasa Indonesia; terjemahan Inggris dicari di sini saat respons ditulis.
// Teks yang belum punya terjemahan dikirim apa adanya (tes memastikan semua pesan error sudah ada).
package i18n

import (
	"regexp"
	"strings"

	"github.com/gofiber/fiber/v2"
)

const (
	ID = "id"
	EN = "en"
)

// LocalsKey: bahasa permintaan ini, diisi middleware sesi dari profil user.
const LocalsKey = "lang"

// Norm: "en", "en-US", "EN" → "en"; selain itu "id".
func Norm(s string) string {
	if strings.HasPrefix(strings.ToLower(strings.TrimSpace(s)), EN) {
		return EN
	}
	return ID
}

// FromCtx: bahasa user yang login; untuk tamu, bahasa pertama di header Accept-Language.
func FromCtx(c *fiber.Ctx) string {
	if l, ok := c.Locals(LocalsKey).(string); ok && l != "" {
		return Norm(l)
	}
	first, _, _ := strings.Cut(c.Get(fiber.HeaderAcceptLanguage), ",")
	return Norm(first)
}

// T menerjemahkan satu teks sumber (Bahasa Indonesia) ke lang.
func T(lang, s string) string {
	if lang != EN || s == "" {
		return s
	}
	if v, ok := en[s]; ok {
		return v
	}
	for _, p := range enPatterns {
		if p.re.MatchString(s) {
			return p.re.ReplaceAllString(s, p.to)
		}
	}
	return s
}

// Fields menerjemahkan pesan per kolom (respons 422).
func Fields(lang string, fields map[string]string) map[string]string {
	if lang != EN {
		return fields
	}
	out := make(map[string]string, len(fields))
	for k, v := range fields {
		out[k] = T(lang, v)
	}
	return out
}

var en = map[string]string{
	// umum
	"Periksa kembali isian Anda":  "Please check your input",
	"Format data tidak dikenali":  "Unrecognized data format",
	"Data tidak valid":            "Invalid data",
	"Data tidak ditemukan":        "Not found",
	"Alamat tidak ditemukan":      "Address not found",
	"Terjadi kesalahan di server": "Something went wrong on the server",
	// sesi
	"Silakan masuk terlebih dahulu":                     "Please sign in first",
	"Sesi berakhir, silakan masuk kembali":              "Your session has ended, please sign in again",
	"Asal permintaan tidak diizinkan":                   "Request origin not allowed",
	"Terlalu banyak percobaan, coba lagi sebentar lagi": "Too many attempts, try again shortly",
	"Undangan tidak ditemukan":                          "Invitation not found",
	"Halaman ini khusus Super Admin":                    "This page is for Super Admins only",
	"Halaman ini khusus Admin Klien":                    "This page is for Client Admins only",
	// profil
	"Nama 2–100 karakter":                 "Name must be 2–100 characters",
	"Pilih Bahasa Indonesia atau English": "Choose Bahasa Indonesia or English",
	"Zona waktu tidak dikenal":            "Unknown time zone",
	"jenis notifikasi tidak dikenal":      "Unknown notification type",
	// tiket
	"Tiket tidak ditemukan":                                                                "Ticket not found",
	"File lampiran tidak ditemukan":                                                        "Attachment not found",
	"Tautan lampiran tidak berlaku. Muat ulang halaman tiket.":                             "The attachment link is no longer valid. Reload the ticket page.",
	"Anda tidak punya izin untuk aksi ini":                                                 "You don't have permission for this action",
	"Status tiket sudah berubah atau perpindahan ini tidak diizinkan. Muat ulang halaman.": "The ticket status has changed or this transition isn't allowed. Reload the page.",
	"Pilih jenis laporan":                                                                  "Choose a report type",
	"Prioritas tidak dikenal":                                                              "Unknown priority",
	"Judul 3–200 karakter":                                                                 "Title must be 3–200 characters",
	"Ceritakan apa yang terjadi":                                                           "Describe what happened",
	"Lingkungan tidak dikenal":                                                             "Unknown environment",
	"Alamat halaman terlalu panjang":                                                       "Page address is too long",
	"Wajib untuk laporan bug":                                                              "Required for bug reports",
	"Pesan tidak boleh kosong":                                                             "Message can't be empty",
	"Pesan terlalu panjang":                                                                "Message is too long",
	"Produk tidak tersedia untuk akun Anda":                                                "This product isn't available for your account",
	"Tuliskan keterangannya":                                                               "Write a note",
	"Developer tidak dikenal":                                                              "Unknown developer",
	"Developer ini tidak punya akses ke produk tiket":                                      "This developer has no access to the ticket's product",
	// data induk
	"Akun ini sudah aktif atau nonaktif, jadi tidak perlu undangan.":              "This account is already active or inactive, so no invitation is needed.",
	"Undangan baru saja dikirim. Tunggu satu menit sebelum mengirim ulang.":       "An invitation was just sent. Wait a minute before resending.",
	"2–6 huruf kapital atau angka, mis. PTA":                                      "2–6 uppercase letters or digits, e.g. PTA",
	"Nama PT 2–200 karakter":                                                      "Company name must be 2–200 characters",
	"Email tidak valid":                                                           "Invalid email",
	"Isi angka 1 atau lebih, atau kosongkan bila tanpa batas":                     "Enter 1 or more, or leave empty for no limit",
	"Status tidak dikenal":                                                        "Unknown status",
	"Pilih produk":                                                                "Choose a product",
	"Awali dengan https:// atau http://":                                          "Start with https:// or http://",
	"Versi terlalu panjang":                                                       "Version is too long",
	"Tanggal tidak valid":                                                         "Invalid date",
	"Pilih peran":                                                                 "Choose a role",
	"Produk tidak dikenal":                                                        "Unknown product",
	"Nama produk 2–100 karakter":                                                  "Product name must be 2–100 characters",
	"Huruf kecil, angka, dan tanda hubung, mis. aplikasi-kasir":                   "Lowercase letters, digits, and hyphens, e.g. cashier-app",
	"Deskripsi terlalu panjang":                                                   "Description is too long",
	"Produk custom harus punya PT pemilik":                                        "A custom product needs an owner company",
	"Pilih jenis produk":                                                          "Choose a product type",
	"Kode tidak bisa diubah karena PT sudah punya tiket":                          "The code can't be changed because the company already has tickets",
	"Produk tidak ada atau sudah diarsipkan":                                      "The product doesn't exist or is archived",
	"Produk custom hanya bisa dipasang di PT pemiliknya":                          "A custom product can only be added to its owner company",
	"Produk ini sudah terpasang di PT ini":                                        "This product is already added to this company",
	"Email ini sudah terdaftar":                                                   "This email is already registered",
	"Ini Admin terakhir PT. Jadikan pengguna lain Admin dulu.":                    "This is the company's last Admin. Make another user an Admin first.",
	"Ada produk yang bukan milik PT ini":                                          "Some products don't belong to this company",
	"Email tidak bisa diubah karena akun sudah terhubung ke Google":               "The email can't be changed because the account is linked to Google",
	"PT tidak ditemukan":                                                          "Company not found",
	"Pilih developer":                                                             "Choose a developer",
	"Pilih seluruh PT atau satu produk, tidak keduanya":                           "Choose a whole company or one product, not both",
	"Pilih PT atau produk":                                                        "Choose a company or product",
	"PT atau produk tidak dikenal":                                                "Unknown company or product",
	"Anda tidak bisa mengubah peran akun sendiri":                                 "You can't change your own role",
	"Anda tidak bisa menonaktifkan akun sendiri":                                  "You can't deactivate your own account",
	"Ini Super Admin terakhir. Jadikan akun lain Super Admin dulu.":               "This is the last Super Admin. Make another account a Super Admin first.",
	"Super Admin sudah melihat semua PT tanpa perlu akses":                        "Super Admins already see every company without access grants",
	"Akun developer ini nonaktif":                                                 "This developer account is inactive",
	"PT atau produk tidak ditemukan":                                              "Company or product not found",
	"Developer ini sudah punya akses ke seluruh PT ini":                           "This developer already has access to this whole company",
	"Developer ini sudah punya akses ke produk ini":                               "This developer already has access to this product",
	"Pilih minimal satu hari kerja":                                               "Choose at least one working day",
	"Hari tidak valid":                                                            "Invalid day",
	"Hari ini tercantum dua kali":                                                 "This day is listed twice",
	"Format jam harus JJ:MM":                                                      "Time must be in HH:MM format",
	"Jam tutup harus setelah jam buka":                                            "Closing time must be after opening time",
	"Tanggal ini sudah ada di daftar libur":                                       "This date is already in the holiday list",
	"Prioritas ini tercantum dua kali":                                            "This priority is listed twice",
	"Target respons dan penyelesaian harus lebih dari 0":                          "Response and resolution targets must be more than 0",
	"Target terlalu lama (maksimal 1 tahun)":                                      "Target is too long (at most 1 year)",
	"Target respons tidak boleh lebih lama dari penyelesaian":                     "The response target can't be longer than the resolution target",
	"24 jam hanya untuk prioritas Darurat":                                        "Around the clock is only for Urgent priority",
	"Isi target untuk semua prioritas":                                            "Fill in targets for every priority",
	"Nama paket sudah dipakai":                                                    "This plan name is already used",
	"Paket ini masih dipakai kontrak atau tiket. Ganti paket di kontraknya dulu.": "This plan is still used by contracts or tickets. Change the plan on those contracts first.",
}

// Teks dengan isian (nama file, angka, kode).
var enPatterns = []struct {
	re *regexp.Regexp
	to string
}{
	{regexp.MustCompile(`^Maksimal (\d+) file sekali kirim$`), "At most $1 files per send"},
	{regexp.MustCompile(`^(.+) lebih dari (\d+) MB$`), "$1 is larger than $2 MB"},
	{regexp.MustCompile(`^(.+): tipe file tidak diterima\. Pakai gambar, video, PDF, dokumen Office, teks, atau ZIP\.$`), "$1: file type not accepted. Use images, video, PDF, Office documents, text, or ZIP."},
	{regexp.MustCompile(`^(.+) kosong$`), "$1 is empty"},
	{regexp.MustCompile(`^Kode (.+) sudah dipakai PT lain$`), "Code $1 is already used by another company"},
	{regexp.MustCompile(`^Slug (.+) sudah dipakai produk lain$`), "Slug $1 is already used by another product"},
	{regexp.MustCompile(`^Saat ini sudah ada (\d+) akun aktif$`), "There are already $1 active accounts"},
	{regexp.MustCompile(`^Batas akun PT ini \((\d+)\) sudah tercapai\. Nonaktifkan akun lain atau naikkan batasnya\.$`), "This company's account limit ($1) has been reached. Deactivate another account or raise the limit."},
	{regexp.MustCompile(`^PT ini sudah punya (\d+) Admin Klien \(batas maksimal\)$`), "This company already has $1 Client Admins (the maximum)"},
	{regexp.MustCompile(`^Email harus memakai domain (.+)$`), "Email must use the domain $1"},
	{regexp.MustCompile(`^Domain tidak valid: (.+)$`), "Invalid domain: $1"},
}
