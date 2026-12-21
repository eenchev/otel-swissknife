package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"sync"
	"time"

	"github.com/eenchev/otel-swissknife/internal/capture"
	"github.com/eenchev/otel-swissknife/internal/cluster"
	"github.com/eenchev/otel-swissknife/internal/compose"
	"github.com/eenchev/otel-swissknife/internal/conntest"
	"github.com/eenchev/otel-swissknife/internal/forwarder"
	"github.com/eenchev/otel-swissknife/internal/model"
)

// NewExecutor returns the executor of the commands of Main in an
// ingestor (cluster.Runner): it runs them with the config destinations of
// the ingestor, as the standalone API does. get returns the API server of
// the ingestor; nil while it starts.
func NewExecutor(get func() *Server) cluster.Executor { return &executor{get: get} }

type executor struct {
	get func() *Server
	// handler is the API handler, made at the first call.
	once    sync.Once
	handler http.Handler
}

// errStarting is the answer before the API server is set.
var errStarting = errors.New("the ingestor is starting")

func (e *executor) Send(ctx context.Context, req compose.SendRequest) (*compose.Result, error) {
	s := e.get()
	if s == nil || s.Composer == nil {
		return nil, errStarting
	}
	return s.Composer.Send(ctx, req)
}

func (e *executor) TestDestination(ctx context.Context, name string) (any, error) {
	s := e.get()
	if s == nil {
		return nil, errStarting
	}
	d, ok := s.P.Forward.Config(name)
	if !ok {
		return nil, forwarder.ErrNotFound
	}
	return conntest.Run(ctx, d), nil
}

func (e *executor) DestinationBatches(name string) (any, error) {
	s := e.get()
	if s == nil {
		return nil, errStarting
	}
	b, err := s.P.Forward.Batches(name)
	return map[string]any{"batches": b}, err
}

// Call runs the API handler of the ingestor in the process (the headless
// roles serve no API).
func (e *executor) Call(ctx context.Context, method, path string, body []byte) (code int, out []byte) {
	s := e.get()
	if s == nil {
		return http.StatusServiceUnavailable, []byte(`{"error":"the ingestor is starting"}`)
	}
	req, err := http.NewRequestWithContext(ctx, method, path, bytes.NewReader(body))
	if err != nil {
		return http.StatusBadRequest, []byte(`{"error":"bad request"}`)
	}
	req.Header.Set("Content-Type", "application/json")
	e.once.Do(func() { e.handler = s.Handler() })
	w := &recorder{h: http.Header{}, code: http.StatusOK}
	e.handler.ServeHTTP(w, req)
	return w.code, w.body.Bytes()
}

// Import keeps the items (oldest first) as a paused capture.
func (e *executor) Import(items cluster.ItemSet) (string, error) {
	s := e.get()
	if s == nil {
		return "", errStarting
	}
	sig := model.Signal(items.Signal)
	recs := make([]*capture.Record, 0, len(items.Records))
	for i, raw := range items.Records {
		r := &capture.Record{}
		if err := json.Unmarshal(raw, r); err != nil {
			return "", fmt.Errorf("item %d: %w", i+1, err)
		}
		if _, err := r.OTLP(); err != nil {
			return "", fmt.Errorf("item %d: %w", i+1, err)
		}
		recs = append(recs, r)
	}
	slices.Reverse(recs) // Import takes the newest first
	info, err := s.P.Captures.Import(capture.Definition{Name: "Command of Main", Signal: sig}, recs, capture.Counts{},
		capture.Imported{Bundled: time.Now()})
	return info.ID, err
}

func (e *executor) Drop(id string) {
	if s := e.get(); s != nil {
		_ = s.P.Captures.Delete(id)
	}
}

// recorder keeps the answer of an in-process API call.
type recorder struct {
	h    http.Header
	code int
	body bytes.Buffer
}

func (r *recorder) Header() http.Header         { return r.h }
func (r *recorder) Write(b []byte) (int, error) { return r.body.Write(b) }
func (r *recorder) WriteHeader(code int)        { r.code = code }
