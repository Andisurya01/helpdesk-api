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
<html lang="{{.Lang}}"><body style="margin:0;background:#f4f4f3;font-family:Arial,Helvetica,sans-serif;color:#1a1a1a">
<table role="presentation" width="100%" cellpadding="0" cellspacing="0"><tr><td align="center" style="padding:32px 12px">
<table role="presentation" width="480" cellpadding="0" cellspacing="0" style="max-width:480px;background:#ffffff;border:1px solid #e4e4e2;border-radius:10px">
<tr><td style="padding:28px 28px 8px;font-size:13px;color:#6b6b6b">{{.App}}</td></tr>
<tr><td style="padding:0 28px;font-size:20px;font-weight:bold">{{.Title}}</td></tr>
<tr><td style="padding:12px 28px 0;font-size:15px;line-height:1.55">{{range .Lines}}<p style="margin:0 0 12px">{{.}}</p>{{end}}</td></tr>
<tr><td style="padding:8px 28px 8px"><a href="{{.URL}}" style="display:inline-block;background:#1a1a1a;color:#ffffff;text-decoration:none;padding:11px 18px;border-radius:7px;font-size:15px">{{.Button}}</a></td></tr>
<tr><td style="padding:12px 28px 28px;font-size:12px;line-height:1.5;color:#6b6b6b">{{.Footer}}<br>{{.CopyHint}}<br><span style="word-break:break-all">{{.URL}}</span></td></tr>
</table></td></tr></table></body></html>`))

type view struct {
	Lang, App, Title, Button, URL, Footer, CopyHint string
	Lines                                           []string
}

// Teks email per bahasa. Bahasa = pilihan penerima di profilnya (users.locale).
type texts struct {
	copyHint                                         string
	inviteSubject, inviteTitle, inviteButton         string
	inviteWhereInternal, inviteWhereOrg              string
	inviteBody, inviteFooter                         string
	hello                                            string
	magicSubject, magicTitle, magicBody, magicButton string
	magicFooter                                      string
	digestButton, digestFooter                       string
	noticeButton, noticeFooter                       string
	dailySubject, weeklySubject                      string
	dailyIntro, weeklyIntro, digestMore              string
	digestOpen, digestFooterNote                     string
}

var langs = map[string]texts{
	"id": {
		copyHint:            "Bila tombol tidak bisa diklik, salin alamat ini ke browser:",
		inviteSubject:       "Undangan masuk ke %s",
		inviteTitle:         "Anda diundang",
		inviteButton:        "Buka undangan",
		inviteWhereInternal: "tim internal %s",
		inviteWhereOrg:      "portal support %s",
		inviteBody:          "Anda didaftarkan sebagai pengguna %s. Buka undangan ini untuk masuk pertama kali, dengan akun Google yang memakai email ini atau langsung lewat tautan ini.",
		inviteFooter:        "Undangan berlaku %d hari dan hanya untuk %s. Abaikan email ini bila Anda tidak merasa didaftarkan.",
		hello:               "Halo %s,",
		magicSubject:        "Tautan masuk %s",
		magicTitle:          "Tautan masuk Anda",
		magicBody:           "Seseorang (semoga Anda) meminta tautan untuk masuk tanpa Google.",
		magicButton:         "Masuk sekarang",
		magicFooter:         "Tautan berlaku %d menit dan hanya bisa dipakai sekali. Abaikan email ini bila Anda tidak memintanya; akun Anda tetap aman.",
		digestButton:        "Buka tiket",
		digestFooter:        "Anda menerima email ini karena terlibat di tiket ini. Jenis notifikasi bisa diatur di halaman Profil.",
		noticeButton:        "Buka",
		noticeFooter:        "Jenis notifikasi bisa diatur di halaman Profil.",
		dailySubject:        "Ringkasan harian %s",
		weeklySubject:       "Ringkasan mingguan %s",
		dailyIntro:          "Berikut ringkasan tiket yang perlu perhatian hari ini.",
		weeklyIntro:         "Berikut ringkasan tiket PT Anda selama seminggu terakhir.",
		digestMore:          "dan %d lainnya",
		digestOpen:          "Buka aplikasi",
		digestFooterNote:    "Ringkasan ini bisa dimatikan atau diubah jam kirimnya di halaman Profil.",
	},
	"en": {
		copyHint:            "If the button doesn't work, copy this address into your browser:",
		inviteSubject:       "Your invitation to %s",
		inviteTitle:         "You're invited",
		inviteButton:        "Open invitation",
		inviteWhereInternal: "the %s internal team",
		inviteWhereOrg:      "the %s support portal",
		inviteBody:          "You've been registered as a user of %s. Open this invitation to sign in for the first time, with the Google account for this email or directly through this link.",
		inviteFooter:        "The invitation is valid for %d days and only for %s. Ignore this email if you weren't expecting it.",
		hello:               "Hello %s,",
		magicSubject:        "Your %s sign-in link",
		magicTitle:          "Your sign-in link",
		magicBody:           "Someone (hopefully you) asked for a link to sign in without Google.",
		magicButton:         "Sign in now",
		magicFooter:         "The link is valid for %d minutes and can only be used once. Ignore this email if you didn't ask for it; your account is still safe.",
		digestButton:        "Open ticket",
		digestFooter:        "You're receiving this email because you're involved in this ticket. You can choose notification types on your Profile page.",
		noticeButton:        "Open",
		noticeFooter:        "You can choose notification types on your Profile page.",
		dailySubject:        "%s daily summary",
		weeklySubject:       "%s weekly summary",
		dailyIntro:          "Here are the tickets that need attention today.",
		weeklyIntro:         "Here is a summary of your company's tickets over the past week.",
		digestMore:          "and %d more",
		digestOpen:          "Open the app",
		digestFooterNote:    "You can turn this summary off or change when it's sent on your Profile page.",
	},
}

func textsFor(lang string) (string, texts) {
	if t, ok := langs[lang]; ok {
		return lang, t
	}
	return "id", langs["id"]
}

func render(to, subject string, v view) Message {
	v.App = AppName
	var b bytes.Buffer
	_ = layout.Execute(&b, v)
	text := v.Title + "\n\n" + strings.Join(v.Lines, "\n\n") + "\n\n" + v.Button + ":\n" + v.URL + "\n\n" + v.Footer + "\n"
	return Message{To: to, Subject: subject, Text: text, HTML: b.String()}
}

// Invitation: email undangan akun baru. org kosong untuk akun internal.
func Invitation(lang, to, name, org, url string, days int) Message {
	lang, t := textsFor(lang)
	where := fmt.Sprintf(t.inviteWhereInternal, AppName)
	if org != "" {
		where = fmt.Sprintf(t.inviteWhereOrg, org)
	}
	return render(to, fmt.Sprintf(t.inviteSubject, AppName), view{
		Lang:     lang,
		Title:    t.inviteTitle,
		Lines:    []string{fmt.Sprintf(t.hello, name), fmt.Sprintf(t.inviteBody, where)},
		Button:   t.inviteButton,
		URL:      url,
		Footer:   fmt.Sprintf(t.inviteFooter, days, to),
		CopyHint: t.copyHint,
	})
}

// MagicLink: tautan masuk sekali pakai.
func MagicLink(lang, to, name, url string, minutes int) Message {
	lang, t := textsFor(lang)
	return render(to, fmt.Sprintf(t.magicSubject, AppName), view{
		Lang:     lang,
		Title:    t.magicTitle,
		Lines:    []string{fmt.Sprintf(t.hello, name), t.magicBody},
		Button:   t.magicButton,
		URL:      url,
		Footer:   fmt.Sprintf(t.magicFooter, minutes),
		CopyHint: t.copyHint,
	})
}

// TicketDigest: satu email untuk beberapa kejadian di satu tiket (digabung per 5 menit).
// lines sudah dalam bahasa penerima (notify.Describe).
func TicketDigest(lang, to, name, ticketNo, title string, lines []string, url string) Message {
	lang, t := textsFor(lang)
	subject := fmt.Sprintf("[%s] %s", ticketNo, title)
	return render(to, subject, view{
		Lang:     lang,
		Title:    ticketNo + " · " + title,
		Lines:    append([]string{fmt.Sprintf(t.hello, name)}, lines...),
		Button:   t.digestButton,
		URL:      url,
		Footer:   t.digestFooter,
		CopyHint: t.copyHint,
	})
}

// Notice: email satu pemberitahuan tanpa tiket (mis. kontrak berakhir).
func Notice(lang, to, name, title, line, url string) Message {
	lang, t := textsFor(lang)
	return render(to, title, view{
		Lang:     lang,
		Title:    title,
		Lines:    []string{fmt.Sprintf(t.hello, name), line},
		Button:   t.noticeButton,
		URL:      url,
		Footer:   t.noticeFooter,
		CopyHint: t.copyHint,
	})
}

// DigestLine: satu tiket/rilis di ringkasan. Note berisi status, PT, atau tanda SLA (sudah diterjemahkan).
type DigestLine struct {
	Text, Note, URL string
}

// DigestSection: satu bagian ringkasan. More = jumlah butir yang tidak ditampilkan.
type DigestSection struct {
	Heading string
	Items   []DigestLine
	More    int
}

var digestLayout = template.Must(template.New("digest").Parse(`<!doctype html>
<html lang="{{.Lang}}"><body style="margin:0;background:#f4f4f3;font-family:Arial,Helvetica,sans-serif;color:#1a1a1a">
<table role="presentation" width="100%" cellpadding="0" cellspacing="0"><tr><td align="center" style="padding:32px 12px">
<table role="presentation" width="560" cellpadding="0" cellspacing="0" style="max-width:560px;background:#ffffff;border:1px solid #e4e4e2;border-radius:10px">
<tr><td style="padding:28px 28px 8px;font-size:13px;color:#6b6b6b">{{.App}}</td></tr>
<tr><td style="padding:0 28px;font-size:20px;font-weight:bold">{{.Title}}</td></tr>
<tr><td style="padding:12px 28px 4px;font-size:15px;line-height:1.55"><p style="margin:0 0 8px">{{.Hello}}</p><p style="margin:0">{{.Intro}}</p></td></tr>
{{range .Sections}}<tr><td style="padding:16px 28px 0">
<div style="font-size:13px;font-weight:bold;color:#3b3b3b;border-bottom:1px solid #e4e4e2;padding-bottom:6px;margin-bottom:6px">{{.Heading}}</div>
{{range .Items}}<div style="font-size:14px;line-height:1.45;padding:4px 0"><a href="{{.URL}}" style="color:#1a1a1a">{{.Text}}</a>{{if .Note}}<br><span style="font-size:12px;color:#6b6b6b">{{.Note}}</span>{{end}}</div>
{{end}}{{if .MoreText}}<div style="font-size:12px;color:#6b6b6b;padding:4px 0">{{.MoreText}}</div>{{end}}
</td></tr>{{end}}
<tr><td style="padding:20px 28px 8px"><a href="{{.URL}}" style="display:inline-block;background:#1a1a1a;color:#ffffff;text-decoration:none;padding:11px 18px;border-radius:7px;font-size:15px">{{.Button}}</a></td></tr>
<tr><td style="padding:12px 28px 28px;font-size:12px;line-height:1.5;color:#6b6b6b">{{.Footer}}</td></tr>
</table></td></tr></table></body></html>`))

type digestSectionView struct {
	Heading  string
	Items    []DigestLine
	MoreText string
}

// Digest: email ringkasan harian (internal) atau mingguan (Admin Klien). Bagian kosong sudah dibuang pemanggil.
func Digest(lang, to, name string, weekly bool, sections []DigestSection, url string) Message {
	lang, t := textsFor(lang)
	subject, intro := fmt.Sprintf(t.dailySubject, AppName), t.dailyIntro
	if weekly {
		subject, intro = fmt.Sprintf(t.weeklySubject, AppName), t.weeklyIntro
	}
	v := struct {
		Lang, App, Title, Hello, Intro, Button, URL, Footer string
		Sections                                            []digestSectionView
	}{Lang: lang, App: AppName, Title: subject, Hello: fmt.Sprintf(t.hello, name), Intro: intro,
		Button: t.digestOpen, URL: url, Footer: t.digestFooterNote}
	var plain strings.Builder
	plain.WriteString(subject + "\n\n" + v.Hello + "\n\n" + intro + "\n")
	for _, s := range sections {
		sv := digestSectionView{Heading: s.Heading, Items: s.Items}
		if s.More > 0 {
			sv.MoreText = fmt.Sprintf(t.digestMore, s.More)
		}
		v.Sections = append(v.Sections, sv)
		plain.WriteString("\n" + s.Heading + "\n")
		for _, it := range s.Items {
			plain.WriteString("- " + it.Text)
			if it.Note != "" {
				plain.WriteString(" (" + it.Note + ")")
			}
			plain.WriteString("\n  " + it.URL + "\n")
		}
		if sv.MoreText != "" {
			plain.WriteString("  " + sv.MoreText + "\n")
		}
	}
	plain.WriteString("\n" + t.digestOpen + ":\n" + url + "\n\n" + t.digestFooterNote + "\n")
	var b bytes.Buffer
	_ = digestLayout.Execute(&b, v)
	return Message{To: to, Subject: subject, Text: plain.String(), HTML: b.String()}
}
