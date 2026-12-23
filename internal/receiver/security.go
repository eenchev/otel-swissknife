package receiver

import (
	"context"
	"crypto/subtle"
	"crypto/tls"
	"log/slog"
	"net"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"

	"github.com/eenchev/otel-swissknife/internal/config"
	"github.com/eenchev/otel-swissknife/internal/confval"
	"github.com/eenchev/otel-swissknife/internal/hostguard"
)

// Security tells how a receiver protects itself, for the UI. It shows no
// secret.
type Security struct {
	TLS    bool `json:"tls"`
	MTLS   bool `json:"mtls"`
	Tokens int  `json:"tokens"`
}

func securityOf(c config.Listener) Security {
	s := Security{Tokens: len(c.Tokens)}
	if c.TLS != nil {
		s.TLS = true
		s.MTLS = c.TLS.ClientCAFile != "" && c.TLS.ClientCert != confval.ClientCertOptional
	}
	return s
}

// warnOpen logs a warning for a receiver on a non-loopback address
// without tokens or mTLS: anyone on the network can send to it.
func warnOpen(kind string, cfg config.Listener, addr string) bool {
	s := securityOf(cfg)
	if s.MTLS || s.Tokens > 0 || hostguard.Loopback(addr) || (addr == "" && hostguard.Loopback(cfg.Listen)) {
		return false
	}
	msg := "receiver has no authentication: set tokens or tls.client_ca_file"
	if strings.HasPrefix(kind, "jaeger_") {
		// The Jaeger agent UDP receivers cannot have tokens or TLS.
		msg = "UDP receiver has no authentication: limit who can reach it, for example with a firewall or a NetworkPolicy"
	}
	slog.Warn(msg, "kind", kind, "address", addr)
	return true
}

// authorized reports whether an Authorization header has one of the
// tokens. Without tokens, all requests are authorized.
func authorized(header string, tokens []string) bool {
	if len(tokens) == 0 {
		return true
	}
	token, ok := strings.CutPrefix(header, "Bearer ")
	if !ok {
		return false
	}
	for _, t := range tokens {
		if subtle.ConstantTimeCompare([]byte(token), []byte(t)) == 1 {
			return true
		}
	}
	return false
}

// withTLS wraps ln in TLS when the listener has TLS; proto is the ALPN
// protocol (h2 for gRPC, http/1.1 for OTLP/HTTP).
func withTLS(ln net.Listener, t *config.ServerTLS, proto string) (net.Listener, error) {
	if t == nil {
		return ln, nil
	}
	c, err := t.ServerConfig()
	if err != nil {
		return nil, err
	}
	c.NextProtos = []string{proto}
	return tls.NewListener(ln, c), nil
}

// httpSecurity adds the DNS rebinding guard, the bearer-token check and
// CORS to an OTLP/HTTP handler. On a loopback listener, the Host must be
// a loopback name, thus a web page cannot send to the receiver with DNS
// rebinding. A CORS preflight needs no token. denied (when set) gets the
// path of a request without a valid token.
func httpSecurity(h http.Handler, cfg config.Listener, denied func(path string)) http.Handler {
	return hostguard.Wrap(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if cors(w, req, cfg.CORS) {
			return
		}
		if !authorized(req.Header.Get("Authorization"), cfg.Tokens) {
			if denied != nil {
				denied(req.URL.Path)
			}
			w.Header().Set("WWW-Authenticate", "Bearer")
			http.Error(w, "unauthenticated: send Authorization: Bearer <token>", http.StatusUnauthorized)
			return
		}
		h.ServeHTTP(w, req)
	}), nil)
}

// cors sets the CORS headers for an allowed origin. It answers a
// preflight request and then returns true.
func cors(w http.ResponseWriter, req *http.Request, c *config.CORS) bool {
	origin := req.Header.Get("Origin")
	allowed := c != nil && (slices.Contains(c.AllowedOrigins, "*") || slices.Contains(c.AllowedOrigins, origin))
	if origin == "" || !allowed {
		return false
	}
	w.Header().Set("Access-Control-Allow-Origin", origin)
	w.Header().Add("Vary", "Origin")
	if req.Method != http.MethodOptions || req.Header.Get("Access-Control-Request-Method") == "" {
		return false
	}
	headers := append([]string{"Content-Type", "Content-Encoding", "Authorization"}, c.AllowedHeaders...)
	w.Header().Set("Access-Control-Allow-Methods", http.MethodPost)
	w.Header().Set("Access-Control-Allow-Headers", strings.Join(headers, ", "))
	if age := int(c.MaxAge.D().Seconds()); age > 0 {
		w.Header().Set("Access-Control-Max-Age", strconv.Itoa(age))
	}
	w.WriteHeader(http.StatusNoContent)
	return true
}

// grpcToken checks the authorization metadata of a gRPC call.
func grpcToken(ctx context.Context, tokens []string) error {
	md, _ := metadata.FromIncomingContext(ctx)
	if authorized(strings.Join(md.Get("authorization"), ""), tokens) {
		return nil
	}
	return status.Error(codes.Unauthenticated, "send the authorization: Bearer <token> metadata")
}

// grpcAuth returns the interceptors that check the bearer token. denied
// (when set) gets the method of a call without a valid token.
func grpcAuth(tokens []string, denied func(method string)) []grpc.ServerOption {
	check := func(ctx context.Context, method string) error {
		err := grpcToken(ctx, tokens)
		if err != nil && denied != nil {
			denied(method)
		}
		return err
	}
	unary := func(ctx context.Context, req any, info *grpc.UnaryServerInfo, h grpc.UnaryHandler) (any, error) {
		if err := check(ctx, info.FullMethod); err != nil {
			return nil, err
		}
		return h(ctx, req)
	}
	stream := func(srv any, ss grpc.ServerStream, info *grpc.StreamServerInfo, h grpc.StreamHandler) error {
		if err := check(ss.Context(), info.FullMethod); err != nil {
			return err
		}
		return h(srv, ss)
	}
	return []grpc.ServerOption{grpc.ChainUnaryInterceptor(unary), grpc.ChainStreamInterceptor(stream, recoverStream)}
}
