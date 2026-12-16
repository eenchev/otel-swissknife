package selftel

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"strings"
	"sync"
	"time"

	collogspb "go.opentelemetry.io/proto/otlp/collector/logs/v1"
	commonpb "go.opentelemetry.io/proto/otlp/common/v1"
	logspb "go.opentelemetry.io/proto/otlp/logs/v1"
	"google.golang.org/protobuf/proto"

	"github.com/eenchev/otel-swissknife/internal/config"
	"github.com/eenchev/otel-swissknife/internal/flow"
	"github.com/eenchev/otel-swissknife/internal/forwarder"
	"github.com/eenchev/otel-swissknife/internal/model"
)

// SelfMarker is the marker header value on our own telemetry. Any
// otel-swissknife that receives it only counts the request: it neither
// forwards nor captures it, so pointing the export at the proxy itself
// cannot loop.
const SelfMarker = "self"

// send exports one request; failures go to stderr, never to slog (that
// would feed the log exporter with its own errors).
func send(ctx context.Context, cfg config.Destination, sig model.Signal, msg proto.Message) {
	raw, err := proto.Marshal(msg)
	if err != nil {
		return
	}
	out := forwarder.SendOnce(ctx, cfg, &forwarder.Payload{
		Signal: sig, Msg: msg, Raw: raw, Items: model.CountItems(msg),
		Headers: map[string][]string{forwarder.MarkerHeader: {SelfMarker}},
		Request: flow.NewRequest(sig, "self", "", "", len(raw), 0),
	})
	if out.State != flow.StateOK && out.State != flow.StatePartial {
		fmt.Fprintf(os.Stderr, "otel-swissknife: exporting own %s to %s failed: %s\n", sig, cfg.Endpoint, out.Error)
	}
}

// ExportMetrics pushes the self metrics every interval until ctx is done.
func ExportMetrics(
	ctx context.Context, cfg config.Destination, interval time.Duration, collect func() []*Family, version string,
) {
	cfg.Name = "self-metrics"
	start := time.Now()
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			send(context.WithoutCancel(ctx), cfg, model.Metrics, ToOTLP(collect(), start, time.Now(), version))
			return
		case <-t.C:
			send(ctx, cfg, model.Metrics, ToOTLP(collect(), start, time.Now(), version))
		}
	}
}

// NewLogger builds the process logger: text or JSON on stderr at level,
// and, when otlp is set, the same records also exported over OTLP.
// Call the returned stop function on shutdown to flush.
func NewLogger(level, format string, otlp *config.Destination, version string) (*slog.Logger, func(), error) {
	var lvl slog.Level
	if err := lvl.UnmarshalText([]byte(level)); err != nil {
		return nil, nil, fmt.Errorf("log level: %w", err)
	}
	opts := &slog.HandlerOptions{Level: lvl}
	var h slog.Handler
	switch strings.ToLower(format) {
	case "", "text":
		h = slog.NewTextHandler(os.Stderr, opts)
	case "json":
		h = slog.NewJSONHandler(os.Stderr, opts)
	default:
		return nil, nil, fmt.Errorf("log format must be text or json, got %q", format)
	}
	if otlp == nil || otlp.Endpoint == "" {
		return slog.New(h), func() {}, nil
	}
	cfg := *otlp
	cfg.Name = "self-logs"
	if err := cfg.Normalize(); err != nil {
		return nil, nil, fmt.Errorf("telemetry.logs.otlp: %w", err)
	}
	b := &batcher{cfg: cfg, version: version, ch: make(chan *logspb.LogRecord, 1000), done: make(chan struct{})}
	go b.run()
	return slog.New(&teeHandler{console: h, b: b, level: lvl}), b.stop, nil
}

type batcher struct {
	cfg     config.Destination
	version string
	ch      chan *logspb.LogRecord
	done    chan struct{}
	once    sync.Once
}

func (b *batcher) run() {
	t := time.NewTicker(2 * time.Second)
	defer t.Stop()
	var buf []*logspb.LogRecord
	flush := func() {
		if len(buf) == 0 {
			return
		}
		req := &collogspb.ExportLogsServiceRequest{ResourceLogs: []*logspb.ResourceLogs{{
			Resource: Resource(b.version),
			ScopeLogs: []*logspb.ScopeLogs{{
				Scope:      &commonpb.InstrumentationScope{Name: "otel-swissknife", Version: b.version},
				LogRecords: buf,
			}},
		}}}
		send(context.Background(), b.cfg, model.Logs, req)
		buf = nil
	}
	for {
		select {
		case r, ok := <-b.ch:
			if !ok {
				flush()
				close(b.done)
				return
			}
			buf = append(buf, r)
			if len(buf) >= 200 {
				flush()
			}
		case <-t.C:
			flush()
		}
	}
}

func (b *batcher) stop() {
	b.once.Do(func() { close(b.ch) })
	select {
	case <-b.done:
	case <-time.After(5 * time.Second):
	}
}

// teeHandler writes to the console and queues an OTLP log record.
type teeHandler struct {
	console slog.Handler
	b       *batcher
	level   slog.Level
	attrs   []slog.Attr
	group   string
}

func (t *teeHandler) Enabled(_ context.Context, l slog.Level) bool { return l >= t.level }

func (t *teeHandler) Handle(ctx context.Context, r slog.Record) error {
	err := t.console.Handle(ctx, r)
	lr := &logspb.LogRecord{
		TimeUnixNano: uint64(r.Time.UnixNano()), ObservedTimeUnixNano: uint64(time.Now().UnixNano()),
		SeverityNumber: severity(r.Level), SeverityText: r.Level.String(),
		Body: &commonpb.AnyValue{Value: &commonpb.AnyValue_StringValue{StringValue: r.Message}},
	}
	add := func(a slog.Attr) {
		k := a.Key
		if t.group != "" {
			k = t.group + "." + k
		}
		lr.Attributes = append(lr.Attributes, strKV(k, a.Value.String()))
	}
	for _, a := range t.attrs {
		add(a)
	}
	r.Attrs(func(a slog.Attr) bool { add(a); return true })
	defer func() { _ = recover() }() // channel closed during shutdown
	select {
	case t.b.ch <- lr:
	default: // drop rather than block the program
	}
	return err
}

func (t *teeHandler) WithAttrs(as []slog.Attr) slog.Handler {
	c := *t
	c.console = t.console.WithAttrs(as)
	c.attrs = append(append([]slog.Attr(nil), t.attrs...), as...)
	return &c
}

func (t *teeHandler) WithGroup(name string) slog.Handler {
	c := *t
	c.console = t.console.WithGroup(name)
	if c.group != "" {
		name = c.group + "." + name
	}
	c.group = name
	return &c
}

func severity(l slog.Level) logspb.SeverityNumber {
	switch {
	case l >= slog.LevelError:
		return logspb.SeverityNumber_SEVERITY_NUMBER_ERROR
	case l >= slog.LevelWarn:
		return logspb.SeverityNumber_SEVERITY_NUMBER_WARN
	case l >= slog.LevelInfo:
		return logspb.SeverityNumber_SEVERITY_NUMBER_INFO
	}
	return logspb.SeverityNumber_SEVERITY_NUMBER_DEBUG
}
