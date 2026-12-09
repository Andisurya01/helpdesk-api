package ticket

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v2"

	"helpdesk-api/internal/auth"
)

// stubStore hanya mengembalikan error/nilai yang disiapkan tes; logika SQL dites di store_test.go.
type stubStore struct {
	Store
	err   error
	actor Actor
}

func (s *stubStore) Create(_ context.Context, a Actor, _ CreateInput, _ ...NewFile) (string, error) {
	s.actor = a
	return "PTA-0001", s.err
}
func (s *stubStore) Get(context.Context, Actor, string) (*Detail, error) { return nil, s.err }
func (s *stubStore) ChangeStatus(context.Context, Actor, string, StatusInput) error {
	return s.err
}
func (s *stubStore) AddMessage(context.Context, Actor, string, MessageInput, ...NewFile) error {
	return s.err
}

func newApp(store Store) *fiber.App {
	role := "member"
	user := &auth.SessionUser{UserID: "u1", UserType: auth.UserClient, ClientRole: &role}
	h := &Handler{
		Store: store,
		RequireSession: func(c *fiber.Ctx) error {
			if c.Get("Cookie") == "" {
				return fiber.NewError(fiber.StatusUnauthorized, "Silakan masuk")
			}
			return c.Next()
		},
		Session: func(*fiber.Ctx) *auth.SessionUser { return user },
	}
	app := fiber.New(fiber.Config{ErrorHandler: func(c *fiber.Ctx, err error) error {
		if fe, ok := err.(*fiber.Error); ok {
			return c.SendStatus(fe.Code)
		}
		return c.SendStatus(500)
	}})
	h.Mount(app)
	return app
}

func call(t *testing.T, app *fiber.App, method, path, body string, cookie bool) *http.Response {
	t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	if cookie {
		req.Header.Set("Cookie", "hd_session=x")
	}
	resp, err := app.Test(req, -1)
	if err != nil {
		t.Fatal(err)
	}
	return resp
}

func TestTanpaSesi401(t *testing.T) {
	if r := call(t, newApp(&stubStore{}), "GET", "/tickets/PTA-0001", "", false); r.StatusCode != 401 {
		t.Fatalf("status %d", r.StatusCode)
	}
}

func TestBuatTiket201DanPelakuDariSesi(t *testing.T) {
	st := &stubStore{}
	r := call(t, newApp(st), "POST", "/tickets", `{"title":"x"}`, true)
	if r.StatusCode != 201 {
		t.Fatalf("status %d", r.StatusCode)
	}
	var body struct{ TicketNo string }
	_ = json.NewDecoder(r.Body).Decode(&body)
	if body.TicketNo != "PTA-0001" || st.actor.UserID != "u1" || st.actor.ClientRole != "member" || st.actor.Internal {
		t.Fatalf("respons/pelaku salah: %+v %+v", body, st.actor)
	}
}

func TestErrorValidasi422BerisiKolom(t *testing.T) {
	r := call(t, newApp(&stubStore{err: FieldErrors{"title": "Judul 3–200 karakter"}}), "POST", "/tickets", `{}`, true)
	if r.StatusCode != 422 {
		t.Fatalf("status %d", r.StatusCode)
	}
	var body struct {
		Error struct {
			Code   string
			Fields map[string]string
		}
	}
	_ = json.NewDecoder(r.Body).Decode(&body)
	if body.Error.Code != "validation_failed" || body.Error.Fields["title"] == "" {
		t.Fatalf("isi error salah: %+v", body)
	}
}

func TestPemetaanError(t *testing.T) {
	cases := []struct {
		err    error
		method string
		path   string
		want   int
	}{
		{ErrNotFound, "GET", "/tickets/PTB-0001", 404},
		{ErrForbidden, "POST", "/tickets/PTA-0001/messages", 403},
		{ErrTransition, "POST", "/tickets/PTA-0001/status", 409},
	}
	for _, c := range cases {
		if r := call(t, newApp(&stubStore{err: c.err}), c.method, c.path, `{}`, true); r.StatusCode != c.want {
			t.Errorf("%v: status %d, mau %d", c.err, r.StatusCode, c.want)
		}
	}
	if r := call(t, newApp(&stubStore{}), "POST", "/tickets", `bukan json`, true); r.StatusCode != 400 {
		t.Errorf("body rusak: status %d", r.StatusCode)
	}
}
