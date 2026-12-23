package api

import (
	"fmt"
	"net/http"

	"github.com/eenchev/otel-swissknife/internal/app"
	"github.com/eenchev/otel-swissknife/internal/config"
	"github.com/eenchev/otel-swissknife/internal/model"
	"github.com/eenchev/otel-swissknife/internal/sampling"
	"github.com/eenchev/otel-swissknife/internal/transform"
)

// On Main, a change of the processors or the sampling in their own pages
// publishes a new version of the cluster-wide desired settings, as
// PUT /api/v1/cluster/settings does: the same editors, checks and audit
// (docs/cluster.md#settings-from-main).

// orDesired runs onMain on Main and local elsewhere.
func orDesired[A any](s *Server, onMain, local func(*http.Request) (A, error)) func(*http.Request) (A, error) {
	return func(r *http.Request) (A, error) {
		if s.Live != nil {
			return onMain(r)
		}
		return local(r)
	}
}

// publishCluster reads the cluster-wide desired settings of the
// ingestors, changes them with change and publishes the next version.
func (s *Server) publishCluster(r *http.Request, change func(*config.DesiredSettings)) error {
	return s.publishRole(r, s.ingestorSettings(), change)
}

// publishRole is publishCluster for the settings of a role.
func (s *Server) publishRole(r *http.Request, set settingsSet, change func(*config.DesiredSettings)) error {
	if set.d == nil {
		return errNoSettings
	}
	cur, _, err := set.d.Read(r.Context(), "")
	if err != nil {
		return err
	}
	b := desiredBody{Version: cur.Version, Settings: cur.Settings}
	change(&b.Settings)
	_, err = s.publishClusterBody(r, set, b)
	return err
}

func (s *Server) mainProcessors(r *http.Request) (app.ProcessorList, error) {
	var body processorsBody
	if err := decode(r, &body); err != nil {
		return app.ProcessorList{}, err
	}
	ps := body.Processors
	if ps == nil {
		ps = []config.Processor{}
	}
	ch, err := transform.Compile(ps)
	if err != nil {
		return app.ProcessorList{}, badRequest(err)
	}
	if err := s.publishCluster(r, func(d *config.DesiredSettings) { d.Processors = &ps }); err != nil {
		return app.ProcessorList{}, err
	}
	return app.ProcessorList{Processors: ch.Status(), Contexts: transform.Contexts}, nil
}

func (s *Server) mainSampling(r *http.Request) (app.Sampling, error) {
	var b app.Sampling
	if err := decode(r, &b); err != nil {
		return app.Sampling{}, err
	}
	cfg, err := samplingOf(b)
	if err != nil {
		return app.Sampling{}, err
	}
	if err := s.publishCluster(r, func(d *config.DesiredSettings) { d.Sampling = &cfg }); err != nil {
		return app.Sampling{}, err
	}
	// The counters start again when an ingestor applies the new sampling.
	b.Stats = &sampling.Stats{}
	return b, nil
}

// mainSettings publishes the answer mode for the ingestors, and the
// service attributes for the ingestors and the analyzers. Main uses the
// attributes too.
func (s *Server) mainSettings(r *http.Request) (settingsBody, error) {
	var b settingsBody
	if err := decode(r, &b); err != nil {
		return settingsBody{}, err
	}
	if err := s.settingsManaged(r, b); err != nil {
		return settingsBody{}, err
	}
	mode, attrs := b.ResponseMode, b.ServiceAttributes
	if mode == "" && attrs == nil {
		return s.settings(r)
	}
	if err := s.publishCluster(r, func(d *config.DesiredSettings) {
		if mode != "" {
			d.ResponseMode = &mode
		}
		if attrs != nil {
			d.ServiceAttributes = &attrs
		}
	}); err != nil {
		return settingsBody{}, err
	}
	if attrs != nil {
		if err := s.publishRole(r, s.analyzerSettings(), func(d *config.DesiredSettings) {
			d.ServiceAttributes = &attrs
		}); err != nil {
			return settingsBody{}, fmt.Errorf("the ingestors have the new service attributes, the analyzers not: %w", err)
		}
		model.SetServiceAttributes(attrs)
	}
	out, err := s.settings(r)
	if mode != "" {
		out.ResponseMode = mode
	}
	return out, err
}
