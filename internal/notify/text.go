package notify

// Label status sama dengan helpdesk-web lib/ticket-status.ts. Klien melihat label yang lebih sederhana.
var internalStatus = map[string]string{
	"new": "Baru", "triage": "Ditinjau", "need_info": "Butuh info", "estimating": "Estimasi",
	"awaiting_approval": "Menunggu persetujuan", "in_progress": "Dikerjakan", "in_review": "Review",
	"ready_for_uat": "Siap UAT", "resolved": "Selesai", "cancelled": "Dibatalkan",
}

var clientStatus = map[string]string{
	"new": "Diterima", "triage": "Diterima", "estimating": "Diterima",
	"need_info": "Menunggu jawaban Anda", "awaiting_approval": "Menunggu persetujuan Anda",
	"in_progress": "Sedang dikerjakan", "in_review": "Sedang dikerjakan",
	"ready_for_uat": "Silakan dicek", "resolved": "Selesai", "cancelled": "Dibatalkan",
}

func ClientStatusLabel(s string) string { return clientStatus[s] }

// actor: nama pelaku untuk penerima. Klien melihat semua orang internal sebagai "Tim Support".
func (p Payload) actor(viewerInternal bool) string {
	switch {
	case p.ActorInternal && !viewerInternal:
		return "Tim Support"
	case p.ActorName == "":
		return "Seseorang"
	}
	return p.ActorName
}

// Describe: kalimat notifikasi untuk penerima (lonceng dan email).
func Describe(eventType string, p Payload, viewerInternal, viewerIsReporter bool) string {
	who := p.actor(viewerInternal)
	quote := func(s string) string {
		if p.Excerpt == "" {
			return s + " (lampiran)"
		}
		return s + ": “" + p.Excerpt + "”"
	}
	switch eventType {
	case TicketCreated:
		if viewerIsReporter {
			return "Laporan Anda sudah diterima dengan nomor " + p.TicketNo + ". Tim Support akan segera menanggapi."
		}
		return who + " melaporkan tiket baru"
	case Reply:
		return quote(who + " membalas")
	case OrgActivity:
		return quote(who + " membalas di tiket PT Anda")
	case InternalNote:
		return quote(who + " menulis catatan internal")
	case Mention:
		return quote(who + " menyebut Anda di catatan internal")
	case StatusChanged:
		label := internalStatus[p.Status]
		if !viewerInternal {
			label = clientStatus[p.Status]
		}
		return who + " mengubah status menjadi " + label
	case Assigned:
		return who + " meng-assign tiket ini kepada Anda"
	}
	return "Ada pembaruan di tiket ini"
}

// Pilihan di halaman preferensi, per jenis user. Admin Klien juga mendapat "Aktivitas PT".
type EventOption struct {
	Type  string `json:"type"`
	Label string `json:"label"`
	Hint  string `json:"hint"`
}

func EventOptions(internal, clientAdmin bool) []EventOption {
	if internal {
		return []EventOption{
			{TicketCreated, "Tiket baru", "Tiket baru di produk yang bisa Anda lihat"},
			{Assigned, "Di-assign ke saya", "Tiket diserahkan kepada Anda"},
			{Mention, "Di-mention", "Seseorang menulis @nama Anda di catatan internal"},
			{Reply, "Balasan baru", "Balasan publik di tiket yang Anda tangani atau ikuti"},
			{InternalNote, "Catatan internal", "Catatan internal di tiket yang Anda tangani atau ikuti"},
			{StatusChanged, "Status berubah", "Perubahan status tiket yang Anda tangani atau ikuti"},
		}
	}
	opts := []EventOption{
		{TicketCreated, "Laporan diterima", "Konfirmasi saat laporan Anda tercatat"},
		{Reply, "Balasan baru", "Balasan di tiket yang Anda laporkan atau ikuti"},
		{StatusChanged, "Status berubah", "Perubahan status tiket yang Anda laporkan atau ikuti"},
	}
	if clientAdmin {
		opts = append(opts, EventOption{OrgActivity, "Aktivitas PT", "Balasan di semua tiket PT Anda, termasuk yang tidak Anda ikuti"})
	}
	return opts
}
