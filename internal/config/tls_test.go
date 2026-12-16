package config_test

import (
	"crypto/tls"
	"net"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/eenchev/otel-swissknife/internal/config"
	"github.com/eenchev/otel-swissknife/internal/testutil"
)

func TestServerTLSValidate(t *testing.T) {
	var nilTLS *config.ServerTLS
	if err := nilTLS.Validate("ui"); err != nil {
		t.Error(err)
	}
	bad := []config.ServerTLS{
		{CertFile: "c"},
		{CertFile: "c", KeyFile: "k", ClientCert: "maybe", ClientCAFile: "ca"},
		{CertFile: "c", KeyFile: "k", ClientCert: config.ClientCertOptional},
	}
	for _, b := range bad {
		if err := b.Validate("ui"); err == nil {
			t.Errorf("%+v: no error", b)
		}
	}
	f := t.TempDir() + "/c.yaml"
	if err := os.WriteFile(f, []byte("ui:\n  tls:\n    cert_file: c\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, err := config.Load(f)
	if err == nil || !strings.Contains(err.Error(), "ui.tls") {
		t.Errorf("parse: %v", err)
	}
}

// handshake connects a TLS client to a server with cfg.
func handshake(t *testing.T, srv, cli *tls.Config) error {
	t.Helper()
	ln, err := tls.Listen("tcp", "127.0.0.1:0", srv)
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		c, err := ln.Accept()
		if err == nil {
			_ = c.(*tls.Conn).Handshake()
			_ = c.Close()
		}
	}()
	c, err := tls.DialWithDialer(&net.Dialer{Timeout: 2 * time.Second}, "tcp", ln.Addr().String(), cli)
	if err != nil {
		return err
	}
	defer c.Close()
	// TLS 1.3 reports a refused client certificate on the first read.
	_ = c.SetReadDeadline(time.Now().Add(2 * time.Second))
	_, err = c.Read(make([]byte, 1))
	if err != nil && !strings.Contains(err.Error(), "EOF") {
		return err
	}
	return nil
}

func TestServerTLSMutual(t *testing.T) {
	certs := testutil.NewCerts(t)
	client := func(withCert bool) *tls.Config {
		c := config.TLS{CAFile: certs.CA}
		if withCert {
			c.CertFile, c.KeyFile = certs.ClientCert, certs.ClientKey
		}
		tc, err := c.ClientConfig()
		if err != nil {
			t.Fatal(err)
		}
		return tc
	}
	server := func(st config.ServerTLS) *tls.Config {
		st.CertFile, st.KeyFile = certs.ServerCert, certs.ServerKey
		tc, err := st.ServerConfig()
		if err != nil {
			t.Fatal(err)
		}
		return tc
	}
	if err := handshake(t, server(config.ServerTLS{}), client(false)); err != nil {
		t.Errorf("plain TLS: %v", err)
	}
	mtls := server(config.ServerTLS{ClientCAFile: certs.CA})
	if err := handshake(t, mtls, client(true)); err != nil {
		t.Errorf("mTLS: %v", err)
	}
	if err := handshake(t, mtls, client(false)); err == nil {
		t.Error("mTLS accepts a client without a certificate")
	}
	opt := server(config.ServerTLS{ClientCAFile: certs.CA, ClientCert: config.ClientCertOptional})
	if err := handshake(t, opt, client(false)); err != nil {
		t.Errorf("optional: %v", err)
	}
	if _, err := (config.ServerTLS{CertFile: "/none", KeyFile: "/none"}).ServerConfig(); err == nil {
		t.Error("missing files are accepted")
	}
	if _, err := (config.ServerTLS{
		CertFile: certs.ServerCert, KeyFile: certs.ServerKey, ClientCAFile: certs.ServerKey,
	}).ServerConfig(); err == nil {
		t.Error("a CA file without certificates is accepted")
	}
}

// A renewed certificate is used without a restart.
func TestServerTLSReload(t *testing.T) {
	a, b := testutil.NewCerts(t), testutil.NewCerts(t)
	dir := t.TempDir()
	cert, key := dir+"/tls.crt", dir+"/tls.key"
	cp := func(from, to string) {
		raw, err := os.ReadFile(from)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(to, raw, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	cp(a.ServerCert, cert)
	cp(a.ServerKey, key)
	tc, err := (config.ServerTLS{CertFile: cert, KeyFile: key}).ServerConfig()
	if err != nil {
		t.Fatal(err)
	}
	trust := func(ca string) *tls.Config {
		c, err := (config.TLS{CAFile: ca}).ClientConfig()
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	if err := handshake(t, tc, trust(a.CA)); err != nil {
		t.Fatalf("first certificate: %v", err)
	}
	cp(b.ServerCert, cert)
	cp(b.ServerKey, key)
	later := time.Now().Add(time.Minute)
	for _, f := range []string{cert, key} {
		if err := os.Chtimes(f, later, later); err != nil {
			t.Fatal(err)
		}
	}
	if err := handshake(t, tc, trust(b.CA)); err != nil {
		t.Errorf("renewed certificate: %v", err)
	}
}
