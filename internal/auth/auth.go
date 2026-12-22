// Package auth protects the UI and the API with HTTP basic auth, OpenID
// Connect sign-in, or both. Sessions are HMAC-signed cookies.
package auth

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"golang.org/x/crypto/bcrypt"

	"github.com/eenchev/otel-swissknife/internal/config"
)

const (
	sessionCookie = "osk_session"
	loginCookie   = "osk_login"
	// Paths under /auth/ are served by Auth itself.
	pathPrefix = "/auth/"
)

// Auth checks every request against the configured sign-in methods.
type Auth struct {
	cfg    config.UIAuth
	secret []byte
	oidc   *oidcFlow
	now    func() time.Time
	// open are paths that need no sign-in (health checks, metrics).
	open map[string]bool
	// limit stops password guessing with basic auth.
	limit limiter
	// dummyHash is checked when no user has the name, so a wrong name
	// takes as long as a wrong password (no user name discovery).
	dummyHash []byte
}

// New sets up auth; open lists the paths that stay public.
func New(cfg config.UIAuth, open ...string) (*Auth, error) {
	a := &Auth{cfg: cfg, secret: []byte(cfg.SessionSecret), now: time.Now, open: map[string]bool{}}
	if len(a.secret) == 0 {
		a.secret = make([]byte, 32)
		if _, err := rand.Read(a.secret); err != nil {
			return nil, err
		}
	}
	for _, p := range open {
		a.open[p] = true
	}
	if cfg.OIDC != nil {
		a.oidc = newOIDCFlow(*cfg.OIDC)
	}
	if err := a.makeDummyHash(); err != nil {
		return nil, err
	}
	return a, nil
}

// User is who a request is signed in as.
type User struct {
	Name   string `json:"user"`
	Method string `json:"method"` // basic or oidc
}

type userKey struct{}

// WithUser returns ctx with the signed-in user.
func WithUser(ctx context.Context, u *User) context.Context {
	return context.WithValue(ctx, userKey{}, u)
}

// UserOf is the signed-in user of a request; nil without sign-in.
func UserOf(ctx context.Context) *User {
	u, _ := ctx.Value(userKey{}).(*User)
	return u
}

// Wrap guards next: signed-in requests pass, others get a 401 or, for
// browser pages with OIDC on, a redirect to the sign-in.
func (a *Auth) Wrap(next http.Handler) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /auth/me", a.me)
	mux.HandleFunc("GET /auth/logout", logout)
	if a.oidc != nil {
		mux.HandleFunc("GET /auth/login", a.login)
		mux.HandleFunc("GET /auth/callback", a.callback)
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case a.open[r.URL.Path]:
			next.ServeHTTP(w, r)
		case strings.HasPrefix(r.URL.Path, pathPrefix):
			mux.ServeHTTP(w, r)
		default:
			a.guard(w, r, func(u *User) { //nolint:contextcheck // the context of r, with the user
				next.ServeHTTP(w, r.WithContext(WithUser(r.Context(), u)))
			})
		}
	})
}

// guard calls ok with the signed-in user. Else it sends 429 to a client
// with too many failed sign-ins, or 401.
func (a *Auth) guard(w http.ResponseWriter, r *http.Request, ok func(*User)) {
	u, wait := a.user(r)
	switch {
	case wait > 0:
		tooMany(w, wait)
	case u != nil:
		ok(u)
	default:
		a.deny(w, r)
	}
}

func (a *Auth) deny(w http.ResponseWriter, r *http.Request) {
	if a.oidc != nil && !strings.HasPrefix(r.URL.Path, "/api/") {
		http.Redirect(w, r, "/auth/login", http.StatusFound)
		return
	}
	if a.cfg.Basic != nil {
		w.Header().Add("WWW-Authenticate", `Basic realm="otel-swissknife", charset="UTF-8"`)
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusUnauthorized)
	_, _ = w.Write([]byte(`{"error":"sign-in required"}` + "\n"))
}

// user returns the signed-in user, or nil. wait is more than 0 when the
// client has too many failed basic sign-ins: then the password is not
// checked.
func (a *Auth) user(r *http.Request) (u *User, wait time.Duration) {
	if c, err := r.Cookie(sessionCookie); err == nil {
		if name, ok := a.verify(sessionCookie, c.Value); ok {
			return &User{Name: name, Method: "oidc"}, 0
		}
	}
	name, pass, ok := r.BasicAuth()
	if !ok || a.cfg.Basic == nil {
		return nil, 0
	}
	addr, now := clientAddr(r), a.now()
	if wait := a.limit.blocked(addr, now); wait > 0 {
		return nil, wait
	}
	if a.checkBasic(name, pass) {
		return &User{Name: name, Method: "basic"}, 0
	}
	a.limit.fail(addr, now)
	return nil, 0
}

// makeDummyHash makes a bcrypt hash with the cost of the users' hashes.
func (a *Auth) makeDummyHash() error {
	if a.cfg.Basic == nil {
		return nil
	}
	for _, u := range a.cfg.Basic.Users {
		cost, err := bcrypt.Cost([]byte(u.PasswordHash))
		if u.PasswordHash == "" || err != nil {
			continue
		}
		a.dummyHash, err = bcrypt.GenerateFromPassword([]byte("no user has this name"), cost)
		return err
	}
	return nil
}

func (a *Auth) checkBasic(name, pass string) bool {
	if a.cfg.Basic == nil {
		return false
	}
	for _, u := range a.cfg.Basic.Users {
		if subtle.ConstantTimeCompare([]byte(u.Username), []byte(name)) != 1 {
			continue
		}
		if u.PasswordHash != "" {
			return bcrypt.CompareHashAndPassword([]byte(u.PasswordHash), []byte(pass)) == nil
		}
		return subtle.ConstantTimeCompare([]byte(u.Password), []byte(pass)) == 1
	}
	if a.dummyHash != nil {
		_ = bcrypt.CompareHashAndPassword(a.dummyHash, []byte(pass))
	}
	return false
}

func (a *Auth) me(w http.ResponseWriter, r *http.Request) {
	a.guard(w, r, func(u *User) { writeJSON(w, u) })
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(v); err != nil {
		slog.Debug("writing JSON response", "err", err)
	}
}

func logout(w http.ResponseWriter, r *http.Request) {
	http.SetCookie(w, cookie(r, sessionCookie, "", -1))
	http.Redirect(w, r, "/", http.StatusFound)
}

// sign makes "payload.mac" for the cookie named purpose; verify checks
// it and the expiry inside. The MAC covers purpose, thus a token made
// for one cookie (the sign-in state) is not valid as another (the session).
func (a *Auth) sign(purpose, value string, ttl time.Duration) string {
	payload := base64.RawURLEncoding.EncodeToString([]byte(
		strconv.FormatInt(a.now().Add(ttl).Unix(), 10) + "|" + value))
	return payload + "." + a.mac(purpose, payload)
}

func (a *Auth) mac(purpose, payload string) string {
	m := hmac.New(sha256.New, a.secret)
	m.Write([]byte(purpose + "\x00" + payload))
	return base64.RawURLEncoding.EncodeToString(m.Sum(nil))
}

func (a *Auth) verify(purpose, token string) (string, bool) {
	payload, sig, ok := strings.Cut(token, ".")
	if !ok || !hmac.Equal([]byte(sig), []byte(a.mac(purpose, payload))) {
		return "", false
	}
	raw, err := base64.RawURLEncoding.DecodeString(payload)
	if err != nil {
		return "", false
	}
	exp, value, ok := strings.Cut(string(raw), "|")
	n, err := strconv.ParseInt(exp, 10, 64)
	if !ok || err != nil || a.now().Unix() >= n {
		return "", false
	}
	return value, true
}

// cookie is HttpOnly and SameSite=Lax, and Secure when the request came
// over HTTPS (directly or through a TLS proxy).
func cookie(r *http.Request, name, value string, maxAge int) *http.Cookie {
	secure := r.TLS != nil || r.Header.Get("X-Forwarded-Proto") == "https"
	return &http.Cookie{ //nolint:gosec // Secure is off only for plain HTTP, where a secure cookie is not sent back.
		Name: name, Value: value, Path: "/", MaxAge: maxAge,
		HttpOnly: true, Secure: secure, SameSite: http.SameSiteLaxMode,
	}
}

var errDenied = errors.New("this account may not use otel-swissknife")

// Off answers GET /auth/me with 204 No Content when UI auth is off, so the
// UI sees "no user" without a 404 in the browser console.
func Off(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == pathPrefix+"me" {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		next.ServeHTTP(w, r)
	})
}
