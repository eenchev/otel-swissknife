package selftel

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"os"
	"sync"
	"time"

	collogspb "go.opentelemetry.io/proto/otlp/collector/logs/v1"
	colmetricspb "go.opentelemetry.io/proto/otlp/collector/metrics/v1"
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

// send exports one request; failures go only to the console: the log
// exporter must not get its own errors.
func (l *Live) send(ctx context.Context, cfg config.Destination, sig model.Signal, msg proto.Message) {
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
		l.console.WarnContext(ctx, "exporting the own telemetry failed", "signal", string(sig), "endpoint", cfg.Endpoint,
			"err", out.Error)
	}
}

// ExportMetrics pushes the self metrics every interval of live until ctx
// is done. It sends only while the export is on, and it picks up a new
// interval at once.
func ExportMetrics(ctx context.Context, live *Live, collect func() []*Family, version string) {
	if live.MetricsOTLP == nil {
		return
	}
	cfg := *live.MetricsOTLP
	cfg.Name = "self-metrics"
	start := time.Now()
	t := time.NewTimer(live.Interval())
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			if live.metricsOn() {
				live.send(context.WithoutCancel(ctx), cfg, model.Metrics, live.request(collect(), start, version))
			}
			return
		case <-live.changed:
		case <-t.C:
			if live.metricsOn() {
				live.send(ctx, cfg, model.Metrics, live.request(collect(), start, version))
			}
		}
		t.Reset(live.Interval())
	}
}

func (l *Live) request(fams []*Family, start time.Time, version string) *colmetricspb.ExportMetricsServiceRequest {
	return ToOTLP(fams, start, time.Now(), version, l.process.Load())
}

// NewLogger builds the process logger: text or JSON on stderr at the level
// of live, and, when live has a logs target, the same records also
// exported over OTLP while that export is on. Call the returned stop
// function on shutdown to flush.
func NewLogger(live *Live, version string) (*slog.Logger, func(), error) {
	h := newConsole(live, os.Stderr)
	if live.LogsOTLP == nil {
		return slog.New(h), func() {}, nil
	}
	cfg := *live.LogsOTLP
	cfg.Name = "self-logs"
	if err := cfg.Normalize(); err != nil {
		return nil, nil, fmt.Errorf("telemetry.logs.otlp: %w", err)
	}
	b := &batcher{
		live: live, cfg: cfg, version: version,
		ch: make(chan *logspb.LogRecord, 1000), done: make(chan struct{}),
	}
	go b.run()
	return slog.New(&teeHandler{console: h, b: b, live: live}), b.stop, nil
}

type batcher struct {
	live    *Live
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
			Resource: resource(b.version, b.live.process.Load()),
			ScopeLogs: []*logspb.ScopeLogs{{
				Scope:      &commonpb.InstrumentationScope{Name: "otel-swissknife", Version: b.version},
				LogRecords: buf,
			}},
		}}}
		b.live.send(context.Background(), b.cfg, model.Logs, req)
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
	live    *Live
	attrs   []slog.Attr
	group   string
}

func (t *teeHandler) Enabled(_ context.Context, l slog.Level) bool {
	return l >= t.live.Level().Level()
}

func (t *teeHandler) Handle(ctx context.Context, r slog.Record) error {
	err := t.console.Handle(ctx, r)
	if !t.live.logsOn() {
		return err
	}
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

// consoleHandler writes text or JSON, in the format that live has now.
type consoleHandler struct {
	text, json slog.Handler
	live       *Live
}

func newConsole(live *Live, w io.Writer) slog.Handler {
	opts := &slog.HandlerOptions{Level: live.Level()}
	return &consoleHandler{text: slog.NewTextHandler(w, opts), json: slog.NewJSONHandler(w, opts), live: live}
}

func (c *consoleHandler) Enabled(ctx context.Context, l slog.Level) bool {
	return c.text.Enabled(ctx, l)
}

func (c *consoleHandler) Handle(ctx context.Context, r slog.Record) error {
	if p := c.live.process.Load(); p != nil {
		r = r.Clone()
		r.AddAttrs(slog.String("process_role", p.Role), slog.String("process_instance", p.Instance))
	}
	if c.live.jsonLogs.Load() {
		return c.json.Handle(ctx, r)
	}
	return c.text.Handle(ctx, r)
}

func (c *consoleHandler) WithAttrs(as []slog.Attr) slog.Handler {
	return &consoleHandler{text: c.text.WithAttrs(as), json: c.json.WithAttrs(as), live: c.live}
}

func (c *consoleHandler) WithGroup(name string) slog.Handler {
	return &consoleHandler{text: c.text.WithGroup(name), json: c.json.WithGroup(name), live: c.live}
}
