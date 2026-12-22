package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"slices"
	"time"

	"github.com/eenchev/otel-swissknife/internal/findstore"

	"github.com/eenchev/otel-swissknife/internal/app"
	"github.com/eenchev/otel-swissknife/internal/capture"
	"github.com/eenchev/otel-swissknife/internal/cluster"
	"github.com/eenchev/otel-swissknife/internal/config"
	"github.com/eenchev/otel-swissknife/internal/registry"
	"github.com/eenchev/otel-swissknife/internal/storage"
)

// status publishes the status snapshot of a distributed process to the
// registry, and gives Main its view of the cluster (docs/cluster.md).
// processStart is the start of the process, before it counts anything:
// Main tells from it whether all counts of a boot are after a reset.
var processStart = time.Now().UTC()

type status struct {
	pub  *registry.Publisher
	stop chan struct{}
	done chan struct{}
	// errs is the last error count: more errors make the state degraded.
	errs uint64
	// instance is the id of the process; role is its role.
	instance, role string
}

// streamsTTL is how long Main uses a list of the streams of a partition: a
// new ingestor shows after this time.
const streamsTTL = 30 * time.Second

// startView gives Main its view of the cluster, before the API starts.
func (a *proc) startView(cfg *config.Config, id storage.Identity) error {
	reg, err := registry.NewRegistry(a.dist.store, id.Tenant)
	if err != nil {
		return err
	}
	every := cfg.SharedStorage.StatusInterval.D()
	a.dist.view = cluster.NewView(reg, a.dist.archive, min(every, 10*time.Second))
	a.dist.view.Streams.TTL = streamsTTL
	a.dist.remote.View = a.dist.view
	a.dist.liveView = cluster.NewLiveView(a.dist.live, min(every, 5*time.Second), 3*every)
	if a.dist.liveView.Resets, err = cluster.NewResetStore(a.dist.store, id.Tenant); err != nil {
		return err
	}
	if a.dist.liveView.Durable, err = findstore.NewReader(a.dist.store, a.dist.archive, id.Tenant); err != nil {
		return err
	}
	a.dist.liveView.Durable.StaleAfter = max(2*time.Minute, 3*every)
	a.dist.liveView.Durable.Streams.TTL = streamsTTL
	ctx, cancel := context.WithTimeout(context.Background(), openTimeout)
	defer cancel()
	return a.adoptCatalog(ctx)
}

// adoptCatalog gives Main the captures of the shared catalog that its
// config does not have, as the stored captures of a standalone process:
// the catalog keeps the captures made in the UI across restarts. Then it
// reads the items that the analyzers saved.
func (a *proc) adoptCatalog(ctx context.Context) error {
	cat, _, err := a.dist.cats.Read(ctx)
	if err != nil {
		return fmt.Errorf("capture catalog: %w", err)
	}
	defs := a.caps.Definitions()
	for _, d := range cat.Definitions {
		if i := slices.IndexFunc(defs, func(o capture.Definition) bool { return o.ID == d.ID }); i >= 0 {
			defs[i].Cleared = d.Cleared // not in the config
		} else {
			defs = append(defs, d)
		}
	}
	if _, err := a.caps.Sync(defs); err != nil {
		return fmt.Errorf("capture catalog: %w", err)
	}
	if err := a.caps.Refresh(); err != nil {
		return err
	}
	a.refreshTails(ctx)
	return nil
}

// refreshTails puts the newest items of the analyzers in the live tails of
// Main.
func (a *proc) refreshTails(ctx context.Context) {
	ctx, cancel := context.WithTimeout(ctx, openTimeout)
	defer cancel()
	tails, err := a.dist.recent.Load(ctx, time.Now())
	if err != nil {
		slog.WarnContext(ctx, "live tails: read", "err", err)
	}
	a.caps.RefreshTails(tails)
}

// startStatus starts the publisher of a distributed process. It starts
// after the API: the snapshots read it.
func (a *proc) startStatus(cfg *config.Config, id storage.Identity) error {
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
	s := &status{pub: pub, stop: make(chan struct{}), done: make(chan struct{}), instance: id.Ingestor, role: role}
	a.dist.status = s
	go func() {
		defer close(s.done)
		t := time.NewTicker(every)
		defer t.Stop()
		for {
			a.syncDefinitions(role, every)
			a.stepDesired(every)
			a.followAttributes(role, every)
			a.renewReplays(role, every)
			a.publishLive(role, id, every)
			if role == config.RoleAnalyzer {
				a.publishTails(id, cfg.Analyzer.Tail.MaxSize, every)
			}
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
func (a *proc) snapshot(role string, s *status) registry.Status {
	out := registry.Status{Live: true, Ready: true, State: registry.StateReady}
	if a.core != nil && a.core.SelfMetrics != nil {
		out.SelfMetrics = a.core.SelfMetrics.Get().Resolved()
	}
	var d cluster.Details
	var errs uint64
	switch role {
	case config.RoleMain:
		d.Main = &cluster.MainDetails{DefinitionsRevision: a.dist.rev, Captures: len(a.caps.Definitions())}
	case config.RoleIngestor:
		d.Ingestor = cluster.IngestorOf(a.recv.Status(), a.fwd.List(), a.dist.writerStats())
		if a.dist.applier != nil {
			st := a.dist.applier.State()
			d.Ingestor.Desired = &st
		}
		d.Ingestor.SettingsDisabled = a.dist.applier == nil
		d.Ingestor.CommandsDisabled = a.dist.cmdDone == nil // no command runner
		errs = d.Ingestor.Writer.Failed
	case config.RoleAnalyzer:
		d.Analyzer = cluster.AnalyzerOf(a.dist.analyzer)
		d.Analyzer.DefinitionsRevision, d.Analyzer.DefinitionsError = a.dist.rev, a.dist.syncErr
		d.Analyzer.Captures = len(a.caps.Definitions())
		if a.dist.applier != nil {
			st := a.dist.applier.State()
			d.Analyzer.Desired = &st
		}
		d.Analyzer.SettingsDisabled = a.dist.applier == nil
		d.Analyzer.CommandsDisabled = a.dist.cmdDone == nil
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
func (a *proc) syncDefinitions(role string, every time.Duration) {
	ctx, cancel := context.WithTimeout(context.Background(), every)
	defer cancel()
	switch role {
	case config.RoleMain:
		rev, err := a.dist.cats.Publish(ctx, a.caps.Shared(), time.Now())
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
func (a *proc) applyCatalog(ctx context.Context) error {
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

// stepDesired applies a new version of the desired settings of Main in
// an ingestor, within one interval.
func (a *proc) stepDesired(every time.Duration) {
	if a.dist.applier == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), every)
	defer cancel()
	if err := a.dist.applier.Step(ctx, time.Now()); err != nil {
		slog.WarnContext(ctx, "desired settings: read", "err", err)
	}
}

// followAttributes gives Main the service attributes that it published for
// the ingestors, else the ones of its config: Main names the services as
// the other roles do, also after a restart.
func (a *proc) followAttributes(role string, every time.Duration) {
	if role != config.RoleMain {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), every)
	defer cancel()
	d, _, err := a.dist.desired.Read(ctx, "")
	if err != nil {
		slog.WarnContext(ctx, "desired settings: read", "err", err)
		return
	}
	a.core.FollowAttributes(d.Settings.ServiceAttributes)
}

// renewReplays renews the lease of the replays that repeat until stopped,
// while an ingestor shows one: also the ones from before a restart of Main.
func (a *proc) renewReplays(role string, every time.Duration) {
	if role != config.RoleMain {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), every)
	defer cancel()
	lives, err := a.dist.liveView.Get(ctx, time.Now())
	if err == nil && app.EndlessReplay(lives) {
		err = a.dist.remote.C.RenewRuns(ctx, time.Now())
	}
	if err != nil {
		slog.WarnContext(ctx, "replays: renew the lease", "err", err)
	}
}

// publishLive writes the live record of an ingestor (its traffic and
// pipeline map) or of an analyzer (its findings), within one interval:
// Main shows them merged.
func (a *proc) publishLive(role string, id storage.Identity, every time.Duration) {
	var l *cluster.Live
	switch role {
	case config.RoleIngestor:
		l = cluster.IngestorLive(a.pipe, time.Now())
		l.Pipeline = a.core.PipelineParts()
		if a.hist != nil {
			l.History = a.hist.Progress(time.Now())
		}
	case config.RoleAnalyzer:
		l = cluster.AnalyzerLive(a.pipe, time.Now())
	default:
		return
	}
	if b, err := a.core.ConfigYAML(); err != nil {
		slog.Warn("live: config", "err", err)
	} else {
		l.Config = string(b)
	}
	l.Instance, l.Boot, l.Started = id.Ingestor, id.Boot, processStart
	ctx, cancel := context.WithTimeout(context.Background(), every)
	defer cancel()
	if err := a.dist.live.Publish(ctx, l); err != nil {
		slog.WarnContext(ctx, "live: publish", "err", err)
	}
}

// publishTails writes the newest items of an analyzer for the live tails of
// Main, within one interval.
func (a *proc) publishTails(id storage.Identity, maxSize config.ByteSize, every time.Duration) {
	ctx, cancel := context.WithTimeout(context.Background(), every)
	defer cancel()
	tails, err := a.caps.RecentTails(int64(maxSize))
	if err == nil {
		err = a.dist.recent.Publish(ctx, id, tails)
	}
	if err != nil {
		slog.WarnContext(ctx, "live tails: publish", "err", err)
	}
}

// closeStatus writes the last snapshot, with the state stopped.
func (d *distributed) closeStatus(ctx context.Context) {
	if d.status == nil {
		return
	}
	close(d.status.stop)
	<-d.status.done
	if d.status.role != config.RoleMain {
		// Main stops to show the traffic of this process at once.
		if err := d.live.Remove(ctx, d.status.instance); err != nil {
			slog.WarnContext(ctx, "live: remove", "err", err)
		}
	}
	if d.status.role == config.RoleAnalyzer {
		if err := d.recent.Remove(ctx, d.status.instance); err != nil {
			slog.WarnContext(ctx, "live tails: remove", "err", err)
		}
	}
	if err := d.status.pub.Close(ctx); err != nil {
		slog.WarnContext(ctx, "status: last snapshot", "err", err)
	}
}
