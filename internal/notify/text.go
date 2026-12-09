package notify

import (
	"fmt"

	"helpdesk-api/internal/i18n"
)

// Label status sama dengan helpdesk-web lib/ticket-status.ts. Klien melihat label yang lebih sederhana.
var internalStatus = map[string]map[string]string{
	i18n.ID: {
		"new": "Baru", "triage": "Ditinjau", "need_info": "Butuh info", "estimating": "Estimasi",
		"awaiting_approval": "Menunggu persetujuan", "in_progress": "Dikerjakan", "in_review": "Review",
		"ready_for_uat": "Siap UAT", "resolved": "Selesai", "cancelled": "Dibatalkan",
	},
	i18n.EN: {
		"new": "New", "triage": "Triage", "need_info": "Needs info", "estimating": "Estimating",
		"awaiting_approval": "Awaiting approval", "in_progress": "In progress", "in_review": "In review",
		"ready_for_uat": "Ready for UAT", "resolved": "Resolved", "cancelled": "Cancelled",
	},
}

var clientStatus = map[string]map[string]string{
	i18n.ID: {
		"new": "Diterima", "triage": "Diterima", "estimating": "Diterima",
		"need_info": "Menunggu jawaban Anda", "awaiting_approval": "Menunggu persetujuan Anda",
		"in_progress": "Sedang dikerjakan", "in_review": "Sedang dikerjakan",
		"ready_for_uat": "Silakan dicek", "resolved": "Selesai", "cancelled": "Dibatalkan",
	},
	i18n.EN: {
		"new": "Received", "triage": "Received", "estimating": "Received",
		"need_info": "Waiting for your answer", "awaiting_approval": "Waiting for your approval",
		"in_progress": "In progress", "in_review": "In progress",
		"ready_for_uat": "Please check", "resolved": "Resolved", "cancelled": "Cancelled",
	},
}

// ClientStatusLabel: label status yang dilihat klien (Bahasa Indonesia; dipakai untuk membandingkan status).
func ClientStatusLabel(s string) string { return clientStatus[i18n.ID][s] }

type phrases struct {
	support, someone, attachment                    string
	created, createdOther, reply, orgActivity, note string
	mention, status, assigned, fallback             string
}

var text = map[string]phrases{
	i18n.ID: {
		support: "Tim Support", someone: "Seseorang", attachment: " (lampiran)",
		created:      "Laporan Anda sudah diterima dengan nomor %s. Tim Support akan segera menanggapi.",
		createdOther: "%s melaporkan tiket baru",
		reply:        "%s membalas",
		orgActivity:  "%s membalas di tiket PT Anda",
		note:         "%s menulis catatan internal",
		mention:      "%s menyebut Anda di catatan internal",
		status:       "%s mengubah status menjadi %s",
		assigned:     "%s meng-assign tiket ini kepada Anda",
		fallback:     "Ada pembaruan di tiket ini",
	},
	i18n.EN: {
		support: "Support", someone: "Someone", attachment: " (attachment)",
		created:      "Your report was received with number %s. Support will respond soon.",
		createdOther: "%s reported a new ticket",
		reply:        "%s replied",
		orgActivity:  "%s replied on your company's ticket",
		note:         "%s wrote an internal note",
		mention:      "%s mentioned you in an internal note",
		status:       "%s changed the status to %s",
		assigned:     "%s assigned this ticket to you",
		fallback:     "There's an update on this ticket",
	},
}

func phrasesFor(lang string) (string, phrases) {
	lang = i18n.Norm(lang)
	return lang, text[lang]
}

// actor: nama pelaku untuk penerima. Klien melihat semua orang internal sebagai "Tim Support".
func (p Payload) actor(viewerInternal bool, t phrases) string {
	switch {
	case p.ActorInternal && !viewerInternal:
		return t.support
	case p.ActorName == "":
		return t.someone
	}
	return p.ActorName
}

// Describe: kalimat notifikasi untuk penerima (lonceng dan email), dalam bahasa penerima.
func Describe(lang, eventType string, p Payload, viewerInternal, viewerIsReporter bool) string {
	lang, t := phrasesFor(lang)
	who := p.actor(viewerInternal, t)
	quote := func(format string) string {
		s := sprintf(format, who)
		if p.Excerpt == "" {
			return s + t.attachment
		}
		return s + ": “" + p.Excerpt + "”"
	}
	switch eventType {
	case TicketCreated:
		if viewerIsReporter {
			return sprintf(t.created, p.TicketNo)
		}
		return sprintf(t.createdOther, who)
	case Reply:
		return quote(t.reply)
	case OrgActivity:
		return quote(t.orgActivity)
	case InternalNote:
		return quote(t.note)
	case Mention:
		return quote(t.mention)
	case StatusChanged:
		label := internalStatus[lang][p.Status]
		if !viewerInternal {
			label = clientStatus[lang][p.Status]
		}
		return sprintf(t.status, who, label)
	case Assigned:
		return sprintf(t.assigned, who)
	}
	return t.fallback
}

// Pilihan di halaman preferensi, per jenis user. Admin Klien juga mendapat "Aktivitas PT".
type EventOption struct {
	Type  string `json:"type"`
	Label string `json:"label"`
	Hint  string `json:"hint"`
}

var options = map[string]map[string][2]string{
	i18n.ID: {
		"internal." + TicketCreated: {"Tiket baru", "Tiket baru di produk yang bisa Anda lihat"},
		"internal." + Assigned:      {"Di-assign ke saya", "Tiket diserahkan kepada Anda"},
		"internal." + Mention:       {"Di-mention", "Seseorang menulis @nama Anda di catatan internal"},
		"internal." + Reply:         {"Balasan baru", "Balasan publik di tiket yang Anda tangani atau ikuti"},
		"internal." + InternalNote:  {"Catatan internal", "Catatan internal di tiket yang Anda tangani atau ikuti"},
		"internal." + StatusChanged: {"Status berubah", "Perubahan status tiket yang Anda tangani atau ikuti"},
		"client." + TicketCreated:   {"Laporan diterima", "Konfirmasi saat laporan Anda tercatat"},
		"client." + Reply:           {"Balasan baru", "Balasan di tiket yang Anda laporkan atau ikuti"},
		"client." + StatusChanged:   {"Status berubah", "Perubahan status tiket yang Anda laporkan atau ikuti"},
		"client." + OrgActivity:     {"Aktivitas PT", "Balasan di semua tiket PT Anda, termasuk yang tidak Anda ikuti"},
	},
	i18n.EN: {
		"internal." + TicketCreated: {"New ticket", "New tickets for products you can see"},
		"internal." + Assigned:      {"Assigned to me", "A ticket is handed to you"},
		"internal." + Mention:       {"Mentioned", "Someone writes your @name in an internal note"},
		"internal." + Reply:         {"New reply", "Public replies on tickets you handle or follow"},
		"internal." + InternalNote:  {"Internal note", "Internal notes on tickets you handle or follow"},
		"internal." + StatusChanged: {"Status changed", "Status changes on tickets you handle or follow"},
		"client." + TicketCreated:   {"Report received", "Confirmation when your report is recorded"},
		"client." + Reply:           {"New reply", "Replies on tickets you reported or follow"},
		"client." + StatusChanged:   {"Status changed", "Status changes on tickets you reported or follow"},
		"client." + OrgActivity:     {"Company activity", "Replies on all of your company's tickets, including ones you don't follow"},
	},
}

func EventOptions(lang string, internal, clientAdmin bool) []EventOption {
	lang = i18n.Norm(lang)
	prefix, types := "client.", []string{TicketCreated, Reply, StatusChanged}
	if internal {
		prefix, types = "internal.", []string{TicketCreated, Assigned, Mention, Reply, InternalNote, StatusChanged}
	} else if clientAdmin {
		types = append(types, OrgActivity)
	}
	out := make([]EventOption, len(types))
	for i, typ := range types {
		o := options[lang][prefix+typ]
		out[i] = EventOption{typ, o[0], o[1]}
	}
	return out
}

func sprintf(format string, a ...any) string { return fmt.Sprintf(format, a...) }
