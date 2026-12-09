package mail

import (
	"bytes"
	"fmt"
	"html/template"
	"strings"
)

// AppName tampil di subjek dan kepala email. Nama final aplikasi masih menunggu keputusan (PRD: hal terbuka no. 1).
var AppName = "Helpdesk"

// layout: HTML sederhana yang aman di klien email (tabel, gaya inline, tanpa gambar luar).
var layout = template.Must(template.New("layout").Parse(`<!doctype html>
<html lang="id"><body style="margin:0;background:#f4f4f3;font-family:Arial,Helvetica,sans-serif;color:#1a1a1a">
<table role="presentation" width="100%" cellpadding="0" cellspacing="0"><tr><td align="center" style="padding:32px 12px">
<table role="presentation" width="480" cellpadding="0" cellspacing="0" style="max-width:480px;background:#ffffff;border:1px solid #e4e4e2;border-radius:10px">
<tr><td style="padding:28px 28px 8px;font-size:13px;color:#6b6b6b">{{.App}}</td></tr>
<tr><td style="padding:0 28px;font-size:20px;font-weight:bold">{{.Title}}</td></tr>
<tr><td style="padding:12px 28px 0;font-size:15px;line-height:1.55">{{range .Lines}}<p style="margin:0 0 12px">{{.}}</p>{{end}}</td></tr>
<tr><td style="padding:8px 28px 8px"><a href="{{.URL}}" style="display:inline-block;background:#1a1a1a;color:#ffffff;text-decoration:none;padding:11px 18px;border-radius:7px;font-size:15px">{{.Button}}</a></td></tr>
<tr><td style="padding:12px 28px 28px;font-size:12px;line-height:1.5;color:#6b6b6b">{{.Footer}}<br>Bila tombol tidak bisa diklik, salin alamat ini ke browser:<br><span style="word-break:break-all">{{.URL}}</span></td></tr>
</table></td></tr></table></body></html>`))

type view struct {
	App, Title, Button, URL, Footer string
	Lines                           []string
}

func render(to, subject string, v view) Message {
	v.App = AppName
	var b bytes.Buffer
	_ = layout.Execute(&b, v)
	text := v.Title + "\n\n" + strings.Join(v.Lines, "\n\n") + "\n\n" + v.Button + ":\n" + v.URL + "\n\n" + v.Footer + "\n"
	return Message{To: to, Subject: subject, Text: text, HTML: b.String()}
}

// Invitation: email undangan akun baru. org kosong untuk akun internal.
func Invitation(to, name, org, url string, days int) Message {
	where := "tim internal " + AppName
	if org != "" {
		where = "portal support " + org
	}
	return render(to, fmt.Sprintf("Undangan masuk ke %s", AppName), view{
		Title:  "Anda diundang",
		Lines:  []string{fmt.Sprintf("Halo %s,", name), fmt.Sprintf("Anda didaftarkan sebagai pengguna %s. Buka undangan ini untuk masuk pertama kali, dengan akun Google yang memakai email ini atau langsung lewat tautan ini.", where)},
		Button: "Buka undangan",
		URL:    url,
		Footer: fmt.Sprintf("Undangan berlaku %d hari dan hanya untuk %s. Abaikan email ini bila Anda tidak merasa didaftarkan.", days, to),
	})
}

// MagicLink: tautan masuk sekali pakai.
func MagicLink(to, name, url string, minutes int) Message {
	return render(to, fmt.Sprintf("Tautan masuk %s", AppName), view{
		Title:  "Tautan masuk Anda",
		Lines:  []string{fmt.Sprintf("Halo %s,", name), "Seseorang (semoga Anda) meminta tautan untuk masuk tanpa Google."},
		Button: "Masuk sekarang",
		URL:    url,
		Footer: fmt.Sprintf("Tautan berlaku %d menit dan hanya bisa dipakai sekali. Abaikan email ini bila Anda tidak memintanya; akun Anda tetap aman.", minutes),
	})
}

// TicketDigest: satu email untuk beberapa kejadian di satu tiket (digabung per 5 menit).
func TicketDigest(to, name, ticketNo, title string, lines []string, url string) Message {
	subject := fmt.Sprintf("[%s] %s", ticketNo, title)
	return render(to, subject, view{
		Title:  ticketNo + " · " + title,
		Lines:  append([]string{fmt.Sprintf("Halo %s,", name)}, lines...),
		Button: "Buka tiket",
		URL:    url,
		Footer: "Anda menerima email ini karena terlibat di tiket ini. Jenis notifikasi bisa diatur di halaman Profil.",
	})
}
