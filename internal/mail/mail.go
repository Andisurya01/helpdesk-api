// Package mail mengirim email. Driver "log" (bawaan lokal) hanya mencetak email ke log, jadi tidak ada
// email nyata yang terkirim; driver "smtp" mengirim lewat SMTP Google Workspace (docs/TEKNOLOGI.md bagian 5).
package mail

import (
	"context"
	"fmt"
	"log/slog"

	gomail "github.com/wneessen/go-mail"
)

type Message struct {
	To      string `json:"to"`
	Subject string `json:"subject"`
	Text    string `json:"text"`
	HTML    string `json:"html"`
}

type Mailer interface {
	Send(ctx context.Context, m Message) error
}

// LogMailer mencetak email ke log. Isi teks ikut dicetak supaya tautan undangan/magic link bisa dicoba lokal.
type LogMailer struct{ Log *slog.Logger }

func (l LogMailer) Send(_ context.Context, m Message) error {
	l.Log.Info("email (driver log, tidak dikirim)", "to", m.To, "subject", m.Subject, "text", m.Text)
	return nil
}

type SMTPMailer struct {
	Host, User, Pass, From, FromName string
	Port                             int
}

func (s SMTPMailer) Send(ctx context.Context, m Message) error {
	msg := gomail.NewMsg()
	if err := msg.FromFormat(s.FromName, s.From); err != nil {
		return fmt.Errorf("alamat pengirim: %w", err)
	}
	if err := msg.To(m.To); err != nil {
		return fmt.Errorf("alamat tujuan: %w", err)
	}
	msg.Subject(m.Subject)
	msg.SetBodyString(gomail.TypeTextPlain, m.Text)
	if m.HTML != "" {
		msg.AddAlternativeString(gomail.TypeTextHTML, m.HTML)
	}
	c, err := gomail.NewClient(s.Host, gomail.WithPort(s.Port), gomail.WithTLSPolicy(gomail.TLSMandatory),
		gomail.WithSMTPAuth(gomail.SMTPAuthPlain), gomail.WithUsername(s.User), gomail.WithPassword(s.Pass))
	if err != nil {
		return err
	}
	return c.DialAndSendWithContext(ctx, msg)
}
