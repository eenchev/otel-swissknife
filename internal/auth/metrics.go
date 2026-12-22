package auth

import (
	"crypto/subtle"
	"crypto/tls"
	"net/http"
	"strings"

	"github.com/eenchev/otel-swissknife/internal/config"
	"github.com/eenchev/otel-swissknife/internal/confval"
)

// Metrics guards the metrics path with a bearer token, basic auth or,
// with an optional client certificate (tls.client_cert: optional), that
// certificate. The guard is nil without auth and without mTLS.
func Metrics(p config.Prometheus) (func(http.Handler) http.Handler, error) {
	if p.Auth == nil {
		if p.TLS != nil && p.TLS.ClientCAFile != "" && p.TLS.ClientCert == confval.ClientCertOptional {
			return certOnly, nil
		}
		return nil, nil //nolint:nilnil // nil: the path is open
	}
	a, err := New(config.UIAuth{Basic: p.Auth.Basic})
	if err != nil {
		return nil, err
	}
	return func(next http.Handler) http.Handler { return a.metrics(p.Auth.Tokens, next) }, nil
}

func (a *Auth) metrics(tokens []string, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if tokenOK(r.Header.Get("Authorization"), tokens) {
			next.ServeHTTP(w, r)
			return
		}
		if len(tokens) > 0 {
			w.Header().Add("WWW-Authenticate", `Bearer realm="otel-swissknife"`)
		}
		a.guard(w, r, func(*User) {
			w.Header().Del("WWW-Authenticate")
			next.ServeHTTP(w, r)
		})
	})
}

// certOnly lets only clients with a certificate pass. The TLS listener
// verified it.
func certOnly(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !verified(r.TLS) {
			http.Error(w, "a client certificate is necessary", http.StatusUnauthorized)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func verified(s *tls.ConnectionState) bool { return s != nil && len(s.VerifiedChains) > 0 }

// tokenOK compares with each token, so that the time does not tell which
// one is near.
func tokenOK(header string, tokens []string) bool {
	scheme, got, _ := strings.Cut(header, " ")
	if !strings.EqualFold(scheme, "Bearer") {
		return false
	}
	ok := 0
	for _, t := range tokens {
		ok |= subtle.ConstantTimeCompare([]byte(t), []byte(got))
	}
	return ok == 1
}
