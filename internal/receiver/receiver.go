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
	"sync"
	"time"

	collogspb "go.opentelemetry.io/proto/otlp/collector/logs/v1"
	colmetricspb "go.opentelemetry.io/proto/otlp/collector/metrics/v1"
	coltracepb "go.opentelemetry.io/proto/otlp/collector/trace/v1"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/protobuf/proto"

	"github.com/eenchev/otel-swissknife/internal/config"
	"github.com/eenchev/otel-swissknife/internal/flow"
	"github.com/eenchev/otel-swissknife/internal/forwarder"
	"github.com/eenchev/otel-swissknife/internal/model"
	"github.com/eenchev/otel-swissknife/internal/otlpgrpc"
	"github.com/eenchev/otel-swissknife/internal/pipeline"
)

// Kinds of listeners.
const (
	GRPC = "grpc"
	HTTP = "http"
)

// Status is the JSON view of one listener.
type Status struct {
	Kind    string          `json:"kind"`
	Config  config.Listener `json:"config"`
	Running bool            `json:"running"`
	Address string          `json:"address,omitempty"` // actual bound address
	Error   string          `json:"error,omitempty"`
	Since   *time.Time      `json:"since,omitempty"`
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
}

// New creates the receivers (not started).
func New(p *pipeline.Pipeline) *Receivers {
	return &Receivers{p: p, ls: map[string]*listener{GRPC: {}, HTTP: {}}}
}

// Apply (re)configures a listener: stops it if running, then starts it
// unless disabled or without an address.
func (r *Receivers) Apply(kind string, cfg config.Listener) error {
	if kind != GRPC && kind != HTTP {
		return fmt.Errorf("unknown receiver %q", kind)
	}
	if cfg.MaxRequestMiB <= 0 {
		cfg.MaxRequestMiB = 16
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	l := r.ls[kind]
	if l.running {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		_ = l.stop(ctx)
		cancel()
		l.running = false
	}
	l.cfg, l.err, l.addr = cfg, "", ""
	if cfg.Disabled || cfg.Listen == "" {
		return nil
	}
	ln, err := (&net.ListenConfig{}).Listen(context.Background(), "tcp", cfg.Listen)
	if err != nil {
		l.err = err.Error()
		return fmt.Errorf("%s receiver: %w", kind, err)
	}
	l.addr = ln.Addr().String()
	l.since = time.Now()
	l.running = true
	maxBytes := cfg.MaxRequestMiB << 20
	switch kind {
	case GRPC:
		srv := grpc.NewServer(grpc.ForceServerCodec(otlpgrpc.Codec{}), grpc.MaxRecvMsgSize(maxBytes))
		for _, s := range model.AllSignals {
			srv.RegisterService(r.serviceDesc(s), struct{}{})
		}
		go r.serve(kind, func() error { return srv.Serve(ln) })
		l.stop = func(ctx context.Context) error {
			done := make(chan struct{})
			go func() { srv.GracefulStop(); close(done) }()
			select {
			case <-done:
			case <-ctx.Done():
				srv.Stop()
			}
			return nil
		}
	case HTTP:
		srv := &http.Server{Handler: r.httpHandler(int64(maxBytes)), ReadHeaderTimeout: 10 * time.Second}
		go r.serve(kind, func() error { return srv.Serve(ln) })
		l.stop = srv.Shutdown
	}
	slog.Info("OTLP receiver listening", "kind", kind, "address", l.addr)
	return nil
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
	out := []Status{}
	for _, k := range []string{GRPC, HTTP} {
		l := r.ls[k]
		s := Status{Kind: k, Config: l.cfg, Running: l.running, Address: l.addr, Error: l.err}
		if l.running {
			t := l.since
			s.Since = &t
		}
		out = append(out, s)
	}
	return out
}

// Config returns a listener's current config.
func (r *Receivers) Config(kind string) config.Listener {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.ls[kind].cfg
}

// Close stops both listeners.
func (r *Receivers) Close(ctx context.Context) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, l := range r.ls {
		if l.running {
			_ = l.stop(ctx)
			l.running = false
		}
	}
}

func newRequest(s model.Signal) proto.Message {
	switch s {
	case model.Traces:
		return &coltracepb.ExportTraceServiceRequest{}
	case model.Metrics:
		return &colmetricspb.ExportMetricsServiceRequest{}
	}
	return &collogspb.ExportLogsServiceRequest{}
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
	}
	r := &collogspb.ExportLogsServiceResponse{}
	if partial {
		r.PartialSuccess = &collogspb.ExportLogsPartialSuccess{RejectedLogRecords: rej, ErrorMessage: msg}
	}
	return r
}

// wait blocks for the primary destination's answer, if there is one.
func wait(ctx context.Context, reply <-chan forwarder.Outcome) (*forwarder.Outcome, error) {
	if reply == nil {
		return nil, nil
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
