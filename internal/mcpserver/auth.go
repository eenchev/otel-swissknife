package mcpserver

import (
	"crypto/subtle"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/eenchev/otel-swissknife/internal/basicauth"
	"github.com/eenchev/otel-swissknife/internal/caller"
)

var (
	errNoToken      = errors.New("sign-in is necessary: send a valid Authorization header")
	errInvalidToken = errors.New("the credentials are not valid")
	errScope        = errors.New("the bearer token does not have the necessary scopes")
	errRole         = errors.New("no value of the bearer token gives the read or the write role")
)

// authenticator finds who a client is, from the Authorization header.
type authenticator struct {
	cfg   Auth
	basic *basicauth.Checker // nil: no basic auth
	jwt   *jwtVerifier       // nil: no OAuth
}

func newAuthenticator(cfg Auth) (*authenticator, error) {
	a := &authenticator{cfg: cfg}
	if cfg.OAuth != nil {
		a.jwt = &jwtVerifier{cfg: *cfg.OAuth}
	}
	var err error
	a.basic, err = cfg.Basic.checker()
	return a, err
}

// metricsHandler is the metrics path, behind metrics.auth when it is set.
func (s *Server) metricsHandler() http.Handler {
	a := &authenticator{}
	if m := s.cfg.Metrics.Auth; m != nil {
		for _, t := range m.Tokens {
			a.cfg.Tokens = append(a.cfg.Tokens, Token{Token: t, Role: RoleRead})
		}
	}
	return a.wrap(s.metrics, http.HandlerFunc(s.metrics.serve))
}

// wrap gives next only the requests of known clients, with their role and
// name. Without an auth method, all clients have the write role.
func (a *authenticator) wrap(m *metrics, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id, wait, err := a.identify(r)
		if wait > 0 {
			m.unauthorized.Add(1)
			basicauth.TooMany(w, wait)
			return
		}
		if err != nil {
			m.unauthorized.Add(1)
			a.refuse(w, err)
			return
		}
		r = r.Clone(withRole(r.Context(), id.role))
		// Only this check tells the caller, not the client.
		r.Header.Del(caller.Header)
		if id.name != "" {
			r.Header.Set(caller.Header, caller.Clean(id.name))
		}
		next.ServeHTTP(w, r)
	})
}

// identify gives the client of a request. wait is more than 0 after too
// many wrong passwords.
func (a *authenticator) identify(r *http.Request) (id identity, wait time.Duration, err error) {
	if !a.cfg.on() {
		return identity{role: RoleWrite}, 0, nil
	}
	scheme, cred, _ := strings.Cut(r.Header.Get("Authorization"), " ")
	switch {
	case cred == "":
		return id, 0, errNoToken
	case a.basic != nil && strings.EqualFold(scheme, "basic"):
		name, ok, wait := a.basic.Check(r)
		if !ok {
			return id, wait, errInvalidToken
		}
		return identity{"basic:" + name, a.cfg.Basic.role(name)}, 0, nil
	case !strings.EqualFold(scheme, "bearer"):
		return id, 0, errNoToken
	}
	for i, t := range a.cfg.Tokens {
		if subtle.ConstantTimeCompare([]byte(cred), []byte(t.Token)) == 1 {
			return identity{"token:" + t.name(i), t.Role}, 0, nil
		}
	}
	if a.jwt == nil {
		return id, 0, errInvalidToken
	}
	id, err = a.jwt.verify(r.Context(), cred)
	return id, 0, err
}

// name is the name of the token, or its position in the config.
func (t *Token) name(i int) string {
	if t.Name != "" {
		return t.Name
	}
	return strconv.Itoa(i + 1)
}

func (a *authenticator) refuse(w http.ResponseWriter, err error) {
	code := http.StatusUnauthorized
	switch {
	case errors.Is(err, errScope), errors.Is(err, errRole):
		code = http.StatusForbidden
	case !errors.Is(err, errNoToken) && !errors.Is(err, errInvalidToken):
		code = http.StatusServiceUnavailable // the issuer cannot be reached
	}
	if len(a.cfg.Tokens) > 0 || a.cfg.OAuth != nil {
		w.Header().Set("WWW-Authenticate", challenge(err, a.cfg.OAuth))
	}
	if a.basic != nil {
		w.Header().Add("WWW-Authenticate", `Basic realm="otel-swissknife-mcp", charset="UTF-8"`)
	}
	http.Error(w, err.Error(), code)
}

// challenge is the WWW-Authenticate header (RFC 6750 3, RFC 9728 5.1).
func challenge(err error, oauth *OAuth) string {
	parts := []string{`Bearer realm="otel-swissknife-mcp"`}
	switch {
	case errors.Is(err, errScope), errors.Is(err, errRole) && oauth.Roles.Claim == "":
		parts = append(parts, `error="insufficient_scope"`)
	case errors.Is(err, errInvalidToken):
		parts = append(parts, `error="invalid_token"`)
	}
	if oauth != nil {
		parts = append(parts, fmt.Sprintf("resource_metadata=%q", oauth.metadataURL()))
		if s := oauth.allScopes(); len(s) > 0 {
			parts = append(parts, fmt.Sprintf("scope=%q", strings.Join(s, " ")))
		}
	}
	return strings.Join(parts, ", ")
}

// allScopes are the scopes that a client asks the authorization server
// for: the necessary ones, and the ones that give a role. The server then
// decides which of them the user gets.
func (o *OAuth) allScopes() []string {
	out := slices.Clone(o.Scopes)
	if o.Roles != nil && o.Roles.Claim == "" {
		for _, s := range slices.Concat(o.Roles.Read, o.Roles.Write) {
			if !slices.Contains(out, s) {
				out = append(out, s)
			}
		}
	}
	return out
}
