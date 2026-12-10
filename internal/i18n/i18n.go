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
	"Nama 2–100 karakter":                            "Name must be 2–100 characters",
	"Pilih Bahasa Indonesia atau English":            "Choose Bahasa Indonesia or English",
	"Zona waktu tidak dikenal":                       "Unknown time zone",
	"jenis notifikasi tidak dikenal":                 "Unknown notification type",
	"Ringkasan email tidak tersedia untuk akun Anda": "Email summaries aren't available for your account",
	"Jam kirim harus antara 0 dan 23":                "The send hour must be between 0 and 23",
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
	"Pilih jenis kontrak":                                                         "Choose a contract type",
	"Tanggal selesai harus setelah tanggal mulai":                                 "End date must be after the start date",
	"Paket SLA tidak dikenal":                                                     "Unknown SLA plan",
	"Pilih satuan kuota":                                                          "Choose a quota unit",
	"Isi jumlah kuota lebih dari 0":                                               "Enter a quota greater than 0",
	"Pilih periode kuota":                                                         "Choose a quota period",
	"Isi tarif":                                                                   "Enter a rate",
	"Pilih satuan tarif":                                                          "Choose a rate unit",
	"Pilih mode revisi":                                                           "Choose a revision mode",
	"Catatan terlalu panjang":                                                     "Note is too long",
	"Periode ini bertabrakan dengan kontrak lain untuk produk yang sama":          "This period overlaps another contract for the same product",
	"Kontrak ini sudah dipakai tiket, jadi tidak bisa dihapus. Ubah tanggal selesainya bila kontrak berhenti lebih awal.": "This contract is already used by tickets, so it can't be deleted. Change its end date if the contract stops early.",
	"Isi perkiraan jam lebih dari 0":                                  "Enter estimated hours greater than 0",
	"Isi perkiraan biaya untuk kontrak berbayar":                      "Enter an estimated cost for a paid contract",
	"Biaya tidak boleh negatif":                                       "Cost can't be negative",
	"Estimasi ini melebihi sisa kuota. Tuliskan catatan untuk klien.": "This estimate exceeds the remaining quota. Write a note for the client.",
	"Pilih setujui atau tolak":                                        "Choose approve or reject",
	"Tuliskan alasan penolakan":                                       "Write the reason for rejecting",
	"Estimasi hanya boleh dilewati untuk kontrak mode gratis. Kirim estimasi untuk disetujui klien.": "Estimates can only be skipped on free-mode contracts. Send an estimate for the client to approve.",
	"Tuliskan alasan melewati estimasi":                                   "Write why the estimate is skipped",
	"Pilih puas atau tidak puas":                                          "Choose satisfied or not satisfied",
	"Komentar terlalu panjang":                                            "Comment is too long",
	"Tiket asal tidak ditemukan atau masih terbuka":                       "The original ticket wasn't found or is still open",
	"Batas buka ulang sudah lewat. Buat laporan lanjutan dari tiket ini.": "The reopen window has passed. Create a follow-up report from this ticket.",
	"Pengingat harus sebelum tutup otomatis":                              "The reminder must come before the automatic close",
	"Pilih jenis pengumuman":                                              "Choose an announcement type",
	"Pilih produk atau Produk Klien":                                      "Choose a product or Client Product",
	"Pilih salah satu: produk atau Produk Klien":                          "Choose only one: a product or a Client Product",
	"Produk tidak ditemukan":                                              "Product not found",
	"Judul wajib diisi":                                                   "Title is required",
	"Judul maksimal 200 karakter":                                         "Title can be at most 200 characters",
	"Isi maksimal 5000 karakter":                                          "Content can be at most 5000 characters",
	"Waktu selesai harus setelah waktu mulai":                             "The end time must be after the start time",
	"Tiket ini sudah ditutup":                                             "This ticket is already closed",
	"Label tidak dikenal":                                                 "Unknown label",
	"Isi tanggal kerja":                                                   "Enter the work date",
	"Tanggal kerja tidak boleh di masa depan":                             "The work date can't be in the future",
	"Isi durasi 1 menit sampai 24 jam":                                    "Enter a duration from 1 minute to 24 hours",
	"Catatan maksimal 500 karakter":                                       "Note can be at most 500 characters",
	"Isi nama rahasia, mis. Akses cPanel":                                 "Enter a name for the secret, e.g. cPanel access",
	"Nama maksimal 100 karakter":                                          "Name can be at most 100 characters",
	"Isi rahasianya":                                                      "Enter the secret",
	"Isi maksimal 4000 karakter":                                          "Content can be at most 4000 characters",
	"Rahasia ini sudah dihapus karena tiket ditutup":                      "This secret was deleted because the ticket was closed",
	"Kolom rahasia belum aktif karena ENCRYPTION_KEY belum diisi":         "Secret fields aren't active because ENCRYPTION_KEY is not set",
	"Kunci enkripsi tidak cocok, rahasia tidak bisa dibuka":               "The encryption key doesn't match, so the secret can't be opened",
	"Isi nama template":                                                   "Enter a template name",
	"Isi balasan Bahasa Indonesia":                                        "Enter the Indonesian reply",
	"Isi balasan Bahasa Inggris":                                          "Enter the English reply",
	"Balasan terlalu panjang":                                             "Reply is too long",
	"Isi nama label":                                                      "Enter a label name",
	"Nama label maksimal 40 karakter":                                     "Label name can be at most 40 characters",
	"Warna tidak dikenal":                                                 "Unknown color",
	"Label dengan nama ini sudah ada":                                     "A label with this name already exists",
	"Nilai tidak dikenali":                                                "Unrecognized value",
	"Wajib diisi":                                                         "Required",
	"Maksimal 500 karakter":                                               "At most 500 characters",
	"Isi angka":                                                           "Enter a number",
	"Isi tanggal":                                                         "Enter a date",
	"Pilih salah satu pilihan":                                            "Choose one of the options",
	"Kunci memakai huruf kecil, angka, dan garis bawah, diawali huruf (mis. nomor_struk)": "The key uses lowercase letters, numbers, and underscores, starting with a letter (e.g. receipt_no)",
	"Label wajib diisi":                                                                       "Label is required",
	"Label maksimal 100 karakter":                                                             "Label can be at most 100 characters",
	"Pilih tipe field":                                                                        "Choose a field type",
	"Isi minimal 2 pilihan":                                                                   "Enter at least 2 options",
	"Pilih minimal satu tipe tiket":                                                           "Choose at least one ticket type",
	"Kunci ini sudah dipakai field lain di produk ini":                                        "This key is already used by another field on this product",
	"Notifikasi push belum diaktifkan di server":                                              "Push notifications aren't enabled on the server yet",
	"Data langganan push tidak valid":                                                         "Invalid push subscription data",
	"Perangkat ini belum berlangganan notifikasi":                                             "This device isn't subscribed to notifications yet",
	"Langganan di perangkat ini sudah tidak berlaku. Aktifkan ulang.":                         "The subscription on this device has expired. Turn it on again.",
	"Layanan push browser tidak bisa dihubungi, coba lagi nanti":                              "The browser's push service can't be reached, try again later",
	"Telegram hanya untuk tim internal":                                                       "Telegram is for the internal team only",
	"Bot Telegram belum diaktifkan di server":                                                 "The Telegram bot isn't enabled on the server yet",
	"Telegram tidak bisa dihubungi, coba lagi nanti":                                          "Telegram can't be reached, try again later",
	"Mode lihat sebagai klien hanya untuk melihat. Keluar dari mode ini untuk mengubah data.": "View-as-client mode is read-only. Exit this mode to change data.",
	"Hanya Super Admin yang bisa melihat sebagai klien":                                       "Only Super Admins can view as a client",
	"Pilih user klien":                                                                        "Choose a client user",
	"User klien tidak ditemukan atau tidak aktif":                                             "Client user not found or inactive",
	"Notifikasi di perangkat ini sudah aktif.":                                                "Notifications are on for this device.",
	"Telegram terhubung. Notifikasi penting tiket akan dikirim ke sini.":                      "Telegram connected. Important ticket notifications will be sent here.",
	"Chat ID berupa angka, mis. 123456789":                                                    "Chat ID is a number, e.g. 123456789",
	"Chat tidak ditemukan. Buka bot di Telegram dan kirim /start dulu.":                       "Chat not found. Open the bot in Telegram and send /start first.",
	// Fase 3: Issue Induk dan relasi tiket.
	"Judul minimal 3 karakter":                                    "Title must be at least 3 characters",
	"Lepas dulu semua tiket dari issue ini":                       "Unlink all tickets from this issue first",
	"Issue sudah selesai. Buka ulang dulu untuk menautkan tiket.": "This issue is already resolved. Reopen it first to link tickets.",
	"Tiket harus dari produk yang sama dengan issue":              "The ticket must be for the same product as the issue",
	"Tiket sudah tertaut ke issue lain":                           "The ticket is already linked to another issue",
	"Issue sudah selesai":                                         "The issue is already resolved",
	"Ada tiket tertaut dari PT yang tidak bisa Anda akses. Minta Super Admin menyelesaikan issue ini.": "Some linked tickets belong to companies you can't access. Ask a Super Admin to resolve this issue.",
	"Issue tidak ditemukan":                             "Issue not found",
	"Tidak bisa menautkan tiket ke dirinya sendiri":     "A ticket can't be linked to itself",
	"Isi nomor tiket utama":                             "Enter the main ticket number",
	"Tidak bisa menggabungkan tiket ke dirinya sendiri": "A ticket can't be merged into itself",
	"Tiket utama sudah ditutup":                         "The main ticket is already closed",
	"Tiket utama harus dari PT dan produk yang sama. Untuk PT lain, pakai Issue Induk.": "The main ticket must be from the same company and product. For other companies, use a parent issue.",
	"Tiket utama sudah digabung ke tiket lain":                                          "The main ticket has already been merged into another ticket",
	// Fase 3: rilis dan changelog.
	"Isi nomor versi": "Enter a version number",
	"Versi maksimal 40 karakter tanpa spasi, mis. v1.4.0":                   "Version: at most 40 characters without spaces, e.g. v1.4.0",
	"Catatan rilis terlalu panjang":                                         "Release notes are too long",
	"Status rilis tidak dikenal":                                            "Unknown release status",
	"Versi ini sudah ada untuk produk ini":                                  "This version already exists for this product",
	"Rilis sudah terpasang di PT. Versi dan status tidak bisa diubah lagi.": "This release is already deployed to a company. Its version and status can no longer be changed.",
	"Rilis yang sudah terpasang tidak bisa dihapus":                         "A deployed release can't be deleted",
	"Rilis tidak ditemukan":                                                 "Release not found",
	// Fase 4: widget lapor masalah.
	"Label maksimal 80 karakter":                                                "Label can be at most 80 characters",
	"Isi minimal satu domain, mis. https://app.contoh.co.id":                    "Enter at least one domain, e.g. https://app.example.com",
	"Terlalu banyak domain untuk satu kunci":                                    "Too many domains for one key",
	"Kunci widget tidak ditemukan atau sudah dicabut":                           "Widget key not found or already revoked",
	"Kunci widget belum bisa dibuat karena ENCRYPTION_KEY belum diisi":          "Widget keys can't be created because ENCRYPTION_KEY is not set",
	"Widget tidak aktif untuk situs ini":                                        "The widget isn't active for this site",
	"Terlalu banyak laporan dari perangkat ini. Coba lagi beberapa menit lagi.": "Too many reports from this device. Try again in a few minutes.",
	"Isi email Anda supaya tim bisa menghubungi":                                "Enter your email so the team can contact you",
	"Screenshot harus berupa gambar":                                            "The screenshot must be an image",
	"Hanya satu screenshot per laporan":                                         "Only one screenshot per report",
	"Tiket sudah terpasang di production lewat rilisnya, tidak bisa dipindah":   "The ticket is already in production through its release and can't be moved",
	"Tiket harus dari produk yang sama dengan rilis":                            "The ticket must be for the same product as the release",
	"Pilih PT tempat rilis dipasang":                                            "Choose the company where the release is deployed",
	"Rilis ini sudah terpasang di PT tersebut":                                  "This release is already deployed to that company",
	"Bulan tidak valid":                                                         "Invalid month",
	// Fase 4: integrasi GitHub.
	"Integrasi GitHub belum diatur":                                       "The GitHub integration isn't set up",
	"Isi webhook terlalu besar":                                           "The webhook payload is too large",
	"Tanda tangan webhook tidak valid":                                    "Invalid webhook signature",
	"Isi webhook tidak dikenali":                                          "Unrecognized webhook payload",
	"Rahasia webhook belum bisa dibuat karena ENCRYPTION_KEY belum diisi": "The webhook secret can't be created because ENCRYPTION_KEY is not set",
	"Rahasia webhook belum dibuat":                                        "No webhook secret has been created yet",
	// Fase 4: knowledge base.
	"Slug hanya boleh huruf kecil, angka, dan tanda hubung (maks 100 karakter)": "The slug may only contain lowercase letters, numbers, and hyphens (max 100 characters)",
	"Isi artikel terlalu panjang":                                 "The article body is too long",
	"Visibilitas tidak dikenal":                                   "Unknown visibility",
	"Bahasa tidak dikenal":                                        "Unknown language",
	"Artikel umum (tanpa produk) hanya bisa dikelola Super Admin": "General articles (without a product) can only be managed by a Super Admin",
	"Artikel sumber sudah punya terjemahan":                       "The source article already has a translation",
	"Slug ini sudah dipakai artikel lain dalam bahasa yang sama":  "This slug is already used by another article in the same language",
	"Artikel sumber terjemahan tidak ditemukan":                   "The source article for this translation was not found",
	"Bahasa harus berbeda dari pasangan terjemahannya":            "The language must differ from its translation pair",
	"Isi artikel sebelum diterbitkan":                             "Fill in the article body before publishing",
	"Hanya tiket Selesai yang bisa dijadikan artikel":             "Only resolved tickets can be turned into an article",
	"Artikel tidak ditemukan":                                     "Article not found",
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
	{regexp.MustCompile(`^Isi angka (\d+)–(\d+)$`), "Enter a number from $1 to $2"},
}
