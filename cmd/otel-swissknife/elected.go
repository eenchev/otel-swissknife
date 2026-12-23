package main

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/eenchev/otel-swissknife/internal/app"
	"github.com/eenchev/otel-swissknife/internal/auth"
	"github.com/eenchev/otel-swissknife/internal/cluster"
	"github.com/eenchev/otel-swissknife/internal/config"
	"github.com/eenchev/otel-swissknife/internal/leader"
	"github.com/eenchev/otel-swissknife/internal/lint"
	"github.com/eenchev/otel-swissknife/internal/objstore"
	"github.com/eenchev/otel-swissknife/internal/registry"
	"github.com/eenchev/otel-swissknife/internal/selftel"
	"github.com/eenchev/otel-swissknife/internal/storage"
)

// term is the time in which this replica of Main leads
// (docs/high-availability.md).
type term struct {
	el *leader.Elector
	id storage.Identity
	// takeOver stops the standby: its addresses are free after it.
	takeOver func()
	// standby answers in place of the UI when the lease is lost.
	standby http.Handler
}

// guard serves next only while this replica leads. The lease can end while
// the servers of the leader still run.
func (t *term) guard(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !t.el.Leading() {
			t.standby.ServeHTTP(w, r)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// leads tells whether this process does the work of its role: false only
// for a Main that lost the leader election.
func (a *proc) leads() bool { return a.term == nil || a.term.el.Leading() }

// runElected runs Main with leader_election: it is a standby until it
// leads, and again after it lost the lease. Each term is a complete new
// start of Main, which reads its state from the shared storage.
func runElected(ctx context.Context, cfg *config.Config, f *flags, val *lint.Validator, live *selftel.Live) error {
	// A standby has nothing to reload; without this, SIGHUP stops it.
	signal.Notify(make(chan os.Signal, 1), syscall.SIGHUP)
	st, err := openStorage(cfg)
	if err != nil {
		return err
	}
	id, err := newIdentity(cfg)
	if err != nil {
		return err
	}
	live.Identify(selftel.Process{Role: cfg.Role, Instance: id.Ingestor})
	c := cfg.Cluster.LeaderElection
	el, err := leader.New(st, id.Tenant, config.RoleMain, id.Ingestor, id.Boot, leader.Timing{
		Interval: c.CheckInterval.D(), Timeout: c.CheckTimeout.D(), Threshold: c.FailureThreshold,
	})
	if err != nil {
		return err
	}
	el.Pod = os.Getenv("POD_UID")
	var label *leader.PodLabel
	if c.PodLabel != "" {
		if label, err = leader.NewPodLabel(c.PodLabel, leader.ServiceAccountDir); err != nil {
			return err
		}
		go label.Run(ctx)
	}
	for ctx.Err() == nil {
		label.Set(false)
		sb, err := startStandby(cfg, live, st, id, el) //nolint:contextcheck // a start and a stop have their own time limits
		if err != nil {
			return err
		}
		slog.InfoContext(ctx, "leader election: standby", "check_interval", c.CheckInterval.D(),
			"failure_threshold", c.FailureThreshold)
		if el.Acquire(ctx) != nil { // the process stops
			sb.stop()  //nolint:contextcheck // a start and a stop have their own time limits
			return nil //nolint:nilerr // the end of ctx is the normal end
		}
		slog.InfoContext(ctx, "leader election: this Main leads", "epoch", el.Stats().Epoch)
		// The file can have changed since the start of the standby.
		if next, err := config.LoadWith(f.config, f.configFlags()); err != nil {
			slog.ErrorContext(ctx, "the config file is not good; the last good config stays", "err", err)
		} else if next.Cluster.LeaderElection.Enabled {
			cfg = next
		}
		t := &term{el: el, id: id, takeOver: sb.stop, standby: sb.ui}
		if err := lead(ctx, cfg, f, val, live, t, label); err != nil {
			return err
		}
	}
	return nil
}

// lead runs Main until ctx ends or the lease is lost.
func lead(
	ctx context.Context, cfg *config.Config, f *flags, val *lint.Validator, live *selftel.Live, t *term,
	label *leader.PodLabel,
) error {
	ctx, lost := context.WithCancel(ctx)
	defer lost()
	// The renewal goes on until the work is done, also after a signal.
	holding, done := context.WithCancel(context.WithoutCancel(ctx))
	held := make(chan struct{})
	go func() {
		defer close(held)
		if err := t.el.Hold(holding); err != nil {
			slog.ErrorContext(holding, "leader election: this Main does not lead any more", "err", err)
			lost()
		}
	}()
	a, err := start(cfg, f, val, live, t) //nolint:contextcheck // a start and a stop have their own time limits
	if err == nil {
		label.Set(true)
		a.serve(ctx, cfg)
		label.Set(false)
		a.shutdown() //nolint:contextcheck // a start and a stop have their own time limits
	}
	done()
	<-held
	rctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	if rerr := t.el.Release(rctx); rerr != nil {
		slog.WarnContext(rctx, "leader election: the release of the lease", "err", rerr)
	}
	return err
}

// standby is a Main that does not lead: a page in place of the UI, a few
// metrics and its status in the registry.
type standby struct {
	// ui is the handler of the UI address.
	ui      http.Handler
	servers []*http.Server
	pub     *registry.Publisher
	export  context.CancelFunc
	done    chan struct{}
}

func startStandby(
	cfg *config.Config, live *selftel.Live, st objstore.Store, id storage.Identity, el *leader.Elector,
) (*standby, error) {
	p := cfg.Telemetry.Metrics.Prometheus
	guard, err := auth.Metrics(p)
	if err != nil {
		return nil, err
	}
	metrics := func() []*selftel.Family {
		return selftel.StandbyFamilies(version, revision, el.Stats(), cfg.Telemetry.Metrics.SelfMetrics)
	}
	h := &app.Standby{Page: cfg.Cluster.LeaderElection.Standby, Metrics: metrics, GuardMetrics: guard}
	path := p.Path
	if p.Disabled {
		path = ""
	}
	uiPath := path
	if p.Listen != "" {
		uiPath = ""
	}
	s := &standby{ui: h.UI(uiPath), done: make(chan struct{})}
	ui, err := serveUI(cfg, s.ui)
	if err != nil {
		return nil, err
	}
	s.servers = append(s.servers, ui)
	ops, err := serveOps(p, h.Ops(path))
	if err == nil && ops != nil {
		s.servers = append(s.servers, ops)
	}
	if err == nil {
		s.pub, err = publishStandby(cfg, st, id)
	}
	if err != nil {
		s.close()
		return nil, err
	}
	ctx, cancel := context.WithCancel(context.Background())
	s.export = cancel
	go func() {
		defer close(s.done)
		selftel.ExportMetrics(ctx, live, metrics, version)
	}()
	return s, nil
}

// publishStandby puts the standby in the registry: Main shows it on the
// Cluster page.
func publishStandby(cfg *config.Config, st objstore.Store, id storage.Identity) (*registry.Publisher, error) {
	details, err := json.Marshal(cluster.Details{Main: &cluster.MainDetails{Standby: true}})
	if err != nil {
		return nil, err
	}
	return registry.NewPublisher(st, registry.Status{
		Tenant: id.Tenant, Instance: id.Ingestor, Role: cfg.Role, Boot: id.Boot, AppVersion: version,
		Revision: revision, Started: time.Now().UTC(), Live: true, Ready: true, State: registry.StateReady,
		SelfMetrics: groupsOn(cfg.Telemetry.Metrics.SelfMetrics, true), Details: details,
	}, cfg.Cluster.StatusInterval.D())
}

func (s *standby) close() {
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	for _, srv := range s.servers {
		if errors.Is(srv.Shutdown(ctx), context.DeadlineExceeded) {
			_ = srv.Close()
		}
	}
}

// stop ends the standby. Its last status is "stopped"; the leader, which
// has the same identity, writes its own one next.
func (s *standby) stop() {
	s.close()
	s.export()
	<-s.done
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := s.pub.Close(ctx); err != nil {
		slog.WarnContext(ctx, "status: last snapshot", "err", err)
	}
}
