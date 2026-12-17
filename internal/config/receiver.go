package config

import (
	"errors"
	"fmt"
)

// kindHTTP is the OTLP/HTTP receiver, the only one with CORS.
const kindHTTP = "http"

// CORS lets browser apps send to the OTLP/HTTP receiver.
type CORS struct {
	// AllowedOrigins are the origins that can send, such as
	// https://app.example.com; "*" allows all origins.
	AllowedOrigins []string `yaml:"allowed_origins" json:"allowed_origins"`
	// AllowedHeaders are request headers that browsers can send, in
	// addition to Content-Type, Content-Encoding and Authorization.
	AllowedHeaders []string `yaml:"allowed_headers,omitempty" json:"allowed_headers,omitempty"`
	// MaxAge is how long, in seconds, a browser keeps a preflight answer.
	MaxAge int `yaml:"max_age,omitempty" json:"max_age,omitempty"`
}

// validate checks the TLS, the tokens and CORS of each listener.
func (r *Receivers) validate() error {
	for kind, l := range r.Listeners() {
		if err := l.validate(kind); err != nil {
			return err
		}
	}
	return nil
}

func (l *Listener) validate(kind string) error {
	where := "receivers." + kind
	udp := kind == "jaeger_compact" || kind == "jaeger_binary"
	if udp && (l.TLS != nil || len(l.Tokens) > 0) {
		return fmt.Errorf("%s: a UDP receiver has no tls or tokens", where)
	}
	if l.CORS != nil && kind != kindHTTP {
		return fmt.Errorf("%s: only the http receiver has cors", where)
	}
	for _, t := range l.Tokens {
		if t == "" {
			return fmt.Errorf("%s.tokens: a token must not be empty", where)
		}
	}
	if l.CORS != nil && len(l.CORS.AllowedOrigins) == 0 {
		return errors.New(where + ".cors: allowed_origins is necessary")
	}
	if l.CORS != nil && l.CORS.MaxAge < 0 {
		return errors.New(where + ".cors.max_age must not be negative")
	}
	return l.TLS.Validate(where)
}
