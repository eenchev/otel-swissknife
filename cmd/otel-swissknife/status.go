package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"slices"
	"time"

	"github.com/eenchev/otel-swissknife/internal/capture"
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
	a.dist.remote.View = a.dist.view
	ctx, cancel := context.WithTimeout(context.Background(), openTimeout)
	defer cancel()
	return a.adoptCatalog(ctx)
}

// adoptCatalog gives Main the captures of the shared catalog that its
// config does not have, as the stored captures of a standalone process:
// the catalog keeps the captures made in the UI across restarts. Then it
// reads the items that the analyzers saved.
func (a *app) adoptCatalog(ctx context.Context) error {
	cat, _, err := a.dist.cats.Read(ctx)
	if err != nil {
		return fmt.Errorf("capture catalog: %w", err)
	}
	defs := a.caps.Definitions()
	for _, d := range cat.Definitions {
		if !slices.ContainsFunc(defs, func(o capture.Definition) bool { return o.ID == d.ID }) {
			defs = append(defs, d)
		}
	}
	if _, err := a.caps.Sync(defs); err != nil {
		return fmt.Errorf("capture catalog: %w", err)
	}
	return a.caps.Refresh()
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
			a.syncDefinitions(role, every)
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
	case config.RoleMain:
		d.Main = &cluster.MainDetails{DefinitionsRevision: a.dist.rev, Captures: len(a.caps.Definitions())}
	case config.RoleIngestor:
		d.Ingestor = cluster.IngestorOf(a.recv.Status(), a.fwd.List(), a.dist.writerStats())
		errs = d.Ingestor.Writer.Failed
	case config.RoleAnalyzer:
		d.Analyzer = cluster.AnalyzerOf(a.dist.analyzer)
		d.Analyzer.DefinitionsRevision, d.Analyzer.DefinitionsError = a.dist.rev, a.dist.syncErr
		d.Analyzer.Captures = len(a.caps.Definitions())
		errs = d.Analyzer.Errors
	}
	if errs > s.errs {
		out.State, out.Reason = registry.StateDegraded, "storage or processing errors since the last status"
	}
	s.errs = errs
	if b, err := json.Marshal(d); err == nil {
		out.Details = b
	}
	return out
}

// syncDefinitions publishes the capture catalog (Main) or applies it
// (analyzer), within one interval.
func (a *app) syncDefinitions(role string, every time.Duration) {
	ctx, cancel := context.WithTimeout(context.Background(), every)
	defer cancel()
	switch role {
	case config.RoleMain:
		rev, err := a.dist.cats.Publish(ctx, a.caps.Definitions(), time.Now())
		if err != nil {
			slog.WarnContext(ctx, "capture catalog: publish", "err", err)
			return
		}
		a.dist.rev = rev
	case config.RoleAnalyzer:
		if err := a.applyCatalog(ctx); err != nil {
			slog.WarnContext(ctx, "capture catalog: read", "err", err)
		}
	}
}

// applyCatalog applies a new revision of the capture catalog. It returns
// the read errors; a sync error goes in the status, and the revision
// stays until Main publishes a new one.
func (a *app) applyCatalog(ctx context.Context) error {
	cat, changed, err := a.dist.cats.Read(ctx)
	if err != nil {
		return fmt.Errorf("capture catalog: %w", err)
	}
	if !changed || cat.Revision == a.dist.rev {
		return nil
	}
	n, err := a.caps.Sync(cat.Definitions)
	if err != nil {
		a.dist.syncErr = err.Error()
		slog.WarnContext(ctx, "capture catalog: apply", "revision", cat.Revision, "err", err)
		return nil
	}
	a.dist.rev, a.dist.syncErr = cat.Revision, ""
	slog.InfoContext(ctx, "capture catalog applied", "revision", cat.Revision, "changed", n)
	return nil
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
