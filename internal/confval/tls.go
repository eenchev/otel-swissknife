package confval

import (
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"os"
	"sync"
	"time"
)

// TLS is the TLS of a client: a destination, or the MCP server to Main.
type TLS struct {
	Insecure           bool   `yaml:"insecure" json:"insecure"` // plaintext
	CAFile             string `yaml:"ca_file" json:"ca_file"`
	CertFile           string `yaml:"cert_file" json:"cert_file"`
	KeyFile            string `yaml:"key_file" json:"key_file"`
	InsecureSkipVerify bool   `yaml:"insecure_skip_verify" json:"insecure_skip_verify"`
}

// ClientConfig builds the TLS client config: an optional CA bundle and
// client certificate (mTLS).
func (t TLS) ClientConfig() (*tls.Config, error) {
	c := &tls.Config{InsecureSkipVerify: t.InsecureSkipVerify} //nolint:gosec // user opt-in
	if t.CAFile != "" {
		pem, err := os.ReadFile(t.CAFile)
		if err != nil {
			return nil, err
		}
		pool := x509.NewCertPool()
		if !pool.AppendCertsFromPEM(pem) {
			return nil, fmt.Errorf("no certificates in %s", t.CAFile)
		}
		c.RootCAs = pool
	}
	if t.CertFile != "" || t.KeyFile != "" {
		cert, err := tls.LoadX509KeyPair(t.CertFile, t.KeyFile)
		if err != nil {
			return nil, err
		}
		c.Certificates = []tls.Certificate{cert}
	}
	return c, nil
}

// ServerTLS is the TLS of a server (the UI and API, or the MCP server).
type ServerTLS struct {
	CertFile string `yaml:"cert_file" json:"cert_file"`
	KeyFile  string `yaml:"key_file" json:"key_file"`
	// ClientCAFile turns on mTLS: clients must show a certificate that this
	// CA bundle signed.
	ClientCAFile string `yaml:"client_ca_file,omitempty" json:"client_ca_file,omitempty"`
	// ClientCert is require (default with a client CA) or optional: a
	// client without a certificate can connect (for example a health
	// probe), but a certificate that a client shows must be valid.
	ClientCert string `yaml:"client_cert,omitempty" json:"client_cert,omitempty"`
}

// Values of ServerTLS.ClientCert.
const (
	ClientCertRequire  = "require"
	ClientCertOptional = "optional"
)

// Validate checks a server TLS config; where names it in errors.
func (t *ServerTLS) Validate(where string) error {
	if t == nil {
		return nil
	}
	if t.CertFile == "" || t.KeyFile == "" {
		return fmt.Errorf("%s.tls: cert_file and key_file are necessary", where)
	}
	switch t.ClientCert {
	case "", ClientCertRequire, ClientCertOptional:
	default:
		return fmt.Errorf("%s.tls.client_cert must be require or optional", where)
	}
	if t.ClientCert != "" && t.ClientCAFile == "" {
		return fmt.Errorf("%s.tls.client_cert needs client_ca_file", where)
	}
	return nil
}

// ServerConfig builds the TLS server config. It reads the certificate and
// the key again when the files change (for example a renewed Kubernetes
// Secret), so a renewal needs no restart.
func (t ServerTLS) ServerConfig() (*tls.Config, error) {
	kp := &keyPair{cert: t.CertFile, key: t.KeyFile}
	if _, err := kp.get(nil); err != nil {
		return nil, err
	}
	c := &tls.Config{MinVersion: tls.VersionTLS12, GetCertificate: kp.get}
	if t.ClientCAFile != "" {
		pem, err := os.ReadFile(t.ClientCAFile)
		if err != nil {
			return nil, err
		}
		pool := x509.NewCertPool()
		if !pool.AppendCertsFromPEM(pem) {
			return nil, fmt.Errorf("no certificates in %s", t.ClientCAFile)
		}
		c.ClientCAs = pool
		c.ClientAuth = tls.RequireAndVerifyClientCert
		if t.ClientCert == ClientCertOptional {
			c.ClientAuth = tls.VerifyClientCertIfGiven
		}
	}
	return c, nil
}

// keyPair loads a certificate and its key, and loads them again when a
// file has a new modification time.
type keyPair struct {
	cert, key string
	mu        sync.Mutex
	mod       [2]time.Time
	cur       *tls.Certificate
}

func (k *keyPair) get(*tls.ClientHelloInfo) (*tls.Certificate, error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	var mod [2]time.Time
	for i, f := range []string{k.cert, k.key} {
		if st, err := os.Stat(f); err == nil {
			mod[i] = st.ModTime()
		}
	}
	if k.cur != nil && mod == k.mod {
		return k.cur, nil
	}
	c, err := tls.LoadX509KeyPair(k.cert, k.key)
	if err != nil {
		if k.cur != nil {
			return k.cur, nil // keep the old pair while the files change
		}
		return nil, err
	}
	k.cur, k.mod = &c, mod
	return k.cur, nil
}
