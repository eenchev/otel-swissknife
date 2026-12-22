package config

import (
	"errors"
	"fmt"
	"net/url"
	"slices"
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
	// Client connects this program, as an agent, to another OpAMP server.
	Client OpAMPClient `yaml:"client,omitempty" json:"client"`
}

// OpAMPClient is the opt-in OpAMP client: this program takes a part of its
// config from an OpAMP server (docs/opamp-client.md). Only the config file
// sets it: the UI and the API cannot turn it on or change the server.
type OpAMPClient struct {
	Enabled bool `yaml:"enabled,omitempty" json:"enabled"`
	// Endpoint is the URL of the server: ws:// or wss:// (WebSocket), or
	// http:// or https:// (plain HTTP, with a poll).
	Endpoint string `yaml:"endpoint,omitempty" json:"endpoint,omitempty"`
	// Headers go with each connection, for example authorization.
	Headers map[string]string `yaml:"headers,omitempty" json:"-"`
	// TLS is for wss:// and https://.
	TLS TLS `yaml:"tls,omitempty" json:"tls"`
	// PollInterval is the time between two polls of plain HTTP, and between
	// two heartbeats of WebSocket (default 30s).
	PollInterval Duration `yaml:"poll_interval,omitempty" json:"poll_interval,omitempty"`
}

func (c *OpAMPClient) validate() error {
	if !c.Enabled {
		return nil
	}
	const where = "opamp.client"
	u, err := url.Parse(c.Endpoint)
	if err != nil || u.Host == "" || !slices.Contains([]string{"ws", "wss", kindHTTP, "https"}, u.Scheme) {
		return errors.New(where + ".endpoint must be a ws://, wss://, http:// or https:// URL")
	}
	if u.User != nil {
		return errors.New(where + ".endpoint must not have a user or a password: use headers")
	}
	if c.TLS.Insecure {
		return errors.New(where + ".tls.insecure is not used: a ws:// or http:// endpoint has no TLS")
	}
	if c.TLS != (TLS{}) && (u.Scheme == "ws" || u.Scheme == "http") {
		return errors.New(where + ".tls needs a wss:// or https:// endpoint")
	}
	orDefault(&c.PollInterval, Duration(30*time.Second))
	if d := c.PollInterval.D(); d < time.Second || d > time.Hour {
		return errors.New(where + ".poll_interval must be from 1s to 1h")
	}
	return nil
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
	return errors.Join(o.TLS.Validate("opamp"), o.Client.validate())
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
	if len(o.Client.Headers) > 0 {
		h := make(map[string]string, len(o.Client.Headers))
		for k := range o.Client.Headers {
			h[k] = redactedValue
		}
		o.Client.Headers = h
	}
	return o
}
