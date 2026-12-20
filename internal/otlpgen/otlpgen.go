// Package otlpgen is the `otel-swissknife loadgen` command: it sends
// synthetic OTLP traces, metrics, logs and profiles
// (-signals traces,metrics,logs,profiles), to try the proxy without a real
// application.
package otlpgen

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"sync"
	"time"

	collogspb "go.opentelemetry.io/proto/otlp/collector/logs/v1"
	colmetricspb "go.opentelemetry.io/proto/otlp/collector/metrics/v1"
	colprofilespb "go.opentelemetry.io/proto/otlp/collector/profiles/v1development"
	coltracepb "go.opentelemetry.io/proto/otlp/collector/trace/v1"
	commonpb "go.opentelemetry.io/proto/otlp/common/v1"
	logspb "go.opentelemetry.io/proto/otlp/logs/v1"
	metricspb "go.opentelemetry.io/proto/otlp/metrics/v1"
	resourcepb "go.opentelemetry.io/proto/otlp/resource/v1"
	tracepb "go.opentelemetry.io/proto/otlp/trace/v1"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/protobuf/proto"

	"github.com/eenchev/otel-swissknife/internal/numutil"
)

// Main runs the command with its arguments (after "loadgen") and returns
// the exit code.
func Main(args []string, stderr io.Writer) int {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	if err := run(ctx, args, stderr); err != nil {
		fmt.Fprintln(stderr, "otel-swissknife loadgen:", err)
		return 1
	}
	return 0
}

type sendFunc func(ctx context.Context, path string, req, resp proto.Message) error

func run(ctx context.Context, args []string, stderr io.Writer) error {
	fs := flag.NewFlagSet("otel-swissknife loadgen", flag.ContinueOnError)
	fs.SetOutput(stderr)
	endpoint := fs.String("endpoint", "localhost:4317", "gRPC host:port, or http://host:4318 with -protocol http")
	protocol := fs.String("protocol", "grpc", "grpc or http")
	rate := fs.Float64("rate", 2, "requests per second per signal")
	batch := fs.Int("batch", 10, "traces / data points / log records per request")
	errPct := fs.Float64("errors", 10, "percent of traces and logs that are errors")
	signals := fs.String("signals", "traces,metrics,logs", "signals to send")
	duration := fs.Duration("duration", 0, "stop after this long (0 = until Ctrl-C)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *rate <= 0 {
		return errors.New("-rate must be more than 0")
	}
	logger := log.New(stderr, "", log.LstdFlags)
	if *duration > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, *duration)
		defer cancel()
	}
	send, closeFn, err := newSend(*protocol, *endpoint)
	if err != nil {
		return err
	}
	defer closeFn()

	g := &gen{batch: *batch, errPct: *errPct}
	tick := time.NewTicker(time.Duration(float64(time.Second) / *rate))
	defer tick.Stop()
	var sent, failed int
	for {
		select {
		case <-ctx.Done():
			logger.Printf("done: %d requests sent, %d failed", sent, failed)
			return nil
		case <-tick.C:
		}
		for _, sig := range strings.Split(*signals, ",") {
			err := g.send(ctx, send, strings.TrimSpace(sig))
			switch {
			case ctx.Err() != nil: // stopping: the run's end cut this send short
			case err != nil:
				failed++
				logger.Printf("%s: %v", sig, err)
			default:
				sent++
			}
		}
	}
}

func newSend(protocol, endpoint string) (sendFunc, func(), error) {
	switch protocol {
	case "grpc":
		conn, err := grpc.NewClient(endpoint, grpc.WithTransportCredentials(insecure.NewCredentials()))
		if err != nil {
			return nil, nil, err
		}
		send := func(ctx context.Context, path string, req, resp proto.Message) error {
			return conn.Invoke(ctx, path, req, resp)
		}
		return send, func() { _ = conn.Close() }, nil
	case "http":
		return httpSend(strings.TrimSuffix(endpoint, "/")), func() {}, nil
	}
	return nil, nil, fmt.Errorf("unknown protocol %q", protocol)
}

func httpSend(base string) sendFunc {
	return func(ctx context.Context, path string, req, _ proto.Message) error {
		b, _ := proto.Marshal(req)
		p := "/v1/traces"
		for k, v := range map[string]string{
			"trace": "/v1/traces", "metrics": "/v1/metrics", "logs": "/v1/logs", "profiles": "/v1development/profiles",
		} {
			if strings.Contains(strings.ToLower(path), "."+k+".") {
				p = v
			}
		}
		hr, err := http.NewRequestWithContext(ctx, http.MethodPost, base+p, bytes.NewReader(b))
		if err != nil {
			return err
		}
		hr.Header.Set("Content-Type", "application/x-protobuf")
		res, err := http.DefaultClient.Do(hr)
		if err != nil {
			return err
		}
		_ = res.Body.Close()
		if res.StatusCode >= 300 {
			return fmt.Errorf("HTTP %d", res.StatusCode)
		}
		return nil
	}
}

type gen struct {
	batch  int
	errPct float64
	n      int64

	// last is a recent server span: logs and exemplars point to it, so
	// the trace view has correlated data.
	mu   sync.Mutex
	last [2][]byte // trace id, span id
}

func (g *gen) remember(traceID, spanID []byte) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.last = [2][]byte{traceID, spanID}
}

// recent returns the last remembered span, or new random ids.
func (g *gen) recent() (traceID, spanID []byte) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.last[0] == nil {
		return id(16), id(8)
	}
	return g.last[0], g.last[1]
}

func (g *gen) send(ctx context.Context, send sendFunc, sig string) error {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	switch sig {
	case "traces":
		return send(ctx, "/opentelemetry.proto.collector.trace.v1.TraceService/Export",
			g.traces(), &coltracepb.ExportTraceServiceResponse{})
	case "metrics":
		return send(ctx, "/opentelemetry.proto.collector.metrics.v1.MetricsService/Export",
			g.metrics(), &colmetricspb.ExportMetricsServiceResponse{})
	case "logs":
		return send(ctx, "/opentelemetry.proto.collector.logs.v1.LogsService/Export",
			g.logs(), &collogspb.ExportLogsServiceResponse{})
	case "profiles":
		return send(ctx, colprofilespb.ProfilesService_Export_FullMethodName,
			g.profiles(), &colprofilespb.ExportProfilesServiceResponse{})
	}
	return fmt.Errorf("unknown signal %q", sig)
}

var (
	services = []string{"checkout", "cart", "payments", "frontend"}
	routes   = []string{"/api/cart", "/api/checkout", "/api/pay", "/health"}
)

func str(k, v string) *commonpb.KeyValue {
	return &commonpb.KeyValue{Key: k, Value: &commonpb.AnyValue{Value: &commonpb.AnyValue_StringValue{StringValue: v}}}
}

func num(k string, v int64) *commonpb.KeyValue {
	return &commonpb.KeyValue{Key: k, Value: &commonpb.AnyValue{Value: &commonpb.AnyValue_IntValue{IntValue: v}}}
}
func id(n int) []byte     { b := make([]byte, n); _, _ = rand.Read(b); return b }
func pick[T any](s []T) T { return s[numutil.IntN(len(s))] }

func resource() *resourcepb.Resource {
	return &resourcepb.Resource{Attributes: []*commonpb.KeyValue{
		str("service.name", pick(services)), str("deployment.environment", "dev"),
	}}
}

var scope = &commonpb.InstrumentationScope{Name: "otlpgen", Version: "1"}

func (g *gen) traces() *coltracepb.ExportTraceServiceRequest {
	spans := make([]*tracepb.Span, 0, 2*g.batch)
	now := time.Now()
	for range g.batch {
		tid, root := id(16), id(8)
		start := now.Add(-time.Duration(numutil.IntN(500)+50) * time.Millisecond)
		status := &tracepb.Status{Code: tracepb.Status_STATUS_CODE_OK}
		code := int64(200)
		if numutil.Float64()*100 < g.errPct {
			status = &tracepb.Status{Code: tracepb.Status_STATUS_CODE_ERROR, Message: "upstream timeout"}
			code = 500
		}
		route := pick(routes)
		g.remember(tid, root)
		spans = append(spans,
			&tracepb.Span{
				TraceId: tid, SpanId: root, Name: "GET " + route, Kind: tracepb.Span_SPAN_KIND_SERVER,
				StartTimeUnixNano: uint64(start.UnixNano()), EndTimeUnixNano: uint64(now.UnixNano()), Status: status,
				Attributes: []*commonpb.KeyValue{str("http.route", route), num("http.response.status_code", code)},
			},
			&tracepb.Span{
				TraceId: tid, SpanId: id(8), ParentSpanId: root, Name: "SELECT orders", Kind: tracepb.Span_SPAN_KIND_CLIENT,
				StartTimeUnixNano: uint64(start.Add(5 * time.Millisecond).UnixNano()),
				EndTimeUnixNano:   uint64(start.Add(30 * time.Millisecond).UnixNano()),
				Attributes:        []*commonpb.KeyValue{str("db.system", "postgresql")},
			})
	}
	return &coltracepb.ExportTraceServiceRequest{ResourceSpans: []*tracepb.ResourceSpans{{
		Resource:   resource(),
		ScopeSpans: []*tracepb.ScopeSpans{{Scope: scope, Spans: spans}},
	}}}
}

func (g *gen) metrics() *colmetricspb.ExportMetricsServiceRequest {
	now := uint64(time.Now().UnixNano())
	g.n += int64(g.batch)
	gauge, sum := make([]*metricspb.NumberDataPoint, 0, g.batch), make([]*metricspb.NumberDataPoint, 0, g.batch)
	hist := make([]*metricspb.HistogramDataPoint, 0, g.batch)
	for range g.batch {
		attrs := []*commonpb.KeyValue{str("http.route", pick(routes))}
		gauge = append(gauge, &metricspb.NumberDataPoint{
			Attributes: attrs, TimeUnixNano: now,
			Value: &metricspb.NumberDataPoint_AsDouble{AsDouble: numutil.Float64() * 100},
		})
		sum = append(sum, &metricspb.NumberDataPoint{
			Attributes: attrs, TimeUnixNano: now, Value: &metricspb.NumberDataPoint_AsInt{AsInt: g.n},
		})
		s := numutil.Float64() * 1000
		tid, sid := g.recent()
		hist = append(hist, &metricspb.HistogramDataPoint{
			Attributes: attrs, TimeUnixNano: now, Count: 4, Sum: &s,
			ExplicitBounds: []float64{10, 100, 500}, BucketCounts: []uint64{1, 1, 1, 1},
			Exemplars: []*metricspb.Exemplar{{
				TimeUnixNano: now, TraceId: tid, SpanId: sid, Value: &metricspb.Exemplar_AsDouble{AsDouble: s / 4},
			}},
		})
	}
	return &colmetricspb.ExportMetricsServiceRequest{ResourceMetrics: []*metricspb.ResourceMetrics{{
		Resource: resource(),
		ScopeMetrics: []*metricspb.ScopeMetrics{{Scope: scope, Metrics: []*metricspb.Metric{
			{
				Name: "system.cpu.utilization", Unit: "%",
				Data: &metricspb.Metric_Gauge{Gauge: &metricspb.Gauge{DataPoints: gauge}},
			},
			{Name: "http.server.requests", Unit: "{request}", Data: &metricspb.Metric_Sum{Sum: &metricspb.Sum{
				IsMonotonic:            true,
				AggregationTemporality: metricspb.AggregationTemporality_AGGREGATION_TEMPORALITY_CUMULATIVE, DataPoints: sum,
			}}},
			{Name: "http.server.duration", Unit: "ms", Data: &metricspb.Metric_Histogram{Histogram: &metricspb.Histogram{
				AggregationTemporality: metricspb.AggregationTemporality_AGGREGATION_TEMPORALITY_DELTA, DataPoints: hist,
			}}},
		}}},
	}}}
}

func (g *gen) logs() *collogspb.ExportLogsServiceRequest {
	recs := make([]*logspb.LogRecord, 0, g.batch)
	now := uint64(time.Now().UnixNano())
	for range g.batch {
		sev, text, body := logspb.SeverityNumber_SEVERITY_NUMBER_INFO, "INFO", "request handled"
		if numutil.Float64()*100 < g.errPct {
			sev, text, body = logspb.SeverityNumber_SEVERITY_NUMBER_ERROR, "ERROR", "payment failed: card declined"
		}
		tid, sid := g.recent()
		recs = append(recs, &logspb.LogRecord{
			TimeUnixNano: now, ObservedTimeUnixNano: now, SeverityNumber: sev, SeverityText: text,
			Body: &commonpb.AnyValue{Value: &commonpb.AnyValue_StringValue{StringValue: body}}, TraceId: tid, SpanId: sid,
			Attributes: []*commonpb.KeyValue{str("http.route", pick(routes)), str("user.id", strconv.Itoa(numutil.IntN(100)))},
		})
	}
	return &collogspb.ExportLogsServiceRequest{ResourceLogs: []*logspb.ResourceLogs{{
		Resource:  resource(),
		ScopeLogs: []*logspb.ScopeLogs{{Scope: scope, LogRecords: recs}},
	}}}
}
