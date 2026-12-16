package api

import (
	"net/http"

	"github.com/eenchev/otel-swissknife/internal/config"
	"github.com/eenchev/otel-swissknife/internal/pii"
)

func (s *Server) piiRoutes(h func(string, func(*http.Request) (any, error))) {
	h("GET /api/v1/pii/{signal}", s.piiFindings)
	h("DELETE /api/v1/pii/{signal}", s.resetPII)
	h("POST /api/v1/pii/redact", s.autosaved(s.redactPII))
}

func (s *Server) piiFindings(r *http.Request) (any, error) {
	sig, err := signalOf(r)
	if err != nil {
		return nil, err
	}
	return s.P.PII[sig].Report(), nil
}

func (s *Server) resetPII(r *http.Request) (any, error) {
	sig, err := signalOf(r)
	if err != nil {
		return nil, err
	}
	s.P.PII[sig].Reset()
	return map[string]bool{"ok": true}, nil
}

// redactPII adds the OTTL step that redacts one finding to the end of the
// transform chain. A step with the same name is not added again.
func (s *Server) redactPII(r *http.Request) (any, error) {
	var t pii.Target
	if err := decode(r, &t); err != nil {
		return nil, err
	}
	step, err := pii.Step(t)
	if err != nil {
		return nil, badRequest(err)
	}
	cur := s.P.Processors().Config()
	added := !pii.HasStep(cur, step.Name)
	if added {
		if err := s.P.SetProcessors(append(append([]config.Processor{}, cur...), step)); err != nil {
			return nil, badRequest(err)
		}
	}
	return map[string]any{"step": step, "added": added, "processors": s.P.Processors().Status()}, nil
}
