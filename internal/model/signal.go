// Package model holds the signal types and a flat "view" over OTLP items
// (a span, a metric data point, a log record) that the rest of the
// application uses for counting, filtering and display.
package model

import "fmt"

// Signal is one of the four OTLP signal types.
type Signal string

// The four signals. Profiles is the development OTLP profiles signal
// (opentelemetry.proto.collector.profiles.v1development).
const (
	Traces   Signal = "traces"
	Metrics  Signal = "metrics"
	Logs     Signal = "logs"
	Profiles Signal = "profiles"
)

// AllSignals lists the signals in display order.
var AllSignals = []Signal{Traces, Metrics, Logs, Profiles}

// StableSignals are the signals without the development profiles. Most
// backends and Collectors (without the profiles feature gate) refuse
// profiles, thus a destination sends these by default.
var StableSignals = []Signal{Traces, Metrics, Logs}

// ParseSignal validates a signal name.
func ParseSignal(s string) (Signal, error) {
	switch Signal(s) {
	case Traces, Metrics, Logs, Profiles:
		return Signal(s), nil
	}
	return "", fmt.Errorf("unknown signal %q (want traces, metrics, logs or profiles)", s)
}

// HTTPPath is the OTLP/HTTP path of the signal, e.g. /v1/traces. The
// profiles signal is still in development and uses /v1development/profiles.
func (s Signal) HTTPPath() string {
	if s == Profiles {
		return "/v1development/profiles"
	}
	return "/v1/" + string(s)
}

// ItemNoun is how a single item of the signal is called in the UI.
func (s Signal) ItemNoun() string {
	switch s {
	case Traces:
		return "spans"
	case Metrics:
		return "data points"
	case Logs:
		return "log records"
	case Profiles:
		return "profiles"
	}
	return "items"
}

// Types lists the values the "type" filter accepts for a signal.
func (s Signal) Types() []string {
	switch s {
	case Traces:
		return []string{"internal", "server", "client", "producer", "consumer", unspecified}
	case Metrics:
		return []string{"gauge", "sum", "histogram", "exponential_histogram", "summary"}
	case Logs:
		return []string{"trace", "debug", "info", "warn", "error", "fatal", unspecified}
	case Profiles:
		return nil // the sample type is free text (cpu, alloc_space, ...)
	}
	return nil
}

// unspecified names an unset span kind or log severity.
const unspecified = "unspecified"
