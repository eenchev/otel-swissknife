package main

import (
	"fmt"
	"time"

	"github.com/eenchev/otel-swissknife/internal/cluster"
	"github.com/eenchev/otel-swissknife/internal/config"
	"github.com/eenchev/otel-swissknife/internal/history"
	"github.com/eenchev/otel-swissknife/internal/model"
	"github.com/eenchev/otel-swissknife/internal/objstore"
	"github.com/eenchev/otel-swissknife/internal/pipeline"
	"github.com/eenchev/otel-swissknife/internal/storage"
)

// historyTick is how often the proxy drops expired raw items and writes
// the steps of the stats history that ended.
const historyTick = 10 * time.Second

// startHistory starts the stats history in the store of the captures;
// nil when storage.stats is off.
// In the distributed roles, the history of each instance is in the
// shared storage: stats/v1/<tenant>/<role>/<instance>/. Main reads the
// histories of the ingestors (cluster.History).
func startHistory(
	c config.StorageSettings, store storage.Store, shared objstore.Store, role string, id storage.Identity,
	p *pipeline.Pipeline,
) (*history.Engine, error) {
	if !c.Stats.On() {
		return nil, nil //nolint:nilnil // off
	}
	h, err := openHistory(c, store, shared, role, id)
	if err != nil {
		return nil, fmt.Errorf("storage.stats: %w", err)
	}
	e, err := history.New(p.Stats, h, c.Stats.Levels(), c.Stats.TopKeys, topSources(p)...)
	if err != nil {
		return nil, err
	}
	e.Start(time.Now())
	return e, nil
}

func openHistory(
	c config.StorageSettings, store storage.Store, shared objstore.Store, role string, id storage.Identity,
) (storage.History, error) {
	switch {
	case shared == nil:
		return storage.OpenHistory(c.Config, c.DataDir, store)
	case role == config.RoleMain:
		return cluster.NewHistory(shared, id.Tenant), nil
	}
	b, err := cluster.StatsBlobs(shared, id.Tenant, role, id.Ingestor)
	if err != nil {
		return nil, err
	}
	return storage.SharedHistory(b), nil
}

// topSources are the top lists of the history: services, names, the
// flows of the pipeline map, and the series of each metric.
func topSources(p *pipeline.Pipeline) []history.TopSource {
	tops := func(dim string) func(model.Signal) map[string]uint64 {
		return func(sig model.Signal) map[string]uint64 { return p.Stats.Get(sig).Tops()[dim] }
	}
	return []history.TopSource{
		{Dim: "service", Read: tops("service")},
		{Dim: "name", Read: tops("name")},
		{Dim: "flow", Read: func(sig model.Signal) map[string]uint64 {
			out := map[string]uint64{}
			for _, f := range p.Map.Report(sig, time.Now()).Flows {
				out[history.FlowKey(f.Service, f.Agent, f.Peer, f.Transport)] += f.Items
			}
			return out
		}},
		{Dim: "metric_series", Gauge: true, Read: func(sig model.Signal) map[string]uint64 {
			out := map[string]uint64{}
			if sig != model.Metrics {
				return out
			}
			for _, m := range p.Cardinality.Overview().Metrics {
				out[m.Name] = uint64(max(m.Series, 0))
			}
			return out
		}},
	}
}
