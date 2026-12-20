// Package api serves the REST API under /api/v1, Prometheus metrics on
// /metrics and the embedded web UI.
package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net/http"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"go.yaml.in/yaml/v3"

	"github.com/eenchev/otel-swissknife/internal/capture"
	"github.com/eenchev/otel-swissknife/internal/cardinality"
	"github.com/eenchev/otel-swissknife/internal/checks"
	"github.com/eenchev/otel-swissknife/internal/clockskew"
	"github.com/eenchev/otel-swissknife/internal/compose"
	"github.com/eenchev/otel-swissknife/internal/config"
	"github.com/eenchev/otel-swissknife/internal/conntest"
	"github.com/eenchev/otel-swissknife/internal/forwarder"
	"github.com/eenchev/otel-swissknife/internal/lint"
	"github.com/eenchev/otel-swissknife/internal/loadgen"
	"github.com/eenchev/otel-swissknife/internal/model"
	"github.com/eenchev/otel-swissknife/internal/opamp"
	"github.com/eenchev/otel-swissknife/internal/pipeline"
	"github.com/eenchev/otel-swissknife/internal/receiver"
	"github.com/eenchev/otel-swissknife/internal/replay"
	"github.com/eenchev/otel-swissknife/internal/selftel"
	"github.com/eenchev/otel-swissknife/internal/semconv"
	"github.com/eenchev/otel-swissknife/internal/stats"
	"github.com/eenchev/otel-swissknife/internal/storage"
)

// Server is the HTTP API + UI.
type Server struct {
	P         *pipeline.Pipeline
	Receivers *receiver.Receivers
	Config    *config.Config // initial config, used for config export
	// File saves runtime changes back to the config file; nil disables it.
	File     *config.File
	Version  string
	Revision string
	Composer *compose.Sender
	// Replays runs replays of captures; nil disables them.
	Replays *replay.Manager
	// Loads runs the load generator; nil disables it.
	Loads *loadgen.Manager
	// OpAMP is the OpAMP server; nil when it is off.
	OpAMP *opamp.Server
	// MetricsPath serves Prometheus metrics there; empty disables it.
	MetricsPath string
	// SelfMetrics are the self-metric groups that are on; nil has the defaults.
	SelfMetrics *selftel.Groups
	// Telemetry has the log level and the own OTLP export settings that
	// the UI can change; nil makes them from Config.
	Telemetry *selftel.Live
	// Registry is the Weaver registry of the contract checks; nil has none.
	Registry *semconv.Store
	// Validator runs otelcol validate for POST /lint/collector with
	// validate; nil disables it. Only a startup flag sets it.
	Validator *lint.Validator
	// Reload serves a config reload endpoint; nil disables it.
	ReloadEndpoint *config.ReloadEndpoint
	UI             fs.FS
	started        time.Time
	health         health
	// histConfig is destination_stats.histograms of the config (startup
	// or the last reload). The group destination_histograms also turns
	// the histograms on.
	histConfig atomic.Bool
	// comparing is set while a destination comparison runs: one at a time.
	comparing atomic.Bool
	// validating is set while otelcol validate runs: one at a time.
	validating atomic.Bool
	// endpoints and raw are the routes, for the OpenAPI document.
	endpoints []namedEndpoint
	raw       []rawRoute
}

type namedEndpoint struct {
	pattern string
	endpoint
}

// Handler returns the HTTP handler.
func (s *Server) Handler() http.Handler {
	s.started = time.Now()
	s.endpoints, s.raw = nil, nil
	if s.SelfMetrics == nil {
		s.SelfMetrics = selftel.NewGroups(config.SelfMetrics{})
	}
	if s.Config != nil {
		s.histConfig.Store(s.Config.DestinationStats.Histograms)
	}
	if s.Telemetry == nil {
		s.Telemetry = s.defaultTelemetry()
	}
	s.syncHistograms()
	mux := http.NewServeMux()
	h := func(pattern string, e endpoint) {
		s.endpoints = append(s.endpoints, namedEndpoint{pattern, e})
		mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
			v, err := e.fn(r)
			if err != nil {
				writeErr(w, err)
				return
			}
			writeJSON(w, http.StatusOK, v)
		})
	}
	for _, add := range []func(route){
		s.statsRoutes, s.captureRoutes, s.destinationRoutes, s.processorRoutes, s.receiverRoutes,
		s.checkRoutes, s.piiRoutes, s.duplicateRoutes, s.mapRoutes, s.composeRoutes, s.replayRoutes,
		s.loadRoutes, s.lintRoutes, s.configFileRoutes, arrowRoutes, s.profileRoutes, s.bundleRoutes,
		s.opampRoutes, s.diffRoutes, s.collectorRoutes, s.spanMetricsRoutes, s.contractRoutes, s.compareRoutes,
	} {
		add(h)
	}
	raw := func(r rawRoute, fn http.HandlerFunc) {
		s.raw = append(s.raw, r)
		mux.HandleFunc(r.pattern, fn)
	}
	raw(rawRoute{
		"GET /api/v1/captures/{id}/export", "Download the items of a capture as JSON lines", "application/x-ndjson", nil,
	},
		s.exportCapture)
	raw(rawRoute{
		"GET /api/v1/config", "Get the live config as YAML, with secrets redacted", "application/yaml",
		[]string{"download"},
	}, s.exportConfig)
	raw(rawRoute{"GET /api/v1/openapi.json", "Get this OpenAPI document", mimeJSON, nil}, s.openAPI)
	s.bundleRaw(raw)
	s.configFileRaw(raw)
	s.extraRoutes(raw)
	s.healthRoutes(raw)
	mux.HandleFunc("/api/", func(w http.ResponseWriter, _ *http.Request) {
		writeErr(w, httpError{http.StatusNotFound, "no such API endpoint"})
	})
	if s.UI != nil {
		mux.Handle("/", spa(s.UI))
	}
	return mux
}

// route adds a JSON API route.
type route func(pattern string, e endpoint)

func (s *Server) statsRoutes(h route) {
	h("GET /api/v1/stats/overview",
		do("Get the totals of all signals, the destinations, the receivers and the captures", s.overview))
	h("GET /api/v1/stats/{signal}", do("Get the stats and the history of one signal", s.signalStats).withQuery("top"))
	h("GET /api/v1/stats/{signal}/attributes", do("Get the attribute keys and their top values", s.attributes))
	h("POST /api/v1/stats/{signal}/reset", do("Set the stats of one signal to zero", s.resetStats))
	h("GET /api/v1/requests/{signal}", do("List the newest request records", s.requests).withQuery("limit", "status"))
	h("DELETE /api/v1/requests/{signal}", do("Remove the request records", s.clearRequests))
	h("GET /api/v1/meta/{signal}", do("Get the filter fields, operators and item types of a signal", s.meta))
	s.selfMetricRoutes(h)
	s.telemetryRoutes(h)
}

func (s *Server) captureRoutes(h route) {
	h("GET /api/v1/captures", do("List the captures and the live tails", s.listCaptures).withQuery("signal"))
	h("POST /api/v1/captures", withBody[capture.Spec](do("Make a capture", s.createCapture)))
	h("GET /api/v1/captures/{id}", do("Get a capture", s.getCapture))
	h("PUT /api/v1/captures/{id}", withBody[capture.Spec](do("Change a capture", s.updateCapture)))
	h("DELETE /api/v1/captures/{id}", do("Remove a capture", s.deleteCapture))
	h("POST /api/v1/captures/{id}/{action}",
		do("Pause, resume or clear a capture (action: pause, resume, clear)", s.captureAction))
	h("GET /api/v1/captures/{id}/items",
		do("Find captured items, newest first", s.items).
			withQuery("limit", "before", "q", "trace_id", "status", "errors", "from", "to"))
	h("GET /api/v1/captures/{id}/items/{seq}", do("Get one captured item with its request", s.item))
	h("GET /api/v1/storage", do("Show what the capture store holds and each stored capture", s.storageStats))
	h("GET /api/v1/traces/{traceId}", do("Get the items of a trace from the live tails and all captures", s.traceAll))
}

func (s *Server) destinationRoutes(h route) {
	h("GET /api/v1/destinations", do("List the destinations and the answer mode", s.listDestinations))
	h("POST /api/v1/destinations", withBody[config.Destination](
		do("Add a black hole destination", autosaved(s, s.createDestination))))
	h("PUT /api/v1/destinations/{name}", withBody[config.Destination](
		do("Change a destination (not its address or credentials)", autosaved(s, s.updateDestination))))
	h("DELETE /api/v1/destinations/{name}", do("Remove a destination", autosaved(s, s.deleteDestination)))
	h("GET /api/v1/destinations/{name}/batches",
		do("List the recent batches of a destination with the backend's answer, newest first", s.destinationBatches))
	h("POST /api/v1/destinations/{name}/test", do("Test the connection to a destination, step by step", s.testDestination))
	h("POST /api/v1/destinations/{name}/{action}",
		do("Enable or disable a destination (action: enable, disable)", autosaved(s, s.destinationAction)))
}

func (s *Server) processorRoutes(h route) {
	h("GET /api/v1/processors", do("List the transform and filter steps", s.listProcessors))
	h("PUT /api/v1/processors", withBody[processorsBody](
		do("Set the transform and filter steps", autosaved(s, s.updateProcessors))))
	h("POST /api/v1/processors/preview", withBody[previewBody](
		do("Test transform and filter steps on captured items", s.previewProcessors)))
	h("GET /api/v1/pipeline/simulate/draft",
		do("Get the live pipeline as draft YAML for the pipeline simulation", s.pipesimDraft))
	h("POST /api/v1/pipeline/simulate", withBody[pipesimBody](
		do("Run captured items through the live and a draft pipeline, sending nothing", s.simulatePipeline)))
	h("POST /api/v1/sampling/simulate", withBody[simulateBody](
		do("Run tail-sampling policies on captured traces", s.simulateSampling)))
	h("GET /api/v1/sampling", do("Get the sampling of the forwarded traces", s.getSampling))
	h("PUT /api/v1/sampling", withBody[samplingBody](
		do("Set the sampling of the forwarded traces", autosaved(s, s.updateSampling))))
}

func (s *Server) receiverRoutes(h route) {
	h("GET /api/v1/receivers", do("List the receivers", s.listReceivers))
	h("PUT /api/v1/receivers/{kind}", withBody[config.Listener](
		do("Change a receiver, not its address (Kafka: a config.KafkaReceiver body)", autosaved(s, s.updateReceiver))))
	h("POST /api/v1/receivers/{kind}/{action}",
		do("Enable or disable a receiver (action: enable, disable)", autosaved(s, s.receiverAction)))
	h("GET /api/v1/settings", do("Get the answer mode", s.settings))
	h("PUT /api/v1/settings", withBody[settingsBody](do("Set the answer mode", autosaved(s, s.updateSettings))))
}

// extraRoutes adds the metrics and the reload endpoints, when set.
func (s *Server) extraRoutes(raw func(rawRoute, http.HandlerFunc)) {
	if s.MetricsPath != "" {
		raw(rawRoute{"GET " + s.MetricsPath, "Get the self-metrics in the Prometheus text format", "text/plain", nil},
			s.metrics)
	}
	if e := s.ReloadEndpoint; e != nil {
		raw(rawRoute{e.Method + " " + e.Path, "Read the config file again (config.reload)", mimeJSON, nil},
			s.reloadEndpoint)
	}
}

// spa serves the UI files. The UI uses hash routes (/#/traces), thus an
// unknown path is a 404, not the index page.
func spa(root fs.FS) http.Handler {
	files := http.FileServerFS(root)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := strings.TrimPrefix(r.URL.Path, "/")
		if strings.HasSuffix(p, ".mjs") || strings.HasSuffix(p, ".js") {
			w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
		}
		w.Header().Set("Cache-Control", "no-cache")
		files.ServeHTTP(w, r)
	})
}

type httpError struct {
	code int
	msg  string
}

func (e httpError) Error() string { return e.msg }

func badRequest(err error) error { return httpError{http.StatusBadRequest, err.Error()} }

func writeErr(w http.ResponseWriter, err error) {
	code := http.StatusInternalServerError
	var he httpError
	switch {
	case errors.As(err, &he):
		code = he.code
	case errors.Is(err, capture.ErrNotFound), errors.Is(err, forwarder.ErrNotFound):
		code = http.StatusNotFound
	}
	writeJSON(w, code, map[string]string{"error": err.Error()})
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", mimeJSON)
	w.WriteHeader(code)
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		slog.Debug("writing JSON response", "err", err)
	}
}

func decode(r *http.Request, v any) error {
	dec := json.NewDecoder(http.MaxBytesReader(nil, r.Body, 1<<20))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return badRequest(fmt.Errorf("bad JSON body: %w", err))
	}
	return nil
}

func signalOf(r *http.Request) (model.Signal, error) {
	s, err := model.ParseSignal(r.PathValue("signal"))
	if err != nil {
		return "", httpError{http.StatusNotFound, err.Error()}
	}
	return s, nil
}

func intParam(r *http.Request, name string, def int) int {
	if v, err := strconv.Atoi(r.URL.Query().Get(name)); err == nil {
		return v
	}
	return def
}

// --- stats ---

func (s *Server) overview(*http.Request) (overviewAnswer, error) {
	sigs := make([]stats.Detail, 0, len(model.AllSignals))
	for _, sig := range model.AllSignals {
		d := s.P.Stats.Get(sig).Detail(5)
		// Only the last 60 s of history for sparklines.
		d.History = d.History[len(d.History)-60:]
		sigs = append(sigs, d)
	}
	depth, capacity := s.P.InspectionQueue()
	return overviewAnswer{
		Version: s.Version, Revision: s.Revision, Started: s.started, Signals: sigs,
		Destinations: s.P.Forward.List(), Receivers: s.Receivers.Status(), Mode: s.P.Forward.Mode(),
		Captures:   s.P.Captures.List(""),
		Inspection: inspection{Dropped: s.P.InspectionDropped(), QueueDepth: depth, QueueCapacity: capacity},
	}, nil
}

func (s *Server) signalStats(r *http.Request) (stats.Detail, error) {
	sig, err := signalOf(r)
	if err != nil {
		return stats.Detail{}, err
	}
	return s.P.Stats.Get(sig).Detail(intParam(r, "top", 20)), nil
}

func (s *Server) attributes(r *http.Request) (stats.Attributes, error) {
	sig, err := signalOf(r)
	if err != nil {
		return stats.Attributes{}, err
	}
	return s.P.Stats.Get(sig).Attributes(), nil
}

func (s *Server) checks(r *http.Request) (checks.Report, error) {
	sig, err := signalOf(r)
	if err != nil {
		return checks.Report{}, err
	}
	return s.P.Checks[sig].Report(), nil
}

func (s *Server) resetChecks(r *http.Request) (okAnswer, error) {
	sig, err := signalOf(r)
	if err != nil {
		return okAnswer{}, err
	}
	s.P.Checks[sig].Reset()
	return okResult, nil
}

// checkRoutes are the checks, backend limits, cardinality and clock-skew
// routes.
func (s *Server) checkRoutes(h route) {
	h("GET /api/v1/checks/{signal}", do("Get the check findings of a signal", s.checks))
	h("DELETE /api/v1/checks/{signal}", do("Remove the check findings of a signal", s.resetChecks))
	h("GET /api/v1/limits", do("Get the backend limits", s.limits))
	h("PUT /api/v1/limits", withBody[config.Limits](do("Set the backend limits", autosaved(s, s.updateLimits))))
	h("GET /api/v1/cardinality", do("List the metrics by series count", s.cardinality))
	h("GET /api/v1/cardinality/metric",
		do("Get the attributes and top values of one metric", s.cardinalityMetric).withQuery("name"))
	h("DELETE /api/v1/cardinality", do("Remove the cardinality data", s.resetCardinality))
	h("GET /api/v1/clockskew", do("Get the services with a clock skew", s.clockSkew).withQuery("signal"))
	h("DELETE /api/v1/clockskew", do("Remove the clock-skew findings", s.resetClockSkew))
	h("PUT /api/v1/clockskew/settings", withBody[config.ClockSkew](
		do("Set the clock-skew thresholds", autosaved(s, s.updateClockSkew))))
}

// clockSkew takes an optional ?signal=.
func (s *Server) clockSkew(r *http.Request) (clockskew.Report, error) {
	var sig model.Signal
	if q := r.URL.Query().Get("signal"); q != "" {
		var err error
		if sig, err = model.ParseSignal(q); err != nil {
			return clockskew.Report{}, badRequest(err)
		}
	}
	return s.P.Clock.Report(sig), nil
}

func (s *Server) resetClockSkew(*http.Request) (okAnswer, error) {
	s.P.Clock.Reset()
	return okResult, nil
}

func (s *Server) updateClockSkew(r *http.Request) (config.ClockSkew, error) {
	var c config.ClockSkew
	if err := decode(r, &c); err != nil {
		return config.ClockSkew{}, err
	}
	if err := s.P.Clock.SetSettings(c); err != nil {
		return config.ClockSkew{}, badRequest(err)
	}
	return s.P.Clock.Settings(), nil
}

func (s *Server) limits(*http.Request) (config.Limits, error) { return s.P.Limits(), nil }

func (s *Server) updateLimits(r *http.Request) (config.Limits, error) {
	var l config.Limits
	if err := decode(r, &l); err != nil {
		return config.Limits{}, err
	}
	if err := s.P.SetLimits(l); err != nil {
		return config.Limits{}, badRequest(err)
	}
	return s.P.Limits(), nil
}

func (s *Server) cardinality(*http.Request) (cardinality.Overview, error) {
	return s.P.Cardinality.Overview(), nil
}

// cardinalityMetric takes the metric in ?name=, as names may hold "/".
func (s *Server) cardinalityMetric(r *http.Request) (cardinality.Detail, error) {
	name := r.URL.Query().Get("name")
	d, ok := s.P.Cardinality.Detail(name)
	if !ok {
		return cardinality.Detail{}, httpError{http.StatusNotFound, fmt.Sprintf("metric %q not seen", name)}
	}
	return d, nil
}

func (s *Server) resetCardinality(*http.Request) (okAnswer, error) {
	s.P.Cardinality.Reset()
	return okResult, nil
}

func (s *Server) resetStats(r *http.Request) (okAnswer, error) {
	sig, err := signalOf(r)
	if err != nil {
		return okAnswer{}, err
	}
	s.P.Stats.Get(sig).Reset()
	return okResult, nil
}

func (s *Server) requests(r *http.Request) (requestsAnswer, error) {
	sig, err := signalOf(r)
	if err != nil {
		return requestsAnswer{}, err
	}
	limit := intParam(r, "limit", 100)
	st := r.URL.Query().Get("status")
	if st == "" {
		return requestsAnswer{Requests: s.P.Requests[sig].Recent(limit)}, nil
	}
	// The status filter looks at all records, then keeps the newest limit.
	reqs := s.P.Requests[sig].Recent(0)
	filtered := reqs[:0]
	for _, q := range reqs {
		if q.Overall() == st && (limit <= 0 || len(filtered) < limit) {
			filtered = append(filtered, q)
		}
	}
	return requestsAnswer{Requests: filtered}, nil
}

func (s *Server) clearRequests(r *http.Request) (okAnswer, error) {
	sig, err := signalOf(r)
	if err != nil {
		return okAnswer{}, err
	}
	s.P.Requests[sig].Clear()
	return okResult, nil
}

func (*Server) meta(r *http.Request) (metaAnswer, error) {
	sig, err := signalOf(r)
	if err != nil {
		return metaAnswer{}, err
	}
	return metaAnswer{
		Signal: sig, ItemNoun: sig.ItemNoun(), Fields: capture.Fields(sig), Ops: capture.Ops, Types: sig.Types(),
	}, nil
}

// --- captures ---

func (s *Server) listCaptures(r *http.Request) (capturesAnswer, error) {
	var sig model.Signal
	if v := r.URL.Query().Get("signal"); v != "" {
		var err error
		if sig, err = model.ParseSignal(v); err != nil {
			return capturesAnswer{}, badRequest(err)
		}
	}
	return capturesAnswer{Captures: s.P.Captures.List(sig)}, nil
}

// storageStats reads the manifests (or counts the rows), not the items.
// Type memory: no store, the captures stay in memory only.
func (s *Server) storageStats(*http.Request) (storage.Stats, error) {
	st := s.P.Captures.Store()
	if st == nil {
		return storage.Stats{Type: "memory", Captures: []storage.CaptureStats{}}, nil
	}
	return st.Stats()
}

func (s *Server) createCapture(r *http.Request) (capture.Info, error) {
	var spec capture.Spec
	if err := decode(r, &spec); err != nil {
		return capture.Info{}, err
	}
	info, err := s.P.Captures.Create(spec)
	if err != nil {
		return capture.Info{}, badRequest(err)
	}
	return info, nil
}

func (s *Server) session(r *http.Request) (*capture.Session, error) {
	return s.P.Captures.Session(r.PathValue("id"))
}

func (s *Server) getCapture(r *http.Request) (capture.Info, error) {
	sess, err := s.session(r)
	if err != nil {
		return capture.Info{}, err
	}
	return sess.Info(), nil
}

func (s *Server) updateCapture(r *http.Request) (capture.Info, error) {
	var spec capture.Spec
	if err := decode(r, &spec); err != nil {
		return capture.Info{}, err
	}
	info, err := s.P.Captures.Update(r.PathValue("id"), spec)
	if err != nil && !errors.Is(err, capture.ErrNotFound) {
		return capture.Info{}, badRequest(err)
	}
	return info, err
}

func (s *Server) deleteCapture(r *http.Request) (okAnswer, error) {
	return okResult, s.P.Captures.Delete(r.PathValue("id"))
}

func (s *Server) captureAction(r *http.Request) (capture.Info, error) {
	id := r.PathValue("id")
	var err error
	switch r.PathValue("action") {
	case "pause":
		err = s.P.Captures.SetPaused(id, true)
	case "resume":
		err = s.P.Captures.SetPaused(id, false)
	case "clear":
		err = s.P.Captures.Clear(id)
	default:
		return capture.Info{}, httpError{http.StatusNotFound, "unknown action (pause, resume, clear)"}
	}
	if err != nil {
		return capture.Info{}, err
	}
	sess, err := s.P.Captures.Session(id)
	if err != nil {
		return capture.Info{}, err
	}
	return sess.Info(), nil
}

func (s *Server) items(r *http.Request) (capture.Page, error) {
	sess, err := s.session(r)
	if err != nil {
		return capture.Page{}, err
	}
	q := r.URL.Query()
	from, err := timeParam(q.Get("from"))
	if err != nil {
		return capture.Page{}, badRequest(fmt.Errorf("from: %w", err))
	}
	to, err := timeParam(q.Get("to"))
	if err != nil {
		return capture.Page{}, badRequest(fmt.Errorf("to: %w", err))
	}
	before, _ := strconv.ParseUint(q.Get("before"), 10, 64)
	return sess.Find(capture.Query{
		Before:  before,
		Limit:   intParam(r, "limit", 100),
		Text:    q.Get("q"),
		TraceID: q.Get("trace_id"),
		Status:  q.Get("status"),
		Errors:  q.Get("errors") == "1" || q.Get("errors") == "true",
		From:    from,
		To:      to,
	}), nil
}

// timeParam parses an RFC 3339 time; an empty value is the zero time.
func timeParam(v string) (time.Time, error) {
	if v == "" {
		return time.Time{}, nil
	}
	return time.Parse(time.RFC3339Nano, v)
}

func (s *Server) item(r *http.Request) (*capture.Record, error) {
	sess, err := s.session(r)
	if err != nil {
		return nil, err
	}
	seq, err := strconv.ParseUint(r.PathValue("seq"), 10, 64)
	if err != nil {
		return nil, httpError{http.StatusBadRequest, "the item seq must be a positive number"}
	}
	rec := sess.Get(seq)
	if rec == nil {
		return nil, httpError{http.StatusNotFound, "item not in buffer (evicted?)"}
	}
	return rec, nil
}

// traceAll returns a trace's items from every capture: spans, logs and
// metric data points whose exemplars point to it.
func (s *Server) traceAll(r *http.Request) (traceAnswer, error) {
	id := r.PathValue("traceId")
	return traceAnswer{TraceID: id, Items: s.P.Captures.FindTrace(id, 1000)}, nil
}

// exportCapture downloads the buffered records as JSON lines.
func (s *Server) exportCapture(w http.ResponseWriter, r *http.Request) {
	sess, err := s.session(r)
	if err != nil {
		writeErr(w, err)
		return
	}
	info := sess.Info()
	w.Header().Set("Content-Type", "application/x-ndjson")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="capture-%s.jsonl"`, info.ID))
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	page := sess.Find(capture.Query{Limit: 1000})
	for {
		for _, rec := range page.Items {
			if err := enc.Encode(rec); err != nil {
				return // client went away
			}
		}
		if page.NextBefore == 0 {
			return
		}
		page = sess.Find(capture.Query{Limit: 1000, Before: page.NextBefore})
	}
}

// --- destinations ---

func (s *Server) listDestinations(*http.Request) (destinationsAnswer, error) {
	return destinationsAnswer{Destinations: s.P.Forward.List(), Mode: s.P.Forward.Mode()}, nil
}

func (s *Server) destinationBatches(r *http.Request) (batchesAnswer, error) {
	b, err := s.P.Forward.Batches(r.PathValue("name"))
	return batchesAnswer{Batches: b}, err
}

// errLocked is the answer to a change of an endpoint: endpoints come only
// from the config file.
var errLocked = httpError{http.StatusForbidden, "endpoints come from the config file: " +
	"edit the file and reload the config (SIGHUP, or Reload in the UI)"}

// createDestination adds a black hole destination; other destinations come
// only from the config file.
func (s *Server) createDestination(r *http.Request) (forwarder.Status, error) {
	var d config.Destination
	if err := decode(r, &d); err != nil {
		return forwarder.Status{}, err
	}
	if d.Type != config.TypeBlackhole {
		return forwarder.Status{}, errLocked
	}
	st, err := s.P.Forward.Add(d)
	if err != nil {
		return forwarder.Status{}, badRequest(err)
	}
	return st, nil
}

func (s *Server) updateDestination(r *http.Request) (forwarder.Status, error) {
	name := r.PathValue("name")
	var d config.Destination
	if err := decode(r, &d); err != nil {
		return forwarder.Status{}, err
	}
	s.keepSecrets(name, &d)
	cur, ok := s.P.Forward.Config(name)
	if !ok {
		return forwarder.Status{}, forwarder.ErrNotFound
	}
	if d.Type != config.TypeBlackhole && !sameEndpoint(cur, d) {
		return forwarder.Status{}, errLocked
	}
	st, err := s.P.Forward.Update(name, d)
	if err != nil && !errors.Is(err, forwarder.ErrNotFound) {
		return forwarder.Status{}, badRequest(err)
	}
	return st, err
}

// sameEndpoint reports whether b has the identity of a: where it sends
// (type, endpoint, protocol, load-balancing backends, Kafka brokers) and
// how it signs in (TLS, headers, SASL). Only these come from the config
// file alone; all other settings can change at runtime.
func sameEndpoint(a, b config.Destination) bool {
	return reflect.DeepEqual(destIdentity(a), destIdentity(b))
}

type identity struct {
	Type, Endpoint, Protocol string
	TLS                      config.TLS
	Headers                  map[string]string
	LBEndpoints              []string
	LBDNS                    string
	Kafka                    any
}

func destIdentity(d config.Destination) identity {
	_ = d.Normalize()
	id := identity{
		Type: d.Type, Endpoint: d.Endpoint, Protocol: d.Protocol, TLS: d.TLS, Headers: d.Headers,
		Kafka: kafkaIdentity(d.Kafka),
	}
	if len(id.Headers) == 0 {
		id.Headers = nil
	}
	if lb := d.LoadBalance; lb != nil {
		id.LBEndpoints, id.LBDNS = lb.Endpoints, lb.DNS
	}
	return id
}

// kafkaIdentity is where a Kafka client connects and how it signs in.
func kafkaIdentity(k *config.Kafka) any {
	if k == nil {
		return nil
	}
	return struct {
		Brokers  []string
		ClientID string
		TLS      *config.TLS
		SASL     *config.KafkaSASL
	}{k.Brokers, k.ClientID, k.TLS, k.SASL}
}

// testTimeout bounds a connection test.
const testTimeout = 20 * time.Second

// keepSecrets gives header values and the Kafka password shown as
// <redacted> the current value of destination name.
func (s *Server) keepSecrets(name string, d *config.Destination) {
	for _, cur := range s.P.Forward.Configs() {
		if cur.Name == name {
			for k, v := range d.Headers {
				if v == "<redacted>" {
					d.Headers[k] = cur.Headers[k]
				}
			}
			keepKafkaPassword(d.Kafka, cur.Kafka)
		}
	}
}

// testDestination checks the connection to a configured destination,
// step by step.
func (s *Server) testDestination(r *http.Request) (conntest.Report, error) {
	d, ok := s.P.Forward.Config(r.PathValue("name"))
	if !ok {
		return conntest.Report{}, forwarder.ErrNotFound
	}
	ctx, cancel := context.WithTimeout(r.Context(), testTimeout)
	defer cancel()
	return conntest.Run(ctx, d), nil
}

func (s *Server) deleteDestination(r *http.Request) (okAnswer, error) {
	return okResult, s.P.Forward.Remove(r.PathValue("name"))
}

func (s *Server) destinationAction(r *http.Request) (okAnswer, error) {
	name := r.PathValue("name")
	switch r.PathValue("action") {
	case "enable":
		return okResult, s.P.Forward.SetDisabled(name, false)
	case "disable":
		return okResult, s.P.Forward.SetDisabled(name, true)
	}
	return okAnswer{}, httpError{http.StatusNotFound, "unknown action (enable, disable)"}
}

// --- receivers & settings ---

func (s *Server) receiverList() receiversAnswer {
	return receiversAnswer{Receivers: s.Receivers.Status()}
}

func (s *Server) listReceivers(*http.Request) (receiversAnswer, error) {
	return s.receiverList(), nil
}

// receiverAction enables or disables a receiver of the config file. The
// addresses come only from the config file.
func (s *Server) receiverAction(r *http.Request) (receiversAnswer, error) {
	kind := r.PathValue("kind")
	var disabled bool
	switch r.PathValue("action") {
	case "enable":
	case "disable":
		disabled = true
	default:
		return receiversAnswer{}, httpError{http.StatusNotFound, "unknown action (enable, disable)"}
	}
	if kind == receiver.Kafka {
		k := s.Receivers.KafkaConfig()
		if k == nil {
			return receiversAnswer{}, httpError{http.StatusNotFound, "the config file has no Kafka receiver"}
		}
		k.Disabled = disabled
		if err := s.Receivers.ApplyKafka(k); err != nil {
			return receiversAnswer{}, badRequest(err)
		}
		return s.receiverList(), nil
	}
	if !slices.Contains(receiver.Kinds, kind) {
		return receiversAnswer{}, httpError{http.StatusNotFound, fmt.Sprintf("receiver must be one of %v", receiver.Kinds)}
	}
	l := s.Receivers.Config(kind)
	l.Disabled = disabled
	if err := s.Receivers.Apply(kind, l); err != nil {
		return receiversAnswer{}, badRequest(err)
	}
	return s.receiverList(), nil
}

// updateReceiver changes the settings of a receiver of the config file,
// except its address (and for Kafka the brokers, TLS and SASL), which come
// from the config file.
func (s *Server) updateReceiver(r *http.Request) (receiversAnswer, error) {
	kind := r.PathValue("kind")
	if kind == receiver.Kafka {
		return s.updateKafkaReceiver(r)
	}
	if !slices.Contains(receiver.Kinds, kind) {
		return receiversAnswer{}, httpError{http.StatusNotFound, fmt.Sprintf("receiver must be one of %v", receiver.Kinds)}
	}
	var l config.Listener
	if err := decode(r, &l); err != nil {
		return receiversAnswer{}, err
	}
	cur := s.Receivers.Config(kind)
	// A body without the address keeps it: the address cannot change.
	if l.Listen == "" {
		l.Listen = cur.Listen
	}
	if l.Listen != cur.Listen {
		return receiversAnswer{}, errLocked
	}
	// TLS and tokens are identity: they come from the config file only.
	l.TLS, l.Tokens = cur.TLS, cur.Tokens
	if err := (&config.Config{Receivers: receiversWith(kind, l)}).Validate(); err != nil {
		return receiversAnswer{}, badRequest(err)
	}
	if err := s.Receivers.Apply(kind, l); err != nil {
		return receiversAnswer{}, badRequest(err)
	}
	return s.receiverList(), nil
}

// receiversWith is a Receivers with only the listener of kind set, to
// validate it.
func receiversWith(kind string, l config.Listener) config.Receivers {
	var r config.Receivers
	*r.Listeners()[kind] = l
	return r
}

// updateKafkaReceiver changes the topics, the encoding and the consumer
// group of the Kafka receiver of the config file. A SASL password shown as
// <redacted> keeps its current value.
func (s *Server) updateKafkaReceiver(r *http.Request) (receiversAnswer, error) {
	cur := s.Receivers.KafkaConfig()
	if cur == nil {
		return receiversAnswer{}, httpError{http.StatusNotFound, "the config file has no Kafka receiver"}
	}
	var k config.KafkaReceiver
	if err := decode(r, &k); err != nil {
		return receiversAnswer{}, err
	}
	keepKafkaPassword(&k.Kafka, &cur.Kafka)
	if err := (&config.Config{Receivers: config.Receivers{Kafka: &k}}).Validate(); err != nil {
		return receiversAnswer{}, badRequest(err)
	}
	if !reflect.DeepEqual(kafkaIdentity(&k.Kafka), kafkaIdentity(&cur.Kafka)) {
		return receiversAnswer{}, errLocked
	}
	if err := s.Receivers.ApplyKafka(&k); err != nil {
		return receiversAnswer{}, badRequest(err)
	}
	return s.receiverList(), nil
}

// keepKafkaPassword keeps the current SASL password when the UI sends it
// back as <redacted>.
func keepKafkaPassword(k, cur *config.Kafka) {
	if k != nil && k.SASL != nil && k.SASL.Password == "<redacted>" && cur != nil && cur.SASL != nil {
		k.SASL.Password = cur.SASL.Password
	}
}

type settingsBody struct {
	ResponseMode string `json:"response_mode"`
}

func (s *Server) settings(*http.Request) (settingsBody, error) {
	return settingsBody{ResponseMode: s.P.Forward.Mode()}, nil
}

func (s *Server) updateSettings(r *http.Request) (settingsBody, error) {
	var b settingsBody
	if err := decode(r, &b); err != nil {
		return settingsBody{}, err
	}
	if err := s.P.Forward.SetMode(b.ResponseMode); err != nil {
		return settingsBody{}, badRequest(err)
	}
	return b, nil
}

// exportConfig returns the current runtime state as a config file, with
// header values redacted.
func (s *Server) exportConfig(w http.ResponseWriter, r *http.Request) {
	b, err := yaml.Marshal(s.liveConfig().Redacted())
	if err != nil {
		writeErr(w, err)
		return
	}
	w.Header().Set("Content-Type", "application/yaml")
	if r.URL.Query().Get("download") == "1" {
		w.Header().Set("Content-Disposition", `attachment; filename="otel-swissknife.yaml"`)
	}
	_, _ = w.Write(b)
}

// defaultTelemetry makes the live telemetry settings from the config, or
// the defaults when the config has none or a bad one.
func (s *Server) defaultTelemetry() *selftel.Live {
	if s.Config != nil {
		if l, err := selftel.NewLive(s.Config.Telemetry); err == nil {
			return l
		}
	}
	l, _ := selftel.NewLive(config.Telemetry{}) // the defaults are valid
	return l
}
