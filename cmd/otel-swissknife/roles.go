package main

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"time"

	"github.com/eenchev/otel-swissknife/internal/analyzer"
	"github.com/eenchev/otel-swissknife/internal/api"
	"github.com/eenchev/otel-swissknife/internal/app"
	"github.com/eenchev/otel-swissknife/internal/archive"
	"github.com/eenchev/otel-swissknife/internal/cluster"
	"github.com/eenchev/otel-swissknife/internal/config"
	"github.com/eenchev/otel-swissknife/internal/findstore"
	"github.com/eenchev/otel-swissknife/internal/flow"
	"github.com/eenchev/otel-swissknife/internal/ingest"
	"github.com/eenchev/otel-swissknife/internal/kafkalog"
	"github.com/eenchev/otel-swissknife/internal/leader"
	"github.com/eenchev/otel-swissknife/internal/objstore"
	"github.com/eenchev/otel-swissknife/internal/pipeline"
	"github.com/eenchev/otel-swissknife/internal/registry"
	"github.com/eenchev/otel-swissknife/internal/storage"
)

// eventWriter writes the events of an ingestor to the durable log: the
// segments of the shared storage or Kafka.
type eventWriter interface {
	ingest.Appender
	ingest.DeliveryAppender
	Progress(ctx context.Context) ([]archive.Progress, error)
	WriterStats() *archive.WriterStats
	Close(ctx context.Context)
}

// distributed is what the distributed roles add: the shared storage, the
// ingress archive and, for an ingestor, its writer (docs/roles.md).
type distributed struct {
	store   objstore.Store
	archive *archive.Archive
	writer  eventWriter
	// log is the Kafka log (nil without kafka_log).
	log *kafkalog.Log
	// progress is the backlog of writer. Only the status loop uses it.
	progress []archive.Progress
	// deliveries sends the answers of the destinations of an ingestor to
	// the analyzers.
	deliveries *ingest.Deliveries
	// status publishes the status of the process; view is Main's view
	// of the cluster (nil in the other roles).
	status *status
	view   *cluster.View
	// cats is the shared capture catalog: Main writes it, the analyzers
	// apply it.
	cats *cluster.Catalogs
	// rev is the catalog revision written (Main) or applied (analyzer);
	// syncErr is the last error of the sync. Only the status loop
	// changes them after the start.
	rev     uint64
	syncErr string
	// remote sends the requests of Main through an ingestor (Main only).
	remote *cluster.Remote
	// desired keeps the desired settings of the ingestors; applier
	// applies them in an ingestor (nil in the other roles, and with
	// cluster.settings.enabled: false).
	desired *cluster.DesiredStore
	applier *cluster.Applier
	// preflight keeps the candidates of the cluster-wide settings: Main
	// writes them, each ingestor checks them.
	preflight *cluster.PreflightStore
	// anDesired and anPreflight are the same for the detector settings of
	// the analyzers.
	anDesired   *cluster.DesiredStore
	anPreflight *cluster.PreflightStore
	// live keeps the traffic records of the ingestors: an ingestor writes
	// its own, liveView is Main's view of them.
	live     *cluster.LiveStore
	liveView *cluster.LiveView
	// history is Main's view of the stats histories; cleaner removes the
	// history of an ingestor or an analyzer when Main tells it.
	history *cluster.History
	cleaner *cluster.HistoryCleaner
	// recent keeps the newest items of the analyzers, for the live tails
	// of Main.
	recent *cluster.RecentStore
	// analyzer runs until stop; done closes when it gave up its leases.
	analyzer *analyzer.Analyzer
	// findings keeps the findings of the partitions of an analyzer.
	findings *findstore.Store
	stop     context.CancelFunc
	done     chan struct{}
	// cmdStop and cmdDone are the same for the command runner.
	cmdStop context.CancelFunc
	cmdDone chan struct{}
}

// openTimeout limits the first contact with the shared storage.
const openTimeout = 30 * time.Second

// openStore opens the shared storage of c, with its client-side
// encryption when a key is set.
func openStore(c *config.SharedStorage) (objstore.Store, error) {
	ci, err := c.Cipher()
	if err != nil {
		return nil, err
	}
	var st objstore.Store
	if c.Type == "s3" {
		st, err = objstore.NewS3(*c.S3, "")
	} else {
		st, err = objstore.NewFile(c.Dir)
	}
	if err != nil {
		return nil, err
	}
	st = objstore.Meter(st)
	if ci == nil {
		return st, nil
	}
	return objstore.Seal(st, ci), nil
}

// startRole opens the shared storage of a distributed role. The ingestor
// gets the archive writer, and its boundary goes on the receivers before
// they start; the other roles do not receive telemetry.
func (a *proc) startRole(cfg *config.Config, id storage.Identity, st objstore.Store) error {
	role := cfg.Role
	if !cfg.Distributed() {
		return nil
	}
	if role != config.RoleIngestor {
		a.recv.SetOff("the " + role + " role does not receive telemetry")
	}
	ctx, cancel := context.WithTimeout(context.Background(), openTimeout)
	defer cancel()
	ar, err := archive.Open(ctx, st, id.Tenant, cfg.SharedStorage.Partitions)
	if err != nil {
		return fmt.Errorf("shared_storage: %w", err)
	}
	a.dist.archive, a.dist.store = ar, st
	if err := a.dist.openLog(ctx, cfg); err != nil {
		return err
	}
	cmds, err := a.dist.openStores(st, id.Tenant)
	if err != nil {
		return err
	}
	slog.Info("shared storage open", "role", role, "type", cfg.SharedStorage.Type, "partitions", ar.Partitions(),
		"tenant_id", id.Tenant, "encrypted", cfg.SharedStorage.Encryption.Key != "")
	warnOneHost(cfg)
	switch role {
	case config.RoleAnalyzer:
		// The captures are in place before the first event.
		if err := a.applyCatalog(ctx); err != nil {
			return err
		}
		reg, err := registry.NewRegistry(st, id.Tenant)
		if err != nil {
			return err
		}
		peers := liveAnalyzers(reg, id.Ingestor)
		if err := a.startAnalyzer(cfg.Analyzer, cfg.Cluster.SettleTime.D(), id, peers); err != nil {
			return err
		}
		a.startSettings(&cfg.Cluster, id, a.dist.anDesired, a.dist.anPreflight)
		a.startCommands(cmds, id, &cfg.Cluster, cluster.KindReload)
	case config.RoleMain:
		if a.term != nil {
			cmds.Epoch = a.term.el.Stats().Epoch
		}
		a.dist.remote = &cluster.Remote{C: cmds, Poll: commandWait, Settle: cfg.Cluster.SettleTime.D()}
		return a.startView(cfg, id)
	case config.RoleIngestor:
		return a.startIngestor(cfg, id, cmds)
	}
	return nil
}

// startIngestor puts the writer of the log behind the receivers.
func (a *proc) startIngestor(cfg *config.Config, id storage.Identity, cmds *cluster.Commands) error {
	in := cfg.Ingest
	w, err := a.dist.newWriter(in, archive.Instance{ID: id.Ingestor, Boot: id.Boot})
	if err != nil {
		return err
	}
	a.dist.writer = w
	b := ingest.NewBoundary(w, in.RawOn(), in.Timeout.D())
	a.recv.SetBoundary(b)
	// The loads and replays of Main get at most a quarter of the writer.
	a.pipe.SetBoundary(b, int64(in.MaxPending)/4)
	a.dist.deliveries = ingest.NewDeliveries(w, in.ResultsInterval.D())
	a.pipe.SetDeliveries(a.dist.deliveries)
	b.SetDeliveries(a.dist.deliveries)
	a.startCommands(cmds, id, &cfg.Cluster)
	a.startSettings(&cfg.Cluster, id, a.dist.desired, a.dist.preflight)
	return nil
}

// openLog opens the Kafka log when kafka_log is set, and checks that all
// roles use the same log.
func (d *distributed) openLog(ctx context.Context, cfg *config.Config) error {
	topic := ""
	if k := cfg.KafkaLog; k != nil {
		ci, err := cfg.SharedStorage.Cipher()
		if err != nil {
			return fmt.Errorf("shared_storage: %w", err)
		}
		var c objstore.Cipher // a nil *storage.Cipher is not a nil Cipher
		if ci != nil {
			c = ci
		}
		if d.log, err = kafkalog.Open(ctx, k, d.archive.Partitions(), c); err != nil {
			return err
		}
		topic = k.Topic
	}
	if err := d.archive.CheckLog(ctx, topic); err != nil {
		return fmt.Errorf("kafka_log: %w", err)
	}
	if topic != "" {
		slog.InfoContext(ctx, "kafka log open", "topic", topic)
	}
	return nil
}

// newWriter makes the writer of an ingestor for the log of the setup.
func (d *distributed) newWriter(in config.Ingest, id archive.Instance) (eventWriter, error) {
	if d.log != nil {
		return d.log.NewWriter(d.archive, id, kafkalog.WriterConfig{
			MaxPendingBytes: int(in.MaxPending), MaxEventBytes: int(in.MaxEventSize),
		})
	}
	return d.archive.NewWriter(id, archive.WriterConfig{
		MaxSegmentBytes: int(in.Segment.MaxSize), MaxSegmentEvents: in.Segment.MaxEvents,
		MaxSegmentAge: in.Segment.MaxAge.D(), MaxPendingBytes: int(in.MaxPending), MaxEventBytes: int(in.MaxEventSize),
	})
}

// startSettings applies the desired settings of Main in an ingestor or an
// analyzer, and checks the candidates of the preflight.
func (a *proc) startSettings(c *config.Cluster, id storage.Identity, d *cluster.DesiredStore,
	pf *cluster.PreflightStore,
) {
	if c.Settings.Disabled {
		return
	}
	a.dist.applier = &cluster.Applier{Store: d, Instance: id.Ingestor, Apply: a.applyDesired}
	v := &cluster.Validator{
		Store: pf, Desired: d, Instance: id.Ingestor, Boot: id.Boot, AppVersion: version, Check: a.checkDesired,
	}
	// The validator runs for the life of the process; it reads only the
	// preflight namespace, never the traffic path.
	go v.Run(context.Background(), c.Commands.PollInterval.D())
}

// checkDesired checks the desired settings of a preflight, without
// applying them.
func (a *proc) checkDesired(clusterWide, own config.DesiredSettings) (string, error) {
	s := a.ready.Load()
	if s == nil {
		return "", cluster.ErrStarting
	}
	return s.CheckDesired(clusterWide, own)
}

// applyDesired applies the desired settings of Main.
func (a *proc) applyDesired(clusterWide, own config.DesiredSettings) error {
	s := a.ready.Load()
	if s == nil {
		return cluster.ErrStarting
	}
	return s.ApplyDesired(clusterWide, own)
}

// warnOneHost warns that a folder works as shared storage only when all
// processes see it: on one host, or on one shared volume.
func warnOneHost(cfg *config.Config) {
	const why = "all processes of the setup must see the same folder (one host or one shared volume)"
	if cfg.SharedStorage.Type == "file" {
		slog.Warn("shared_storage: type file: "+why, "dir", cfg.SharedStorage.Dir)
	}
}

// waitDone waits until done closes or ctx ends.
func waitDone(ctx context.Context, done <-chan struct{}) {
	select {
	case <-done:
	case <-ctx.Done():
	}
}

// commandWait is how often Main reads the result of a command.
const commandWait = 200 * time.Millisecond

// startCommands runs the commands of Main (docs/cluster.md): all kinds in
// an ingestor, which sends each request to its own destinations, and only
// these kinds in an analyzer.
func (a *proc) startCommands(c *cluster.Commands, id storage.Identity, cl *config.Cluster, only ...string) {
	if cl.Commands.Disabled {
		return
	}
	r := &cluster.Runner{
		C: c, Ingestor: id.Ingestor, Boot: id.Boot, Exec: app.NewExecutor(a.ready.Load),
		Poll: cl.Commands.PollInterval.D(), Only: only,
		LeaseTTL: cluster.RunLease(cl.StatusInterval.D()),
		LeaderEpoch: func(ctx context.Context) (uint64, error) {
			return leader.Epoch(ctx, a.dist.store, id.Tenant, config.RoleMain)
		},
	}
	ctx, cancel := context.WithCancel(context.Background())
	a.dist.cmdStop, a.dist.cmdDone = cancel, make(chan struct{})
	go func() {
		defer close(a.dist.cmdDone)
		r.Run(ctx)
	}()
}

// results is the analyzer's handler: the pipeline inspects and captures
// each event, the detector set of its partition finds the problems, and
// the capture store and the findings store keep the results.
type results struct {
	a    *proc
	sets *findstore.Store
}

func (r results) Handle(ev *ingest.Event, w analyzer.Work) error {
	return r.a.pipe.HandleEvent(ev, pipeline.EventOptions{
		Detectors: r.sets.Detectors(w.Partition), NoDetect: !w.Detect, NoCapture: w.Captured,
	})
}

func (r results) Deliver(ds []flow.Delivery, seen func(eventID string) bool) {
	r.a.caps.Deliver(ds, seen)
}

func (r results) Sync() error { return r.a.caps.Save() }

// rareLook is after how many polls the analyzer looks again for new
// ingestors, free leases and segments of quiet streams.
const rareLook = 10

// startAnalyzer starts the processing of the archive (docs/analyzer.md).
func (a *proc) startAnalyzer(
	c config.Analyzer, settle time.Duration, id storage.Identity, peers func(context.Context) (int, error),
) error {
	d := &a.dist
	sets, err := findstore.New(d.store, id.Tenant, a.pipe, d.archive.Partitions())
	if err != nil {
		return err
	}
	d.findings = sets
	self := archive.Instance{ID: id.Ingestor, Boot: id.Boot}
	var reader *kafkalog.Reader
	if d.log != nil {
		if reader, err = d.log.NewReader(); err != nil {
			return err
		}
	}
	d.analyzer = analyzer.New(d.archive, self, results{a, sets}, analyzer.Config{
		LeaseTTL: c.LeaseTTL.D(), Poll: c.PollInterval.D(), Batch: c.BatchSegments, Parallel: c.ReadParallelism,
		MaxPartitions: c.MaxPartitions, Peers: peers, Settle: settle, Dedup: c.DedupWindow,
		CommitEvery:  c.CheckpointInterval.D(),
		Rare:         rareLook * c.PollInterval.D(),
		CompactEvery: c.Compaction.Interval.D(), NoCompact: bool(c.Compaction.Disabled), MaxAge: c.Retention.MaxAge.D(),
		Compact:         archive.CompactLimits{MaxBytes: int64(c.Compaction.MaxSize), MaxSegments: c.Compaction.MaxSegments},
		CompactParallel: c.Compaction.Parallelism,
		Results:         sets,
		Log:             reader, LogTopic: d.log, ArchiveEvery: c.Compaction.Interval.D(),
	})
	ctx, cancel := context.WithCancel(context.Background())
	d.stop, d.done = cancel, make(chan struct{})
	go func() {
		defer close(d.done)
		d.analyzer.Run(ctx)
	}()
	slog.Info("analyzer started", "partitions", d.archive.Partitions(), "max_partitions", c.MaxPartitions,
		"lease_ttl", c.LeaseTTL.D(), "settle_time", settle)
	return nil
}

// liveAnalyzers counts the analyzers whose status is current, and this
// one (self) also before its first status shows: the analyzers then share
// the partitions of the ones that are gone.
func liveAnalyzers(reg *registry.Registry, self string) func(context.Context) (int, error) {
	return func(ctx context.Context) (int, error) {
		es, _, err := reg.LoadRole(ctx, registry.RoleAnalyzer, time.Now())
		if err != nil {
			return 0, err
		}
		n, seen := 0, false
		for _, e := range es {
			if e.Health == registry.HealthUp && !e.Older {
				n++
				seen = seen || e.Instance == self
			}
		}
		if !seen {
			n++
		}
		return n, nil
	}
}

// analyzerStats are the counters of the analyzer; nil in other roles.
func (d *distributed) analyzerStats() *analyzer.Stats {
	if d.analyzer == nil {
		return nil
	}
	return &d.analyzer.Stats
}

// writerStats are the counters of the ingestor's writer; nil otherwise.
func (d *distributed) writerStats() *archive.WriterStats {
	if d.writer == nil {
		return nil
	}
	return d.writer.WriterStats()
}

// stopWork stops the command runner of an ingestor, or the analyzer: it
// saves its results, moves its checkpoints and gives up its leases.
func (d *distributed) stopWork(ctx context.Context) {
	if d.cmdStop != nil {
		d.cmdStop()
		waitDone(ctx, d.cmdDone)
	}
	if d.stop != nil {
		d.stop()
		waitDone(ctx, d.done)
	}
}

// closeRole writes the last delivery results of the ingestor and commits
// its open segments, and writes the last status. The receivers and the
// destinations are closed, thus no new events and results arrive.
func (d *distributed) closeRole(ctx context.Context) {
	if d.writer != nil {
		d.deliveries.Close(ctx)
		d.writer.Close(ctx)
	}
	d.closeStatus(ctx)
	if d.log != nil {
		d.log.Close()
	}
}

// startOps serves /livez, /readyz and the metrics on
// telemetry.metrics.prometheus.listen, when it is set.
func (a *proc) startOps(cfg *config.Config) error {
	p := cfg.Telemetry.Metrics.Prometheus
	if p.Disabled {
		p.Path = ""
	}
	var err error
	a.ops, err = serveOps(p, a.core.OpsHandler(p.Path))
	return err
}

// serveOps serves handler on the separate metrics listener; nil when
// listen is empty.
func serveOps(p config.Prometheus, handler http.Handler) (*http.Server, error) {
	if p.Listen == "" {
		return nil, nil //nolint:nilnil // nil: no separate listener
	}
	ln, err := (&net.ListenConfig{}).Listen(context.Background(), "tcp", p.Listen)
	if err != nil {
		return nil, fmt.Errorf("telemetry.metrics.prometheus.listen: %w", err)
	}
	if p.TLS != nil {
		tc, err := p.TLS.ServerConfig()
		if err != nil {
			_ = ln.Close()
			return nil, fmt.Errorf("telemetry.metrics.prometheus.tls: %w", err)
		}
		ln = tls.NewListener(ln, tc)
	}
	srv := &http.Server{Handler: handler, ReadHeaderTimeout: 10 * time.Second}
	go func() {
		if err := srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			slog.Error("metrics server", "err", err)
		}
	}()
	slog.Info("metrics listener started", "address", ln.Addr().String(), "path", p.Path,
		"tls", p.TLS != nil, "auth", p.Auth != nil)
	return srv, nil
}

// mainSettings sets the desired settings and preflight stores of the
// ingestors and the analyzers in the API of Main; they stay nil in the
// other roles.
func (d *distributed) mainSettings(cfg *config.Config, s *api.Server) {
	if cfg.Role != config.RoleMain {
		return
	}
	s.Desired, s.Preflight, s.AnalyzerDesired, s.AnalyzerPreflight = d.desired, d.preflight, d.anDesired, d.anPreflight
}

// openStores opens the catalog, live and desired settings stores, and
// returns the commands.
func (d *distributed) openStores(st objstore.Store, tenant string) (*cluster.Commands, error) {
	var err error
	if d.cats, err = cluster.NewCatalogs(st, tenant); err != nil {
		return nil, err
	}
	if d.live, err = cluster.NewLiveStore(st, tenant); err != nil {
		return nil, err
	}
	if d.recent, err = cluster.NewRecentStore(st, tenant); err != nil {
		return nil, err
	}
	if d.desired, err = cluster.NewDesiredStore(st, tenant, config.RoleIngestor); err != nil {
		return nil, err
	}
	if d.preflight, err = cluster.NewPreflightStore(st, tenant, config.RoleIngestor); err != nil {
		return nil, err
	}
	if d.anDesired, err = cluster.NewDesiredStore(st, tenant, config.RoleAnalyzer); err != nil {
		return nil, err
	}
	if d.anPreflight, err = cluster.NewPreflightStore(st, tenant, config.RoleAnalyzer); err != nil {
		return nil, err
	}
	return cluster.NewCommands(st, tenant)
}
