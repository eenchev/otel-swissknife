package config

import "github.com/eenchev/otel-swissknife/internal/confval"

// The values that this package shares with the config of the MCP server.
type (
	// Duration is a time.Duration written as "10s".
	Duration = confval.Duration
	// Disabled is a switch written as "enabled", on by default.
	Disabled = confval.Disabled
	// TLS is the TLS of a destination.
	TLS = confval.TLS
	// ServerTLS is the TLS of a server.
	ServerTLS = confval.ServerTLS
)
