package api

import (
	"net/http"

	"github.com/eenchev/otel-swissknife/internal/config"
	"github.com/eenchev/otel-swissknife/internal/pii"
)

func (s *Server) piiRoutes(h route) {
	h("POST /api/v1/pii/redact", withBody[pii.Target](
		do("Add a transform step that redacts one finding", autosaved(s, s.redactPII))))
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
