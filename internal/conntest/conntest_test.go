package conntest

import (
	"context"
	"crypto/tls"
	"encoding/pem"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/twmb/franz-go/pkg/kfake"
	"google.golang.org/grpc"

	"github.com/eenchev/otel-swissknife/internal/config"
)

func run(t *testing.T, d config.Destination) Report {
	t.Helper()
	if d.Name == "" {
		d.Name = "t"
	}
	d.Timeout = config.Duration(3 * time.Second)
	if err := d.Normalize(); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	return Run(ctx, d)
}

// step returns the named step, or fails.
func step(t *testing.T, r Report, name string) Step {
	t.Helper()
	for _, s := range r.Steps {
		if s.Name == name {
			return s
		}
	}
	t.Fatalf("no %s step in %+v", name, r.Steps)
	return Step{}
}

func otlpHTTP(status int) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/traces" {
			http.NotFound(w, r)
			return
		}
		w.WriteHeader(status)
	})
}

func TestHTTP(t *testing.T) {
	ok := httptest.NewServer(otlpHTTP(200))
	defer ok.Close()
	r := run(t, config.Destination{Endpoint: ok.URL, Protocol: "http/protobuf"})
	if !r.OK || step(t, r, "tcp").Status != OK || step(t, r, "tls").Status != Skip || step(t, r, "otlp").Status != OK {
		t.Errorf("ok server: %+v", r)
	}
	if s := step(t, run(t, config.Destination{Endpoint: ok.URL + "/base", Protocol: "http/protobuf"}), "otlp"); !strings.Contains(s.Hint, "path") {
		t.Errorf("404: %+v", s)
	}
	denied := httptest.NewServer(otlpHTTP(401))
	defer denied.Close()
	r = run(t, config.Destination{Endpoint: denied.URL, Protocol: "http/json"})
	if s := step(t, r, "otlp"); r.OK || s.Status != Fail || !strings.Contains(s.Hint, "credentials") || !strings.Contains(s.Detail, "401") {
		t.Errorf("401: %+v", s)
	}
}

func TestNetworkFailures(t *testing.T) {
	ln, _ := net.Listen("tcp", "127.0.0.1:0")
	addr := ln.Addr().String()
	_ = ln.Close()
	if s := step(t, run(t, config.Destination{Endpoint: addr, TLS: config.TLS{Insecure: true}}), "tcp"); s.Status != Fail || !strings.Contains(s.Hint, "Nothing listens") {
		t.Errorf("refused: %+v", s)
	}
	if s := step(t, run(t, config.Destination{Endpoint: "nothing.invalid:4317"}), "dns"); s.Status != Fail || s.Hint == "" {
		t.Errorf("dns: %+v", s)
	}
}

func writeCA(t *testing.T, srv *httptest.Server) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "ca.pem")
	b := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw})
	if err := os.WriteFile(path, b, 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestTLS(t *testing.T) {
	srv := httptest.NewTLSServer(otlpHTTP(200))
	defer srv.Close()
	r := run(t, config.Destination{Endpoint: srv.URL, Protocol: "http/protobuf"})
	s := step(t, r, "tls")
	if r.OK || s.Status != Fail || !strings.Contains(s.Hint, "ca_file") || s.TLS == nil || len(s.TLS.Chain) == 0 {
		t.Errorf("untrusted: %+v", s)
	}
	ca := writeCA(t, srv)
	r = run(t, config.Destination{Endpoint: srv.URL, Protocol: "http/protobuf", TLS: config.TLS{CAFile: ca}})
	if s := step(t, r, "tls"); !r.OK || s.Status != OK || s.TLS.Version == "" {
		t.Errorf("trusted: %+v %+v", s, r)
	}
	// Plaintext against a TLS server: the TLS step warns.
	plain := "http://" + strings.TrimPrefix(srv.URL, "https://")
	if s := step(t, run(t, config.Destination{Endpoint: plain, Protocol: "http/protobuf"}), "tls"); s.Status != Warn {
		t.Errorf("plaintext to TLS: %+v", s)
	}
}

func TestMTLS(t *testing.T) {
	srv := httptest.NewUnstartedServer(otlpHTTP(200))
	srv.TLS = &tls.Config{ClientAuth: tls.VerifyClientCertIfGiven}
	srv.StartTLS()
	defer srv.Close()
	r := run(t, config.Destination{Endpoint: srv.URL, Protocol: "http/protobuf", TLS: config.TLS{CAFile: writeCA(t, srv)}})
	if s := step(t, r, "tls"); s.Status != Warn || !s.TLS.ClientCertRequested || s.TLS.ClientCertSent || !strings.Contains(s.Hint, "mTLS") {
		t.Errorf("optional client cert: %+v", s)
	}
}

func TestGRPCUnimplemented(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	gs := grpc.NewServer()
	go func() { _ = gs.Serve(ln) }()
	defer gs.Stop()
	r := run(t, config.Destination{Endpoint: ln.Addr().String(), TLS: config.TLS{Insecure: true}})
	if s := step(t, r, "otlp"); s.Status != Fail || !strings.Contains(s.Hint, "service") {
		t.Errorf("unimplemented: %+v", s)
	}
}

func TestOtherTypes(t *testing.T) {
	if r := run(t, config.Destination{Type: config.TypeBlackhole}); !r.OK || len(r.Steps) != 1 {
		t.Errorf("blackhole: %+v", r)
	}
	ok := httptest.NewServer(otlpHTTP(200))
	defer ok.Close()
	lb := &config.LoadBalance{Endpoints: []string{ok.URL, ok.URL}}
	r := run(t, config.Destination{LoadBalance: lb, Protocol: "http/protobuf", Endpoint: ok.URL})
	if n := strings.Count(stepNames(r), "tcp"); n != 2 {
		t.Errorf("load balancing: %d tcp steps, %+v", n, r)
	}
	port := ok.URL[strings.LastIndex(ok.URL, ":")+1:]
	lb = &config.LoadBalance{DNS: "http://localhost:" + port}
	// localhost can also resolve to ::1, where nothing listens: one
	// backend at least is reached.
	if r := run(t, config.Destination{LoadBalance: lb, Protocol: "http/protobuf"}); step(t, r, "otlp").Status != OK {
		t.Errorf("load balancing by DNS: %+v", r)
	}
	c, err := kfake.NewCluster(kfake.NumBrokers(1))
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	r = run(t, config.Destination{Type: config.TypeKafka, Kafka: &config.Kafka{Brokers: c.ListenAddrs()}})
	if s := step(t, r, "kafka"); s.Status != Warn || !strings.Contains(s.Detail, "otlp_spans") {
		t.Errorf("kafka without topics: %+v", s)
	}
}

func stepNames(r Report) string {
	var b strings.Builder
	for _, s := range r.Steps {
		b.WriteString(s.Name + " ")
	}
	return b.String()
}

func TestExplain(t *testing.T) {
	if Explain("x509: certificate signed by unknown authority") == "" || Explain("all good") != "" {
		t.Error("explain")
	}
}
