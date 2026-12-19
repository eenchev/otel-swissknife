package contract

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"

	"github.com/eenchev/otel-swissknife/internal/config"
)

// PasswordEnv is the variable with the basic-auth password of -username.
const PasswordEnv = "OTEL_SWISSKNIFE_PASSWORD" //nolint:gosec // the name of a variable, not a secret

// proxyConn is how the CLI signs in to a running proxy: basic auth and
// TLS with an optional client certificate (mTLS).
type proxyConn struct {
	username, passwordFile string
	tls                    config.TLS
}

func (c *proxyConn) flags(fs *flag.FlagSet) {
	fs.StringVar(&c.username, "username", "", "with -proxy: basic-auth user; the password is in $"+PasswordEnv)
	fs.StringVar(&c.passwordFile, "password-file", "", "with -proxy: file with the basic-auth password")
	fs.StringVar(&c.tls.CAFile, "ca-file", "", "with -proxy: CA bundle that signed the proxy's certificate")
	fs.StringVar(&c.tls.CertFile, "cert-file", "", "with -proxy: client certificate for mTLS")
	fs.StringVar(&c.tls.KeyFile, "key-file", "", "with -proxy: key of the client certificate")
	fs.BoolVar(&c.tls.InsecureSkipVerify, "insecure-skip-verify", false,
		"with -proxy: do not verify the proxy's certificate (tests only)")
}

func (c *proxyConn) set() bool {
	return c.username != "" || c.passwordFile != "" || c.tls != (config.TLS{})
}

// validate checks the flags. They need -proxy.
func (c *proxyConn) validate(proxy bool) error {
	switch {
	case c.set() && !proxy:
		return errors.New("-username, -password-file and the TLS flags need -proxy")
	case (c.tls.CertFile == "") != (c.tls.KeyFile == ""):
		return errors.New("give both -cert-file and -key-file, or neither")
	case c.passwordFile != "" && c.username == "":
		return errors.New("-password-file needs -username")
	}
	return nil
}

func (c *proxyConn) password() (string, error) {
	if c.passwordFile != "" {
		b, err := os.ReadFile(c.passwordFile)
		if err != nil {
			return "", err
		}
		return strings.TrimRight(string(b), "\r\n"), nil
	}
	pw, ok := os.LookupEnv(PasswordEnv)
	if !ok {
		return "", fmt.Errorf("-username needs the password in $%s or -password-file", PasswordEnv)
	}
	return pw, nil
}

func (c *proxyConn) client() (*http.Client, error) {
	tc, err := c.tls.ClientConfig()
	if err != nil {
		return nil, fmt.Errorf("tls: %w", err)
	}
	tr := http.DefaultTransport.(*http.Transport).Clone() //nolint:forcetypeassert // the standard transport
	tr.TLSClientConfig = tc
	return &http.Client{Transport: tr}, nil
}

// fetch downloads the capture as a bundle without redaction. User info in
// the URL is also sent as basic authentication.
func fetch(f cliFlags) ([]Item, error) {
	base, err := url.Parse(strings.TrimSuffix(f.proxy, "/"))
	if err != nil || (base.Scheme != "http" && base.Scheme != "https") {
		return nil, fmt.Errorf("-proxy %q is not an http or https URL", f.proxy)
	}
	u := base.JoinPath("api", "v1", "captures", url.PathEscape(f.capture), "bundle")
	u.User = nil
	u.RawQuery = url.Values{"redact": {"false"}}.Encode()
	ctx, cancel := context.WithTimeout(context.Background(), f.timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), http.NoBody)
	if err != nil {
		return nil, err
	}
	if pw, ok := base.User.Password(); ok {
		req.SetBasicAuth(base.User.Username(), pw)
	}
	if f.conn.username != "" {
		pw, err := f.conn.password()
		if err != nil {
			return nil, err
		}
		req.SetBasicAuth(f.conn.username, pw)
	}
	hc, err := f.conn.client()
	if err != nil {
		return nil, err
	}
	resp, err := hc.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return nil, fmt.Errorf("capture %s: %s: %s", f.capture, resp.Status, strings.TrimSpace(string(b)))
	}
	return Read(resp.Body, "capture "+f.capture)
}
