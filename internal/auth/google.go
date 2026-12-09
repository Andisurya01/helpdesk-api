package auth

import (
	"context"
	"errors"
	"fmt"
	"sync"

	"github.com/coreos/go-oidc/v3/oidc"
	"golang.org/x/oauth2"
)

// IdentityProvider dipisah sebagai interface supaya alur callback bisa dites tanpa Google.
type IdentityProvider interface {
	Configured() bool
	AuthCodeURL(ctx context.Context, state, nonce, verifier string) (string, error)
	Exchange(ctx context.Context, code, verifier, nonce string) (Identity, error)
}

const googleIssuer = "https://accounts.google.com"

// GoogleProvider memakai OpenID Connect dengan PKCE dan nonce.
// Discovery ke Google dilakukan saat login pertama (bukan saat server menyala),
// supaya API tetap bisa jalan walau sedang offline.
type GoogleProvider struct {
	ClientID     string
	ClientSecret string
	RedirectURL  string

	mu       sync.Mutex
	conf     *oauth2.Config
	verifier *oidc.IDTokenVerifier
}

func (g *GoogleProvider) Configured() bool { return g.ClientID != "" && g.ClientSecret != "" }

func (g *GoogleProvider) init(ctx context.Context) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.conf != nil {
		return nil
	}
	p, err := oidc.NewProvider(ctx, googleIssuer)
	if err != nil {
		return fmt.Errorf("discovery Google: %w", err)
	}
	g.conf = &oauth2.Config{
		ClientID:     g.ClientID,
		ClientSecret: g.ClientSecret,
		RedirectURL:  g.RedirectURL,
		Endpoint:     p.Endpoint(),
		Scopes:       []string{oidc.ScopeOpenID, "email", "profile"},
	}
	g.verifier = p.Verifier(&oidc.Config{ClientID: g.ClientID})
	return nil
}

func (g *GoogleProvider) AuthCodeURL(ctx context.Context, state, nonce, verifier string) (string, error) {
	if err := g.init(ctx); err != nil {
		return "", err
	}
	return g.conf.AuthCodeURL(state,
		oidc.Nonce(nonce),
		oauth2.S256ChallengeOption(verifier),
		oauth2.SetAuthURLParam("prompt", "select_account"),
	), nil
}

func (g *GoogleProvider) Exchange(ctx context.Context, code, verifier, nonce string) (Identity, error) {
	if err := g.init(ctx); err != nil {
		return Identity{}, err
	}
	tok, err := g.conf.Exchange(ctx, code, oauth2.VerifierOption(verifier))
	if err != nil {
		return Identity{}, fmt.Errorf("tukar kode: %w", err)
	}
	raw, ok := tok.Extra("id_token").(string)
	if !ok {
		return Identity{}, errors.New("respons Google tanpa id_token")
	}
	idt, err := g.verifier.Verify(ctx, raw)
	if err != nil {
		return Identity{}, fmt.Errorf("verifikasi id_token: %w", err)
	}
	if idt.Nonce != nonce {
		return Identity{}, errors.New("nonce tidak cocok")
	}
	var c struct {
		Email         string `json:"email"`
		EmailVerified bool   `json:"email_verified"`
		Name          string `json:"name"`
		Picture       string `json:"picture"`
	}
	if err := idt.Claims(&c); err != nil {
		return Identity{}, fmt.Errorf("baca klaim: %w", err)
	}
	return Identity{Sub: idt.Subject, Email: c.Email, EmailVerified: c.EmailVerified, Name: c.Name, Picture: c.Picture}, nil
}
