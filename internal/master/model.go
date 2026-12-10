// Package master berisi data induk yang dikelola Super Admin: PT, produk, Produk Klien, dan akun klien per PT.
// Aturan akun klien (PRD: Aturan akun klien) diterapkan di sini, di dalam transaksi yang mengunci baris PT.
package master

import (
	"errors"
	"net/mail"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

// FieldErrors dikirim ke web sebagai 422 supaya pesan muncul di bawah kolom yang salah.
type FieldErrors map[string]string

func (f FieldErrors) Error() string { return "input tidak valid" }

func (f FieldErrors) orNil() error {
	if len(f) == 0 {
		return nil
	}
	return f
}

var (
	ErrNotFound  = errors.New("data tidak ditemukan")
	ErrForbidden = errors.New("khusus Super Admin")
)

var (
	codeRe   = regexp.MustCompile(`^[A-Z0-9]{2,6}$`)
	slugRe   = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)
	domainRe = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]*[a-z0-9])?(\.[a-z0-9]([a-z0-9-]*[a-z0-9])?)+$`)
	uuidRe   = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)
	nonSlug  = regexp.MustCompile(`[^a-z0-9]+`)
)

func isUUID(s string) bool { return uuidRe.MatchString(s) }

var (
	OrgStatuses = []string{"active", "locked", "inactive"}
	ClientRoles = []string{"admin", "member", "viewer"}
)

// MaxAdmins: Admin Klien maksimal 2 per PT (PRD: Aturan akun klien no. 2).
const MaxAdmins = 2

// ---------- PT ----------

type OrgInput struct {
	Code                string     `json:"code"`
	Name                string     `json:"name"`
	Address             string     `json:"address"`
	Email               string     `json:"email"`
	Phone               string     `json:"phone"`
	Notes               string     `json:"notes"`
	MaxUsers            *int       `json:"maxUsers"`
	AllowedEmailDomains []string   `json:"allowedEmailDomains"`
	Status              string     `json:"status"`     // hanya saat ubah
	FirstAdmin          *UserInput `json:"firstAdmin"` // hanya saat buat, opsional
}

func (in *OrgInput) Normalize() {
	in.Code = strings.ToUpper(strings.TrimSpace(in.Code))
	in.Name = strings.TrimSpace(in.Name)
	in.Address = strings.TrimSpace(in.Address)
	in.Email = strings.ToLower(strings.TrimSpace(in.Email))
	in.Phone = strings.TrimSpace(in.Phone)
	in.Notes = strings.TrimSpace(in.Notes)
	domains := []string{}
	for _, d := range in.AllowedEmailDomains {
		d = strings.TrimPrefix(strings.ToLower(strings.TrimSpace(d)), "@")
		if d != "" && !slices.Contains(domains, d) {
			domains = append(domains, d)
		}
	}
	in.AllowedEmailDomains = domains
	if in.FirstAdmin != nil {
		in.FirstAdmin.Normalize()
		in.FirstAdmin.Role = "admin"
		if in.FirstAdmin.Name == "" && in.FirstAdmin.Email == "" {
			in.FirstAdmin = nil
		}
	}
}

func (in OrgInput) Validate(update bool) error {
	e := FieldErrors{}
	if !codeRe.MatchString(in.Code) {
		e["code"] = "2–6 huruf kapital atau angka, mis. PTA"
	}
	if n := utf8.RuneCountInString(in.Name); n < 2 || n > 200 {
		e["name"] = "Nama PT 2–200 karakter"
	}
	if in.Email != "" && !validEmail(in.Email) {
		e["email"] = "Email tidak valid"
	}
	if in.MaxUsers != nil && (*in.MaxUsers < 1 || *in.MaxUsers > 10000) {
		e["maxUsers"] = "Isi angka 1 atau lebih, atau kosongkan bila tanpa batas"
	}
	for _, d := range in.AllowedEmailDomains {
		if !domainRe.MatchString(d) {
			e["allowedEmailDomains"] = "Domain tidak valid: " + d
			break
		}
	}
	if update && !slices.Contains(OrgStatuses, in.Status) {
		e["status"] = "Status tidak dikenal"
	}
	if !update && in.FirstAdmin != nil {
		for k, v := range in.FirstAdmin.validate(false) {
			e["firstAdmin."+k] = v
		}
		if len(in.AllowedEmailDomains) > 0 && !emailInDomains(in.FirstAdmin.Email, in.AllowedEmailDomains) {
			e["firstAdmin.email"] = "Email harus memakai domain " + strings.Join(in.AllowedEmailDomains, ", ")
		}
	}
	return e.orNil()
}

type OrgSummary struct {
	ID          string    `json:"id"`
	Code        string    `json:"code"`
	Name        string    `json:"name"`
	Status      string    `json:"status"`
	MaxUsers    *int      `json:"maxUsers"`
	UserCount   int       `json:"userCount"`
	Products    int       `json:"productCount"`
	OpenTickets int       `json:"openTickets"`
	CreatedAt   time.Time `json:"createdAt"`
}

type OrgDetail struct {
	OrgSummary
	Address             *string           `json:"address"`
	Email               *string           `json:"email"`
	Phone               *string           `json:"phone"`
	Notes               *string           `json:"notes"`
	AllowedEmailDomains []string          `json:"allowedEmailDomains"`
	CodeLocked          bool              `json:"codeLocked"`
	ClientProducts      []ClientProduct   `json:"clientProducts"`
	Users               []OrgUser         `json:"users"`
	AvailableProducts   []ProductOption   `json:"availableProducts"`
	DeveloperAccess     []AccessGrant     `json:"developerAccess"`
	Developers          []DeveloperOption `json:"developers"`
	SLAPolicies         []NamedOption     `json:"slaPolicies"`
}

type NamedOption struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// ---------- Produk Klien ----------

type ClientProductInput struct {
	ProductID        string `json:"productId"` // hanya saat pasang
	ProductionURL    string `json:"productionUrl"`
	StagingURL       string `json:"stagingUrl"`
	InstalledVersion string `json:"installedVersion"`
	GoLiveDate       string `json:"goLiveDate"` // YYYY-MM-DD atau kosong
	Status           string `json:"status"`     // hanya saat ubah
}

func (in *ClientProductInput) Normalize() {
	in.ProductionURL = strings.TrimSpace(in.ProductionURL)
	in.StagingURL = strings.TrimSpace(in.StagingURL)
	in.InstalledVersion = strings.TrimSpace(in.InstalledVersion)
	in.GoLiveDate = strings.TrimSpace(in.GoLiveDate)
}

func (in ClientProductInput) Validate(update bool) error {
	e := FieldErrors{}
	if !update && !isUUID(in.ProductID) {
		e["productId"] = "Pilih produk"
	}
	if in.ProductionURL != "" && !validURL(in.ProductionURL) {
		e["productionUrl"] = "Awali dengan https:// atau http://"
	}
	if in.StagingURL != "" && !validURL(in.StagingURL) {
		e["stagingUrl"] = "Awali dengan https:// atau http://"
	}
	if utf8.RuneCountInString(in.InstalledVersion) > 50 {
		e["installedVersion"] = "Versi terlalu panjang"
	}
	if in.GoLiveDate != "" {
		if _, err := time.Parse("2006-01-02", in.GoLiveDate); err != nil {
			e["goLiveDate"] = "Tanggal tidak valid"
		}
	}
	if update && in.Status != "active" && in.Status != "inactive" {
		e["status"] = "Status tidak dikenal"
	}
	return e.orNil()
}

type ClientProduct struct {
	ID               string     `json:"id"`
	ProductID        string     `json:"productId"`
	ProductName      string     `json:"productName"`
	ProductKind      string     `json:"productKind"`
	ProductionURL    *string    `json:"productionUrl"`
	StagingURL       *string    `json:"stagingUrl"`
	InstalledVersion *string    `json:"installedVersion"`
	GoLiveDate       *string    `json:"goLiveDate"`
	Status           string     `json:"status"`
	OpenTickets      int        `json:"openTickets"`
	Contracts        []Contract `json:"contracts"`
}

// ---------- akun klien ----------

type UserInput struct {
	Name       string   `json:"name"`
	Email      string   `json:"email"`
	Role       string   `json:"role"`
	ProductIDs []string `json:"productIds"` // Produk Klien untuk Anggota/Pemantau; Admin otomatis semua
	Status     string   `json:"status"`     // hanya saat ubah: active | inactive
}

func (in *UserInput) Normalize() {
	in.Name = strings.TrimSpace(in.Name)
	in.Email = strings.ToLower(strings.TrimSpace(in.Email))
	ids := []string{}
	for _, id := range in.ProductIDs {
		if !slices.Contains(ids, id) {
			ids = append(ids, id)
		}
	}
	in.ProductIDs = ids
}

func (in UserInput) validate(update bool) FieldErrors {
	e := FieldErrors{}
	if n := utf8.RuneCountInString(in.Name); n < 2 || n > 100 {
		e["name"] = "Nama 2–100 karakter"
	}
	if !validEmail(in.Email) {
		e["email"] = "Email tidak valid"
	}
	if !slices.Contains(ClientRoles, in.Role) {
		e["role"] = "Pilih peran"
	}
	for _, id := range in.ProductIDs {
		if !isUUID(id) {
			e["productIds"] = "Produk tidak dikenal"
		}
	}
	if update && in.Status != "active" && in.Status != "inactive" {
		e["status"] = "Status tidak dikenal"
	}
	return e
}

func (in UserInput) Validate(update bool) error { return in.validate(update).orNil() }

type OrgUser struct {
	ID          string     `json:"id"`
	Name        string     `json:"name"`
	Email       string     `json:"email"`
	Role        string     `json:"role"`
	Status      string     `json:"status"`
	LastLoginAt *time.Time `json:"lastLoginAt"`
	ProductIDs  []string   `json:"productIds"`
	EmailLocked bool       `json:"emailLocked"` // sudah terikat akun Google, email tidak bisa diubah
}

// ---------- produk ----------

type ProductInput struct {
	Name                string `json:"name"`
	Slug                string `json:"slug"`
	Kind                string `json:"kind"`                // hanya saat buat: custom | own
	OwnerOrganizationID string `json:"ownerOrganizationId"` // hanya saat buat, wajib untuk custom
	Description         string `json:"description"`
	Archived            bool   `json:"archived"` // hanya saat ubah
}

func (in *ProductInput) Normalize() {
	in.Name = strings.TrimSpace(in.Name)
	in.Slug = strings.TrimSpace(in.Slug)
	in.Description = strings.TrimSpace(in.Description)
	if in.Slug == "" {
		in.Slug = Slugify(in.Name)
	}
	if in.Kind != "custom" {
		in.OwnerOrganizationID = ""
	}
}

func (in ProductInput) Validate(update bool) error {
	e := FieldErrors{}
	if n := utf8.RuneCountInString(in.Name); n < 2 || n > 100 {
		e["name"] = "Nama produk 2–100 karakter"
	}
	if !slugRe.MatchString(in.Slug) || len(in.Slug) > 60 {
		e["slug"] = "Huruf kecil, angka, dan tanda hubung, mis. aplikasi-kasir"
	}
	if utf8.RuneCountInString(in.Description) > 2000 {
		e["description"] = "Deskripsi terlalu panjang"
	}
	if !update {
		switch in.Kind {
		case "own":
		case "custom":
			if !isUUID(in.OwnerOrganizationID) {
				e["ownerOrganizationId"] = "Produk custom harus punya PT pemilik"
			}
		default:
			e["kind"] = "Pilih jenis produk"
		}
	}
	return e.orNil()
}

type Product struct {
	ID          string    `json:"id"`
	Name        string    `json:"name"`
	Slug        string    `json:"slug"`
	Kind        string    `json:"kind"`
	OwnerOrg    *OrgRef   `json:"ownerOrg"`
	Description *string   `json:"description"`
	Archived    bool      `json:"archived"`
	OrgCount    int       `json:"orgCount"`
	CreatedAt   time.Time `json:"createdAt"`
}

type OrgRef struct {
	ID   string `json:"id"`
	Code string `json:"code"`
	Name string `json:"name"`
}

type ProductOption struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Kind string `json:"kind"`
}

// ---------- bantu ----------

// Slugify: "Aplikasi Kasir v2" → "aplikasi-kasir-v2".
func Slugify(s string) string {
	return strings.Trim(nonSlug.ReplaceAllString(strings.ToLower(s), "-"), "-")
}

func validEmail(s string) bool {
	if len(s) > 254 || strings.ContainsAny(s, " \t<>") {
		return false
	}
	a, err := mail.ParseAddress(s)
	return err == nil && a.Address == s && strings.Contains(s[strings.LastIndex(s, "@"):], ".")
}

func validURL(s string) bool {
	return (strings.HasPrefix(s, "https://") || strings.HasPrefix(s, "http://")) && len(s) > 10 && len(s) <= 500 && !strings.ContainsAny(s, " \t")
}

func emailInDomains(email string, domains []string) bool {
	at := strings.LastIndex(email, "@")
	return at >= 0 && slices.Contains(domains, email[at+1:])
}
