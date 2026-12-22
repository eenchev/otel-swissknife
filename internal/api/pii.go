package api

import (
	"encoding/json"
	"net/http"
	"reflect"

	"github.com/eenchev/otel-swissknife/internal/app"
	"github.com/eenchev/otel-swissknife/internal/config"
	"github.com/eenchev/otel-swissknife/internal/pii"
	"github.com/eenchev/otel-swissknife/internal/transform"
)

func (s *Server) piiRoutes(h route) {
	h("POST /api/v1/pii/redact", withBody[pii.Target](
		do("Add a transform step that redacts one finding", orDesired(s, s.mainRedact,
			autosaved(s, unmanaged(s, secProcessors, s.redactPII))))))
}

// redactPII adds the OTTL step that redacts one finding to the end of the
// transform chain. A step with the same name is not added again.
func (s *Server) redactPII(r *http.Request) (redactAnswer, error) {
	var t pii.Target
	if err := decode(r, &t); err != nil {
		return redactAnswer{}, err
	}
	step, chain, added, err := pii.AddStep(s.P.Processors().Config(), t)
	if err != nil {
		return redactAnswer{}, badRequest(err)
	}
	if added {
		if err := s.P.SetProcessors(chain); err != nil {
			return redactAnswer{}, badRequest(err)
		}
	}
	return redactAnswer{Step: step, Added: added, Processors: s.P.Processors().Status()}, nil
}

// mainRedact is redactPII on Main: it publishes the chain with the step to
// all ingestors, as the Transforms page does.
func (s *Server) mainRedact(r *http.Request) (redactAnswer, error) {
	var t pii.Target
	if err := decode(r, &t); err != nil {
		return redactAnswer{}, err
	}
	set := s.ingestorSettings()
	if set.d == nil {
		return redactAnswer{}, errNoSettings
	}
	cur, _, err := set.d.Read(r.Context(), "")
	if err != nil {
		return redactAnswer{}, err
	}
	ps, err := s.sharedChain(r, cur.Settings)
	if err != nil {
		return redactAnswer{}, err
	}
	step, chain, added, err := pii.AddStep(ps, t)
	if err != nil {
		return redactAnswer{}, badRequest(err)
	}
	ch, err := transform.Compile(chain)
	if err != nil {
		return redactAnswer{}, badRequest(err)
	}
	out := redactAnswer{Step: step, Added: added, Processors: ch.Status(), Revision: cur.Revision}
	if !added {
		return out, nil
	}
	b := desiredBody{Version: cur.Version, Settings: cur.Settings}
	b.Settings.Processors = &chain
	d, err := s.publishClusterBody(r, set, b)
	out.Revision = d.Revision
	return out, err
}

// sharedChain is the transform chain that all ingestors have: the published
// one, or the one of their config files. A published chain replaces the
// chain of each config file, thus chains that differ are refused: a publish
// would remove the steps of some ingestors.
func (s *Server) sharedChain(r *http.Request, d config.DesiredSettings) ([]config.Processor, error) {
	if d.Processors != nil {
		return *d.Processors, nil
	}
	parts, err := s.Live.Pipelines(r.Context(), app.PartProcessors)
	if err != nil {
		return nil, err
	}
	var chain []config.Processor
	for i, raw := range parts {
		var l app.ProcessorList
		if err := json.Unmarshal(raw, &l); err != nil {
			return nil, err
		}
		ps := make([]config.Processor, len(l.Processors))
		for j := range l.Processors {
			ps[j] = l.Processors[j].Processor
		}
		if i > 0 && !reflect.DeepEqual(ps, chain) {
			return nil, httpError{http.StatusConflict, "the ingestors have different transforms in their config files: " +
				"publish one chain for all in Pipeline > Transforms first, then redact again"}
		}
		chain = ps
	}
	if len(parts) == 0 {
		return nil, httpError{http.StatusConflict, "no ingestor is running: " +
			"Main cannot read the transforms to add the step to"}
	}
	return chain, nil
}
