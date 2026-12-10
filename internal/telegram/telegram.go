// Package telegram mengirim pesan lewat Telegram Bot API (notifikasi khusus tim internal).
package telegram

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"
)

type Bot struct {
	Token   string
	BaseURL string // bawaan https://api.telegram.org; diganti di tes
	Client  *http.Client
}

// New: nil bila token kosong (Telegram dimatikan).
func New(token string) *Bot {
	if token == "" {
		return nil
	}
	return &Bot{Token: token, BaseURL: "https://api.telegram.org", Client: &http.Client{Timeout: 10 * time.Second}}
}

// ErrChat: chat ID salah atau user belum memulai percakapan dengan bot.
var ErrChat = errors.New("telegram: chat tidak bisa dihubungi")

// Send mengirim teks biasa ke satu chat.
func (b *Bot) Send(ctx context.Context, chatID, text string) error {
	if b == nil {
		return errors.New("telegram: bot belum dikonfigurasi")
	}
	form := url.Values{"chat_id": {chatID}, "text": {text}, "disable_web_page_preview": {"true"}}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, b.BaseURL+"/bot"+b.Token+"/sendMessage", strings.NewReader(form.Encode()))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	res, err := b.Client.Do(req)
	if err != nil {
		// Jangan bocorkan token di pesan error (URL berisi token).
		var ue *url.Error
		if errors.As(err, &ue) {
			return fmt.Errorf("telegram: %w", ue.Err)
		}
		return err
	}
	defer res.Body.Close()
	var body struct {
		OK          bool   `json:"ok"`
		Description string `json:"description"`
	}
	_ = json.NewDecoder(res.Body).Decode(&body)
	switch {
	case body.OK:
		return nil
	case res.StatusCode == http.StatusBadRequest || res.StatusCode == http.StatusForbidden:
		return fmt.Errorf("%w: %s", ErrChat, body.Description)
	}
	return fmt.Errorf("telegram: gagal (%d) %s", res.StatusCode, body.Description)
}
