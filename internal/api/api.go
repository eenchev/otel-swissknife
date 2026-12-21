// Package api serves the REST API under /api/v1, Prometheus metrics on
// /metrics and the embedded web UI.
package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"go.yaml.in/yaml/v3"

	"github.com/eenchev/otel-swissknife/internal/analyzer"
	"github.com/eenchev/otel-swissknife/internal/archive"
	"github.com/eenchev/otel-swissknife/internal/capture"
	"github.com/eenchev/otel-swissknife/internal/cluster"
	"github.com/eenchev/otel-swissknife/internal/compose"
	"github.com/eenchev/otel-swissknife/internal/config"
	"github.com/eenchev/otel-swissknife/internal/flow"
	"github.com/eenchev/otel-swissknife/internal/forwarder"
	"github.com/eenchev/otel-swissknife/internal/history"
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
	// History is the stats history; nil when it is off.
	History *history.Engine
	// Loads runs the load generator; nil disables it.
	Loads *loadgen.Manager
	// OpAMP is the OpAMP server; nil when it is off.
	OpAMP *opamp.Server
	// MetricsPath serves Prometheus metrics there; empty disables it.
	MetricsPath string
	// Writer are the counters of the archive writer of an ingestor; nil
	// in the other roles.
	Writer *archive.WriterStats
	// Analyzer are the counters of an analyzer; nil in the other roles.
	Analyzer *analyzer.Stats
	// Cluster is Main's view of the distributed setup; nil in the other
	// roles.
	Cluster *cluster.View
	// Live is Main's view of the traffic of the ingestors: the stats and
	// requests pages read it; nil in the other roles.
	Live *cluster.LiveView
	// Remote sends the Composer requests of Main through an ingestor; nil
	// in the other roles.
	Remote *cluster.Remote
	// Desired keeps the desired settings of the ingestors: Main writes
	// them; nil in the other roles.
	Desired *cluster.DesiredStore
	// Preflight keeps the candidates that the ingestors check before Main
	// publishes cluster-wide settings; nil turns the preflight off.
	Preflight *cluster.PreflightStore
	// AnalyzerDesired and AnalyzerPreflight are the same for the
	// detector settings of the analyzers.
	AnalyzerDesired   *cluster.DesiredStore
	AnalyzerPreflight *cluster.PreflightStore
	// changing serializes the changes of the live config: the edits of the
	// UI and API, the reload and the desired settings of Main.
	changing sync.Mutex
	// desired is the deployment config of an ingestor and the desired
	// settings that it applied.
	desired desiredState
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
	initOnce       sync.Once
	started        time.Time
	health         health
	// comparing is set while a destination comparison runs: one at a time.
	comparing atomic.Bool
	// validating is set while otelcol validate runs: one at a time.
	validating atomic.Bool
	// endpoints and raw are the routes, for the OpenAPI document.
	endpoints []namedEndpoint
	raw       []rawRoute
	// streams are the open item streams.
	streams streams
}

type namedEndpoint struct {
	pattern string
	endpoint
}

// Handler returns the HTTP handler.
func (s *Server) Handler() http.Handler {
	s.init()
	s.endpoints, s.raw = nil, nil
	mux := http.NewServeMux()
	h := func(pattern string, e endpoint) {
		s.endpoints = append(s.endpoints, namedEndpoint{pattern, e})
		mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
			v, err := e.fn(r)
			if err != nil {
				writeErr(w, err)
				return
			}
			writeOK(w, r, v)
		})
	}
	for _, add := range []func(route){
		s.statsRoutes, s.historyRoutes, s.captureRoutes, s.destinationRoutes, s.processorRoutes, s.receiverRoutes,
		s.insightRoutes, s.piiRoutes, s.mapRoutes, s.composeRoutes, s.replayRoutes,
		s.loadRoutes, s.settingsRoutes, s.lintRoutes, s.configFileRoutes, arrowRoutes, s.profileRoutes, s.bundleRoutes,
		s.opampRoutes, s.diffRoutes, s.collectorRoutes, s.spanMetricsRoutes, s.contractRoutes, s.compareRoutes,
		s.clusterRoutes,
	} {
		add(h)
	}
	raw := func(r rawRoute, fn http.HandlerFunc) {
		s.raw = append(s.raw, r)
		mux.HandleFunc(r.pattern, fn)
	}
	raw(rawRoute{
		"GET /api/v1/captures/{id}/export", "Download the items of a capture (or only ?seq=9,7,3) as JSON lines",
		"application/x-ndjson",
		[]string{"seq"},
	}, s.exportCapture)
	raw(rawRoute{
		"GET /api/v1/config", "Get the live config as YAML, with secrets redacted", "application/yaml",
		[]string{"download"},
	}, s.exportConfig)
	raw(rawRoute{"GET /api/v1/openapi.json", "Get this OpenAPI document", mimeJSON, nil}, s.openAPI)
	s.bundleRaw(raw)
	s.streamRaw(raw)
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

// init sets the defaults of the fields that the handlers need, once: the
// UI handler, the metrics listener and the commands of Main can each make
// a handler, also while another one serves.
func (s *Server) init() { s.initOnce.Do(s.setDefaults) }

func (s *Server) setDefaults() {
	s.started = time.Now()
	if s.SelfMetrics == nil {
		s.SelfMetrics = selftel.NewGroups(config.SelfMetrics{})
	}
	if s.Telemetry == nil {
		s.Telemetry = s.defaultTelemetry()
	}
	s.syncHistograms()
}

// OpsHandler serves only /livez, /readyz and the metrics on metricsPath
// (empty: no metrics). It is the handler of the separate metrics listener
// (telemetry.metrics.prometheus.listen), the only HTTP server of the
// ingestor and analyzer roles: no UI, no API.
func (s *Server) OpsHandler(metricsPath string) http.Handler {
	s.init()
	mux := http.NewServeMux()
	s.healthRoutes(func(r rawRoute, fn http.HandlerFunc) { mux.HandleFunc(r.pattern, fn) })
	if metricsPath != "" {
		mux.HandleFunc("GET "+metricsPath, s.metrics)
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

func (s *Server) processorRoutes(h route) {
	h("GET /api/v1/processors", do("List the transform and filter steps", s.listProcessors).withQuery("instance"))
	h("PUT /api/v1/processors", withBody[processorsBody](
		do("Set the transform and filter steps (Main: publish them to the ingestors)",
			orDesired(s, s.mainProcessors, autosaved(s, s.updateProcessors)))))
	h("POST /api/v1/processors/preview", withBody[previewBody](
		do("Test transform and filter steps on captured items", s.previewProcessors)))
	h("GET /api/v1/pipeline/simulate/draft",
		do("Get the live pipeline as draft YAML for the pipeline simulation", s.pipesimDraft).withQuery("instance"))
	h("POST /api/v1/pipeline/simulate", withBody[pipesimBody](
		do("Run captured items through the live and a draft pipeline, sending nothing",
			s.simulatePipeline)).withQuery("instance"))
	h("POST /api/v1/sampling/simulate", withBody[simulateBody](
		do("Run tail-sampling policies on captured traces", s.simulateSampling)))
	h("GET /api/v1/sampling", do("Get the sampling of the forwarded traces", s.getSampling).withQuery("instance"))
	h("PUT /api/v1/sampling", withBody[samplingBody](
		do("Set the sampling of the forwarded traces (Main: publish it to the ingestors)",
			orDesired(s, s.mainSampling, autosaved(s, s.updateSampling)))))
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
// unknown path is a 404, not the index page. The files under assets/ have
// a content hash in their names: browsers keep them for a year. The other
// files (the page, the logo) are checked on each load. Text files are
// gzip-compressed for clients that accept it.
func spa(root fs.FS) http.Handler {
	files := http.FileServerFS(root)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := strings.TrimPrefix(r.URL.Path, "/")
		if strings.HasSuffix(p, ".mjs") || strings.HasSuffix(p, ".js") {
			w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
		}
		if strings.HasPrefix(p, "assets/") {
			w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		} else {
			w.Header().Set("Cache-Control", "no-cache")
		}
		w.Header().Add("Vary", "Accept-Encoding")
		if !acceptsGzip(r) || r.Header.Get("Range") != "" {
			files.ServeHTTP(w, r)
			return
		}
		g := &gzipFiles{ResponseWriter: w}
		defer g.close()
		files.ServeHTTP(g, r)
	})
}

type httpError struct {
	code int
	msg  string
}

func (e httpError) Error() string { return e.msg }

// errOnIngestors refuses a change of the traffic stats on Main: they are
// the ones of the ingestors.
var errOnIngestors = httpError{http.StatusBadRequest, "main shows the stats of the ingestors: reset them there"}

func badRequest(err error) error { return httpError{http.StatusBadRequest, err.Error()} }

func writeErr(w http.ResponseWriter, err error) {
	code := http.StatusInternalServerError
	var he httpError
	var pe preflightError
	switch {
	case errors.As(err, &he):
		code = he.code
	case errors.As(err, &pe):
		writeJSON(w, http.StatusUnprocessableEntity, preflightAnswer{Error: pe.msg, Preflight: pe.pf})
		return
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

func (s *Server) overview(r *http.Request) (overviewAnswer, error) {
	sigs := make([]stats.Detail, 0, len(model.AllSignals))
	for _, sig := range model.AllSignals {
		d := s.P.Stats.Get(sig).Detail(5)
		if s.Live != nil {
			d, _ = s.Live.Detail(r.Context(), sig, 5)
		}
		// Only the last 60 s of history for sparklines.
		d.History = d.History[max(0, len(d.History)-60):]
		sigs = append(sigs, d)
	}
	depth, capacity := s.P.InspectionQueue()
	return overviewAnswer{
		Role: s.role(), Version: s.Version, Revision: s.Revision, Started: s.started, Signals: sigs,
		Destinations: s.P.Forward.List(), Receivers: s.Receivers.Status(), Mode: s.P.Forward.Mode(),
		Captures:   s.captureList(""),
		Inspection: inspection{Dropped: s.P.InspectionDropped(), QueueDepth: depth, QueueCapacity: capacity},
	}, nil
}

func (s *Server) signalStats(r *http.Request) (stats.Detail, error) {
	sig, err := signalOf(r)
	if err != nil {
		return stats.Detail{}, err
	}
	if s.Live != nil {
		return s.Live.Detail(r.Context(), sig, intParam(r, "top", 20))
	}
	return s.P.Stats.Get(sig).Detail(intParam(r, "top", 20)), nil
}

func (s *Server) attributes(r *http.Request) (stats.Attributes, error) {
	sig, err := signalOf(r)
	if err != nil {
		return stats.Attributes{}, err
	}
	if s.Live != nil {
		return s.Live.Attributes(r.Context(), sig)
	}
	return s.P.Stats.Get(sig).Attributes(), nil
}

func (s *Server) resetStats(r *http.Request) (okAnswer, error) {
	sig, err := signalOf(r)
	if err != nil {
		return okAnswer{}, err
	}
	if s.Live != nil {
		return s.mainReset(r, func(actor string) error {
			return s.Live.ResetStats(r.Context(), sig, actor, time.Now())
		})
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
	if s.Live != nil {
		reqs, err := s.Live.Requests(r.Context(), sig, st, limit)
		return requestsAnswer{Requests: reqs}, err
	}
	// The status filter looks at all records, then keeps the newest limit.
	all := 0
	if st == "" {
		all = limit
	}
	out := []flow.RequestView{}
	for _, q := range s.P.Requests[sig].Recent(all) {
		if limit > 0 && len(out) >= limit {
			break
		}
		if st == "" || q.Overall() == st {
			out = append(out, q.View())
		}
	}
	return requestsAnswer{Requests: out}, nil
}

func (s *Server) clearRequests(r *http.Request) (okAnswer, error) {
	sig, err := signalOf(r)
	if err != nil {
		return okAnswer{}, err
	}
	if s.Live != nil {
		return okAnswer{}, errOnIngestors
	}
	s.P.Requests[sig].Clear()
	return okResult, nil
}

func (s *Server) meta(r *http.Request) (metaAnswer, error) {
	sig, err := signalOf(r)
	if err != nil {
		return metaAnswer{}, err
	}
	return metaAnswer{
		Signal: sig, ItemNoun: sig.ItemNoun(), Fields: capture.Fields(sig), Ops: capture.Ops, Types: sig.Types(),
		Persist: s.P.Captures.Store() != nil,
	}, nil
}

// --- captures ---

// settingsBody are the settings of PUT /settings. A field that a PUT leaves
// out keeps its value.
type settingsBody struct {
	ResponseMode string `json:"response_mode,omitempty"`
	// ServiceAttributes are the resource attributes that name the service,
	// in order; service.name is always the last fallback.
	ServiceAttributes []string `json:"service_attributes"`
}

func (s *Server) settings(r *http.Request) (settingsBody, error) {
	b := settingsBody{ResponseMode: s.P.Forward.Mode(), ServiceAttributes: serviceAttrs()}
	// On Main, the answer mode is the one of an ingestor: Main forwards
	// nothing.
	if d, ok, err := fromIngestor[struct {
		Mode string `json:"mode"`
	}](s, r, partDestinations); ok && err == nil && d.Mode != "" {
		b.ResponseMode = d.Mode
	}
	return b, nil
}

func (s *Server) updateSettings(r *http.Request) (settingsBody, error) {
	var b settingsBody
	if err := decode(r, &b); err != nil {
		return settingsBody{}, err
	}
	if b.ResponseMode != "" {
		if err := s.P.Forward.SetMode(b.ResponseMode); err != nil {
			return settingsBody{}, badRequest(err)
		}
	}
	if b.ServiceAttributes != nil {
		model.SetServiceAttributes(b.ServiceAttributes)
	}
	return s.settings(r)
}

// serviceAttrs are the service attributes of the live config: nil when
// service.name only.
func serviceAttrs() []string {
	if k := model.ServiceAttributes(); len(k) > 0 {
		return k
	}
	return nil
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
