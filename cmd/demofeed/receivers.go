package main

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"math"
	"net/http"
	"time"

	"github.com/klauspost/compress/s2"
	collogspb "go.opentelemetry.io/proto/otlp/collector/logs/v1"
	coltracepb "go.opentelemetry.io/proto/otlp/collector/trace/v1"
	commonpb "go.opentelemetry.io/proto/otlp/common/v1"
	logspb "go.opentelemetry.io/proto/otlp/logs/v1"
	resourcepb "go.opentelemetry.io/proto/otlp/resource/v1"
	tracepb "go.opentelemetry.io/proto/otlp/trace/v1"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/protobuf/encoding/protowire"
	"google.golang.org/protobuf/proto"

	"github.com/eenchev/otel-swissknife/internal/arrow"
	"github.com/eenchev/otel-swissknife/internal/model"
)

// The time between two sends of each protocol.
const (
	zipkinEvery     = time.Second
	prometheusEvery = 5 * time.Second
	arrowEvery      = 10 * time.Second
)

// arrowBatch is the spans and the logs of one Arrow batch. In a small
// batch, Arrow is larger than plain OTLP: each batch has the schemas.
const arrowBatch = 100

// every calls send for each interval until ctx ends. The proxy starts after
// the feed: the errors before the first good send are normal.
func every(ctx context.Context, interval time.Duration, name string, send func(ctx context.Context, n int) error) {
	t := time.NewTicker(interval)
	defer t.Stop()
	works := false
	for n := 0; ; n++ {
		sctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		err := send(sctx, n)
		cancel()
		if err == nil && !works {
			works = true
			log.Printf("%s: the proxy accepts the data", name)
		}
		if err != nil && works && ctx.Err() == nil {
			log.Printf("%s: %v", name, err)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// post sends a body to the HTTP receiver of the proxy.
func post(ctx context.Context, url, agent string, headers map[string]string, body []byte) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", agent)
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode/100 != 2 {
		text, _ := io.ReadAll(io.LimitReader(res.Body, 512))
		return fmt.Errorf("%s: %s", res.Status, text)
	}
	return nil
}

// sendZipkin sends one trace of a "shipping" service as Zipkin v2 JSON.
func sendZipkin(ctx context.Context, base string, n int) error {
	return post(ctx, base+"/api/v2/spans", "demo-zipkin",
		map[string]string{"Content-Type": "application/json"}, zipkinTrace(time.Now(), n))
}

// zipkinTrace is a server span and the span of its call to a carrier.
func zipkinTrace(now time.Time, n int) []byte {
	trace, parent := hex.EncodeToString(randomID(16)), hex.EncodeToString(randomID(8))
	local := map[string]any{"serviceName": "shipping"}
	call := map[string]any{"http.method": "GET", "http.path": "/v1/quotes", "http.status_code": "200"}
	if failed(n) {
		call["http.status_code"], call["error"] = "503", "carrier not available"
	}
	b, err := json.Marshal([]map[string]any{
		{
			"traceId": trace, "id": parent, "name": "post /shipments", "kind": "SERVER", "localEndpoint": local,
			"timestamp": now.Add(-60 * time.Millisecond).UnixMicro(), "duration": 60_000,
			"tags": map[string]string{"http.method": "POST", "http.path": "/shipments", "http.status_code": "201"},
		},
		{
			"traceId": trace, "id": hex.EncodeToString(randomID(8)), "parentId": parent,
			"name": "get /v1/quotes", "kind": "CLIENT", "localEndpoint": local,
			"remoteEndpoint": map[string]any{"serviceName": "carrier"},
			"timestamp":      now.Add(-50 * time.Millisecond).UnixMicro(), "duration": 40_000, "tags": call,
		},
	})
	if err != nil {
		panic(err) // the values are strings and numbers only
	}
	return b
}

// sendPrometheus sends the metrics of a node exporter with Prometheus remote write 1.0.
func sendPrometheus(ctx context.Context, base string) error {
	return post(ctx, base+"/api/v1/write", "demo-prometheus", map[string]string{
		"Content-Type": "application/x-protobuf", "Content-Encoding": "snappy",
		"X-Prometheus-Remote-Write-Version": "0.1.0",
	}, s2.EncodeSnappy(nil, writeRequest(time.Now())))
}

// writeRequest is a prometheus.WriteRequest with some node metrics.
func writeRequest(now time.Time) []byte {
	up := float64(now.Unix() % 1_000_000)
	wave := math.Sin(2 * math.Pi * float64(now.UnixMilli()%loop.Milliseconds()) / float64(loop.Milliseconds()))
	var out []byte
	add := func(name string, value float64, labels ...string) {
		out = protowire.AppendTag(out, 1, protowire.BytesType)
		out = protowire.AppendBytes(out, timeSeries(now, value, append([]string{
			"__name__", name, "instance", "node-1:9100", "job", "node",
		}, labels...)))
	}
	add("node_cpu_seconds_total", up*0.7, "mode", "idle")
	add("node_cpu_seconds_total", up*0.2, "mode", "user")
	add("node_cpu_seconds_total", up*0.1, "mode", "system")
	add("node_load1", 1.5+wave)
	add("node_memory_MemAvailable_bytes", math.Round((6+wave)*(1<<30)))
	add("node_filesystem_avail_bytes", 80<<30, "mountpoint", "/")
	return out
}

// timeSeries is a prometheus.TimeSeries with one sample.
func timeSeries(now time.Time, value float64, labels []string) []byte {
	var out []byte
	for i := 0; i < len(labels); i += 2 {
		var l []byte
		l = protowire.AppendTag(l, 1, protowire.BytesType)
		l = protowire.AppendString(l, labels[i])
		l = protowire.AppendTag(l, 2, protowire.BytesType)
		l = protowire.AppendString(l, labels[i+1])
		out = protowire.AppendTag(out, 1, protowire.BytesType)
		out = protowire.AppendBytes(out, l)
	}
	var s []byte
	s = protowire.AppendTag(s, 1, protowire.Fixed64Type)
	s = protowire.AppendFixed64(s, math.Float64bits(value))
	s = protowire.AppendTag(s, 2, protowire.VarintType)
	s = protowire.AppendVarint(s, uint64(now.UnixMilli()))
	out = protowire.AppendTag(out, 2, protowire.BytesType)
	return protowire.AppendBytes(out, s)
}

// arrowSender sends the data of a "notification" service as OTel Arrow batches.
type arrowSender struct {
	conn *grpc.ClientConn
	exp  *arrow.Exporter
}

func newArrowSender(addr string) (*arrowSender, error) {
	conn, err := grpc.NewClient(addr, grpc.WithTransportCredentials(insecure.NewCredentials()),
		grpc.WithUserAgent("demo-otelarrow"))
	if err != nil {
		return nil, fmt.Errorf("arrow: %w", err)
	}
	return &arrowSender{conn: conn, exp: arrow.NewExporter(conn, "demofeed", nil)}, nil
}

func (a *arrowSender) close() {
	a.exp.Close()
	_ = a.conn.Close()
}

func (a *arrowSender) send(ctx context.Context, n int) error {
	spans, logs := notifications(time.Now(), n)
	for _, m := range []struct {
		sig model.Signal
		req proto.Message
	}{{model.Traces, spans}, {model.Logs, logs}} {
		b, err := proto.Marshal(m.req)
		if err != nil {
			return err
		}
		if err := a.exp.Send(ctx, m.sig, b, nil); err != nil {
			return err
		}
	}
	return nil
}

// notifier is the resource of the made-up notification service.
var notifier = &resourcepb.Resource{Attributes: []*commonpb.KeyValue{
	str("service.name", "notification"),
	str("service.version", "1.9.2"),
	str("k8s.namespace.name", "shop"),
	str("k8s.pod.name", "notification-7d5b8c6f4-q9z8w"),
}}

// notifications are the spans of a batch of sent messages, and the log of each one.
func notifications(now time.Time, n int) (*coltracepb.ExportTraceServiceRequest, *collogspb.ExportLogsServiceRequest) {
	spans := make([]*tracepb.Span, 0, arrowBatch)
	logs := make([]*logspb.LogRecord, 0, arrowBatch)
	for i := range arrowBatch {
		// The messages of the batch, over the time since the batch before.
		end := now.Add(-arrowEvery * time.Duration(arrowBatch-1-i) / arrowBatch)
		channel := []string{"push", "sms"}[i%2]
		trace, span := randomID(16), randomID(8)
		st, sev, text := tracepb.Status_STATUS_CODE_OK, logspb.SeverityNumber_SEVERITY_NUMBER_INFO, "INFO"
		body := fmt.Sprintf("%s message sent for order %d", channel, orderAt(end))
		if failed(n*arrowBatch + i) {
			st, sev, text = tracepb.Status_STATUS_CODE_ERROR, logspb.SeverityNumber_SEVERITY_NUMBER_ERROR, "ERROR"
			body = fmt.Sprintf("%s message not sent for order %d", channel, orderAt(end))
		}
		spans = append(spans, &tracepb.Span{
			TraceId: trace, SpanId: span, Name: "send notification", Kind: tracepb.Span_SPAN_KIND_PRODUCER,
			StartTimeUnixNano: nanos(end.Add(-25 * time.Millisecond)), EndTimeUnixNano: nanos(end),
			Status:     &tracepb.Status{Code: st},
			Attributes: []*commonpb.KeyValue{str("messaging.operation.type", "send"), str("app.channel", channel)},
		})
		logs = append(logs, &logspb.LogRecord{
			TimeUnixNano: nanos(end), SeverityNumber: sev, SeverityText: text, TraceId: trace, SpanId: span,
			Body:       &commonpb.AnyValue{Value: &commonpb.AnyValue_StringValue{StringValue: body}},
			Attributes: []*commonpb.KeyValue{str("app.channel", channel)},
		})
	}
	scope := &commonpb.InstrumentationScope{Name: "shop.notification"}
	rs := &tracepb.ResourceSpans{Resource: notifier, ScopeSpans: []*tracepb.ScopeSpans{{Scope: scope, Spans: spans}}}
	rl := &logspb.ResourceLogs{Resource: notifier, ScopeLogs: []*logspb.ScopeLogs{{Scope: scope, LogRecords: logs}}}
	return &coltracepb.ExportTraceServiceRequest{ResourceSpans: []*tracepb.ResourceSpans{rs}},
		&collogspb.ExportLogsServiceRequest{ResourceLogs: []*logspb.ResourceLogs{rl}}
}
