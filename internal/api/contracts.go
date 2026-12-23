package api

import (
	"errors"
	"net/http"
	"time"

	"github.com/eenchev/otel-swissknife/internal/capture"
	"github.com/eenchev/otel-swissknife/internal/contract"
	"github.com/eenchev/otel-swissknife/internal/semconv"
)

// contractRequest checks the items of a capture against a contract.
type contractRequest struct {
	// Contract is the contract file, as YAML or JSON text.
	Contract string `json:"contract"`
	// Capture is a capture id, or a live tail such as tail-traces.
	Capture string `json:"capture"`
	// Source is memory (the default) or store.
	Source string `json:"source,omitempty"`
	// From and To limit the items by capture time; zero is no limit.
	From time.Time `json:"from,omitzero"`
	To   time.Time `json:"to,omitzero"`
}

func (s *Server) contractRoutes(h route) {
	h("GET /api/v1/contracts/registry", do(
		"Get the Weaver registry that registry rules without a path use (contracts.registries)",
		func(*http.Request) (semconv.Info, error) { return s.Registry.Info(), nil }))
	h("POST /api/v1/contracts/check", withBody[contractRequest](do(
		"Check the items of a capture against a telemetry contract: required, forbidden and allowed "+
			"attributes, types, expected values and cardinality limits", s.checkContract)))
}

func (s *Server) checkContract(r *http.Request) (contract.Result, error) {
	var req contractRequest
	if err := decode(r, &req); err != nil {
		return contract.Result{}, err
	}
	if req.Capture == "" {
		return contract.Result{}, badRequest(errors.New("capture is required"))
	}
	c, err := contract.ParseWith([]byte(req.Contract), contract.Options{Registry: s.Registry.Get()})
	if err != nil {
		return contract.Result{}, badRequest(err)
	}
	_, recs, err := s.P.Captures.Items(req.Capture, req.Source, req.From, req.To)
	if err != nil {
		if errors.Is(err, capture.ErrNotFound) {
			return contract.Result{}, err
		}
		return contract.Result{}, badRequest(err)
	}
	items, err := contract.FromRecords(recs, req.Capture)
	if err != nil {
		return contract.Result{}, err
	}
	return contract.Check(c, items)
}
