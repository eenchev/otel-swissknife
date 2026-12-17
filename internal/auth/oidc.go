package auth

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"golang.org/x/oauth2"

	"github.com/eenchev/otel-swissknife/internal/config"
)

// oidcFlow is the authorization code flow with PKCE. The provider is
// discovered on first use, so a provider that is down does not stop the
// proxy from starting.
type oidcFlow struct {
	cfg config.OIDCAuth

	mu       sync.Mutex
	provider *oidc.Provider
}

func newOIDCFlow(cfg config.OIDCAuth) *oidcFlow { return &oidcFlow{cfg: cfg} }

func (f *oidcFlow) setup(ctx context.Context) (*oidc.Provider, *oauth2.Config, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.provider == nil {
		p, err := oidc.NewProvider(ctx, f.cfg.Issuer)
		if err != nil {
			return nil, nil, fmt.Errorf("OIDC discovery: %w", err)
		}
		f.provider = p
	}
	scopes := f.cfg.Scopes
	if len(scopes) == 0 {
		scopes = []string{oidc.ScopeOpenID, "email", "profile"}
	}
	oc := &oauth2.Config{
		ClientID: f.cfg.ClientID, ClientSecret: f.cfg.ClientSecret, RedirectURL: f.cfg.RedirectURL,
		Endpoint: f.provider.Endpoint(), Scopes: scopes,
	}
	return f.provider, oc, nil
}

func randomString() string {
	b := make([]byte, 24)
	_, _ = rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

// login sends the browser to the provider. state, nonce and the PKCE
// verifier go in a short signed cookie.
func (a *Auth) login(w http.ResponseWriter, r *http.Request) {
	_, oc, err := a.oidc.setup(r.Context())
	if err != nil {
		slog.WarnContext(r.Context(), "OIDC sign-in", "err", err)
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	state, nonce, verifier := randomString(), randomString(), oauth2.GenerateVerifier()
	http.SetCookie(w, cookie(r, loginCookie, a.sign(loginCookie, state+" "+nonce+" "+verifier, 10*time.Minute), 600))
	http.Redirect(w, r, oc.AuthCodeURL(state, oidc.Nonce(nonce), oauth2.S256ChallengeOption(verifier)), http.StatusFound)
}

func (a *Auth) callback(w http.ResponseWriter, r *http.Request) {
	email, err := a.finishLogin(r)
	http.SetCookie(w, cookie(r, loginCookie, "", -1))
	if err != nil {
		slog.WarnContext(r.Context(), "OIDC sign-in failed", "err", err)
		http.Error(w, "sign-in failed: "+err.Error(), http.StatusForbidden)
		return
	}
	slog.InfoContext(r.Context(), "signed in", "user", email)
	ttl := a.cfg.SessionTTL.D()
	http.SetCookie(w, cookie(r, sessionCookie, a.sign(sessionCookie, email, ttl), int(ttl.Seconds())))
	http.Redirect(w, r, "/", http.StatusFound)
}

func (a *Auth) finishLogin(r *http.Request) (string, error) {
	c, err := r.Cookie(loginCookie)
	if err != nil {
		return "", errors.New("no sign-in in progress")
	}
	v, ok := a.verify(loginCookie, c.Value)
	parts := strings.Fields(v)
	if !ok || len(parts) != 3 || r.URL.Query().Get("state") != parts[0] {
		return "", errors.New("the sign-in state does not match")
	}
	if e := r.URL.Query().Get("error"); e != "" {
		return "", fmt.Errorf("provider: %s %s", e, r.URL.Query().Get("error_description"))
	}
	p, oc, err := a.oidc.setup(r.Context())
	if err != nil {
		return "", err
	}
	tok, err := oc.Exchange(r.Context(), r.URL.Query().Get("code"), oauth2.VerifierOption(parts[2]))
	if err != nil {
		return "", fmt.Errorf("code exchange: %w", err)
	}
	raw, _ := tok.Extra("id_token").(string)
	idt, err := p.Verifier(&oidc.Config{ClientID: a.oidc.cfg.ClientID}).Verify(r.Context(), raw)
	if err != nil {
		return "", fmt.Errorf("ID token: %w", err)
	}
	if idt.Nonce != parts[1] {
		return "", errors.New("the ID token nonce does not match")
	}
	var claims struct {
		Email    string `json:"email"`
		Verified *bool  `json:"email_verified"`
	}
	if err := idt.Claims(&claims); err != nil {
		return "", err
	}
	if claims.Email == "" || (claims.Verified != nil && !*claims.Verified) {
		return "", errors.New("the provider gave no verified email")
	}
	if !a.oidc.allowed(claims.Email) {
		return "", fmt.Errorf("%w: %s", errDenied, claims.Email)
	}
	return claims.Email, nil
}

func (f *oidcFlow) allowed(email string) bool {
	email = strings.ToLower(email)
	_, domain, _ := strings.Cut(email, "@")
	return slices.ContainsFunc(f.cfg.AllowedEmails, func(e string) bool { return strings.EqualFold(e, email) }) ||
		slices.ContainsFunc(f.cfg.AllowedDomains, func(d string) bool { return strings.EqualFold(d, domain) })
}
