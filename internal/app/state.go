package app

import (
	"encoding/json"

	"go.yaml.in/yaml/v3"

	"github.com/eenchev/otel-swissknife/internal/cluster"
	"github.com/eenchev/otel-swissknife/internal/config"
	"github.com/eenchev/otel-swissknife/internal/forwarder"
	"github.com/eenchev/otel-swissknife/internal/model"
	"github.com/eenchev/otel-swissknife/internal/pipesim"
	"github.com/eenchev/otel-swissknife/internal/receiver"
	"github.com/eenchev/otel-swissknife/internal/sampling"
	"github.com/eenchev/otel-swissknife/internal/transform"
)

// The state of the pipeline as JSON: the API answers with it, and an
// ingestor puts it in its live record, so that Main answers the same
// (docs/cluster.md#pipeline-on-main). It holds no secrets.

// The parts of the pipeline in the live record of an ingestor. The
// backend limits of the checks are with the destinations.
const (
	PartReceivers    = "receivers"
	PartProcessors   = "processors"
	PartSampling     = "sampling"
	PartDestinations = "destinations"
	PartDraft        = "pipesim_draft"
)

// ReceiverList are the receivers with their state.
type ReceiverList struct {
	Receivers []receiver.Status `json:"receivers"`
}

// DestinationList are the destinations and the answer mode.
type DestinationList struct {
	Destinations []forwarder.Status `json:"destinations"`
	Mode         string             `json:"mode"`
}

// ProcessorList are the transform and filter steps.
type ProcessorList struct {
	Processors []transform.StepStatus `json:"processors"`
	Contexts   map[string][]string    `json:"contexts"`
}

// Sampling is the head and tail sampling of the forwarding path. The
// tail policies are YAML text, as in the Collector.
type Sampling struct {
	Head *config.HeadSampling `json:"head"`
	Tail *TailSampling        `json:"tail"`
	// Stats is only in answers.
	Stats *sampling.Stats `json:"stats,omitempty"`
}

// TailSampling is the tail sampling with its policies as YAML text.
type TailSampling struct {
	DecisionWait config.Duration `json:"decision_wait"`
	NumTraces    int             `json:"num_traces"`
	PoliciesYAML string          `json:"policies_yaml"`
}

// Draft is the live pipeline as draft YAML (DraftDoc).
type Draft struct {
	Draft string `json:"draft"`
}

// ReceiverList returns the receivers.
func (c *Core) ReceiverList() ReceiverList { return ReceiverList{c.Receivers.Status()} }

// DestinationList returns the destinations.
func (c *Core) DestinationList() DestinationList {
	return DestinationList{Destinations: c.P.Forward.List(), Mode: c.P.Forward.Mode()}
}

// ProcessorList returns the steps that run now.
func (c *Core) ProcessorList() ProcessorList {
	return ProcessorList{Processors: c.P.Processors().Status(), Contexts: transform.Contexts}
}

// Sampling returns the sampling that runs now.
func (c *Core) Sampling() (Sampling, error) {
	smp := c.P.Sampler()
	if smp == nil {
		return Sampling{}, nil
	}
	cfg, st := smp.Config(), smp.Stats()
	b := Sampling{Head: cfg.Head, Stats: &st}
	if t := cfg.Tail; t != nil {
		y, err := yaml.Marshal(map[string]any{"policies": t.Policies})
		if err != nil {
			return Sampling{}, err
		}
		b.Tail = &TailSampling{DecisionWait: t.DecisionWait, NumTraces: t.NumTraces, PoliciesYAML: string(y)}
	}
	return b, nil
}

// PipelineParts are the parts of the pipeline and the runs, for the live
// record of an ingestor.
func (c *Core) PipelineParts() map[string]json.RawMessage {
	out := map[string]json.RawMessage{}
	add := func(k string, v any, err error) {
		if err != nil {
			return
		}
		if b, err := json.Marshal(v); err == nil {
			out[k] = b
		}
	}
	add(PartReceivers, c.ReceiverList(), nil)
	add(PartProcessors, c.ProcessorList(), nil)
	sm, err := c.Sampling()
	add(PartSampling, sm, err)
	add(PartDestinations, c.DestinationList(), nil)
	d, err := c.Draft()
	add(PartDraft, d, err)
	if c.Loads != nil {
		add(cluster.RunLoads, c.Loads.List(), nil)
	}
	if c.Replays != nil {
		add(cluster.RunReplays, c.Replays.List(), nil)
	}
	return out
}

// ConfigYAML is the live config as YAML, with the secrets redacted.
func (c *Core) ConfigYAML() ([]byte, error) { return yaml.Marshal(c.LiveConfig().Redacted()) }

// LivePipeline is the pipeline that runs now, for the simulator.
func (c *Core) LivePipeline() pipesim.Pipeline {
	p := pipesim.Pipeline{
		Processors: c.P.Processors().Config(), Destinations: c.P.Forward.Configs(), Limits: c.P.Limits(),
	}
	if smp := c.P.Sampler(); smp != nil {
		p.Sampling = smp.Config()
	}
	// The DNS answers that the live load balancers have now.
	for _, st := range c.P.Forward.List() {
		if lb := st.Config.LoadBalance; lb != nil && lb.DNS != "" && len(st.Backends) > 0 {
			if p.Resolve == nil {
				p.Resolve = map[string][]string{}
			}
			p.Resolve[lb.DNS] = st.Backends
		}
	}
	return p
}

// DraftDestination is a destination in the draft template: what decides
// the routing, without credentials, TLS or headers.
type DraftDestination struct {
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

// DraftDoc is the draft YAML of the pipeline simulator.
type DraftDoc struct {
	Processors   []config.Processor  `yaml:"processors"`
	Sampling     config.Sampling     `yaml:"sampling"`
	Destinations []DraftDestination  `yaml:"destinations"`
	Limits       config.Limits       `yaml:"limits"`
	Resolve      map[string][]string `yaml:"resolve,omitempty"`
}

// Draft returns the live pipeline as draft YAML to start from.
func (c *Core) Draft() (Draft, error) {
	live := c.LivePipeline()
	dests := make([]DraftDestination, 0, len(live.Destinations))
	for _, d := range live.Destinations {
		dests = append(dests, DraftDestination{
			Name: d.Name, Type: d.Type, Disabled: d.Disabled, Endpoint: d.Endpoint, LoadBalance: d.LoadBalance,
			Protocol: d.Protocol, Signals: d.Signals, Primary: d.Primary, Batch: d.Batch,
			ForwardHeaders: d.ForwardHeaders, Timeout: d.Timeout, Queue: d.Queue, Retry: d.Retry, Faults: d.Faults,
		})
	}
	out := DraftDoc{live.Processors, live.Sampling, dests, live.Limits, live.Resolve}
	if out.Processors == nil {
		out.Processors = []config.Processor{}
	}
	b, err := yaml.Marshal(out)
	return Draft{Draft: string(b)}, err
}
