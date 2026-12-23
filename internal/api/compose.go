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

func (s *Server) composeRoutes(h route) {
	h("GET /api/v1/compose/templates", do("List the Composer templates of each signal", templates))
	h("GET /api/v1/compose/template", do("Get a Composer template as OTLP/JSON", s.template).withQuery("signal", "kind"))
	h("POST /api/v1/compose/from-capture", withBody[fromCaptureBody](
		do("Get captured items as OTLP/JSON to edit and send", s.fromCapture)))
	h("POST /api/v1/compose/send", withBody[compose.SendRequest](
		do("Send an OTLP/JSON request to a destination or through the proxy", s.send)))
	h("GET /api/v1/compose/results", do("List the newest Composer sends", s.composeResults))
}

func templates(*http.Request) (map[model.Signal][]string, error) { return compose.TemplateKinds, nil }

func (s *Server) composeResults(*http.Request) (resultsAnswer, error) {
	if s.Remote != nil {
		return resultsAnswer{Results: s.Remote.Results()}, nil
	}
	return resultsAnswer{Results: s.Composer.Results()}, nil
}

func (*Server) template(r *http.Request) (templateAnswer, error) {
	sig, err := model.ParseSignal(r.URL.Query().Get("signal"))
	if err != nil {
		return templateAnswer{}, badRequest(err)
	}
	t, err := compose.Template(sig, r.URL.Query().Get("kind"))
	if err != nil {
		return templateAnswer{}, badRequest(err)
	}
	return templateAnswer{Signal: sig, OTLP: t}, nil
}

type fromCaptureBody struct {
	Capture string   `json:"capture"`
	Seqs    []uint64 `json:"seqs,omitempty"`
	TraceID string   `json:"trace_id,omitempty"`
	All     bool     `json:"all,omitempty"`
}

// fromCapture turns captured items back into an OTLP/JSON request that
// can be edited and sent.
func (s *Server) fromCapture(r *http.Request) (fromCaptureAnswer, error) {
	var b fromCaptureBody
	if err := decode(r, &b); err != nil {
		return fromCaptureAnswer{}, err
	}
	sess, err := s.P.Captures.Session(b.Capture)
	if err != nil {
		return fromCaptureAnswer{}, err
	}
	var recs []*capture.Record
	switch {
	case len(b.Seqs) > 0:
		for _, seq := range b.Seqs {
			rec := sess.Get(seq)
			if rec == nil {
				return fromCaptureAnswer{}, httpError{http.StatusNotFound, fmt.Sprintf("item %d is no longer in the capture", seq)}
			}
			recs = append(recs, rec)
		}
	case b.TraceID != "":
		recs = sess.Find(capture.Query{TraceID: b.TraceID, Limit: 1000}).Items
	case b.All:
		recs = sess.Find(capture.Query{Limit: 1000}).Items
	default:
		return fromCaptureAnswer{}, badRequest(errors.New("give seqs, trace_id or all"))
	}
	if len(recs) == 0 {
		return fromCaptureAnswer{}, badRequest(errors.New("no items selected"))
	}
	// Oldest first, as they arrived.
	for i, j := 0, len(recs)-1; i < j; i, j = i+1, j-1 {
		recs[i], recs[j] = recs[j], recs[i]
	}
	sig := sess.Info().Signal
	msg, err := capture.BuildRequest(sig, recs)
	if err != nil {
		return fromCaptureAnswer{}, badRequest(err)
	}
	raw, err := otlpjson.Marshal(msg)
	if err != nil {
		return fromCaptureAnswer{}, err
	}
	var pretty bytes.Buffer
	_ = json.Indent(&pretty, raw, "", "  ")
	return fromCaptureAnswer{Signal: sig, Items: len(recs), OTLP: pretty.String()}, nil
}

func (s *Server) send(r *http.Request) (*compose.Result, error) {
	var req compose.SendRequest
	dec := json.NewDecoder(http.MaxBytesReader(nil, r.Body, 32<<20))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil {
		return nil, badRequest(fmt.Errorf("bad JSON body: %w", err))
	}
	send := s.Composer.Send
	if s.Remote != nil {
		send = s.Remote.Send
	}
	res, err := send(r.Context(), req)
	if err != nil {
		return nil, remoteFailed(sendTo(req.Target.Destination, err))
	}
	return res, nil
}
