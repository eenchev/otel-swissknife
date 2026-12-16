// Package model holds the signal types and a flat "view" over OTLP items
// (a span, a metric data point, a log record) that the rest of the
// application uses for counting, filtering and display.
package model

import "fmt"

// Signal is one of the three OTLP signal types.
type Signal string

// The three signals.
const (
	Traces  Signal = "traces"
	Metrics Signal = "metrics"
	Logs    Signal = "logs"
)

// AllSignals lists the signals in display order.
var AllSignals = []Signal{Traces, Metrics, Logs}

// ParseSignal validates a signal name.
func ParseSignal(s string) (Signal, error) {
	switch Signal(s) {
	case Traces, Metrics, Logs:
		return Signal(s), nil
	}
	return "", fmt.Errorf("unknown signal %q (want traces, metrics or logs)", s)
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
	}
	return nil
}

// unspecified names an unset span kind or log severity.
const unspecified = "unspecified"
