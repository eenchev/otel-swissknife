package api

import (
	"time"

	"github.com/eenchev/otel-swissknife/internal/capture"
	"github.com/eenchev/otel-swissknife/internal/compose"
	"github.com/eenchev/otel-swissknife/internal/config"
	"github.com/eenchev/otel-swissknife/internal/flow"
	"github.com/eenchev/otel-swissknife/internal/forwarder"
	"github.com/eenchev/otel-swissknife/internal/lint"
	"github.com/eenchev/otel-swissknife/internal/loadgen"
	"github.com/eenchev/otel-swissknife/internal/model"
	"github.com/eenchev/otel-swissknife/internal/receiver"
	"github.com/eenchev/otel-swissknife/internal/replay"
	"github.com/eenchev/otel-swissknife/internal/stats"
	"github.com/eenchev/otel-swissknife/internal/transform"
)

// The answer and body types of the JSON API. The OpenAPI document is made
// from them.

type overviewAnswer struct {
	// Role is the runtime role: standalone or main (the other roles have
	// no API).
	Role         string             `json:"role"`
	Version      string             `json:"version"`
	Revision     string             `json:"revision"`
	Started      time.Time          `json:"started"`
	Signals      []stats.Detail     `json:"signals"`
	Destinations []forwarder.Status `json:"destinations"`
	Receivers    []receiver.Status  `json:"receivers"`
	Mode         string             `json:"mode"`
	Captures     []capture.Info     `json:"captures"`
	Inspection   inspection         `json:"inspection"`
}

// inspection is the queue between the forward path and the inspection
// (stats, captures, checks).
type inspection struct {
	Dropped       uint64 `json:"dropped"`
	QueueDepth    int    `json:"queue_depth"`
	QueueCapacity int    `json:"queue_capacity"`
}

type requestsAnswer struct {
	Requests []flow.RequestView `json:"requests"`
}

type metaAnswer struct {
	Signal   model.Signal `json:"signal"`
	ItemNoun string       `json:"item_noun"`
	Fields   []string     `json:"fields"`
	Ops      []string     `json:"ops"`
	Types    []string     `json:"types"`
	// Persist is true when a capture store (file, SQLite or S3) is set, so
	// a capture with persist: true stays after a restart.
	Persist bool `json:"persist"`
}

type capturesAnswer struct {
	Captures []capture.Info `json:"captures"`
}

type traceAnswer struct {
	TraceID string            `json:"trace_id"`
	Items   []*capture.Record `json:"items"`
}

type destinationsAnswer struct {
	Destinations []forwarder.Status `json:"destinations"`
	Mode         string             `json:"mode"`
}

type batchesAnswer struct {
	Batches []forwarder.BatchRecord `json:"batches"`
	// Ingestor is the ingestor that answered (Main only).
	Ingestor string `json:"ingestor,omitempty"`
}

type receiversAnswer struct {
	Receivers []receiver.Status `json:"receivers"`
}

type processorsBody struct {
	Processors []config.Processor `json:"processors"`
}

type processorsAnswer struct {
	Processors []transform.StepStatus `json:"processors"`
	Contexts   map[string][]string    `json:"contexts"`
}

type redactAnswer struct {
	Step       config.Processor       `json:"step"`
	Added      bool                   `json:"added"`
	Processors []transform.StepStatus `json:"processors"`
}

type templateAnswer struct {
	Signal model.Signal `json:"signal"`
	OTLP   string       `json:"otlp"`
}

type fromCaptureAnswer struct {
	Signal model.Signal `json:"signal"`
	Items  int          `json:"items"`
	OTLP   string       `json:"otlp"`
}

type resultsAnswer struct {
	Results []*compose.Result `json:"results"`
}

type lintCollectorBody struct {
	Config string `json:"config"`
	// Target, when set, also checks the config against one Collector
	// release (docs/collector-compatibility.md).
	Target *lint.Target `json:"target,omitempty"`
	// Validate also runs otelcol validate of the Collector binary that
	// the proxy was started with (-otelcol-validate).
	Validate bool `json:"validate,omitempty"`
}

// lintTargetsAnswer lists the Collector releases that a config can be
// checked for, newest first per distribution.
type lintTargetsAnswer struct {
	Distributions []lintDistribution `json:"distributions"`
	// Validate is true when POST /lint/collector can run otelcol validate.
	Validate bool `json:"validate"`
	// Validator names the Collector binary of otelcol validate, from the
	// startup flag; it cannot be changed here.
	Validator *lint.BinaryInfo `json:"validator,omitempty"`
}

type lintDistribution struct {
	Name     string   `json:"name"`
	Versions []string `json:"versions"`
}

type lintAnswer struct {
	Diagnostics []lint.Diagnostic `json:"diagnostics"`
}

type lintOTTLBody struct {
	Type    string   `json:"type"`
	Signal  string   `json:"signal"`
	Context string   `json:"context"`
	Exprs   []string `json:"exprs"`
}

type ottlLintAnswer struct {
	Diagnostics []exprDiag `json:"diagnostics"`
}

type loadsAnswer struct {
	Loads []loadgen.Status `json:"loads"`
}

type replaysAnswer struct {
	Replays []replay.Status `json:"replays"`
}
