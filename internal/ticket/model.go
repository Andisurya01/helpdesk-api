// Package ticket berisi modul tiket: buat, daftar, detail, percakapan, alur status, assign.
//
// Isolasi data: semua query memakai fungsi SQL visible_client_products(user) (migrasi 00006),
// sehingga user hanya pernah melihat tiket dari Produk Klien yang boleh ia lihat.
package ticket

import (
	"errors"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"helpdesk-api/internal/auth"
	"helpdesk-api/internal/sla"
)

// ---------- nilai enum (sama dengan CHECK di migrasi 00004) ----------

var (
	Types      = []string{"bug", "revision", "feature", "question"}
	Priorities = []string{"low", "medium", "high", "urgent"}
	Statuses   = []string{"new", "triage", "need_info", "estimating", "awaiting_approval", "in_progress", "in_review", "ready_for_uat", "resolved", "cancelled"}
)

// Status yang menunggu klien: dipakai untuk waiting_since dan banner "Perlu tindakan Anda".
var waitingOnClient = []string{"need_info", "awaiting_approval", "ready_for_uat"}

func IsWaiting(status string) bool { return slices.Contains(waitingOnClient, status) }
func IsClosed(status string) bool  { return status == "resolved" || status == "cancelled" }

// ---------- pelaku ----------

// Actor adalah ringkasan user yang sedang login, dipakai untuk semua keputusan izin.
type Actor struct {
	UserID       string
	Internal     bool
	InternalRole string // super_admin | developer
	ClientRole   string // admin | member | viewer
}

func ActorFrom(su *auth.SessionUser) Actor {
	a := Actor{UserID: su.UserID, Internal: su.UserType == auth.UserInternal}
	if su.InternalRole != nil {
		a.InternalRole = *su.InternalRole
	}
	if su.ClientRole != nil {
		a.ClientRole = *su.ClientRole
	}
	return a
}

// Pemantau hanya bisa melihat. Semua peran lain boleh membuat tiket dan membalas publik.
func (a Actor) CanWrite() bool {
	return a.Internal || a.ClientRole == "admin" || a.ClientRole == "member"
}

// ---------- input ----------

type CreateInput struct {
	ClientProductID string         `json:"clientProductId"`
	Type            string         `json:"type"`
	Priority        string         `json:"priority"`
	Title           string         `json:"title"`
	Description     string         `json:"description"`
	Environment     string         `json:"environment"`
	PageURL         string         `json:"pageUrl"`
	Steps           string         `json:"steps"`
	Expected        string         `json:"expected"`
	Actual          string         `json:"actual"`
	ClientInfo      map[string]any `json:"clientInfo"`
	// FollowUpOf: nomor tiket lama yang sudah ditutup (laporan lanjutan).
	FollowUpOf string `json:"followUpOf"`
	// CustomFields: nilai field tambahan produk, per key.
	CustomFields map[string]any `json:"customFields"`
}

// FieldErrors dikirim ke web sebagai 422 supaya pesan muncul di bawah kolom yang salah.
type FieldErrors map[string]string

func (f FieldErrors) Error() string { return "input tidak valid" }

func (in *CreateInput) Normalize() {
	in.Title = strings.TrimSpace(in.Title)
	in.Description = strings.TrimSpace(in.Description)
	in.PageURL = strings.TrimSpace(in.PageURL)
	in.Steps = strings.TrimSpace(in.Steps)
	in.Expected = strings.TrimSpace(in.Expected)
	in.Actual = strings.TrimSpace(in.Actual)
	in.FollowUpOf = strings.ToUpper(strings.TrimSpace(in.FollowUpOf))
	if in.Priority == "" {
		in.Priority = "medium"
	}
}

func (in CreateInput) Validate() error {
	e := FieldErrors{}
	if in.ClientProductID == "" {
		e["clientProductId"] = "Pilih produk"
	}
	if !slices.Contains(Types, in.Type) {
		e["type"] = "Pilih jenis laporan"
	}
	if !slices.Contains(Priorities, in.Priority) {
		e["priority"] = "Prioritas tidak dikenal"
	}
	if n := utf8.RuneCountInString(in.Title); n < 3 || n > 200 {
		e["title"] = "Judul 3–200 karakter"
	}
	if in.Description == "" {
		e["description"] = "Ceritakan apa yang terjadi"
	} else if utf8.RuneCountInString(in.Description) > 20000 {
		e["description"] = "Deskripsi terlalu panjang"
	}
	if in.Environment != "" && in.Environment != "production" && in.Environment != "staging" {
		e["environment"] = "Lingkungan tidak dikenal"
	}
	if utf8.RuneCountInString(in.PageURL) > 500 {
		e["pageUrl"] = "Alamat halaman terlalu panjang"
	}
	if in.Type == "bug" {
		if in.Steps == "" {
			e["steps"] = "Wajib untuk laporan bug"
		}
		if in.Expected == "" {
			e["expected"] = "Wajib untuk laporan bug"
		}
		if in.Actual == "" {
			e["actual"] = "Wajib untuk laporan bug"
		}
	}
	if len(e) > 0 {
		return e
	}
	return nil
}

func ValidateBody(body string) (string, error) {
	body = strings.TrimSpace(body)
	if body == "" {
		return "", FieldErrors{"body": "Pesan tidak boleh kosong"}
	}
	if utf8.RuneCountInString(body) > 20000 {
		return "", FieldErrors{"body": "Pesan terlalu panjang"}
	}
	return body, nil
}

// ---------- data keluar ----------

// Person adalah nama yang ditampilkan. Untuk klien, semua orang internal menjadi "Tim Support".
type Person struct {
	ID      *string `json:"id"`
	Name    string  `json:"name"`
	Support bool    `json:"support"`
}

type Summary struct {
	TicketNo      string  `json:"ticketNo"`
	Title         string  `json:"title"`
	Type          string  `json:"type"`
	Priority      string  `json:"priority"`
	Status        string  `json:"status"`
	ProductName   string  `json:"productName"`
	OrgCode       string  `json:"orgCode"`
	OrgName       string  `json:"orgName"`
	Reporter      Person  `json:"reporter"`
	Assignee      *Person `json:"assignee,omitempty"`
	AffectedCount int     `json:"affectedCount"`
	// Source: portal | widget | internal.
	Source         string    `json:"source"`
	CreatedAt      time.Time `json:"createdAt"`
	LastActivityAt time.Time `json:"lastActivityAt"`
	// Hanya untuk tim internal.
	OutOfContract bool        `json:"outOfContract,omitempty"`
	SLA           *sla.Status `json:"sla,omitempty"`
}

type Message struct {
	ID          string       `json:"id"`
	Kind        string       `json:"kind"`
	Visibility  string       `json:"visibility"`
	Body        string       `json:"body"`
	Author      *Person      `json:"author"`
	CreatedAt   time.Time    `json:"createdAt"`
	Attachments []Attachment `json:"attachments"`
	// Mentions: hanya diisi untuk catatan internal.
	Mentions []MentionRef `json:"mentions,omitempty"`
	// Git: rincian commit/PR untuk pesan kind 'git' (internal saja).
	Git *GitInfo `json:"git,omitempty"`
}

type Event struct {
	Type      string         `json:"type"`
	Actor     *Person        `json:"actor"`
	Old       map[string]any `json:"old"`
	New       map[string]any `json:"new"`
	CreatedAt time.Time      `json:"createdAt"`
}

type Permissions struct {
	Reply        bool     `json:"reply"`
	InternalNote bool     `json:"internalNote"`
	Assign       bool     `json:"assign"`
	EditPriority bool     `json:"editPriority"`
	Transitions  []string `json:"transitions"`
	// Status tujuan yang wajib disertai keterangan (mis. "Masih bermasalah", tutup oleh klien).
	NoteRequired []string `json:"noteRequired"`
	// Fase 2.
	Estimate     bool `json:"estimate"`     // internal: kirim estimasi
	SkipEstimate bool `json:"skipEstimate"` // internal: lewati estimasi (kontrak mode gratis)
	Approve      bool `json:"approve"`      // Admin Klien: setujui/tolak estimasi
	Rate         bool `json:"rate"`         // pelapor: beri rating setelah Selesai
	FollowUp     bool `json:"followUp"`     // klien: batas buka ulang lewat, buat laporan lanjutan
	Affected     bool `json:"affected"`     // klien bukan pelapor: "Saya juga mengalami ini"
	Watch        bool `json:"watch"`        // ikuti / berhenti mengikuti
	Labels       bool `json:"labels"`       // internal: ubah label
	TimeLog      bool `json:"timeLog"`      // internal: catat waktu
	AddSecret    bool `json:"addSecret"`    // tambah kolom rahasia (tiket terbuka)
	RevealSecret bool `json:"revealSecret"` // developer yang di-assign dan Super Admin
	// Fase 3 (internal).
	Relate bool `json:"relate"` // tautkan/lepas tiket Terkait
	Merge  bool `json:"merge"`  // gabungkan tiket ini ke tiket utama
	Issue  bool `json:"issue"`  // tautkan/lepas Issue Induk
	// Release: internal, pilih/lepas rilis tiket.
	Release bool `json:"release"`
}

type Detail struct {
	Summary
	ID              string         `json:"id"`
	ClientProductID string         `json:"clientProductId"`
	Description     string         `json:"description"`
	Environment     *string        `json:"environment"`
	PageURL         *string        `json:"pageUrl"`
	Steps           *string        `json:"steps"`
	Expected        *string        `json:"expected"`
	Actual          *string        `json:"actual"`
	ClientInfo      map[string]any `json:"clientInfo,omitempty"`
	CloseReason     *string        `json:"closeReason"`
	ResolvedAt      *time.Time     `json:"resolvedAt"`
	WaitingSince    *time.Time     `json:"waitingSince"`
	Attachments     []Attachment   `json:"attachments"`
	Messages        []Message      `json:"messages"`
	Events          []Event        `json:"events"`
	Permissions     Permissions    `json:"permissions"`
	OutOfHours      bool           `json:"outOfHours"`
	Estimate        *Estimate      `json:"estimate,omitempty"`
	RevisionMode    string         `json:"revisionMode"` // free | quota | paid | "" (tanpa kontrak)
	Links           []TicketLink   `json:"links"`
	Rating          *Rating        `json:"rating"`
	MeAffected      bool           `json:"meAffected"`
	CustomFields    []CustomValue  `json:"customFields"`
	Workbench
	Contract *TicketContract `json:"contract,omitempty"`
	// Fase 3: Issue Induk (internal saja) dan gabung.
	Issue      *IssueRef   `json:"issue,omitempty"`
	MergedInto *TicketRef  `json:"mergedInto"`
	MergedFrom []TicketRef `json:"mergedFrom"`
	// Release: rilis tiket; klien hanya menerimanya setelah terpasang di production PT-nya.
	Release *ReleaseRef `json:"release,omitempty"`
	// GitRefs: commit/PR GitHub yang menyebut tiket ini (Fase 4; internal saja, klien tidak pernah menerimanya).
	GitRefs []GitRef `json:"gitRefs,omitempty"`
}

var ErrNotFound = errors.New("tiket tidak ditemukan")
