package api

import (
	"net/http"

	"github.com/eenchev/otel-swissknife/internal/config"
	"github.com/eenchev/otel-swissknife/internal/pii"
)

func (s *Server) piiRoutes(h route) {
	h("GET /api/v1/pii/{signal}", do("Get the PII findings of a signal", s.piiFindings))
	h("DELETE /api/v1/pii/{signal}", do("Remove the PII findings of a signal", s.resetPII))
	h("POST /api/v1/pii/redact", withBody[pii.Target](
		do("Add a transform step that redacts one finding", autosaved(s, s.redactPII))))
}

func (s *Server) piiFindings(r *http.Request) (pii.Report, error) {
	sig, err := signalOf(r)
	if err != nil {
		return pii.Report{}, err
	}
	return s.P.PII[sig].Report(), nil
}

func (s *Server) resetPII(r *http.Request) (okAnswer, error) {
	sig, err := signalOf(r)
	if err != nil {
		return okAnswer{}, err
	}
	s.P.PII[sig].Reset()
	return okResult, nil
}

// redactPII adds the OTTL step that redacts one finding to the end of the
// transform chain. A step with the same name is not added again.
func (s *Server) redactPII(r *http.Request) (redactAnswer, error) {
	var t pii.Target
	if err := decode(r, &t); err != nil {
		return redactAnswer{}, err
	}
	step, err := pii.Step(t)
	if err != nil {
		return redactAnswer{}, badRequest(err)
	}
	cur := s.P.Processors().Config()
	added := !pii.HasStep(cur, step.Name)
	if added {
		if err := s.P.SetProcessors(append(append([]config.Processor{}, cur...), step)); err != nil {
			return redactAnswer{}, badRequest(err)
		}
	}
	return redactAnswer{Step: step, Added: added, Processors: s.P.Processors().Status()}, nil
}
