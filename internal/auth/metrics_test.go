package auth

import (
	"crypto/tls"
	"crypto/x509"
	"net/http"
	"testing"

	"github.com/eenchev/otel-swissknife/internal/config"
	"github.com/eenchev/otel-swissknife/internal/confval"
)

func TestMetricsGuard(t *testing.T) {
	const token = "0123456789abcdef"
	bearer := func(v string) func(*http.Request) {
		return func(r *http.Request) { r.Header.Set("Authorization", v) }
	}
	basic := func(p string) func(*http.Request) { return func(r *http.Request) { r.SetBasicAuth("prom", p) } }
	users := &config.BasicAuth{Users: []config.BasicUser{{Username: "prom", Password: "pw"}}}
	both := &config.MetricsAuth{Tokens: []string{"another-token-of-16", token}, Basic: users}
	for _, c := range []struct {
		name string
		auth *config.MetricsAuth
		prep func(*http.Request)
		want int
	}{
		{"none", both, nil, 401},
		{"token", both, bearer("Bearer " + token), 200},
		{"lower case scheme", both, bearer("bearer " + token), 200},
		{"wrong token", both, bearer("Bearer " + token + "x"), 401},
		{"empty token", both, bearer("Bearer "), 401},
		{"basic", both, basic("pw"), 200},
		{"wrong password", both, basic("no"), 401},
		{"only tokens", &config.MetricsAuth{Tokens: []string{token}}, bearer("Bearer " + token), 200},
		{"basic without users", &config.MetricsAuth{Tokens: []string{token}}, basic("pw"), 401},
		{"only basic", &config.MetricsAuth{Basic: users}, basic("pw"), 200},
	} {
		g, err := Metrics(config.Prometheus{Auth: c.auth})
		if err != nil {
			t.Fatal(err)
		}
		w := do(g(okHandler), "/metrics", c.prep)
		if w.Code != c.want {
			t.Errorf("%s: %d, want %d", c.name, w.Code, c.want)
		}
		if ch := w.Header().Values("WWW-Authenticate"); (len(ch) > 0) != (w.Code == 401) {
			t.Errorf("%s: challenges %v", c.name, ch)
		}
	}
	if g, err := Metrics(config.Prometheus{}); g != nil || err != nil {
		t.Errorf("without auth: guard %v, %v", g != nil, err)
	}
}

// With an optional client certificate, only the metrics path needs it.
func TestMetricsClientCert(t *testing.T) {
	g, err := Metrics(config.Prometheus{TLS: &config.ServerTLS{
		ClientCAFile: "ca.pem", ClientCert: confval.ClientCertOptional,
	}})
	if err != nil {
		t.Fatal(err)
	}
	for want, chains := range map[int][][]*x509.Certificate{401: nil, 200: {{}}} {
		w := do(g(okHandler), "/metrics", func(r *http.Request) { r.TLS = &tls.ConnectionState{VerifiedChains: chains} })
		if w.Code != want {
			t.Errorf("chains %d: %d, want %d", len(chains), w.Code, want)
		}
	}
}
