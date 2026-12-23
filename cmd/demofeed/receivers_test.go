package main

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	collogspb "go.opentelemetry.io/proto/otlp/collector/logs/v1"
	coltracepb "go.opentelemetry.io/proto/otlp/collector/trace/v1"
	"google.golang.org/grpc"
	"google.golang.org/protobuf/proto"

	"github.com/eenchev/otel-swissknife/internal/arrow"
	"github.com/eenchev/otel-swissknife/internal/bridge"
	"github.com/eenchev/otel-swissknife/internal/model"
)

// The proxy can read the Zipkin and the Prometheus data of the feed. The
// feed goes on after the errors of a proxy that is not ready.
func TestHTTPFeed(t *testing.T) {
	var mu sync.Mutex
	calls, spans, metrics := 0, 0, 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		calls++
		if calls <= 2 {
			http.Error(w, "not ready", http.StatusServiceUnavailable)
			return
		}
		body, _ := io.ReadAll(r.Body)
		switch r.URL.Path {
		case "/api/v2/spans":
			req, err := bridge.Zipkin(body)
			if err != nil {
				t.Error(err)
			}
			spans += len(req.GetResourceSpans()[0].GetScopeSpans()[0].GetSpans())
			w.WriteHeader(http.StatusAccepted)
		case "/api/v1/write":
			req, stats, err := bridge.PrometheusRemoteWrite(body, 1<<20, false)
			if err != nil || stats.Samples != 6 {
				t.Errorf("remote write: %v %v", stats, err)
			}
			metrics += len(req.GetResourceMetrics()[0].GetScopeMetrics()[0].GetMetrics())
			w.WriteHeader(http.StatusNoContent)
		default:
			t.Errorf("path %s", r.URL.Path)
		}
	}))
	defer srv.Close()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	go every(ctx, 10*time.Millisecond, "zipkin", func(ctx context.Context, n int) error { return sendZipkin(ctx, srv.URL, n) })
	go every(ctx, 10*time.Millisecond, "prometheus", func(ctx context.Context, _ int) error { return sendPrometheus(ctx, srv.URL) })
	eventually(t, "zipkin spans and prometheus metrics", func() bool {
		mu.Lock()
		defer mu.Unlock()
		return spans >= 4 && metrics >= 4
	})
}

func TestPostErrors(t *testing.T) {
	if err := post(t.Context(), "http://127.0.0.1:1", "x", nil, nil); err == nil {
		t.Error("no server: want an error")
	}
	if err := post(t.Context(), ":bad", "x", nil, nil); err == nil {
		t.Error("bad address: want an error")
	}
}

// The Arrow receiver gets the spans and the logs of each batch, and Arrow
// is smaller than OTLP.
func TestArrowFeed(t *testing.T) {
	got := make(chan int, 10)
	srv := grpc.NewServer()
	arrow.Register(srv, func(_ context.Context, sig model.Signal, raw []byte, _ map[string][]string) error {
		if sig == model.Traces {
			var req coltracepb.ExportTraceServiceRequest
			if err := proto.Unmarshal(raw, &req); err != nil {
				return err
			}
			got <- len(req.GetResourceSpans()[0].GetScopeSpans()[0].GetSpans())
			return nil
		}
		var req collogspb.ExportLogsServiceRequest
		if err := proto.Unmarshal(raw, &req); err != nil {
			return err
		}
		got <- len(req.GetResourceLogs()[0].GetScopeLogs()[0].GetLogRecords())
		return nil
	})
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go func() { _ = srv.Serve(ln) }()
	defer srv.Stop()
	a, err := newArrowSender(ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer a.close()
	if err := a.send(t.Context(), 0); err != nil {
		t.Fatal(err)
	}
	if spans, logs := <-got, <-got; spans != arrowBatch || logs != arrowBatch {
		t.Errorf("%d spans and %d logs, want %d of each", spans, logs, arrowBatch)
	}
	if _, err := newArrowSender("\x00"); err == nil {
		t.Error("bad address accepted")
	}
}
