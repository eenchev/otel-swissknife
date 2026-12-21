package main

import (
	"context"
	"encoding/json"
	"log/slog"
	"time"

	"github.com/eenchev/otel-swissknife/internal/cluster"
	"github.com/eenchev/otel-swissknife/internal/config"
	"github.com/eenchev/otel-swissknife/internal/registry"
	"github.com/eenchev/otel-swissknife/internal/storage"
)

// status publishes the status snapshot of a distributed process to the
// registry, and gives Main its view of the cluster (docs/cluster.md).
type status struct {
	pub  *registry.Publisher
	stop chan struct{}
	done chan struct{}
	// errs is the last error count: more errors make the state degraded.
	errs uint64
}

// startView gives Main its view of the cluster, before the API starts.
func (a *app) startView(cfg *config.Config, id storage.Identity) error {
	reg, err := registry.NewRegistry(a.dist.store, id.Tenant)
	if err != nil {
		return err
	}
	a.dist.view = cluster.NewView(reg, a.dist.archive, min(cfg.SharedStorage.StatusInterval.D(), 10*time.Second))
	return nil
}

// startStatus starts the publisher of a distributed process. It starts
// after the API: the snapshots read it.
func (a *app) startStatus(cfg *config.Config, id storage.Identity) error {
	if !cfg.Runtime.Distributed() {
		return nil
	}
	st, role := a.dist.store, cfg.Runtime.Role
	every := cfg.SharedStorage.StatusInterval.D()
	pub, err := registry.NewPublisher(st, registry.Status{
		Tenant: id.Tenant, Instance: id.Ingestor, Role: role, Boot: id.Boot, AppVersion: version, Revision: revision,
		Started: time.Now().UTC(), Live: true, State: registry.StateStarting,
	}, every)
	if err != nil {
		return err
	}
	s := &status{pub: pub, stop: make(chan struct{}), done: make(chan struct{})}
	a.dist.status = s
	go func() {
		defer close(s.done)
		t := time.NewTicker(every)
		defer t.Stop()
		for {
			pub.Update(a.snapshot(role, s))
			select {
			case <-s.stop:
				return
			case <-t.C:
			}
		}
	}()
	return nil
}

// snapshot is the status of the process now.
func (a *app) snapshot(role string, s *status) registry.Status {
	out := registry.Status{Live: true, Ready: true, State: registry.StateReady}
	if a.api != nil && a.api.SelfMetrics != nil {
		out.SelfMetrics = a.api.SelfMetrics.Get().Resolved()
	}
	var d cluster.Details
	var errs uint64
	switch role {
	case config.RoleIngestor:
		d.Ingestor = cluster.IngestorOf(a.recv.Status(), a.fwd.List(), a.dist.writerStats())
		errs = d.Ingestor.Writer.Failed
	case config.RoleAnalyzer:
		d.Analyzer = cluster.AnalyzerOf(a.dist.analyzer)
		errs = d.Analyzer.Errors
	}
	if errs > s.errs {
		out.State, out.Reason = registry.StateDegraded, "storage or processing errors since the last status"
	}
	s.errs = errs
	if b, err := json.Marshal(d); err == nil && (d.Ingestor != nil || d.Analyzer != nil) {
		out.Details = b
	}
	return out
}

// closeStatus writes the last snapshot, with the state stopped.
func (d *distributed) closeStatus(ctx context.Context) {
	if d.status == nil {
		return
	}
	close(d.status.stop)
	<-d.status.done
	if err := d.status.pub.Close(ctx); err != nil {
		slog.WarnContext(ctx, "status: last snapshot", "err", err)
	}
}
