package api

import (
	"fmt"
	"maps"
	"net/http"

	"go.yaml.in/yaml/v3"

	"github.com/eenchev/otel-swissknife/internal/capture"
	"github.com/eenchev/otel-swissknife/internal/config"
	"github.com/eenchev/otel-swissknife/internal/model"
	"github.com/eenchev/otel-swissknife/internal/pipesim"
)

type pipesimBody struct {
	// Capture is the capture to replay; empty means the live tails of all
	// signals.
	Capture string `json:"capture"`
	// Draft is YAML with any of the sections processors, sampling,
	// destinations and limits. A missing section is the same as the
	// current pipeline.
	Draft string `json:"draft"`
}

type pipesimResult struct {
	Capture string          `json:"capture"`
	Items   int             `json:"items"`
	Capped  bool            `json:"capped"` // the capture has more than pipesim.MaxItems items
	Current *pipesim.Report `json:"current"`
	Draft   *pipesim.Report `json:"draft"`
}

// draftDestination is a destination in the draft template: what decides
// the routing, without credentials, TLS or headers.
type draftDestination struct {
	Name        string              `yaml:"name"`
	Type        string              `yaml:"type,omitempty"`
	Disabled    bool                `yaml:"disabled,omitempty"`
	Endpoint    string              `yaml:"endpoint,omitempty"`
	LoadBalance *config.LoadBalance `yaml:"loadbalance,omitempty"`
	Protocol    string              `yaml:"protocol,omitempty"`
	Signals     []model.Signal      `yaml:"signals,omitempty"`
	Primary     bool                `yaml:"primary,omitempty"`
	Batch       *config.Batch       `yaml:"batch,omitempty"`
	// ForwardHeaders are header names only: they split the batches.
	ForwardHeaders []string        `yaml:"forward_headers,omitempty"`
	Timeout        config.Duration `yaml:"timeout,omitempty"`
	Queue          config.Queue    `yaml:"queue"`
	Retry          config.Retry    `yaml:"retry"`
	Faults         *config.Faults  `yaml:"faults,omitempty"`
}

type draftTemplate struct {
	Draft string `json:"draft"`
}

// livePipeline is the pipeline that runs now.
func (s *Server) livePipeline() pipesim.Pipeline {
	p := pipesim.Pipeline{
		Processors: s.P.Processors().Config(), Destinations: s.P.Forward.Configs(), Limits: s.P.Limits(),
	}
	if smp := s.P.Sampler(); smp != nil {
		p.Sampling = smp.Config()
	}
	// The DNS answers that the live load balancers have now.
	for _, st := range s.P.Forward.List() {
		if lb := st.Config.LoadBalance; lb != nil && lb.DNS != "" && len(st.Backends) > 0 {
			if p.Resolve == nil {
				p.Resolve = map[string][]string{}
			}
			p.Resolve[lb.DNS] = st.Backends
		}
	}
	return p
}

// simPipeline is the live pipeline; on Main, the one of an ingestor
// (?instance=), read from its draft in the live record.
func (s *Server) simPipeline(r *http.Request) (pipesim.Pipeline, error) {
	d, ok, err := s.mainDraft(r)
	if !ok {
		return s.livePipeline(), nil
	}
	if err != nil {
		return pipesim.Pipeline{}, err
	}
	return parseDraft(d.Draft, pipesim.Pipeline{})
}

// mainDraft is the draft of an ingestor on Main, with the limits of the
// analyzers: they run the checks. ok is false outside Main.
func (s *Server) mainDraft(r *http.Request) (draftTemplate, bool, error) {
	d, ok, err := fromIngestor[draftTemplate](s, r, partDraft)
	if !ok || err != nil {
		return d, ok, err
	}
	l, found := s.Live.Limits(r.Context())
	if !found {
		return d, true, nil
	}
	var doc draftDoc
	if err := yaml.Unmarshal([]byte(d.Draft), &doc); err != nil {
		return d, true, err
	}
	doc.Limits = l
	b, err := yaml.Marshal(doc)
	return draftTemplate{Draft: string(b)}, true, err
}

// draftDoc is the draft YAML of the pipeline simulator.
type draftDoc struct {
	Processors   []config.Processor  `yaml:"processors"`
	Sampling     config.Sampling     `yaml:"sampling"`
	Destinations []draftDestination  `yaml:"destinations"`
	Limits       config.Limits       `yaml:"limits"`
	Resolve      map[string][]string `yaml:"resolve,omitempty"`
}

// pipesimDraft returns the live pipeline as draft YAML to start from.
func (s *Server) pipesimDraft(r *http.Request) (draftTemplate, error) {
	if d, ok, err := s.mainDraft(r); ok {
		return d, err
	}
	live := s.livePipeline()
	dests := make([]draftDestination, 0, len(live.Destinations))
	for _, d := range live.Destinations {
		dests = append(dests, draftDestination{
			Name: d.Name, Type: d.Type, Disabled: d.Disabled, Endpoint: d.Endpoint, LoadBalance: d.LoadBalance,
			Protocol: d.Protocol, Signals: d.Signals, Primary: d.Primary, Batch: d.Batch,
			ForwardHeaders: d.ForwardHeaders, Timeout: d.Timeout, Queue: d.Queue, Retry: d.Retry, Faults: d.Faults,
		})
	}
	out := draftDoc{live.Processors, live.Sampling, dests, live.Limits, live.Resolve}
	if out.Processors == nil {
		out.Processors = []config.Processor{}
	}
	b, err := yaml.Marshal(out)
	return draftTemplate{Draft: string(b)}, err
}

// parseDraft reads the draft YAML over the live pipeline: the sections it
// has replace the live ones.
func parseDraft(text string, live pipesim.Pipeline) (pipesim.Pipeline, error) {
	var sections map[string]yaml.Node
	if err := yaml.Unmarshal([]byte(text), &sections); err != nil {
		return pipesim.Pipeline{}, fmt.Errorf("draft: %w", err)
	}
	p := live
	p.Resolve = maps.Clone(live.Resolve) // decoding fills a map in place
	if _, ok := sections["resolve"]; ok {
		p.Resolve = nil // the draft's answers replace the live ones
	}
	targets := map[string]any{
		"processors": &p.Processors, "sampling": &p.Sampling, "destinations": &p.Destinations, "limits": &p.Limits,
		"resolve": &p.Resolve,
	}
	for key, node := range sections {
		dst, ok := targets[key]
		if !ok {
			return pipesim.Pipeline{}, fmt.Errorf(
				"draft: unknown section %q (want processors, sampling, destinations, limits, resolve)", key)
		}
		if err := node.Decode(dst); err != nil {
			return pipesim.Pipeline{}, fmt.Errorf("draft %s: %w", key, err)
		}
	}
	return p, p.Limits.Validate()
}

// simulatePipeline runs a capture through the live and the draft pipeline.
// Nothing is sent.
func (s *Server) simulatePipeline(r *http.Request) (pipesimResult, error) {
	var b pipesimBody
	if err := decode(r, &b); err != nil {
		return pipesimResult{}, err
	}
	live, err := s.simPipeline(r)
	if err != nil {
		return pipesimResult{}, err
	}
	draft, err := parseDraft(b.Draft, live)
	if err != nil {
		return pipesimResult{}, badRequest(err)
	}
	recs, capped, err := s.simRecords(b.Capture)
	if err != nil {
		return pipesimResult{}, err
	}
	in, err := pipesim.Inputs(recs)
	if err != nil {
		return pipesimResult{}, err
	}
	res := pipesimResult{Capture: b.Capture, Items: len(recs), Capped: capped}
	if res.Current, err = pipesim.Run(live, in); err != nil {
		return pipesimResult{}, fmt.Errorf("current pipeline: %w", err)
	}
	if res.Draft, err = pipesim.Run(draft, in); err != nil {
		return pipesimResult{}, badRequest(fmt.Errorf("draft pipeline: %w", err))
	}
	return res, nil
}

// simRecords reads the newest items of a capture, or of all live tails,
// at most pipesim.MaxItems.
func (s *Server) simRecords(id string) (recs []*capture.Record, capped bool, err error) {
	ids := []string{id}
	if id == "" {
		ids = ids[:0]
		for _, sig := range model.AllSignals {
			ids = append(ids, capture.TailID(sig))
		}
	}
	for _, id := range ids {
		sess, err := s.P.Captures.Session(id)
		if err != nil {
			return nil, false, httpError{http.StatusNotFound, err.Error()}
		}
		page := sess.Find(capture.Query{Limit: 1000})
		for {
			recs = append(recs, page.Items...)
			if len(recs) >= pipesim.MaxItems {
				return recs[:pipesim.MaxItems], true, nil
			}
			if page.NextBefore == 0 {
				break
			}
			page = sess.Find(capture.Query{Limit: 1000, Before: page.NextBefore})
		}
	}
	return recs, false, nil
}
