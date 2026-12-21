package api

import (
	"net/http"

	"github.com/eenchev/otel-swissknife/internal/capture"
	"github.com/eenchev/otel-swissknife/internal/config"
	"github.com/eenchev/otel-swissknife/internal/model"
	"github.com/eenchev/otel-swissknife/internal/transform"
)

func (s *Server) listProcessors(r *http.Request) (processorsAnswer, error) {
	if a, ok, err := fromIngestor[processorsAnswer](s, r, partProcessors); ok {
		return a, err
	}
	return processorsAnswer{Processors: s.P.Processors().Status(), Contexts: transform.Contexts}, nil
}

func (s *Server) updateProcessors(r *http.Request) (processorsAnswer, error) {
	var body processorsBody
	if err := decode(r, &body); err != nil {
		return processorsAnswer{}, err
	}
	if err := s.P.SetProcessors(body.Processors); err != nil {
		return processorsAnswer{}, badRequest(err)
	}
	return s.listProcessors(r)
}

type previewBody struct {
	Signal     string             `json:"signal"`
	Processors []config.Processor `json:"processors"`
	// Capture is the capture whose newest items are used; empty means the
	// signal's live tail.
	Capture string `json:"capture"`
	Limit   int    `json:"limit"`
	Query   string `json:"q"`
}

type previewResult struct {
	Items      []previewItem          `json:"items"`
	Processors []transform.StepStatus `json:"processors"`
}

type previewItem struct {
	Seq     uint64         `json:"seq"`
	Before  map[string]any `json:"before"`
	After   map[string]any `json:"after,omitempty"`
	Dropped bool           `json:"dropped"`
	Error   string         `json:"error,omitempty"`
}

func itemMaps(v *model.View) map[string]any {
	return map[string]any{
		"resource": model.AttrsToMap(v.Resource.GetAttributes()), "scope": v.ScopeMap(), "item": v.Item(),
	}
}

// previewProcessors runs a draft chain on captured items, one at a time,
// without changing the live chain or the items.
func (s *Server) previewProcessors(r *http.Request) (previewResult, error) {
	var b previewBody
	if err := decode(r, &b); err != nil {
		return previewResult{}, err
	}
	sig, err := model.ParseSignal(b.Signal)
	if err != nil {
		return previewResult{}, badRequest(err)
	}
	ch, err := transform.Compile(b.Processors)
	if err != nil {
		return previewResult{}, badRequest(err)
	}
	if b.Capture == "" {
		b.Capture = capture.TailID(sig)
	}
	sess, err := s.P.Captures.Session(b.Capture)
	if err != nil {
		return previewResult{}, httpError{http.StatusNotFound, err.Error()}
	}
	if b.Limit <= 0 || b.Limit > 200 {
		b.Limit = 20
	}
	items := []previewItem{}
	for _, rec := range sess.Find(capture.Query{Limit: b.Limit, Text: b.Query}).Items {
		if rec.Signal != sig {
			continue
		}
		items = append(items, previewOne(ch, rec))
	}
	return previewResult{Items: items, Processors: ch.Status()}, nil
}

func previewOne(ch *transform.Chain, rec *capture.Record) previewItem {
	before := map[string]any{"resource": rec.Resource(), "scope": rec.Scope(), "item": rec.Item()}
	it := previewItem{Seq: rec.Seq, Before: before}
	msg, err := rec.OTLP()
	if err == nil {
		msg, _, err = ch.Apply(rec.Signal, msg, nil)
	}
	switch {
	case err != nil:
		it.Error = err.Error()
	case msg == nil:
		it.Dropped = true
	default:
		model.Walk(msg, func(v *model.View) { it.After = itemMaps(v) })
	}
	return it
}
