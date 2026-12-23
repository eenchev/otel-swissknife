// Package receiver runs the OTLP gRPC and HTTP listeners. Both can be
// started, stopped and moved to another address at runtime.
package receiver

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"slices"
	"sync"
	"time"

	collogspb "go.opentelemetry.io/proto/otlp/collector/logs/v1"
	colmetricspb "go.opentelemetry.io/proto/otlp/collector/metrics/v1"
	colprofilespb "go.opentelemetry.io/proto/otlp/collector/profiles/v1development"
	coltracepb "go.opentelemetry.io/proto/otlp/collector/trace/v1"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/protobuf/proto"

	"github.com/eenchev/otel-swissknife/internal/arrow"
	"github.com/eenchev/otel-swissknife/internal/config"
	"github.com/eenchev/otel-swissknife/internal/flow"
	"github.com/eenchev/otel-swissknife/internal/forwarder"
	"github.com/eenchev/otel-swissknife/internal/ingest"
	"github.com/eenchev/otel-swissknife/internal/model"
	"github.com/eenchev/otel-swissknife/internal/otlpgrpc"
	"github.com/eenchev/otel-swissknife/internal/pipeline"
)

// Kinds of listeners. GRPC also serves Jaeger's gRPC collector API and
// HTTP the Zipkin, Jaeger and Prometheus bridges; the Jaeger agent kinds
// are UDP.
const (
	GRPC          = "grpc"
	HTTP          = "http"
	JaegerCompact = "jaeger_compact"
	JaegerBinary  = "jaeger_binary"
	// Arrow serves OTel Arrow streams and plain OTLP/gRPC.
	Arrow = "arrow"
)

// Kinds lists every listener kind, in display order.
var Kinds = []string{GRPC, HTTP, Arrow, JaegerCompact, JaegerBinary}

// Status is the JSON view of one listener.
type Status struct {
	Kind    string          `json:"kind"`
	Config  config.Listener `json:"config"`
	Running bool            `json:"running"`
	Address string          `json:"address,omitempty"` // actual bound address
	Error   string          `json:"error,omitempty"`
	Since   *time.Time      `json:"since,omitempty"`
	// Security tells if TLS, mTLS or bearer tokens protect the receiver.
	Security Security `json:"security"`
	// Kafka is the consumer config (kind kafka only).
	Kafka *config.KafkaReceiver `json:"kafka,omitempty"`
}

type listener struct {
	cfg     config.Listener
	addr    string
	err     string
	since   time.Time
	stop    func(context.Context) error
	running bool
}

// Receivers owns both listeners.
type Receivers struct {
	p  *pipeline.Pipeline
	mu sync.Mutex
	ls map[string]*listener
	// kafka is the running Kafka consumer, if any.
	kafka    *kafkaConsumer
	kafkaCfg *config.KafkaReceiver
	// boundary writes each request to the shared storage in the ingestor
	// role; nil otherwise.
	boundary *ingest.Boundary
	// off, when set, is why no receiver can start (the main and analyzer
	// roles do not receive telemetry).
	off string
}

// SetOff keeps every receiver stopped: Apply and ApplyKafka refuse a
// receiver that is on, with the reason why.
func (r *Receivers) SetOff(reason string) { r.off = reason }

// listenerDefaults sets the request size limit and the Arrow stream
// limit.
func listenerDefaults(kind string, cfg config.Listener) config.Listener {
	if cfg.MaxRequestSize <= 0 && kind != JaegerCompact && kind != JaegerBinary {
		cfg.MaxRequestSize = config.DefaultMaxRequest
	}
	if kind == Arrow && cfg.MaxStreams == 0 {
		cfg.MaxStreams = arrow.DefaultMaxStreams
	}
	return cfg
}

// New creates the receivers (not started).
func New(p *pipeline.Pipeline) *Receivers {
	ls := map[string]*listener{}
	for _, k := range Kinds {
		ls[k] = &listener{}
	}
	return &Receivers{p: p, ls: ls}
}

// Apply (re)configures a listener. A new address is bound before the
// old listener closes, so no export is refused while it moves; in-flight
// requests on the old one finish. For the same port again (a new request
// size limit, or all interfaces in place of localhost) the old listener is
// closed first. On failure the old listener keeps running, or starts again.
func (r *Receivers) Apply(kind string, cfg config.Listener) error {
	if _, ok := r.ls[kind]; !ok {
		return fmt.Errorf("unknown receiver %q", kind)
	}
	cfg = listenerDefaults(kind, cfg)
	if r.off != "" && !cfg.Disabled && cfg.Listen != "" {
		return fmt.Errorf("receiver %s: %s", kind, r.off)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	l := r.ls[kind]
	if cfg.Disabled || cfg.Listen == "" {
		l.close()
		l.cfg, l.err, l.addr = cfg, "", ""
		return nil
	}
	restart := l.running && samePort(cfg.Listen, l.addr)
	if restart {
		l.close() // the same port: it must be free before binding again
	}
	stop, addr, err := r.start(kind, cfg)
	if err != nil {
		if restart {
			r.restart(kind, l)
		}
		if !l.running {
			l.cfg, l.err, l.addr = cfg, err.Error(), ""
		}
		return fmt.Errorf("%s receiver: %w", kind, err)
	}
	l.close()
	l.cfg, l.err, l.addr, l.stop = cfg, "", addr, stop
	l.since, l.running = time.Now(), true
	slog.Info("receiver listening", "kind", kind, "address", addr)
	warnOpen(kind, cfg, addr)
	return nil
}

// ApplyAll applies the listeners that changed. A listener gives its port
// free first when another one takes it: two receivers can swap their ports.
func (r *Receivers) ApplyAll(want map[string]config.Listener) error {
	var changed []string
	for _, k := range Kinds {
		if cfg, ok := want[k]; ok && !config.Same(r.Config(k), cfg) {
			changed = append(changed, k)
		}
	}
	for _, k := range changed {
		taken := slices.ContainsFunc(changed, func(o string) bool {
			return o != k && samePort(want[o].Listen, r.Config(k).Listen)
		})
		if taken {
			if err := r.Apply(k, config.Listener{Disabled: true}); err != nil {
				return err
			}
		}
	}
	for _, k := range changed {
		if err := r.Apply(k, want[k]); err != nil {
			return err
		}
	}
	return nil
}

// samePort reports whether two addresses have the same fixed port.
func samePort(a, b string) bool {
	_, p, err := net.SplitHostPort(a)
	_, q, err2 := net.SplitHostPort(b)
	return err == nil && err2 == nil && p == q && p != "0"
}

// restart starts a closed listener again with its old config.
func (r *Receivers) restart(kind string, l *listener) {
	cfg := l.cfg
	cfg.Listen = l.addr // a port that the system chose stays the same
	if stop, addr, err := r.start(kind, cfg); err == nil {
		l.addr, l.stop, l.since, l.running = addr, stop, time.Now(), true
	}
}

// close stops a running listener, waiting up to 5 s for in-flight requests.
func (l *listener) close() {
	if !l.running {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = l.stop(ctx)
	l.running = false
}

// start binds and serves one listener.
func (r *Receivers) start(kind string, cfg config.Listener) (stop func(context.Context) error, addr string, err error) {
	if kind == JaegerCompact || kind == JaegerBinary {
		return r.startUDP(kind, cfg.Listen)
	}
	alpn := "h2"
	if kind == HTTP {
		alpn = "http/1.1"
	}
	ln, err := listenTCP(cfg, alpn)
	if err != nil {
		return nil, "", err
	}
	maxBytes := int(cfg.MaxRequestSize)
	if kind == HTTP {
		deny := func(path string) { r.denied(kind, path) }
		srv := &http.Server{
			Handler: httpSecurity(r.httpHandler(int64(maxBytes)), cfg, deny), ReadHeaderTimeout: 10 * time.Second,
			IdleTimeout: 90 * time.Second,
		}
		go r.serve(kind, func() error { return srv.Serve(ln) })
		// Close ln too: Shutdown does not close a listener Serve has not
		// picked up yet.
		return func(ctx context.Context) error { err := srv.Shutdown(ctx); _ = ln.Close(); return err },
			ln.Addr().String(), nil
	}
	opts := append([]grpc.ServerOption{grpc.ForceServerCodec(otlpgrpc.Codec{}), grpc.MaxRecvMsgSize(maxBytes)},
		grpcAuth(cfg.Tokens, func(m string) { r.denied(kind, m) })...)
	srv := grpc.NewServer(opts...)
	for _, s := range model.AllSignals {
		srv.RegisterService(r.serviceDesc(s), struct{}{})
	}
	if kind == Arrow {
		arrow.Streams.SetMax(cfg.MaxStreams)
		arrow.RegisterBatches(srv, r.arrowBatch, r.boundary.KeepsRaw())
	} else {
		srv.RegisterService(r.jaegerService(), struct{}{})
	}
	go r.serve(kind, func() error { return srv.Serve(ln) })
	stop = func(ctx context.Context) error {
		done := make(chan struct{})
		go func() { srv.GracefulStop(); close(done) }()
		select {
		case <-done:
		case <-ctx.Done():
			srv.Stop()
		}
		_ = ln.Close()
		return nil
	}
	return stop, ln.Addr().String(), nil
}

// listenTCP binds the address, with TLS when the listener has it.
func listenTCP(cfg config.Listener, alpn string) (net.Listener, error) {
	ln, err := (&net.ListenConfig{}).Listen(context.Background(), "tcp", cfg.Listen)
	if err != nil {
		return nil, err
	}
	tl, err := withTLS(ln, cfg.TLS, alpn)
	if err != nil {
		_ = ln.Close()
		return nil, err
	}
	return tl, nil
}

func (r *Receivers) serve(kind string, fn func() error) {
	err := fn()
	if err != nil && !errors.Is(err, http.ErrServerClosed) && !errors.Is(err, grpc.ErrServerStopped) {
		slog.Error("receiver stopped", "kind", kind, "err", err)
		r.mu.Lock()
		r.ls[kind].err = err.Error()
		r.ls[kind].running = false
		r.mu.Unlock()
	}
}

// Status returns the state of both listeners.
func (r *Receivers) Status() []Status {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]Status, 0, len(Kinds))
	for _, k := range Kinds {
		l := r.ls[k]
		s := Status{
			Kind: k, Config: l.cfg, Running: l.running, Address: l.addr, Error: l.err,
			Security: securityOf(l.cfg),
		}
		if l.running {
			t := l.since
			s.Since = &t
		}
		out = append(out, s)
	}
	return append(out, r.kafkaStatus())
}

// Config returns a listener's current config.
func (r *Receivers) Config(kind string) config.Listener {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.ls[kind].cfg
}

// Close stops the listeners and the Kafka consumer.
func (r *Receivers) Close(ctx context.Context) {
	r.mu.Lock()
	if r.kafka != nil {
		r.kafka.stop()
		r.kafka = nil
	}
	defer r.mu.Unlock()
	for _, l := range r.ls {
		if l.running {
			_ = l.stop(ctx)
			l.running = false
		}
	}
}

func newResponse(s model.Signal, o *forwarder.Outcome) proto.Message {
	var rej int64
	var msg string
	if o != nil && (o.State == flow.StatePartial || o.Rejected > 0) {
		rej, msg = o.Rejected, o.ErrorMessage
	}
	partial := rej > 0 || msg != ""
	switch s {
	case model.Traces:
		r := &coltracepb.ExportTraceServiceResponse{}
		if partial {
			r.PartialSuccess = &coltracepb.ExportTracePartialSuccess{RejectedSpans: rej, ErrorMessage: msg}
		}
		return r
	case model.Metrics:
		r := &colmetricspb.ExportMetricsServiceResponse{}
		if partial {
			r.PartialSuccess = &colmetricspb.ExportMetricsPartialSuccess{RejectedDataPoints: rej, ErrorMessage: msg}
		}
		return r
	case model.Profiles:
		r := &colprofilespb.ExportProfilesServiceResponse{}
		if partial {
			r.PartialSuccess = &colprofilespb.ExportProfilesPartialSuccess{RejectedProfiles: rej, ErrorMessage: msg}
		}
		return r
	default:
		r := &collogspb.ExportLogsServiceResponse{}
		if partial {
			r.PartialSuccess = &collogspb.ExportLogsPartialSuccess{RejectedLogRecords: rej, ErrorMessage: msg}
		}
		return r
	}
}

// wait blocks for the primary destination's answer, if there is one.
func wait(ctx context.Context, reply <-chan forwarder.Outcome) (*forwarder.Outcome, error) {
	if reply == nil {
		return nil, errNoPrimary
	}
	select {
	case o := <-reply:
		return &o, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// grpcCode turns a backend's code (-1 when it was not gRPC) into a
// codes.Code; anything out of range is Unknown.
func grpcCode(c int) codes.Code {
	if c < 0 || c > int(codes.Unauthenticated) {
		return codes.Unknown
	}
	return codes.Code(c)
}

// statusCode is c as the int32 a google.rpc.Status carries.
func statusCode(c codes.Code) int32 {
	if c > codes.Unauthenticated {
		return int32(codes.Unknown)
	}
	return int32(c)
}

// errNoPrimary means no destination answers for the client: reply OK.
var errNoPrimary = errors.New("no primary destination")
