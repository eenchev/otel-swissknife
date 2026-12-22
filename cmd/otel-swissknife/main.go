// Command otel-swissknife is an OTLP troubleshooting proxy: point exporters
// at it, it forwards to one or more backends and shows what passes in a
// web UI.
package main

import (
	"context"
	"crypto/tls"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/eenchev/otel-swissknife/internal/api"
	"github.com/eenchev/otel-swissknife/internal/app"
	"github.com/eenchev/otel-swissknife/internal/auth"
	"github.com/eenchev/otel-swissknife/internal/caller"
	"github.com/eenchev/otel-swissknife/internal/capture"
	"github.com/eenchev/otel-swissknife/internal/cluster"
	"github.com/eenchev/otel-swissknife/internal/compose"
	"github.com/eenchev/otel-swissknife/internal/config"
	"github.com/eenchev/otel-swissknife/internal/contract"
	"github.com/eenchev/otel-swissknife/internal/forwarder"
	"github.com/eenchev/otel-swissknife/internal/history"
	"github.com/eenchev/otel-swissknife/internal/lint"
	"github.com/eenchev/otel-swissknife/internal/loadgen"
	"github.com/eenchev/otel-swissknife/internal/memlimit"
	"github.com/eenchev/otel-swissknife/internal/model"
	"github.com/eenchev/otel-swissknife/internal/objstore"
	"github.com/eenchev/otel-swissknife/internal/opamp"
	"github.com/eenchev/otel-swissknife/internal/opampclient"
	"github.com/eenchev/otel-swissknife/internal/otlpgen"
	"github.com/eenchev/otel-swissknife/internal/pipeline"
	"github.com/eenchev/otel-swissknife/internal/receiver"
	"github.com/eenchev/otel-swissknife/internal/replay"
	"github.com/eenchev/otel-swissknife/internal/selftel"
	"github.com/eenchev/otel-swissknife/internal/semconv"
	"github.com/eenchev/otel-swissknife/internal/stats"
	"github.com/eenchev/otel-swissknife/internal/storage"
	"github.com/eenchev/otel-swissknife/internal/ui"
)

// Set at build time with -ldflags "-X main.version=... -X main.revision=...".
var (
	version  = "dev"
	revision = ""
)

type multiFlag []string

func (m *multiFlag) String() string     { return strings.Join(*m, ",") }
func (m *multiFlag) Set(v string) error { *m = append(*m, v); return nil }

func main() {
	if len(os.Args) > 1 {
		switch os.Args[1] {
		case "contract":
			os.Exit(contract.Main(os.Args[2:], os.Stdin, os.Stdout, os.Stderr))
		case "loadgen":
			os.Exit(otlpgen.Main(os.Args[2:], os.Stderr))
		}
	}
	f := parseFlags()
	if err := run(f); err != nil {
		f.fatal(err)
		os.Exit(1)
	}
}

// flags are the command-line overrides; an empty value keeps the config's.
type flags struct {
	config, grpcListen, httpListen, arrowListen, uiListen, mode string
	role, metricsListen                                         string
	dataDir, logLevel, logFormat, metricsPath, opampListen      string
	otelcolValidate                                             string
	otelcolTimeout                                              time.Duration
	version                                                     bool
	arrowMaxStreams                                             int
	forwards                                                    multiFlag
	// logging is set when the logger of the config is in use.
	logging bool
}

// fatal reports the error that stops the process: as a log line in the
// configured format, or as plain text when the config did not load and no
// flag asks for JSON.
func (f *flags) fatal(err error) {
	switch {
	case f.logging:
	case strings.EqualFold(f.logFormat, "json"):
		slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stderr, nil)))
	default:
		fmt.Fprintln(os.Stderr, "otel-swissknife:", err)
		return
	}
	slog.Error("otel-swissknife stopped", "err", err)
}

func parseFlags() *flags {
	f := &flags{}
	flag.StringVar(&f.config, "config", "", "path to the YAML config file")
	flag.StringVar(&f.role, "role", "", "runtime role, over runtime.role of the config: standalone, main, ingestor "+
		"or analyzer")
	flag.StringVar(&f.metricsListen, "metrics-listen", "",
		"separate listener for /metrics, /livez and /readyz (default for the ingestor and analyzer roles 0.0.0.0:9464)")
	flag.StringVar(&f.grpcListen, "grpc-listen", "",
		"OTLP/gRPC listen address (default 0.0.0.0:4317; empty string in config disables)")
	flag.StringVar(&f.httpListen, "http-listen", "", "OTLP/HTTP listen address (default 0.0.0.0:4318)")
	flag.StringVar(&f.arrowListen, "arrow-listen", "",
		"OTel Arrow gRPC listen address (off by default), for example 0.0.0.0:4319")
	flag.IntVar(&f.arrowMaxStreams, "arrow-max-streams", 0,
		"limit of open OTel Arrow streams (default 32; -1 is no limit)")
	flag.StringVar(&f.uiListen, "ui-listen", "", "web UI, API and /metrics listen address (default 127.0.0.1:8080)")
	flag.StringVar(&f.opampListen, "opamp-listen", "", "OpAMP server listen address, such as 0.0.0.0:4320 (default off)")
	flag.StringVar(&f.mode, "response-mode", "", "primary (pass the primary backend's answer back to clients) or async")
	flag.StringVar(&f.dataDir, "data-dir", "", "directory for persisted captures")
	flag.StringVar(&f.logLevel, "log-level", "", "own log level: debug, info, warn or error (default info)")
	flag.StringVar(&f.logFormat, "log-format", "", "own log format: text or json (default text)")
	flag.StringVar(&f.metricsPath, "metrics-path", "", "path of the Prometheus endpoint on the UI port (default /metrics)")
	flag.StringVar(&f.otelcolValidate, "otelcol-validate", "",
		"path of a Collector binary, such as otelcol-contrib: the Collector lint can also run its validate command")
	flag.DurationVar(&f.otelcolTimeout, "otelcol-validate-timeout", 15*time.Second,
		"time limit of one otelcol validate run")
	flag.BoolVar(&f.version, "version", false, "print the version and exit")
	flag.Var(&f.forwards, "forward",
		"destination, repeatable: grpc://host:4317, grpcs://host:4317, http://host:4318, https://host/path or blackhole")
	flag.Parse()
	return f
}

// override sets *dst to v unless v is empty.
func override(dst *string, v string) {
	if v != "" {
		*dst = v
	}
}

// configFlags are the flags that are stronger than the config file, also
// at a reload.
func (f *flags) configFlags() config.Flags { return config.Flags{Role: f.role, Apply: f.apply} }

func (f *flags) apply(cfg *config.Config) error {
	override(&cfg.Receivers.GRPC.Listen, f.grpcListen)
	override(&cfg.Receivers.HTTP.Listen, f.httpListen)
	override(&cfg.Receivers.Arrow.Listen, f.arrowListen)
	if f.arrowMaxStreams != 0 {
		cfg.Receivers.Arrow.MaxStreams = f.arrowMaxStreams
	}
	override(&cfg.UI.Listen, f.uiListen)
	override(&cfg.OpAMP.Listen, f.opampListen)
	override(&cfg.ResponseMode, f.mode)
	override(&cfg.Storage.DataDir, f.dataDir)
	override(&cfg.Telemetry.Logs.Level, f.logLevel)
	override(&cfg.Telemetry.Logs.Format, f.logFormat)
	override(&cfg.Telemetry.Metrics.Prometheus.Path, f.metricsPath)
	override(&cfg.Telemetry.Metrics.Prometheus.Listen, f.metricsListen)
	return cfg.AddForwards(f.forwards)
}

func versionString() string {
	if revision != "" {
		return fmt.Sprintf("otel-swissknife %s (%s)", version, revision)
	}
	return "otel-swissknife " + version
}

func run(f *flags) error {
	if f.version {
		fmt.Println(versionString())
		return nil
	}
	cfg, err := config.LoadWith(f.config, f.configFlags())
	if err != nil {
		return err
	}
	live, err := selftel.NewLive(cfg.Telemetry)
	if err != nil {
		return err
	}
	logger, stopLogs, err := selftel.NewLogger(live, version)
	if err != nil {
		return err
	}
	defer stopLogs()
	slog.SetDefault(logger)
	f.logging = true
	if n := memlimit.Set("/sys/fs/cgroup"); n > 0 {
		slog.Info("memory limit from the container", "go_limit_bytes", n)
	}

	val, err := validator(f)
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if cfg.LeaderElection.Enabled {
		return runElected(ctx, cfg, f, val, live)
	}
	a, err := start(cfg, f, val, live, nil)
	if err != nil {
		return err
	}
	a.serve(ctx, cfg)
	a.shutdown()
	return nil
}

// validator is the otelcol validate runner of the flags; nil when off.
// Only a flag sets the binary: the config file can change from the UI.
// The binary must be an OpenTelemetry Collector.
func validator(f *flags) (*lint.Validator, error) {
	if f.otelcolValidate == "" {
		return nil, nil //nolint:nilnil // nil: otelcol validate is off
	}
	v := &lint.Validator{Binary: f.otelcolValidate, Timeout: f.otelcolTimeout}
	info, err := v.Probe(context.Background())
	if err != nil {
		return nil, fmt.Errorf("--otelcol-validate: %w", err)
	}
	v.Info = info
	slog.Info("otelcol validate on", "path", info.Path, "distribution", info.Command, "version", info.Version,
		"components", info.Components)
	return v, nil
}

// proc is the running proxy.
type proc struct {
	caps *capture.Manager
	fwd  *forwarder.Manager
	pipe *pipeline.Pipeline
	recv *receiver.Receivers
	// ui serves the UI and the API; nil in the headless roles.
	ui   *http.Server
	core *app.Core
	// ready is core once it is complete: the command runner reads it.
	ready atomic.Pointer[app.Core]
	// ops is the separate metrics listener; nil when it is off.
	ops *http.Server
	// opamp is the OpAMP server; nil when opamp.listen is empty.
	opamp *opamp.Server
	// opampClient is the OpAMP client; empty when opamp.client is off.
	opampClient atomic.Pointer[opampclient.Client]
	// api is the API of the standalone and main roles.
	api *api.Server
	// hist writes the stats history; nil when it is off.
	hist *history.Engine
	// dist is the shared storage of the distributed roles (docs/roles.md).
	dist distributed
	role string
	// term is the leader election of Main; nil without leader_election.
	term *term
}

// newIdentity is the identity of this boot.
func newIdentity(cfg *config.Config) (storage.Identity, error) {
	id, err := storage.NewIdentity(cfg.Storage.InstanceID, cfg.Storage.DataDir)
	if err != nil {
		return id, fmt.Errorf("storage: %w", err)
	}
	slog.Info("instance identity", "tenant_id", id.Tenant, "ingestor_id", id.Ingestor, "boot_id", id.Boot)
	return id, nil
}

// startCaptures makes the capture manager with its store, retention,
// configured captures and stored captures.
// In the distributed roles, shared is the shared storage: the captures
// and the stats history are there (docs/roles.md#capture-store).
func startCaptures(cfg *config.Config, id storage.Identity, shared objstore.Store) (*capture.Manager, error) {
	caps := capture.NewManager(cfg.Capture.TailSize, "")
	if cfg.Runtime.Role == config.RoleAnalyzer {
		n := cfg.Analyzer.Tail.MaxItems
		if cfg.Analyzer.Tail.Disabled {
			n = 0
		}
		if err := caps.SampleTails(n, cfg.SharedStorage.StatusInterval.D()); err != nil {
			return nil, err
		}
	}
	sc := cfg.Storage.Config
	if m := int64(cfg.Storage.Raw.MaxSize); m > 0 {
		sc.MaxObject = m + storage.ObjectSlack // a capture is at most the retention size
	}
	caps.SetIdentity(id)
	var store storage.Store
	var err error
	if cfg.Runtime.Role != config.RoleIngestor { // an ingestor captures nothing
		if store, err = openCaptureStore(sc, cfg.Storage.DataDir, id, shared); err != nil {
			return nil, fmt.Errorf("storage: %w", err)
		}
	}
	caps.SetStore(store)
	// Durable before the checkpoint: an analyzer saves all its results.
	caps.SetPersistAll(cfg.Runtime.Role == config.RoleAnalyzer)
	caps.SetRetention(cfg.Storage.Raw.MaxAge.D(), int64(cfg.Storage.Raw.MaxSize))
	for _, spec := range cfg.Captures {
		if _, err := caps.Create(spec); err != nil {
			return nil, fmt.Errorf("capture %q: %w", spec.Name, err)
		}
	}
	// Main takes its captures from the shared catalog (startView).
	if cfg.Runtime.Role == config.RoleMain {
		return caps, nil
	}
	if err := caps.Load(); err != nil {
		return nil, fmt.Errorf("loading captures: %w", err)
	}
	return caps, nil
}

// openCaptureStore opens the capture store: in the shared storage for
// the distributed roles, else the store of the storage section.
func openCaptureStore(
	sc storage.Config, dataDir string, id storage.Identity, shared objstore.Store,
) (storage.Store, error) {
	if shared == nil {
		return storage.Open(sc, dataDir, id)
	}
	b, err := cluster.CaptureBlobs(shared, id.Tenant)
	if err != nil {
		return nil, err
	}
	return storage.OpenShared(b, id, sc.MaxObject), nil
}

// openStorage opens the shared storage of a distributed role; nil in the
// standalone role.
func openStorage(cfg *config.Config) (objstore.Store, error) {
	if !cfg.Runtime.Distributed() {
		return nil, nil //nolint:nilnil // nil: no shared storage
	}
	st, err := openStore(cfg.SharedStorage)
	if err != nil {
		return nil, fmt.Errorf("shared_storage: %w", err)
	}
	return st, nil
}

// openShared opens the shared storage, and returns the identity of the
// process. An elected Main writes only in its term.
func openShared(cfg *config.Config, t *term) (objstore.Store, storage.Identity, error) {
	st, err := openStorage(cfg)
	if err != nil {
		return nil, storage.Identity{}, err
	}
	if t != nil {
		return t.el.Fence(st), t.id, nil
	}
	id, err := newIdentity(cfg)
	return st, id, err
}

// start starts the process. t is the term of an elected Main, else nil.
func start(cfg *config.Config, f *flags, val *lint.Validator, live *selftel.Live, t *term) (*proc, error) {
	shared, id, err := openShared(cfg, t)
	if err != nil {
		return nil, err
	}
	caps, err := startCaptures(cfg, id, shared)
	if err != nil {
		return nil, err
	}
	if cfg.Runtime.Distributed() {
		live.Identify(selftel.Process{Role: cfg.Runtime.Role, Instance: caps.Identity().Ingestor})
	}
	rem, run, err := loadRemote(cfg, caps.Identity(), shared)
	if err != nil {
		return nil, err
	}
	model.SetServiceAttributes(run.ServiceAttributes)
	fwd, err := forwarder.NewManager(run.ResponseMode, cfg.Destinations)
	if err != nil {
		return nil, err
	}
	st := stats.NewRegistry()
	fwd.SetStats(st)
	a := &proc{caps: caps, fwd: fwd, role: cfg.Runtime.Role, term: t}
	a.pipe = pipeline.New(st, caps, fwd, cfg.Capture.RequestLogSize, 0)
	if err := setPipeline(a.pipe, run); err != nil {
		return nil, err
	}
	sc := cfg.Storage
	sc.InstanceStats = cfg.Runtime.Distributed()
	if a.hist, err = a.startHistory(sc, shared); err != nil {
		return nil, err
	}
	a.recv = receiver.New(a.pipe)
	if err := a.startRole(cfg, caps.Identity(), shared); err != nil {
		return nil, err
	}
	if err := a.startReceivers(cfg.Receivers); err != nil {
		return nil, err
	}
	if err := a.startHTTP(cfg, f, val, live); err != nil {
		return nil, err
	}
	if err := a.startStatus(cfg, caps.Identity()); err != nil {
		return nil, fmt.Errorf("status: %w", err)
	}
	if err := a.startOpAMPClient(cfg, caps.Identity(), rem); err != nil {
		return nil, err
	}
	warnNoDestinations(cfg)
	return a, nil
}

func warnNoDestinations(cfg *config.Config) {
	role := cfg.Runtime.Role
	if len(cfg.Destinations) == 0 && (role == config.RoleStandalone || role == config.RoleIngestor) {
		slog.Warn("no destinations configured: clients get OK and data is only inspected (implicit black hole)")
	}
}

// setPipeline applies the processing settings of cfg to p.
func setPipeline(p *pipeline.Pipeline, cfg *config.Config) error {
	return errors.Join(p.SetProcessors(cfg.Processors), p.SetLimits(cfg.Limits), p.SetSampling(cfg.Sampling),
		p.SetClockSkew(cfg.ClockSkew), p.SetDuplicates(cfg.Duplicates))
}

// startReceivers starts the receivers of the config.
func (a *proc) startReceivers(c config.Receivers) error {
	for _, kind := range receiver.Kinds {
		if err := a.recv.Apply(kind, *c.Listeners()[kind]); err != nil {
			return err
		}
	}
	return a.recv.ApplyKafka(c.Kafka)
}

// startHTTP makes the core of the process, then serves the UI and the API
// (the standalone and main roles) and the separate metrics listener (when
// set).
func (a *proc) startHTTP(cfg *config.Config, f *flags, val *lint.Validator, live *selftel.Live) error {
	if err := a.startOpAMP(cfg.OpAMP); err != nil {
		return err
	}
	reg := &semconv.Store{}
	if err := reg.Set(cfg.Contracts.Registry); err != nil {
		return err
	}
	file := config.NewFile(f.config)
	file.SetAutosave(cfg.File.Autosave)
	file.SetFlags(f.configFlags())
	a.core = &app.Core{
		P: a.pipe, Receivers: a.recv, Config: cfg, File: file, Version: version, Revision: revision,
		Composer: &compose.Sender{P: a.pipe}, Replays: &replay.Manager{P: a.pipe, Caps: a.caps},
		Loads: &loadgen.Manager{P: a.pipe}, OpAMP: a.opamp, History: a.hist, Registry: reg,
		SelfMetrics: selftel.NewGroups(cfg.SelfMetrics), Telemetry: live,
		Writer: a.dist.writerStats(), Analyzer: a.dist.analyzerStats(), Settings: a.dist.applier,
		Cluster: a.dist.view, Live: a.dist.liveView,
	}
	if cfg.OpAMP.Client.Enabled {
		a.core.OpAMPClient = func() opampclient.Status { return a.opampClient.Load().Status() }
	}
	guard, err := auth.Metrics(cfg.Telemetry.Metrics.Prometheus)
	if err != nil {
		return err
	}
	a.core.GuardMetrics = guard
	if a.term != nil {
		a.core.Election = a.term.el.Stats
		a.term.takeOver() // the standby frees the UI and the metrics address
	}
	a.core.Init()
	a.ready.Store(a.core)
	if !cfg.Runtime.Headless() {
		if err := a.startUI(cfg, val); err != nil {
			return err
		}
	}
	if err := a.startOps(cfg); err != nil {
		return err
	}
	slog.Info("otel-swissknife started", "version", version, "role", cfg.Runtime.Role,
		"destinations", len(cfg.Destinations), "response_mode", cfg.ResponseMode)
	return nil
}

// newAPI makes the API server on the core.
func (a *proc) newAPI(cfg *config.Config, val *lint.Validator) *api.Server {
	srv := &api.Server{
		Core: a.core, Validator: val, UI: ui.FS(), ReloadEndpoint: cfg.File.Reload, Remote: a.dist.remote,
	}
	a.dist.mainSettings(cfg, srv)
	if p := cfg.Telemetry.Metrics.Prometheus; !p.Disabled && p.Listen == "" {
		srv.MetricsPath = p.Path
	}
	return srv
}

// startOpAMP starts the OpAMP server when opamp.listen is set.
func (a *proc) startOpAMP(c config.OpAMP) error {
	if c.Listen == "" {
		return nil
	}
	var tc *tls.Config
	if c.TLS != nil {
		var err error
		if tc, err = c.TLS.ServerConfig(); err != nil {
			return fmt.Errorf("opamp.tls: %w", err)
		}
	}
	srv := opamp.New(opamp.Settings{Tokens: c.Tokens, MaxAgents: c.MaxAgents, ForgetAfter: c.ForgetAfter.D()})
	if err := srv.Start(c.Listen, tc); err != nil {
		return err
	}
	a.opamp = srv
	slog.Info("opamp server started", "address", srv.Addr(), "tls", tc != nil, "tokens", len(c.Tokens))
	return nil
}

// startUI serves the UI and the API on ui.listen.
func (a *proc) startUI(cfg *config.Config, val *lint.Validator) error {
	srv := a.newAPI(cfg, val)
	a.api = srv
	handler := caller.Wrap(srv.Handler())
	if cfg.UI.Auth != nil {
		open := []string{"/livez", "/readyz", "/leaderz", srv.MetricsPath}
		if r := cfg.File.Reload; r != nil && r.NoAuth {
			open = append(open, r.Path)
		}
		guard, err := auth.New(*cfg.UI.Auth, open...)
		if err != nil {
			return err
		}
		handler = guard.Wrap(handler)
	} else {
		handler = auth.Off(handler)
	}
	handler = srv.Meter(api.Protect(handler, srv.UI, cfg.UI.AllowedHosts))
	if a.term != nil {
		handler = a.term.guard(handler)
	}
	server, err := serveUI(cfg, handler)
	if err != nil {
		return err
	}
	server.RegisterOnShutdown(srv.CloseStreams)
	a.ui = server
	return nil
}

// serveUI serves handler on ui.listen.
func serveUI(cfg *config.Config, handler http.Handler) (*http.Server, error) {
	srv := &http.Server{Handler: handler, ReadHeaderTimeout: 10 * time.Second}
	ln, err := (&net.ListenConfig{}).Listen(context.Background(), "tcp", cfg.UI.Listen)
	if err != nil {
		return nil, fmt.Errorf("ui: %w", err)
	}
	scheme := "http"
	if t := cfg.UI.TLS; t != nil {
		tc, err := t.ServerConfig()
		if err != nil {
			_ = ln.Close()
			return nil, fmt.Errorf("ui.tls: %w", err)
		}
		ln, scheme = tls.NewListener(ln, tc), "https"
	}
	go func() {
		if err := srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			slog.Error("ui server", "err", err)
		}
	}()
	slog.Info("ui started", "ui", scheme+"://"+ln.Addr().String())
	return srv, nil
}

// mainRefresh is how often Main reads the captures that the analyzers
// saved. The analyzers save at each checkpoint (5s by default); a read of
// the shared store costs more than a local save.
const mainRefresh = 10 * time.Second

// saveEvery is the save interval, or the refresh of Main, which saves
// nothing.
func saveEvery(cfg *config.Config) time.Duration {
	if cfg.Runtime.Role == config.RoleMain {
		return mainRefresh
	}
	return cfg.Storage.SaveInterval.D()
}

// serve runs the periodic work (capture saves, own metrics export) until
// ctx is done.
func (a *proc) serve(ctx context.Context, cfg *config.Config) {
	exportDone := make(chan struct{})
	go func() {
		defer close(exportDone)
		selftel.ExportMetrics(ctx, a.core.Telemetry, a.core.SelfMetricFamilies, version)
	}()
	save := time.NewTicker(saveEvery(cfg))
	defer save.Stop()
	tick := time.NewTicker(historyTick)
	defer tick.Stop()
	hup := make(chan os.Signal, 1)
	signal.Notify(hup, syscall.SIGHUP)
	defer signal.Stop(hup)
	for {
		select {
		case <-ctx.Done():
			<-exportDone
			return
		case <-save.C:
			a.save(ctx)
		case now := <-tick.C:
			a.tick(now)
		case <-hup:
			a.reload(ctx)
		}
	}
}

// reload applies the config file again (SIGHUP).
func (a *proc) reload(ctx context.Context) {
	if err := a.core.Reload(); err != nil { //nolint:contextcheck // receivers use their own shutdown timeout
		slog.ErrorContext(ctx, "config reload failed; the running config stays", "err", err)
		return
	}
	slog.InfoContext(ctx, "config reloaded", "by", "SIGHUP")
	if a.dist.applier != nil {
		a.dist.applier.Again() // the settings of Main go on top of the new config file
	}
}

// tick drops the expired raw items and writes the stats history.
func (a *proc) tick(now time.Time) {
	a.caps.Expire(now)
	if a.hist != nil {
		a.hist.Tick(now)
	}
}

// save writes the captures. Main has no items of its own: it reads the
// captures that the analyzers saved to the shared capture store.
func (a *proc) save(ctx context.Context) {
	if a.role == config.RoleMain {
		if err := a.caps.Refresh(); err != nil {
			slog.WarnContext(ctx, "reading the captures of the analyzers", "err", err)
		}
		a.refreshTails(ctx)
		return
	}
	if err := a.caps.Save(); err != nil {
		slog.WarnContext(ctx, "saving captures", "err", err)
	}
}

func (a *proc) shutdown() {
	slog.Info("shutting down")
	a.stopOpAMPClient()
	a.core.SetDraining()
	if a.core.Replays != nil {
		a.core.Replays.Close()
	}
	if a.core.Loads != nil {
		a.core.Loads.Close()
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	// The UI stops first: its Composer sends go through the pipeline.
	if a.ui != nil {
		_ = a.ui.Shutdown(ctx)
	}
	if a.opamp != nil {
		_ = a.opamp.Stop(ctx)
	}
	// The receivers wait for their requests, thus for the writes of the
	// ingestor. The analyzer stops before the pipeline. The writer of the
	// ingestor stops last: it also gets the answers of the destinations.
	a.recv.Close(ctx)
	a.dist.stopWork(ctx)
	a.pipe.Close()
	a.fwd.Close()
	a.dist.closeRole(ctx)
	if a.role == config.RoleMain {
		a.lastCatalog(ctx) // Main has no items to save
	} else {
		a.save(ctx)
	}
	if a.hist != nil {
		a.hist.Tick(time.Now()) // the steps that ended
	}
	if st := a.caps.Store(); st != nil {
		_ = st.Close()
	}
	// The metrics listener stops last: /readyz says "shutting down" until
	// then.
	if a.ops != nil {
		_ = a.ops.Shutdown(ctx)
	}
}
