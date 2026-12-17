package config

import (
	"errors"
	"fmt"
	"time"
)

// OpAMP is the opt-in OpAMP server: Collectors and SDKs connect to it, show
// their description, health and effective config, and take a remote config
// or a restart.
type OpAMP struct {
	// Listen is the address of the OpAMP server (usually :4320); off when
	// empty. The agents connect to /v1/opamp over WebSocket or plain HTTP.
	Listen string `yaml:"listen,omitempty" json:"listen"`
	// TLS serves OpAMP over TLS (wss:// and https://), with optional mTLS.
	TLS *ServerTLS `yaml:"tls,omitempty" json:"tls,omitempty"`
	// Tokens, when set, are the bearer tokens that the agents must send
	// (Authorization: Bearer <token>).
	Tokens []string `yaml:"tokens,omitempty" json:"-"`
	// MaxAgents is the most agents the server remembers (default 1000).
	MaxAgents int `yaml:"max_agents,omitempty" json:"max_agents"`
	// ForgetAfter removes an agent that is disconnected for this long
	// (default 1h).
	ForgetAfter Duration `yaml:"forget_after,omitempty" json:"forget_after"`
}

// Validate applies the defaults and checks the values.
func (o *OpAMP) Validate() error {
	if o.MaxAgents < 0 || o.ForgetAfter < 0 {
		return fmt.Errorf("opamp: max_agents and forget_after must not be negative, got %d and %s",
			o.MaxAgents, o.ForgetAfter.D())
	}
	orDefault(&o.MaxAgents, 1000)
	orDefault(&o.ForgetAfter, Duration(time.Hour))
	for _, t := range o.Tokens {
		if t == "" {
			return errors.New("opamp.tokens: a token must not be empty")
		}
	}
	return o.TLS.Validate("opamp")
}

// redacted hides the tokens.
func (o OpAMP) redacted() OpAMP {
	if len(o.Tokens) > 0 {
		t := make([]string, len(o.Tokens))
		for i := range t {
			t[i] = redactedValue
		}
		o.Tokens = t
	}
	return o
}
