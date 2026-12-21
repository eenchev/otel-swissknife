// Package conntest checks the connection to a destination step by step:
// DNS, TCP, TLS (with the certificates and mTLS), and the OTLP or Kafka
// protocol with the configured credentials. Each failed step has a hint
// that explains the usual cause and the fix.
package conntest

import (
	"context"
	"net"
	"net/url"
	"strings"
	"time"

	"github.com/eenchev/otel-swissknife/internal/config"
)

// Step states.
const (
	OK   = "ok"
	Warn = "warn"
	Fail = "fail"
	Skip = "skip"
)

// Step is one check.
type Step struct {
	Name   string   `json:"name"` // dns, tcp, tls, otlp, kafka
	Target string   `json:"target"`
	Status string   `json:"status"`
	Ms     float64  `json:"ms"`
	Detail string   `json:"detail,omitempty"`
	Hint   string   `json:"hint,omitempty"`
	TLS    *TLSInfo `json:"tls,omitempty"`
}

// Report is the result of a test.
type Report struct {
	Destination string `json:"destination"`
	OK          bool   `json:"ok"`
	Steps       []Step `json:"steps"`
	// Ingestor is the ingestor that ran the test (Main only).
	Ingestor string `json:"ingestor,omitempty"`
}

const schemeHTTPS = "https"

// maxBackends limits how many load-balancing backends one test checks.
const maxBackends = 5

// Run tests cfg, a normalized destination.
func Run(ctx context.Context, cfg config.Destination) Report {
	r := Report{Destination: cfg.Name}
	switch {
	case cfg.Type == config.TypeBlackhole:
		r.Steps = []Step{{Name: "otlp", Status: OK, Detail: "A black hole sends nothing, so there is nothing to test."}}
	case cfg.Type == config.TypeKafka:
		r.Steps = testKafka(ctx, cfg)
	case cfg.LoadBalance != nil:
		for _, ep := range backends(ctx, cfg) {
			one := cfg
			one.LoadBalance, one.Endpoint = nil, ep
			r.Steps = append(r.Steps, testOTLP(ctx, one)...)
		}
	default:
		r.Steps = testOTLP(ctx, cfg)
	}
	r.OK = true
	for _, s := range r.Steps {
		r.OK = r.OK && s.Status != Fail
	}
	return r
}

// backends are the static endpoints, or the addresses that the DNS name
// resolves to, at most maxBackends.
func backends(ctx context.Context, cfg config.Destination) []string {
	lb := cfg.LoadBalance
	out := lb.Endpoints
	if lb.DNS != "" {
		dns, scheme := lb.DNS, ""
		if i := strings.Index(dns, "://"); i >= 0 {
			scheme, dns = dns[:i+3], dns[i+3:]
		}
		host, port, err := net.SplitHostPort(dns)
		if err != nil {
			return []string{lb.DNS} // the TCP step reports the error
		}
		ips, err := net.DefaultResolver.LookupHost(ctx, host)
		if err != nil {
			return []string{scheme + dns} // the DNS step reports the error
		}
		out = nil
		for _, ip := range ips {
			out = append(out, scheme+net.JoinHostPort(ip, port))
		}
	}
	return out[:min(len(out), maxBackends)]
}

// target is where an OTLP destination connects: host:port, whether it
// uses TLS, and the name that the certificate must match.
type target struct {
	addr, host string
	tls        bool
}

func otlpTarget(cfg config.Destination) (target, error) {
	if cfg.Protocol == config.ProtocolGRPC || cfg.Protocol == config.TypeArrow {
		// As the gRPC sender: an http(s):// URL gives the host and the TLS.
		ep, useTLS := strings.TrimPrefix(strings.TrimPrefix(cfg.Endpoint, "dns:///"), "dns:"), !cfg.TLS.Insecure
		if u, err := url.Parse(ep); err == nil && u.Host != "" && (u.Scheme == "http" || u.Scheme == schemeHTTPS) {
			ep, useTLS = u.Host, u.Scheme == schemeHTTPS && !cfg.TLS.Insecure
		}
		host, _, err := net.SplitHostPort(ep)
		if err != nil {
			host, ep = ep, net.JoinHostPort(ep, "443") // the gRPC default
		}
		return target{addr: ep, host: host, tls: useTLS}, nil
	}
	u, err := url.Parse(cfg.Endpoint)
	if err != nil {
		return target{}, err
	}
	port := u.Port()
	if port == "" {
		port = map[bool]string{true: "443", false: "80"}[u.Scheme == schemeHTTPS]
	}
	return target{addr: net.JoinHostPort(u.Hostname(), port), host: u.Hostname(), tls: u.Scheme == schemeHTTPS}, nil
}

// network runs the DNS and TCP steps; ok is false when TCP failed.
func network(ctx context.Context, addr string) (steps []Step, ok bool) {
	host, _, _ := net.SplitHostPort(addr)
	if net.ParseIP(host) == nil {
		t0 := time.Now()
		ips, err := net.DefaultResolver.LookupHost(ctx, host)
		s := Step{Name: "dns", Target: host, Ms: since(t0)}
		if err != nil {
			s.Status, s.Detail, s.Hint = Fail, err.Error(), Explain(err.Error())
			return append(steps, s), false
		}
		s.Status, s.Detail = OK, strings.Join(ips, ", ")
		steps = append(steps, s)
	}
	t0 := time.Now()
	conn, err := (&net.Dialer{}).DialContext(ctx, "tcp", addr)
	s := Step{Name: "tcp", Target: addr, Ms: since(t0)}
	if err != nil {
		s.Status, s.Detail, s.Hint = Fail, err.Error(), Explain(err.Error())
		return append(steps, s), false
	}
	_ = conn.Close()
	s.Status, s.Detail = OK, "connected"
	return append(steps, s), true
}

func since(t time.Time) float64 { return float64(time.Since(t).Microseconds()) / 1000 }
