package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"time"

	"github.com/eenchev/otel-swissknife/internal/findstore"

	"github.com/eenchev/otel-swissknife/internal/app"
	"github.com/eenchev/otel-swissknife/internal/capture"
	"github.com/eenchev/otel-swissknife/internal/cluster"
	"github.com/eenchev/otel-swissknife/internal/config"
	"github.com/eenchev/otel-swissknife/internal/opstat"
	"github.com/eenchev/otel-swissknife/internal/registry"
	"github.com/eenchev/otel-swissknife/internal/storage"
)

// processStart is the start of the process, before it counts anything:
// Main tells from it whether all counts of a boot are after a reset.
var processStart = time.Now().UTC()

// status publishes the status snapshot of a distributed process to the
// registry, and gives Main its view of the cluster (docs/cluster.md).
type status struct {
	pub  *registry.Publisher
	stop chan struct{}
	done chan struct{}
	// errs is the last error count: more errors make the state degraded.
	errs uint64
	// instance is the id of the process; role is its role.
	instance, role string
}

// startView gives Main its view of the cluster, before the API starts.
func (a *proc) startView(cfg *config.Config, id storage.Identity) error {
	reg, err := registry.NewRegistry(a.dist.store, id.Tenant)
	if err != nil {
		return err
	}
	every := cfg.SharedStorage.StatusInterval.D()
	a.dist.view = cluster.NewView(reg, a.dist.archive, min(every, 10*time.Second))
	a.dist.remote.View = a.dist.view
	a.dist.liveView = cluster.NewLiveView(a.dist.live, min(every, 5*time.Second), 3*every)
	if a.dist.liveView.Resets, err = cluster.NewResetStore(a.dist.store, id.Tenant); err != nil {
		return err
	}
	a.dist.liveView.History = a.dist.history
	if a.dist.liveView.Durable, err = findstore.NewReader(a.dist.store, a.dist.archive, id.Tenant); err != nil {
		return err
	}
	a.dist.liveView.Durable.StaleAfter = max(2*time.Minute, 3*every)
	a.dist.liveView.Durable.Backlogs = a.dist.view.Backlogs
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
	if role != config.RoleMain && a.hist != nil {
		rs, err := cluster.NewResetStore(st, id.Tenant)
		if err != nil {
			return err
		}
		a.dist.cleaner = &cluster.HistoryCleaner{Resets: rs, Role: role, Instance: id.Ingestor, Clear: a.hist.Clear}
	}
	s := &status{pub: pub, stop: make(chan struct{}), done: make(chan struct{}), instance: id.Ingestor, role: role}
	a.dist.status = s
	go func() {
		defer close(s.done)
		t := time.NewTicker(every)
		defer t.Stop()
		for {
			a.step(role, id, cfg.Analyzer.Tail.MaxSize, every)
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

// step runs the tasks of a role once, each within one interval. A task
// that fails runs again at the next step.
func (a *proc) step(role string, id storage.Identity, tail config.ByteSize, every time.Duration) {
	task := func(name string, fn func(context.Context) error) {
		ctx, cancel := context.WithTimeout(context.Background(), every)
		defer cancel()
		if err := opstat.Task(ctx, name, func() error { return fn(ctx) }); err != nil {
			slog.WarnContext(ctx, "task failed", "task", name, "err", err)
		}
	}
	if role == config.RoleMain {
		if !a.leads() {
			return // the new leader does this work
		}
		task("capture_catalog", a.publishCatalog)
		task("service_attributes", a.followAttributes)
		task("replay_leases", a.renewReplays)
		return
	}
	if role == config.RoleAnalyzer {
		task("capture_catalog", a.applyCatalog)
	}
	if a.dist.applier != nil {
		task("settings", func(ctx context.Context) error { return a.dist.applier.Step(ctx, time.Now()) })
	}
	if a.dist.cleaner != nil {
		task("stats_history", a.dist.cleaner.Step) // before the live record, which has the steps in progress
	}
	if a.dist.writer != nil {
		task("backlog", a.readProgress)
	}
	task("live_record", func(ctx context.Context) error { return a.publishLive(ctx, role, id) })
	if role == config.RoleAnalyzer {
		task("live_tails", func(ctx context.Context) error { return a.publishTails(ctx, id, tail) })
	}
}

// readProgress reads the backlog of an ingestor for its next status: Main
// then does not read it for each ingestor and partition.
func (a *proc) readProgress(ctx context.Context) error {
	ps, err := a.dist.writer.Progress(ctx)
	a.dist.progress = ps
	return err
}

// groupsOn are the self-metrics groups of a process for its status. Without
// an election, the status does not name the group of the election.
func groupsOn(c config.SelfMetrics, elected bool) map[string]bool {
	out := c.Resolved()
	if !elected {
		delete(out, config.GroupLeaderElection)
	}
	return out
}

// snapshot is the status of the process now.
func (a *proc) snapshot(role string, s *status) registry.Status {
	out := registry.Status{Live: true, Ready: true, State: registry.StateReady}
	if a.core != nil && a.core.SelfMetrics != nil {
		out.SelfMetrics = groupsOn(a.core.SelfMetrics.Get(), a.term != nil)
	}
	var d cluster.Details
	var errs uint64
	switch role {
	case config.RoleMain:
		d.Main = &cluster.MainDetails{DefinitionsRevision: a.dist.rev, Captures: len(a.caps.Definitions())}
		if a.term != nil {
			d.Main.LeaderEpoch = a.term.el.Stats().Epoch
		}
	case config.RoleIngestor:
		d.Ingestor = cluster.IngestorOf(a.recv.Status(), a.fwd.List(), a.dist.writerStats())
		d.Ingestor.Progress = &a.dist.progress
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

// publishCatalog publishes the capture catalog of Main.
func (a *proc) publishCatalog(ctx context.Context) error {
	rev, err := a.dist.cats.Publish(ctx, a.caps.Shared(), time.Now())
	if err != nil {
		return err
	}
	a.dist.rev = rev
	return nil
}

// lastCatalog publishes the captures that Main got since the last status
// interval, so that the next Main has them. The status loop is over.
func (a *proc) lastCatalog(ctx context.Context) {
	if !a.leads() {
		return
	}
	if err := a.publishCatalog(ctx); err != nil {
		slog.WarnContext(ctx, "capture catalog: last publish", "err", err)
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

// followAttributes gives Main the service attributes that it published for
// the ingestors, else the ones of its config: Main names the services as
// the other roles do, also after a restart.
func (a *proc) followAttributes(ctx context.Context) error {
	d, _, err := a.dist.desired.Read(ctx, "")
	if err != nil {
		return err
	}
	a.core.FollowAttributes(d.Settings.ServiceAttributes)
	return nil
}

// renewReplays renews the lease of the replays that repeat until stopped,
// while an ingestor shows one: also the ones from before a restart of Main.
func (a *proc) renewReplays(ctx context.Context) error {
	lives, err := a.dist.liveView.Get(ctx, time.Now())
	if err != nil || !app.EndlessReplay(lives) {
		return err
	}
	return a.dist.remote.C.RenewRuns(ctx, time.Now())
}

// publishLive writes the live record of an ingestor (its traffic and
// pipeline map) or of an analyzer (its findings and captures): Main shows
// them merged, and exports their metrics.
func (a *proc) publishLive(ctx context.Context, role string, id storage.Identity) error {
	var l *cluster.Live
	if role == config.RoleIngestor {
		l = cluster.IngestorLive(a.pipe, time.Now())
		l.Pipeline = a.core.PipelineParts()
		if a.hist != nil {
			l.History = a.hist.Progress(time.Now())
		}
	} else {
		l = cluster.AnalyzerLive(a.pipe, time.Now())
		// Main reads the committed findings of the partitions.
		l.Findings = l.Findings.OnlyLive()
	}
	b, yerr := a.core.ConfigYAML()
	l.Config = string(b)
	l.Instance, l.Boot, l.Started = id.Ingestor, id.Boot, processStart
	return errors.Join(yerr, a.dist.live.Publish(ctx, l))
}

// publishTails writes the newest items of an analyzer for the live tails of
// Main.
func (a *proc) publishTails(ctx context.Context, id storage.Identity, maxSize config.ByteSize) error {
	tails, err := a.caps.RecentTails(int64(maxSize))
	if err != nil {
		return err
	}
	return a.dist.recent.Publish(ctx, id, tails)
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
