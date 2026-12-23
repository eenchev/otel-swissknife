package receiver

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"

	"github.com/eenchev/otel-swissknife/internal/config"
	"github.com/eenchev/otel-swissknife/internal/confval"
)

func TestAuthorized(t *testing.T) {
	tokens := []string{"a", "b"}
	for _, c := range []struct {
		header string
		tokens []string
		want   bool
	}{
		{"", nil, true},
		{"Bearer b", tokens, true},
		{"Bearer c", tokens, false},
		{"b", tokens, false},
		{"", tokens, false},
	} {
		if got := authorized(c.header, c.tokens); got != c.want {
			t.Errorf("authorized(%q, %v) = %v", c.header, c.tokens, got)
		}
	}
}

func TestGRPCToken(t *testing.T) {
	ctx := metadata.NewIncomingContext(t.Context(), metadata.Pairs("authorization", "Bearer s3"))
	if err := grpcToken(ctx, []string{"s3"}); err != nil {
		t.Error(err)
	}
	err := grpcToken(t.Context(), []string{"s3"})
	if status.Code(err) != codes.Unauthenticated {
		t.Errorf("no token: %v", err)
	}
}

// The token check answers 401; a CORS preflight passes without a token.
func TestHTTPSecurity(t *testing.T) {
	ok := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) })
	cfg := config.Listener{Tokens: []string{"t"}, CORS: &config.CORS{
		AllowedOrigins: []string{"https://app.example"}, AllowedHeaders: []string{"X-Tenant"}, MaxAge: config.Duration(10 * time.Minute),
	}}
	h := httpSecurity(ok, cfg, nil)
	do := func(method, origin, auth string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, "/v1/traces", http.NoBody)
		if origin != "" {
			req.Header.Set("Origin", origin)
			req.Header.Set("Access-Control-Request-Method", "POST")
		}
		if auth != "" {
			req.Header.Set("Authorization", auth)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		return w
	}
	if w := do("POST", "", ""); w.Code != http.StatusUnauthorized || w.Header().Get("WWW-Authenticate") != "Bearer" {
		t.Errorf("no token: %d %v", w.Code, w.Header())
	}
	if w := do("POST", "", "Bearer t"); w.Code != http.StatusOK {
		t.Errorf("token: %d", w.Code)
	}
	w := do("OPTIONS", "https://app.example", "")
	if w.Code != http.StatusNoContent || w.Header().Get("Access-Control-Max-Age") != "600" ||
		!strings.Contains(w.Header().Get("Access-Control-Allow-Headers"), "X-Tenant") {
		t.Errorf("preflight: %d %v", w.Code, w.Header())
	}
	if w := do("POST", "https://app.example", "Bearer t"); w.Header().Get("Access-Control-Allow-Origin") != "https://app.example" {
		t.Errorf("allowed origin: %v", w.Header())
	}
	if w := do("OPTIONS", "https://evil.example", ""); w.Header().Get("Access-Control-Allow-Origin") != "" {
		t.Errorf("other origin got CORS headers: %v", w.Header())
	}
}

// writeCert writes a self-signed certificate for 127.0.0.1.
func writeCert(t *testing.T) (certFile, keyFile string, pool *x509.CertPool) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1), NotAfter: time.Now().Add(time.Hour),
		DNSNames: []string{"localhost"}, IPAddresses: nil,
	}
	tmpl.IPAddresses = append(tmpl.IPAddresses, []byte{127, 0, 0, 1})
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	kb, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	certFile, keyFile = filepath.Join(dir, "c.pem"), filepath.Join(dir, "k.pem")
	_ = os.WriteFile(certFile, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0o600)
	_ = os.WriteFile(keyFile, pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: kb}), 0o600)
	cert, _ := x509.ParseCertificate(der)
	pool = x509.NewCertPool()
	pool.AddCert(cert)
	return certFile, keyFile, pool
}

// The OTLP/HTTP receiver serves TLS and checks the token; the status shows it.
func TestHTTPReceiverTLSAndToken(t *testing.T) {
	cert, key, pool := writeCert(t)
	r := newReceivers(t)
	cfg := config.Listener{
		Listen: "127.0.0.1:0", TLS: &config.ServerTLS{CertFile: cert, KeyFile: key},
		Tokens: []string{"t"},
	}
	if err := r.Apply(HTTP, cfg); err != nil {
		t.Fatal(err)
	}
	c := &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12}}}
	req, _ := http.NewRequestWithContext(t.Context(), http.MethodPost, "https://"+addr(r, HTTP)+"/v1/traces", http.NoBody)
	resp, err := c.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Errorf("status %d, want 401", resp.StatusCode)
	}
	for _, s := range r.Status() {
		if s.Kind == HTTP && (s.Security != Security{TLS: true, Tokens: 1}) {
			t.Errorf("security %+v", s.Security)
		}
	}
}

func TestSecurityOf(t *testing.T) {
	m := securityOf(config.Listener{TLS: &config.ServerTLS{ClientCAFile: "ca.pem"}})
	if !m.TLS || !m.MTLS {
		t.Errorf("mtls: %+v", m)
	}
	o := securityOf(config.Listener{TLS: &config.ServerTLS{ClientCAFile: "ca.pem", ClientCert: confval.ClientCertOptional}})
	if o.MTLS {
		t.Errorf("optional client cert is not mTLS: %+v", o)
	}
}

func TestWarnOpen(t *testing.T) {
	if warnOpen("http", config.Listener{}, "127.0.0.1:4318") {
		t.Error("warned on loopback")
	}
	if !warnOpen("http", config.Listener{}, "0.0.0.0:4318") {
		t.Error("no warning on an open address")
	}
	if !warnOpen("jaeger_compact", config.Listener{}, "0.0.0.0:6831") {
		t.Error("an open UDP receiver must warn")
	}
	if warnOpen("grpc", config.Listener{Tokens: []string{"t"}}, "[::]:4317") {
		t.Error("warned with a token")
	}
	// localhost is loopback: no warning (it was a false positive).
	for _, addr := range []string{"localhost:4318", "[::1]:4318", "[::ffff:127.0.0.1]:4318"} {
		if warnOpen("http", config.Listener{}, addr) {
			t.Errorf("warned on loopback %s", addr)
		}
	}
	if warnOpen("http", config.Listener{Listen: "localhost:4318"}, "") {
		t.Error("warned on a loopback listen address")
	}
}

// On a loopback listener, the OTLP/HTTP receiver refuses a request with
// another Host (DNS rebinding).
func TestHTTPSecurityRebinding(t *testing.T) {
	ok := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) })
	h := httpSecurity(ok, config.Listener{}, nil)
	for host, want := range map[string]int{"localhost:4318": http.StatusOK, "evil.example:4318": http.StatusForbidden} {
		r := httptest.NewRequest(http.MethodPost, "/v1/traces", http.NoBody)
		r.Host = host
		r = r.WithContext(context.WithValue(r.Context(), http.LocalAddrContextKey,
			&net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 4318}))
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, r)
		if rec.Code != want {
			t.Errorf("%s: %d", host, rec.Code)
		}
	}
}
