package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/eenchev/otel-swissknife/internal/capture"
	"github.com/eenchev/otel-swissknife/internal/config"
	"github.com/eenchev/otel-swissknife/internal/model"
)

func (s *Server) captureRoutes(h route) {
	h("GET /api/v1/captures", do("List the captures and the live tails", s.listCaptures).withQuery("signal"))
	h("POST /api/v1/captures", withBody[capture.Definition](do("Make a capture", s.createCapture)))
	h("GET /api/v1/captures/{id}", do("Get a capture", s.getCapture))
	h("PUT /api/v1/captures/{id}", withBody[capture.Definition](do("Change a capture", s.updateCapture)))
	h("DELETE /api/v1/captures/{id}", do("Remove a capture", s.deleteCapture))
	h("POST /api/v1/captures/{id}/{action}",
		do("Pause, resume or clear a capture (action: pause, resume, clear)", s.captureAction))
	h("GET /api/v1/captures/{id}/items",
		do("Find captured items, newest first, with the rate of the feed", s.items).withQuery(itemParams...))
	h("GET /api/v1/captures/{id}/rows",
		do("Find captured items as short rows (the item list's columns), newest first", s.rows).
			withQuery(itemParams...))
	h("GET /api/v1/captures/{id}/groups",
		do("Count the recent items by service and name", s.groups).
			withQuery(groupParams...))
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
	return capturesAnswer{Captures: s.captureList(sig)}, nil
}

// captureList lists the captures of sig (all signals when empty). Main
// receives nothing, thus it has no live tails to show: the analyzers fill
// its captures.
func (s *Server) captureList(sig model.Signal) []capture.Info {
	list := s.P.Captures.List(sig)
	if s.role() != config.RoleMain {
		return list
	}
	return slices.DeleteFunc(list, func(c capture.Info) bool { return c.Tail })
}

func (s *Server) createCapture(r *http.Request) (capture.Info, error) {
	var spec capture.Definition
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
	var spec capture.Definition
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
	if v := r.URL.Query().Get("seq"); v != "" {
		// Only the picked items (?seq=9,7,3), in the given order.
		for part := range strings.SplitSeq(v, ",") {
			seq, err := strconv.ParseUint(strings.TrimSpace(part), 10, 64)
			if err != nil {
				continue
			}
			if rec := sess.Get(seq); rec != nil {
				if err := enc.Encode(rec); err != nil {
					return
				}
			}
		}
		return
	}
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
