package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"github.com/eenchev/otel-swissknife/internal/capture"
	"github.com/eenchev/otel-swissknife/internal/model"
	"github.com/eenchev/otel-swissknife/internal/storage"
)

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
