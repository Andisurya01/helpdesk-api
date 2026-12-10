package auth

import (
	"context"
	"encoding/hex"
	"sync"
)

// fakeStore meniru PgStore di memori untuk tes unit.
type fakeStore struct {
	mu       sync.Mutex
	users    map[string]*LoginUser // per email
	sessions map[string]*SessionUser
	revoked  map[string]bool
	audits   []AuditEntry
	logins   []CompleteLogin
}

func newFakeStore(users ...*LoginUser) *fakeStore {
	s := &fakeStore{users: map[string]*LoginUser{}, sessions: map[string]*SessionUser{}, revoked: map[string]bool{}}
	for _, u := range users {
		s.users[u.Email] = u
	}
	return s
}

func (s *fakeStore) FindLoginUser(_ context.Context, email string) (*LoginUser, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.users[email], nil
}

func (s *fakeStore) CompleteLogin(_ context.Context, p CompleteLogin) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.logins = append(s.logins, p)
	for _, u := range s.users {
		if u.ID == p.UserID {
			u.Status = "active"
			if u.GoogleSub == nil && p.GoogleSub != "" {
				sub := p.GoogleSub
				u.GoogleSub = &sub
			}
			s.sessions[hex.EncodeToString(p.TokenHash)] = &SessionUser{
				SessionID: "s-" + u.ID, UserID: u.ID, Email: u.Email, Name: u.Name, UserType: u.UserType,
				Locale: "id", OrgID: u.OrgID,
			}
		}
	}
	return nil
}

func (s *fakeStore) SessionByToken(_ context.Context, h []byte) (*SessionUser, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	k := hex.EncodeToString(h)
	if s.revoked[k] {
		return nil, nil
	}
	return s.sessions[k], nil
}

func (s *fakeStore) TouchSession(context.Context, string) error { return nil }

func (s *fakeStore) StartViewAs(context.Context, string, string) (*string, bool, error) {
	return nil, false, nil
}

func (s *fakeStore) StopViewAs(context.Context, string) error { return nil }

func (s *fakeStore) RevokeSession(_ context.Context, h []byte) (*string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	k := hex.EncodeToString(h)
	su, ok := s.sessions[k]
	if !ok || s.revoked[k] {
		return nil, nil
	}
	s.revoked[k] = true
	return &su.UserID, nil
}

func (s *fakeStore) Audit(_ context.Context, e AuditEntry) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.audits = append(s.audits, e)
	return nil
}

func (s *fakeStore) lastAudit() AuditEntry {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.audits) == 0 {
		return AuditEntry{}
	}
	return s.audits[len(s.audits)-1]
}

type fakeProvider struct {
	identity Identity
	err      error
	gotNonce string
	gotVerif string
	gotState string
}

func (p *fakeProvider) Configured() bool { return true }

func (p *fakeProvider) AuthCodeURL(_ context.Context, state, nonce, verifier string) (string, error) {
	p.gotState, p.gotNonce, p.gotVerif = state, nonce, verifier
	return "https://accounts.google.test/auth?state=" + state, nil
}

func (p *fakeProvider) Exchange(_ context.Context, code, verifier, nonce string) (Identity, error) {
	if p.err != nil {
		return Identity{}, p.err
	}
	if verifier != p.gotVerif || nonce != p.gotNonce || code != "kode-ok" {
		return Identity{}, context.Canceled
	}
	return p.identity, nil
}

func ptr(s string) *string { return &s }

func (s *fakeStore) FindLoginUserByID(_ context.Context, id string) (*LoginUser, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, u := range s.users {
		if u.ID == id {
			return u, nil
		}
	}
	return nil, nil
}

func (s *fakeStore) InvitationByToken(context.Context, []byte) (*Invitation, error) { return nil, nil }

func (s *fakeStore) CreateLoginToken(context.Context, NewLoginToken) (bool, error) { return true, nil }

func (s *fakeStore) UseLoginToken(context.Context, []byte) (string, error) { return "", nil }

func (s *fakeStore) SettingInt(_ context.Context, _ string, def int) int { return def }
