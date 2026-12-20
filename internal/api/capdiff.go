package api

import (
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/eenchev/otel-swissknife/internal/capdiff"
	"github.com/eenchev/otel-swissknife/internal/capture"
	"github.com/eenchev/otel-swissknife/internal/model"
)

// diffWindow is one side of a capture diff.
type diffWindow struct {
	// Capture is a capture id, or a live tail such as tail-traces.
	Capture string `json:"capture"`
	// Source is memory (the default) or store.
	Source string `json:"source,omitempty"`
	// From and To limit the items by capture time; zero is no limit.
	From time.Time `json:"from,omitzero"`
	To   time.Time `json:"to,omitzero"`
}

// diffRequest compares the items of two captures or time windows.
type diffRequest struct {
	A diffWindow `json:"a"`
	B diffWindow `json:"b"`
	// Signal, when set, must be the signal of both captures.
	Signal model.Signal `json:"signal,omitempty"`
}

func (s *Server) diffRoutes(h route) {
	h("POST /api/v1/captures/diff", withBody[diffRequest](do(
		"Compare two captures or time windows: missing and new attributes, names and scopes, and changed cardinality",
		s.captureDiff)))
}

func (s *Server) captureDiff(r *http.Request) (capdiff.Result, error) {
	var req diffRequest
	if err := decode(r, &req); err != nil {
		return capdiff.Result{}, err
	}
	sigA, a, err := s.diffItems("a", req.A)
	if err != nil {
		return capdiff.Result{}, err
	}
	sigB, b, err := s.diffItems("b", req.B)
	if err != nil {
		return capdiff.Result{}, err
	}
	if sigA != sigB {
		return capdiff.Result{}, badRequest(fmt.Errorf("capture a has %s and capture b has %s", sigA, sigB))
	}
	if req.Signal != "" && req.Signal != sigA {
		return capdiff.Result{}, badRequest(fmt.Errorf("the captures have %s, not %s", sigA, req.Signal))
	}
	return capdiff.Compare(sigA, a, b), nil
}

func (s *Server) diffItems(side string, w diffWindow) (model.Signal, []capdiff.Item, error) {
	if w.Capture == "" {
		return "", nil, badRequest(fmt.Errorf("%s.capture is required", side))
	}
	if !w.From.IsZero() && !w.To.IsZero() && !w.From.Before(w.To) {
		return "", nil, badRequest(fmt.Errorf("%s.from must be before %s.to", side, side))
	}
	sig, recs, err := s.P.Captures.Items(w.Capture, w.Source, w.From, w.To)
	if err != nil {
		if errors.Is(err, capture.ErrNotFound) {
			return "", nil, err
		}
		return "", nil, badRequest(err)
	}
	items := make([]capdiff.Item, len(recs))
	for i, rec := range recs {
		attrs, _ := rec.Item()["attributes"].(map[string]any)
		items[i] = capdiff.Item{Name: rec.Name, Type: rec.Type, Resource: rec.Resource(), Scope: rec.Scope(), Attrs: attrs}
	}
	return sig, items, nil
}
