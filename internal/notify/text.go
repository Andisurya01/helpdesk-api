package notify

import (
	"fmt"
	"strconv"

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
		"new": "New", "triage": "Triage", "need_info": "Need info", "estimating": "Estimating",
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
		"need_info": "Waiting for your reply", "awaiting_approval": "Waiting for your approval",
		"in_progress": "In progress", "in_review": "In progress",
		"ready_for_uat": "Please verify", "resolved": "Resolved", "cancelled": "Cancelled",
	},
}

// ClientStatusLabel: label status yang dilihat klien (Bahasa Indonesia; dipakai untuk membandingkan status).
func ClientStatusLabel(s string) string { return clientStatus[i18n.ID][s] }

// StatusLabel: label status untuk teks (mis. CSV laporan), versi internal atau versi klien.
func StatusLabel(lang, status string, internal bool) string {
	m := clientStatus
	if internal {
		m = internalStatus
	}
	if l, ok := m[i18n.Norm(lang)][status]; ok {
		return l
	}
	return status
}

type phrases struct {
	support, someone, attachment                    string
	created, createdOther, reply, orgActivity, note string
	mention, status, assigned, fallback             string
	contract                                        string
	warranty, maintenance                           string
	slaWarnFirst, slaWarnResolve                    string
	slaBreachFirst, slaBreachResolve                string
	remindNeedInfo, remindUAT                       string
	quotaLow, quotaUsedUp                           string
	unitTicket, unitHour                            string
	autoNeedInfo, autoUAT                           string
	annIncident, annMaintenance, annInfo            string
	released                                        string
	widgetReport                                    string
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
		contract:     "Kontrak %s %s (%s) berakhir %d hari lagi, pada %s",
		warranty:     "garansi", maintenance: "maintenance",
		slaWarnFirst:     "80%% waktu respons pertama sudah terpakai",
		slaWarnResolve:   "80%% waktu penyelesaian sudah terpakai",
		slaBreachFirst:   "Target respons pertama terlewati",
		slaBreachResolve: "Target penyelesaian terlewati",
		remindNeedInfo:   "Tim Support masih menunggu jawaban Anda. Tiket ditutup otomatis bila %d hari tidak ada jawaban.",
		remindUAT:        "Perbaikan menunggu Anda cek. Tiket diselesaikan otomatis bila %d hari tidak ada tanggapan.",
		quotaLow:         "Kuota revisi %s hampir habis: %s dari %s terpakai",
		quotaUsedUp:      "Kuota revisi %s sudah habis: %s dari %s terpakai",
		unitTicket:       "%s tiket", unitHour: "%s jam",
		autoNeedInfo:   "Tiket ditutup otomatis karena %d hari tidak ada jawaban",
		autoUAT:        "Tiket diselesaikan otomatis karena %d hari tidak ada tanggapan setelah siap dicek",
		annIncident:    "Gangguan: %s",
		annMaintenance: "Maintenance terjadwal: %s",
		annInfo:        "Info: %s",
		released:       "Pembaruan %s versi %s sudah terpasang",
		widgetReport:   "Laporan widget dari %s belum terhubung ke akun portal. Mohon ditindaklanjuti.",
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
		contract:     "The %s %s contract (%s) ends in %d days, on %s",
		warranty:     "warranty", maintenance: "maintenance",
		slaWarnFirst:     "80%% of the first-response time has been used",
		slaWarnResolve:   "80%% of the resolution time has been used",
		slaBreachFirst:   "First-response target missed",
		slaBreachResolve: "Resolution target missed",
		remindNeedInfo:   "Support is still waiting for your reply. The ticket closes automatically after %d days without a reply.",
		remindUAT:        "The fix is waiting for you to verify. The ticket resolves automatically after %d days without a response.",
		quotaLow:         "The %s revision quota is almost used up: %s of %s used",
		quotaUsedUp:      "The %s revision quota is used up: %s of %s used",
		unitTicket:       "%s tickets", unitHour: "%s hours",
		autoNeedInfo:   "The ticket was closed automatically after %d days without a reply",
		autoUAT:        "The ticket was resolved automatically after %d days without a response once ready to verify",
		annIncident:    "Outage: %s",
		annMaintenance: "Scheduled maintenance: %s",
		annInfo:        "Info: %s",
		released:       "%s update %s is now live",
		widgetReport:   "Widget report from %s isn't linked to a portal account. Please follow up.",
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
	case ContractExpiring:
		kind := t.maintenance
		if p.Kind == "warranty" {
			kind = t.warranty
		}
		return sprintf(t.contract, kind, p.Title, p.Org, p.Days, p.Date)
	case SLAWarning:
		switch p.Kind {
		case "first_response":
			return t.slaWarnFirst
		case "first_response_breached":
			return t.slaBreachFirst
		case "resolution_breached":
			return t.slaBreachResolve
		}
		return t.slaWarnResolve
	case Reminder:
		if p.Kind == "ready_for_uat" {
			return sprintf(t.remindUAT, p.Days)
		}
		return sprintf(t.remindNeedInfo, p.Days)
	case QuotaLow:
		unit := t.unitTicket
		if p.Unit == "hour" {
			unit = t.unitHour
		}
		f := t.quotaLow
		if p.Used >= p.Total {
			f = t.quotaUsedUp
		}
		return sprintf(f, p.Org, num(p.Used), sprintf(unit, num(p.Total)))
	case Announcement:
		title := p.Title
		if lang == i18n.EN && p.TitleEN != "" {
			title = p.TitleEN
		}
		switch p.Kind {
		case "incident":
			return sprintf(t.annIncident, title)
		case "maintenance":
			return sprintf(t.annMaintenance, title)
		}
		return sprintf(t.annInfo, title)
	case ReleaseDeployed:
		return sprintf(t.released, p.Org, p.Title)
	case WidgetReport:
		return sprintf(t.widgetReport, who)
	case AutoClosed:
		if p.Kind == "auto_uat" {
			return sprintf(t.autoUAT, p.Days)
		}
		return sprintf(t.autoNeedInfo, p.Days)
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
		"internal." + TicketCreated:    {"Tiket baru", "Tiket baru di produk yang bisa Anda lihat"},
		"internal." + Assigned:         {"Di-assign ke saya", "Tiket diserahkan kepada Anda"},
		"internal." + Mention:          {"Di-mention", "Seseorang menulis @nama Anda di catatan internal"},
		"internal." + Reply:            {"Balasan baru", "Balasan publik di tiket yang Anda tangani atau ikuti"},
		"internal." + InternalNote:     {"Catatan internal", "Catatan internal di tiket yang Anda tangani atau ikuti"},
		"internal." + StatusChanged:    {"Status berubah", "Perubahan status tiket yang Anda tangani atau ikuti"},
		"internal." + SLAWarning:       {"Peringatan SLA", "Waktu SLA hampir habis atau terlewati di tiket yang Anda tangani"},
		"internal." + ContractExpiring: {"Kontrak berakhir", "Kontrak klien berakhir 30 dan 7 hari lagi (Super Admin)"},
		"internal." + QuotaLow:         {"Kuota revisi", "Kuota revisi klien hampir atau sudah habis (Super Admin)"},
		"client." + Reminder:           {"Pengingat", "Tiket Anda menunggu jawaban atau pengecekan"},
		"client." + AutoClosed:         {"Ditutup otomatis", "Tiket Anda ditutup otomatis karena tidak ada tanggapan"},
		"client." + QuotaLow:           {"Kuota revisi", "Kuota revisi PT Anda hampir atau sudah habis"},
		"client." + Announcement:       {"Pengumuman", "Gangguan, maintenance terjadwal, dan info untuk produk Anda"},
		"client." + ReleaseDeployed:    {"Rilis terpasang", "Pembaruan produk yang memuat tiket Anda sudah terpasang"},
		"client." + TicketCreated:      {"Laporan diterima", "Konfirmasi saat laporan Anda tercatat"},
		"client." + Reply:              {"Balasan baru", "Balasan di tiket yang Anda laporkan atau ikuti"},
		"client." + StatusChanged:      {"Status berubah", "Perubahan status tiket yang Anda laporkan atau ikuti"},
		"client." + OrgActivity:        {"Aktivitas PT", "Balasan di semua tiket PT Anda, termasuk yang tidak Anda ikuti"},
		"client." + WidgetReport:       {"Laporan widget", "Laporan dari widget yang belum terhubung ke akun portal"},
	},
	i18n.EN: {
		"internal." + TicketCreated:    {"New ticket", "New tickets for products you can see"},
		"internal." + Assigned:         {"Assigned to me", "A ticket is handed to you"},
		"internal." + Mention:          {"Mentioned", "Someone writes your @name in an internal note"},
		"internal." + Reply:            {"New reply", "Public replies on tickets you handle or follow"},
		"internal." + InternalNote:     {"Internal note", "Internal notes on tickets you handle or follow"},
		"internal." + StatusChanged:    {"Status changed", "Status changes on tickets you handle or follow"},
		"internal." + SLAWarning:       {"SLA warning", "SLA time almost up or missed on tickets you handle"},
		"internal." + ContractExpiring: {"Contract ending", "Client contracts ending in 30 and 7 days (Super Admin)"},
		"internal." + QuotaLow:         {"Revision quota", "A client's revision quota is almost or fully used (Super Admin)"},
		"client." + Reminder:           {"Reminders", "Your ticket is waiting for your reply or check"},
		"client." + AutoClosed:         {"Closed automatically", "Your ticket was closed automatically for lack of response"},
		"client." + QuotaLow:           {"Revision quota", "Your company's revision quota is almost or fully used"},
		"client." + Announcement:       {"Announcements", "Outages, scheduled maintenance, and info for your products"},
		"client." + ReleaseDeployed:    {"Release deployed", "A product update containing your tickets is now live"},
		"client." + TicketCreated:      {"Report received", "Confirmation when your report is recorded"},
		"client." + Reply:              {"New reply", "Replies on tickets you reported or follow"},
		"client." + StatusChanged:      {"Status changed", "Status changes on tickets you reported or follow"},
		"client." + OrgActivity:        {"Company activity", "Replies on all of your company's tickets, including ones you don't follow"},
		"client." + WidgetReport:       {"Widget reports", "Reports from the widget that aren't linked to a portal account"},
	},
}

func EventOptions(lang string, internal, clientAdmin bool) []EventOption {
	lang = i18n.Norm(lang)
	prefix, types := "client.", []string{TicketCreated, Reply, StatusChanged, Reminder, AutoClosed, Announcement, ReleaseDeployed}
	if internal {
		prefix, types = "internal.", []string{TicketCreated, Assigned, Mention, Reply, InternalNote, StatusChanged, SLAWarning, ContractExpiring, QuotaLow}
	} else if clientAdmin {
		types = append(types, OrgActivity, QuotaLow, WidgetReport)
	}
	out := make([]EventOption, len(types))
	for i, typ := range types {
		o := options[lang][prefix+typ]
		out[i] = EventOption{typ, o[0], o[1]}
	}
	return out
}

func sprintf(format string, a ...any) string { return fmt.Sprintf(format, a...) }

// num: angka tanpa desimal bila bulat (5, 2.5).
func num(f float64) string { return strconv.FormatFloat(f, 'f', -1, 64) }
