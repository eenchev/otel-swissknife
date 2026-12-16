package conntest

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/eenchev/otel-swissknife/internal/config"
)

// expiryWarning is how soon before expiry a certificate gets a warning.
const expiryWarning = 14 * 24 * time.Hour

// TLSInfo is what the handshake showed.
type TLSInfo struct {
	Version    string `json:"version"`
	Cipher     string `json:"cipher"`
	ServerName string `json:"server_name"`
	ALPN       string `json:"alpn,omitempty"`
	// ClientCertRequested: the server asked for a client certificate
	// (mTLS); ClientCertSent: the proxy had one to send.
	ClientCertRequested bool   `json:"client_cert_requested"`
	ClientCertSent      bool   `json:"client_cert_sent"`
	Chain               []Cert `json:"chain"`
}

// Cert is one certificate of the server's chain.
type Cert struct {
	Subject   string    `json:"subject"`
	Issuer    string    `json:"issuer"`
	DNSNames  []string  `json:"dns_names,omitempty"`
	NotBefore time.Time `json:"not_before"`
	NotAfter  time.Time `json:"not_after"`
}

// handshake does a TLS handshake and records the client-certificate
// request. skipVerify only reads the chain after a verify failure.
func handshake(ctx context.Context, addr, host string, t config.TLS, alpn []string, skipVerify bool) (*TLSInfo, error) {
	tc, err := t.ClientConfig()
	if err != nil {
		return nil, err
	}
	info := &TLSInfo{ServerName: host}
	certs := tc.Certificates
	tc.Certificates = nil
	tc.GetClientCertificate = func(*tls.CertificateRequestInfo) (*tls.Certificate, error) {
		info.ClientCertRequested = true
		if len(certs) == 0 {
			return &tls.Certificate{}, nil
		}
		info.ClientCertSent = true
		return &certs[0], nil
	}
	tc.ServerName, tc.NextProtos = host, alpn
	if skipVerify {
		tc.InsecureSkipVerify = true //nolint:gosec // only to show the chain of a server that failed verification
	}
	conn, err := (&tls.Dialer{Config: tc}).DialContext(ctx, "tcp", addr)
	if err != nil {
		return info, err
	}
	defer func() { _ = conn.Close() }()
	tlsConn, ok := conn.(*tls.Conn)
	if !ok {
		return info, errors.New("not a TLS connection")
	}
	st := tlsConn.ConnectionState()
	info.Version, info.Cipher = tls.VersionName(st.Version), tls.CipherSuiteName(st.CipherSuite)
	info.ALPN = st.NegotiatedProtocol
	for _, c := range st.PeerCertificates {
		info.Chain = append(info.Chain, Cert{
			Subject: c.Subject.String(), Issuer: c.Issuer.String(), DNSNames: c.DNSNames,
			NotBefore: c.NotBefore, NotAfter: c.NotAfter,
		})
	}
	return info, nil
}

// tlsStep checks TLS for a destination that uses it, or, for a plaintext
// one, whether the server expects TLS.
func tlsStep(ctx context.Context, tg target, t config.TLS, alpn []string) Step {
	t0 := time.Now()
	s := Step{Name: "tls", Target: tg.addr}
	if !tg.tls {
		_, err := handshake(ctx, tg.addr, tg.host, config.TLS{InsecureSkipVerify: true}, alpn, true)
		s.Ms = since(t0)
		if err == nil {
			s.Status, s.Detail = Warn, "The destination uses plaintext, but the server accepts TLS."
			s.Hint = "If the server requires TLS, use https:// (OTLP/HTTP) or set tls.insecure: false (gRPC)."
			return s
		}
		s.Status, s.Detail = Skip, "plaintext (no TLS)"
		return s
	}
	info, err := handshake(ctx, tg.addr, tg.host, t, alpn, false)
	s.Ms, s.TLS = since(t0), info
	if err != nil {
		s.Status, s.Detail, s.Hint = Fail, err.Error(), Explain(err.Error())
		var verr *tls.CertificateVerificationError
		var herr x509.HostnameError
		if errors.As(err, &verr) || errors.As(err, &herr) || strings.Contains(err.Error(), "x509:") {
			if chain, cerr := handshake(ctx, tg.addr, tg.host, t, alpn, true); cerr == nil {
				s.TLS = chain
			}
		}
		return s
	}
	s.Status, s.Detail = OK, fmt.Sprintf("%s, %s", info.Version, info.Cipher)
	warnTLS(&s, info)
	return s
}

func warnTLS(s *Step, info *TLSInfo) {
	var hints []string
	if len(info.Chain) > 0 {
		if left := time.Until(info.Chain[0].NotAfter); left < expiryWarning {
			hints = append(hints, fmt.Sprintf("The server certificate expires in %d days.", int(left.Hours()/24)))
		}
	}
	if info.ClientCertRequested && !info.ClientCertSent {
		hints = append(hints, "The server asked for a client certificate (mTLS) and the proxy has none."+
			" If the server requires it, set tls.cert_file and tls.key_file.")
	}
	if len(hints) > 0 {
		s.Status, s.Hint = Warn, strings.Join(hints, " ")
	}
}
