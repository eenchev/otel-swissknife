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
	"time"

	"go.yaml.in/yaml/v3"

	"github.com/eenchev/otel-swissknife/internal/capture"
	"github.com/eenchev/otel-swissknife/internal/compose"
	"github.com/eenchev/otel-swissknife/internal/config"
	"github.com/eenchev/otel-swissknife/internal/conntest"
	"github.com/eenchev/otel-swissknife/internal/forwarder"
	"github.com/eenchev/otel-swissknife/internal/loadgen"
	"github.com/eenchev/otel-swissknife/internal/model"
	"github.com/eenchev/otel-swissknife/internal/pipeline"
	"github.com/eenchev/otel-swissknife/internal/receiver"
	"github.com/eenchev/otel-swissknife/internal/replay"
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
	// MetricsPath serves Prometheus metrics there; empty disables it.
	MetricsPath string
	// Reload serves a config reload endpoint; nil disables it.
	ReloadEndpoint *config.ReloadEndpoint
	UI             fs.FS
	started        time.Time
	health         health
}

// Handler returns the HTTP handler.
func (s *Server) Handler() http.Handler {
	s.started = time.Now()
	mux := http.NewServeMux()
	h := func(pattern string, fn func(*http.Request) (any, error)) {
		mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
			v, err := fn(r)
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
		s.loadRoutes, lintRoutes, s.configFileRoutes,
	} {
		add(h)
	}
	mux.HandleFunc("GET /api/v1/captures/{id}/export", s.exportCapture)
	mux.HandleFunc("GET /api/v1/config", s.exportConfig)
	s.extraRoutes(mux)
	s.healthRoutes(mux)
	mux.HandleFunc("/api/", func(w http.ResponseWriter, _ *http.Request) {
		writeErr(w, httpError{http.StatusNotFound, "no such API endpoint"})
	})
	if s.UI != nil {
		mux.Handle("/", spa(s.UI))
	}
	return mux
}

// route adds a JSON API route.
type route func(pattern string, fn func(*http.Request) (any, error))

func (s *Server) statsRoutes(h route) {
	h("GET /api/v1/stats/overview", s.overview)
	h("GET /api/v1/stats/{signal}", s.signalStats)
	h("GET /api/v1/stats/{signal}/attributes", s.attributes)
	h("POST /api/v1/stats/{signal}/reset", s.resetStats)
	h("GET /api/v1/requests/{signal}", s.requests)
	h("DELETE /api/v1/requests/{signal}", s.clearRequests)
	h("GET /api/v1/meta/{signal}", s.meta)
}

func (s *Server) captureRoutes(h route) {
	h("GET /api/v1/captures", s.listCaptures)
	h("POST /api/v1/captures", s.createCapture)
	h("GET /api/v1/captures/{id}", s.getCapture)
	h("PUT /api/v1/captures/{id}", s.updateCapture)
	h("DELETE /api/v1/captures/{id}", s.deleteCapture)
	h("POST /api/v1/captures/{id}/{action}", s.captureAction)
	h("GET /api/v1/captures/{id}/items", s.items)
	h("GET /api/v1/captures/{id}/items/{seq}", s.item)
	h("GET /api/v1/traces/{traceId}", s.traceAll)
}

func (s *Server) destinationRoutes(h route) {
	h("GET /api/v1/destinations", s.listDestinations)
	h("POST /api/v1/destinations", s.autosaved(s.createDestination))
	h("PUT /api/v1/destinations/{name}", s.autosaved(s.updateDestination))
	h("DELETE /api/v1/destinations/{name}", s.autosaved(s.deleteDestination))
	h("POST /api/v1/destinations/{name}/{action}", s.autosaved(s.destinationAction))
}

func (s *Server) processorRoutes(h route) {
	h("GET /api/v1/processors", s.listProcessors)
	h("PUT /api/v1/processors", s.autosaved(s.updateProcessors))
	h("POST /api/v1/processors/preview", s.previewProcessors)
	h("POST /api/v1/sampling/simulate", s.simulateSampling)
	h("GET /api/v1/sampling", s.getSampling)
	h("PUT /api/v1/sampling", s.autosaved(s.updateSampling))
}

func (s *Server) receiverRoutes(h route) {
	h("GET /api/v1/receivers", s.listReceivers)
	h("PUT /api/v1/receivers/{kind}", s.autosaved(s.updateReceiver))
	h("POST /api/v1/receivers/{kind}/{action}", s.autosaved(s.receiverAction))
	h("GET /api/v1/settings", s.settings)
	h("PUT /api/v1/settings", s.autosaved(s.updateSettings))
}

// extraRoutes adds the metrics and the reload endpoints, when set.
func (s *Server) extraRoutes(mux *http.ServeMux) {
	if s.MetricsPath != "" {
		mux.HandleFunc("GET "+s.MetricsPath, s.metrics)
	}
	if e := s.ReloadEndpoint; e != nil {
		mux.HandleFunc(e.Method+" "+e.Path, s.reloadEndpoint)
	}
}

// spa serves static files and falls back to index.html for client routes.
func spa(root fs.FS) http.Handler {
	files := http.FileServerFS(root)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := strings.TrimPrefix(r.URL.Path, "/")
		if p != "" {
			if _, err := fs.Stat(root, p); err != nil {
				r.URL.Path = "/"
			}
		}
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
	w.Header().Set("Content-Type", "application/json")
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

func (s *Server) overview(*http.Request) (any, error) {
	sigs := make([]any, 0, len(model.AllSignals))
	for _, sig := range model.AllSignals {
		d := s.P.Stats.Get(sig).Detail(5)
		// Only the last 60 s of history for sparklines.
		d.History = d.History[len(d.History)-60:]
		sigs = append(sigs, d)
	}
	depth, capacity := s.P.InspectionQueue()
	return map[string]any{
		"version":      s.Version,
		"revision":     s.Revision,
		"started":      s.started,
		"signals":      sigs,
		"destinations": s.P.Forward.List(),
		"receivers":    s.Receivers.Status(),
		"mode":         s.P.Forward.Mode(),
		"captures":     s.P.Captures.List(""),
		"inspection": map[string]any{
			"dropped":        s.P.InspectionDropped(),
			"queue_depth":    depth,
			"queue_capacity": capacity,
		},
	}, nil
}

func (s *Server) signalStats(r *http.Request) (any, error) {
	sig, err := signalOf(r)
	if err != nil {
		return nil, err
	}
	return s.P.Stats.Get(sig).Detail(intParam(r, "top", 20)), nil
}

func (s *Server) attributes(r *http.Request) (any, error) {
	sig, err := signalOf(r)
	if err != nil {
		return nil, err
	}
	return s.P.Stats.Get(sig).Attributes(), nil
}

func (s *Server) checks(r *http.Request) (any, error) {
	sig, err := signalOf(r)
	if err != nil {
		return nil, err
	}
	return s.P.Checks[sig].Report(), nil
}

func (s *Server) resetChecks(r *http.Request) (any, error) {
	sig, err := signalOf(r)
	if err != nil {
		return nil, err
	}
	s.P.Checks[sig].Reset()
	return map[string]bool{"ok": true}, nil
}

// checkRoutes are the checks, backend limits, cardinality and clock-skew
// routes.
func (s *Server) checkRoutes(h route) {
	h("GET /api/v1/checks/{signal}", s.checks)
	h("DELETE /api/v1/checks/{signal}", s.resetChecks)
	h("GET /api/v1/limits", s.limits)
	h("PUT /api/v1/limits", s.autosaved(s.updateLimits))
	h("GET /api/v1/cardinality", s.cardinality)
	h("GET /api/v1/cardinality/metric", s.cardinalityMetric)
	h("DELETE /api/v1/cardinality", s.resetCardinality)
	h("GET /api/v1/clockskew", s.clockSkew)
	h("DELETE /api/v1/clockskew", s.resetClockSkew)
	h("PUT /api/v1/clockskew/settings", s.autosaved(s.updateClockSkew))
}

// clockSkew takes an optional ?signal=.
func (s *Server) clockSkew(r *http.Request) (any, error) {
	var sig model.Signal
	if q := r.URL.Query().Get("signal"); q != "" {
		var err error
		if sig, err = model.ParseSignal(q); err != nil {
			return nil, badRequest(err)
		}
	}
	return s.P.Clock.Report(sig), nil
}

func (s *Server) resetClockSkew(*http.Request) (any, error) {
	s.P.Clock.Reset()
	return map[string]bool{"ok": true}, nil
}

func (s *Server) updateClockSkew(r *http.Request) (any, error) {
	var c config.ClockSkew
	if err := decode(r, &c); err != nil {
		return nil, err
	}
	if err := s.P.Clock.SetSettings(c); err != nil {
		return nil, badRequest(err)
	}
	return s.P.Clock.Settings(), nil
}

func (s *Server) limits(*http.Request) (any, error) { return s.P.Limits(), nil }

func (s *Server) updateLimits(r *http.Request) (any, error) {
	var l config.Limits
	if err := decode(r, &l); err != nil {
		return nil, err
	}
	if err := s.P.SetLimits(l); err != nil {
		return nil, badRequest(err)
	}
	return s.P.Limits(), nil
}

func (s *Server) cardinality(*http.Request) (any, error) { return s.P.Cardinality.Overview(), nil }

// cardinalityMetric takes the metric in ?name=, as names may hold "/".
func (s *Server) cardinalityMetric(r *http.Request) (any, error) {
	name := r.URL.Query().Get("name")
	d, ok := s.P.Cardinality.Detail(name)
	if !ok {
		return nil, httpError{http.StatusNotFound, fmt.Sprintf("metric %q not seen", name)}
	}
	return d, nil
}

func (s *Server) resetCardinality(*http.Request) (any, error) {
	s.P.Cardinality.Reset()
	return map[string]bool{"ok": true}, nil
}

func (s *Server) resetStats(r *http.Request) (any, error) {
	sig, err := signalOf(r)
	if err != nil {
		return nil, err
	}
	s.P.Stats.Get(sig).Reset()
	return map[string]bool{"ok": true}, nil
}

func (s *Server) requests(r *http.Request) (any, error) {
	sig, err := signalOf(r)
	if err != nil {
		return nil, err
	}
	reqs := s.P.Requests[sig].Recent(intParam(r, "limit", 100))
	if st := r.URL.Query().Get("status"); st != "" {
		filtered := reqs[:0]
		for _, q := range reqs {
			if q.Overall() == st {
				filtered = append(filtered, q)
			}
		}
		reqs = filtered
	}
	return map[string]any{"requests": reqs}, nil
}

func (s *Server) clearRequests(r *http.Request) (any, error) {
	sig, err := signalOf(r)
	if err != nil {
		return nil, err
	}
	s.P.Requests[sig].Clear()
	return map[string]bool{"ok": true}, nil
}

func (*Server) meta(r *http.Request) (any, error) {
	sig, err := signalOf(r)
	if err != nil {
		return nil, err
	}
	return map[string]any{
		"signal":    sig,
		"item_noun": sig.ItemNoun(),
		"fields":    capture.Fields(sig),
		"ops":       capture.Ops,
		"types":     sig.Types(),
	}, nil
}

// --- captures ---

func (s *Server) listCaptures(r *http.Request) (any, error) {
	var sig model.Signal
	if v := r.URL.Query().Get("signal"); v != "" {
		var err error
		if sig, err = model.ParseSignal(v); err != nil {
			return nil, badRequest(err)
		}
	}
	return map[string]any{"captures": s.P.Captures.List(sig)}, nil
}

func (s *Server) createCapture(r *http.Request) (any, error) {
	var spec capture.Spec
	if err := decode(r, &spec); err != nil {
		return nil, err
	}
	info, err := s.P.Captures.Create(spec)
	if err != nil {
		return nil, badRequest(err)
	}
	return info, nil
}

func (s *Server) session(r *http.Request) (*capture.Session, error) {
	return s.P.Captures.Session(r.PathValue("id"))
}

func (s *Server) getCapture(r *http.Request) (any, error) {
	sess, err := s.session(r)
	if err != nil {
		return nil, err
	}
	return sess.Info(), nil
}

func (s *Server) updateCapture(r *http.Request) (any, error) {
	var spec capture.Spec
	if err := decode(r, &spec); err != nil {
		return nil, err
	}
	info, err := s.P.Captures.Update(r.PathValue("id"), spec)
	if err != nil && !errors.Is(err, capture.ErrNotFound) {
		return nil, badRequest(err)
	}
	return info, err
}

func (s *Server) deleteCapture(r *http.Request) (any, error) {
	return map[string]bool{"ok": true}, s.P.Captures.Delete(r.PathValue("id"))
}

func (s *Server) captureAction(r *http.Request) (any, error) {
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
		return nil, httpError{http.StatusNotFound, "unknown action (pause, resume, clear)"}
	}
	if err != nil {
		return nil, err
	}
	sess, err := s.P.Captures.Session(id)
	if err != nil {
		return nil, err
	}
	return sess.Info(), nil
}

func (s *Server) items(r *http.Request) (any, error) {
	sess, err := s.session(r)
	if err != nil {
		return nil, err
	}
	q := r.URL.Query()
	before, _ := strconv.ParseUint(q.Get("before"), 10, 64)
	return sess.Find(capture.Query{
		Before:  before,
		Limit:   intParam(r, "limit", 100),
		Text:    q.Get("q"),
		TraceID: q.Get("trace_id"),
		Status:  q.Get("status"),
		Errors:  q.Get("errors") == "1" || q.Get("errors") == "true",
	}), nil
}

func (s *Server) item(r *http.Request) (any, error) {
	sess, err := s.session(r)
	if err != nil {
		return nil, err
	}
	seq, err := strconv.ParseUint(r.PathValue("seq"), 10, 64)
	if err != nil {
		return nil, badRequest(err)
	}
	rec := sess.Get(seq)
	if rec == nil {
		return nil, httpError{http.StatusNotFound, "item not in buffer (evicted?)"}
	}
	return rec, nil
}

// traceAll returns a trace's items from every capture: spans, logs and
// metric data points whose exemplars point to it.
func (s *Server) traceAll(r *http.Request) (any, error) {
	id := r.PathValue("traceId")
	return map[string]any{"trace_id": id, "items": s.P.Captures.FindTrace(id, 1000)}, nil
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

func (s *Server) listDestinations(*http.Request) (any, error) {
	return map[string]any{"destinations": s.P.Forward.List(), "mode": s.P.Forward.Mode()}, nil
}

// errLocked is the answer to a change of an endpoint: endpoints come only
// from the config file.
var errLocked = httpError{http.StatusForbidden, "endpoints come from the config file: " +
	"edit the file and reload the config (SIGHUP, or Reload in the UI)"}

// createDestination adds a black hole destination; other destinations come
// only from the config file.
func (s *Server) createDestination(r *http.Request) (any, error) {
	var d config.Destination
	if err := decode(r, &d); err != nil {
		return nil, err
	}
	if d.Type != config.TypeBlackhole {
		return nil, errLocked
	}
	st, err := s.P.Forward.Add(d)
	if err != nil {
		return nil, badRequest(err)
	}
	return st, nil
}

func (s *Server) updateDestination(r *http.Request) (any, error) {
	name := r.PathValue("name")
	var d config.Destination
	if err := decode(r, &d); err != nil {
		return nil, err
	}
	s.keepSecrets(name, &d)
	cur, ok := s.P.Forward.Config(name)
	if !ok {
		return nil, forwarder.ErrNotFound
	}
	if d.Type != config.TypeBlackhole && !sameEndpoint(cur, d) {
		return nil, errLocked
	}
	st, err := s.P.Forward.Update(name, d)
	if err != nil && !errors.Is(err, forwarder.ErrNotFound) {
		return nil, badRequest(err)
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
func (s *Server) testDestination(r *http.Request) (any, error) {
	d, ok := s.P.Forward.Config(r.PathValue("name"))
	if !ok {
		return nil, forwarder.ErrNotFound
	}
	ctx, cancel := context.WithTimeout(r.Context(), testTimeout)
	defer cancel()
	return conntest.Run(ctx, d), nil
}

func (s *Server) deleteDestination(r *http.Request) (any, error) {
	return map[string]bool{"ok": true}, s.P.Forward.Remove(r.PathValue("name"))
}

func (s *Server) destinationAction(r *http.Request) (any, error) {
	name := r.PathValue("name")
	switch r.PathValue("action") {
	case "enable":
		return map[string]bool{"ok": true}, s.P.Forward.SetDisabled(name, false)
	case "disable":
		return map[string]bool{"ok": true}, s.P.Forward.SetDisabled(name, true)
	case "test":
		return s.testDestination(r)
	}
	return nil, httpError{http.StatusNotFound, "unknown action (enable, disable, test)"}
}

// --- receivers & settings ---

func (s *Server) receiverList() map[string]any {
	return map[string]any{"receivers": s.Receivers.Status()}
}

func (s *Server) listReceivers(*http.Request) (any, error) {
	return s.receiverList(), nil
}

// receiverAction enables or disables a receiver of the config file. The
// addresses come only from the config file.
func (s *Server) receiverAction(r *http.Request) (any, error) {
	kind := r.PathValue("kind")
	var disabled bool
	switch r.PathValue("action") {
	case "enable":
	case "disable":
		disabled = true
	default:
		return nil, httpError{http.StatusNotFound, "unknown action (enable, disable)"}
	}
	if kind == receiver.Kafka {
		k := s.Receivers.KafkaConfig()
		if k == nil {
			return nil, httpError{http.StatusNotFound, "the config file has no Kafka receiver"}
		}
		k.Disabled = disabled
		if err := s.Receivers.ApplyKafka(k); err != nil {
			return nil, badRequest(err)
		}
		return s.receiverList(), nil
	}
	if !slices.Contains(receiver.Kinds, kind) {
		return nil, httpError{http.StatusNotFound, fmt.Sprintf("receiver must be one of %v", receiver.Kinds)}
	}
	l := s.Receivers.Config(kind)
	l.Disabled = disabled
	if err := s.Receivers.Apply(kind, l); err != nil {
		return nil, badRequest(err)
	}
	return s.receiverList(), nil
}

// updateReceiver changes the settings of a receiver of the config file,
// except its address (and for Kafka the brokers, TLS and SASL), which come
// from the config file.
func (s *Server) updateReceiver(r *http.Request) (any, error) {
	kind := r.PathValue("kind")
	if kind == receiver.Kafka {
		return s.updateKafkaReceiver(r)
	}
	if !slices.Contains(receiver.Kinds, kind) {
		return nil, httpError{http.StatusNotFound, fmt.Sprintf("receiver must be one of %v", receiver.Kinds)}
	}
	var l config.Listener
	if err := decode(r, &l); err != nil {
		return nil, err
	}
	if l.Listen != s.Receivers.Config(kind).Listen {
		return nil, errLocked
	}
	if err := s.Receivers.Apply(kind, l); err != nil {
		return nil, badRequest(err)
	}
	return s.receiverList(), nil
}

// updateKafkaReceiver changes the topics, the encoding and the consumer
// group of the Kafka receiver of the config file. A SASL password shown as
// <redacted> keeps its current value.
func (s *Server) updateKafkaReceiver(r *http.Request) (any, error) {
	cur := s.Receivers.KafkaConfig()
	if cur == nil {
		return nil, httpError{http.StatusNotFound, "the config file has no Kafka receiver"}
	}
	var k config.KafkaReceiver
	if err := decode(r, &k); err != nil {
		return nil, err
	}
	keepKafkaPassword(&k.Kafka, &cur.Kafka)
	if err := (&config.Config{Receivers: config.Receivers{Kafka: &k}}).Validate(); err != nil {
		return nil, badRequest(err)
	}
	if !reflect.DeepEqual(kafkaIdentity(&k.Kafka), kafkaIdentity(&cur.Kafka)) {
		return nil, errLocked
	}
	if err := s.Receivers.ApplyKafka(&k); err != nil {
		return nil, badRequest(err)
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

func (s *Server) settings(*http.Request) (any, error) {
	return settingsBody{ResponseMode: s.P.Forward.Mode()}, nil
}

func (s *Server) updateSettings(r *http.Request) (any, error) {
	var b settingsBody
	if err := decode(r, &b); err != nil {
		return nil, err
	}
	if err := s.P.Forward.SetMode(b.ResponseMode); err != nil {
		return nil, badRequest(err)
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
