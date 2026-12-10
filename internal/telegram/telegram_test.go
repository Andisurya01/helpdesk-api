package telegram

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestSend(t *testing.T) {
	var path, chat, text string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		path, chat, text = r.URL.Path, r.Form.Get("chat_id"), r.Form.Get("text")
		if chat == "000" {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"ok":false,"description":"Bad Request: chat not found"}`))
			return
		}
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer srv.Close()
	b := New("123:abc")
	b.BaseURL, b.Client = srv.URL, srv.Client()
	if err := b.Send(context.Background(), "42", "Tiket darurat UJ-0001"); err != nil {
		t.Fatal(err)
	}
	if path != "/bot123:abc/sendMessage" || chat != "42" || text != "Tiket darurat UJ-0001" {
		t.Fatalf("permintaan: %s %s %s", path, chat, text)
	}
	err := b.Send(context.Background(), "000", "x")
	if !errors.Is(err, ErrChat) || strings.Contains(err.Error(), "abc") {
		t.Fatalf("chat salah: %v", err)
	}
	if New("") != nil {
		t.Fatal("tanpa token: nil")
	}
}
