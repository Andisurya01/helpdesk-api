package ticket

import "slices"

// Perpindahan status yang boleh dilakukan tim internal (PRD: Alur status).
// Estimasi → Menunggu Persetujuan lewat form estimasi (SubmitEstimate); Menunggu Persetujuan → Dikerjakan/Dibatalkan
// lewat keputusan Admin Klien (Decide). Estimasi → Dikerjakan hanya untuk kontrak mode gratis, dengan alasan.
var internalTransitions = map[string][]string{
	"new":               {"triage", "need_info", "estimating", "in_progress", "resolved", "cancelled"},
	"triage":            {"need_info", "estimating", "in_progress", "resolved", "cancelled"},
	"need_info":         {"triage", "in_progress", "cancelled"},
	"estimating":        {"triage", "in_progress", "cancelled"},
	"awaiting_approval": {"estimating", "cancelled"},
	"in_progress":       {"need_info", "in_review", "ready_for_uat", "resolved", "cancelled"},
	"in_review":         {"in_progress", "ready_for_uat", "resolved"},
	"ready_for_uat":     {"in_progress", "resolved"},
	"resolved":          {"in_progress"}, // buka ulang
	"cancelled":         {"triage"},      // buka ulang
}

// Alasan pembatalan yang boleh dipilih tim internal.
var cancelReasons = []string{"rejected", "duplicate", "invalid"}

// TransitionRule adalah hasil pemeriksaan satu perpindahan status.
type TransitionRule struct {
	Allowed      bool
	NoteRequired bool
	CloseReason  string // diisi bila status tujuan resolved/cancelled
}

// CheckTransition memutuskan apakah actor boleh memindahkan tiket dari status from ke to.
// cancelReason hanya dipakai untuk pembatalan oleh tim internal.
func CheckTransition(a Actor, from, to, cancelReason string) TransitionRule {
	if from == to {
		return TransitionRule{}
	}
	if a.Internal {
		if !slices.Contains(internalTransitions[from], to) {
			return TransitionRule{}
		}
		r := TransitionRule{Allowed: true}
		switch to {
		case "resolved":
			r.CloseReason = "developer_resolved"
		case "cancelled":
			if cancelReason == "" {
				cancelReason = "invalid"
			}
			if !slices.Contains(cancelReasons, cancelReason) {
				return TransitionRule{}
			}
			r.CloseReason = cancelReason
		}
		return r
	}

	// Klien: Pemantau tidak bisa mengubah apa pun.
	if !a.CanWrite() {
		return TransitionRule{}
	}
	// Buka kembali tiket Selesai (batas hari diperiksa di store: auto.reopen_window_days).
	if from == "resolved" && to == "triage" {
		return TransitionRule{Allowed: true, NoteRequired: true}
	}
	if IsClosed(from) {
		return TransitionRule{}
	}
	switch {
	case from == "ready_for_uat" && to == "resolved":
		// "Sudah beres"
		return TransitionRule{Allowed: true, CloseReason: "client_confirmed"}
	case from == "ready_for_uat" && to == "in_progress":
		// "Masih bermasalah": wajib keterangan.
		return TransitionRule{Allowed: true, NoteRequired: true}
	case to == "resolved":
		// Klien boleh menutup kapan saja dengan alasan.
		return TransitionRule{Allowed: true, NoteRequired: true, CloseReason: "client_closed"}
	}
	return TransitionRule{}
}

// AllowedTransitions dipakai untuk menampilkan tombol yang tersedia di web.
func AllowedTransitions(a Actor, from string) (to []string, noteRequired []string) {
	to, noteRequired = []string{}, []string{}
	for _, s := range Statuses {
		r := CheckTransition(a, from, s, "")
		if r.Allowed {
			to = append(to, s)
			if r.NoteRequired {
				noteRequired = append(noteRequired, s)
			}
		}
	}
	return to, noteRequired
}

func PermissionsFor(a Actor, status string) Permissions {
	to, note := AllowedTransitions(a, status)
	return Permissions{
		Reply:        a.CanWrite() && (a.Internal || !IsClosed(status)),
		InternalNote: a.Internal,
		Assign:       a.Internal,
		EditPriority: a.Internal,
		Transitions:  to,
		NoteRequired: note,
	}
}

// StatusAfterClientReply: balasan klien saat tim menunggu info mengembalikan giliran ke tim.
func StatusAfterClientReply(status string) (string, bool) {
	if status == "need_info" {
		return "triage", true
	}
	return "", false
}
