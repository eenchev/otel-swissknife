package api

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"

	"github.com/eenchev/otel-swissknife/internal/capture"
	"github.com/eenchev/otel-swissknife/internal/compose"
	"github.com/eenchev/otel-swissknife/internal/model"
	"github.com/eenchev/otel-swissknife/internal/otlpjson"
)

func (s *Server) composeRoutes(h func(string, func(*http.Request) (any, error))) {
	h("GET /api/v1/compose/templates", func(*http.Request) (any, error) { return compose.TemplateKinds, nil })
	h("GET /api/v1/compose/template", s.template)
	h("POST /api/v1/compose/from-capture", s.fromCapture)
	h("POST /api/v1/compose/send", s.send)
	h("GET /api/v1/compose/results", func(*http.Request) (any, error) {
		return map[string]any{"results": s.Composer.Results()}, nil
	})
}

func (s *Server) template(r *http.Request) (any, error) {
	sig, err := model.ParseSignal(r.URL.Query().Get("signal"))
	if err != nil {
		return nil, badRequest(err)
	}
	t, err := compose.Template(sig, r.URL.Query().Get("kind"))
	if err != nil {
		return nil, badRequest(err)
	}
	return map[string]any{"signal": sig, "otlp": t}, nil
}

type fromCaptureBody struct {
	Capture string   `json:"capture"`
	Seqs    []uint64 `json:"seqs,omitempty"`
	TraceID string   `json:"trace_id,omitempty"`
	All     bool     `json:"all,omitempty"`
}

// fromCapture turns captured items back into an OTLP/JSON request that
// can be edited and sent.
func (s *Server) fromCapture(r *http.Request) (any, error) {
	var b fromCaptureBody
	if err := decode(r, &b); err != nil {
		return nil, err
	}
	sess, err := s.P.Captures.Session(b.Capture)
	if err != nil {
		return nil, err
	}
	var recs []*capture.Record
	switch {
	case len(b.Seqs) > 0:
		for _, seq := range b.Seqs {
			rec := sess.Get(seq)
			if rec == nil {
				return nil, httpError{http.StatusNotFound, fmt.Sprintf("item %d is no longer in the capture", seq)}
			}
			recs = append(recs, rec)
		}
	case b.TraceID != "":
		recs = sess.Find(capture.Query{TraceID: b.TraceID, Limit: 1000}).Items
	case b.All:
		recs = sess.Find(capture.Query{Limit: 1000}).Items
	default:
		return nil, badRequest(errors.New("give seqs, trace_id or all"))
	}
	if len(recs) == 0 {
		return nil, badRequest(errors.New("no items selected"))
	}
	// Oldest first, as they arrived.
	for i, j := 0, len(recs)-1; i < j; i, j = i+1, j-1 {
		recs[i], recs[j] = recs[j], recs[i]
	}
	sig := sess.Info().Signal
	msg, err := capture.BuildRequest(sig, recs)
	if err != nil {
		return nil, badRequest(err)
	}
	raw, err := otlpjson.Marshal(msg)
	if err != nil {
		return nil, err
	}
	var pretty bytes.Buffer
	_ = json.Indent(&pretty, raw, "", "  ")
	return map[string]any{"signal": sig, "items": len(recs), "otlp": pretty.String()}, nil
}

func (s *Server) send(r *http.Request) (any, error) {
	var req compose.SendRequest
	dec := json.NewDecoder(http.MaxBytesReader(nil, r.Body, 32<<20))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil {
		return nil, badRequest(fmt.Errorf("bad JSON body: %w", err))
	}
	res, err := s.Composer.Send(r.Context(), req)
	if err != nil {
		return nil, badRequest(err)
	}
	return res, nil
}
