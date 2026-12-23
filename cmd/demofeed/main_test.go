package main

import (
	"bytes"
	"context"
	"errors"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/twmb/franz-go/pkg/kgo"
	collogspb "go.opentelemetry.io/proto/otlp/collector/logs/v1"
	coltracepb "go.opentelemetry.io/proto/otlp/collector/trace/v1"
	"google.golang.org/protobuf/proto"

	"github.com/eenchev/otel-swissknife/internal/objstore"
	"github.com/eenchev/otel-swissknife/internal/opamp"
	"github.com/eenchev/otel-swissknife/internal/storage"
)

func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(15 * time.Second); time.Now().Before(end); time.Sleep(50 * time.Millisecond) {
		if ok() {
			return
		}
	}
	t.Fatalf("timed out: %s", what)
}

func TestWaveRate(t *testing.T) {
	lo, hi := 100.0, 0.0
	for s := range 60 {
		r := waveRate(5, time.Duration(s)*time.Second, 0)
		lo, hi = min(lo, r), max(hi, r)
	}
	if lo < 1.9 || lo > 2.1 || hi < 7.9 || hi > 8.1 {
		t.Errorf("range %v..%v, want 2..8", lo, hi)
	}
	if waveRate(5, 7*time.Second, 1) != waveRate(5, 67*time.Second, 1) {
		t.Error("the wave does not repeat each loop")
	}
}

func TestPayloads(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	tr := traces(now, 0)
	spans := tr.GetResourceSpans()[0].GetScopeSpans()[0].GetSpans()
	if len(spans) != 2 || len(spans[0].GetTraceId()) != 16 || spans[1].GetParentSpanId() == nil {
		t.Fatalf("spans %v", spans)
	}
	if spans[0].GetEndTimeUnixNano() != nanos(now) || spans[0].GetStatus().GetCode() != 1 {
		t.Errorf("span %v", spans[0])
	}
	if c := traces(now, 9).GetResourceSpans()[0].GetScopeSpans()[0].GetSpans()[0].GetStatus().GetCode(); c != 2 {
		t.Errorf("step 9 status %v, want error", c)
	}
	if bytes.Equal(traces(now, 1).GetResourceSpans()[0].GetScopeSpans()[0].GetSpans()[0].GetTraceId(), spans[0].GetTraceId()) {
		t.Error("two traces have the same id")
	}
	rec := logRecords(now, 9).GetResourceLogs()[0].GetScopeLogs()[0].GetLogRecords()[0]
	if rec.GetSeverityText() != "ERROR" || rec.GetBody().GetStringValue() != "stock too low for order 40000" {
		t.Errorf("log %v", rec)
	}
	if logRecords(now, 0).GetResourceLogs()[0].GetScopeLogs()[0].GetLogRecords()[0].GetSeverityText() != "INFO" {
		t.Error("step 0 is not INFO")
	}
}

// The broker gets OTLP messages on the spans and logs topics.
func TestKafka(t *testing.T) {
	k, err := startKafka(0)
	if err != nil {
		t.Fatal(err)
	}
	defer k.close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go k.produce(ctx, 20, time.Now)
	cl, err := kgo.NewClient(kgo.SeedBrokers(k.addr), kgo.ConsumeTopics(spansTopic, logsTopic), kgo.ConsumeResetOffset(kgo.NewOffset().AtStart()))
	if err != nil {
		t.Fatal(err)
	}
	defer cl.Close()
	got := map[string]bool{}
	for len(got) < 2 {
		fctx, fcancel := context.WithTimeout(ctx, 15*time.Second)
		fetches := cl.PollFetches(fctx)
		err := fctx.Err()
		fcancel()
		if err != nil {
			t.Fatalf("poll: %v", err)
		}
		fetches.EachRecord(func(r *kgo.Record) {
			var m proto.Message = &collogspb.ExportLogsServiceRequest{}
			if r.Topic == spansTopic {
				m = &coltracepb.ExportTraceServiceRequest{}
			}
			if err := proto.Unmarshal(r.Value, m); err != nil {
				t.Errorf("%s: %v", r.Topic, err)
			}
			got[r.Topic] = true
		})
	}
}

// The agents connect over WebSocket and plain HTTP, apply or fail a remote
// config, and one goes offline.
func TestAgents(t *testing.T) {
	srv := opamp.New(opamp.Settings{})
	if err := srv.Start("127.0.0.1:0", nil); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = srv.Stop(context.Background()) }()
	all, err := startAgents(context.Background(), "ws://"+srv.Addr()+"/v1/opamp")
	if err != nil {
		t.Fatal(err)
	}
	defer all.stop(context.Background())
	eventually(t, "five agents, one offline", func() bool {
		up := 0
		for _, a := range srv.Agents() {
			if a.Connected {
				up++
			}
		}
		return len(srv.Agents()) == 5 && up == 4
	})
	gateway, node := agentID(t, srv, "gateway-7d9f8-xk2lp"), agentID(t, srv, "node-agent-ip-10-0-3-17")
	if _, err := srv.SetRemoteConfig(gateway, "receivers: {}\n"); err != nil {
		t.Fatal(err)
	}
	if _, err := srv.SetRemoteConfig(node, "receivers: {}\n"); err != nil {
		t.Fatal(err)
	}
	eventually(t, "remote config applied and failed", func() bool {
		g, _ := srv.Agent(gateway)
		n, _ := srv.Agent(node)
		return g.RemoteConfigStatus != nil && strings.EqualFold(g.RemoteConfigStatus.Status, "applied") &&
			len(g.EffectiveConfig) == 1 && g.EffectiveConfig[0].Body == "receivers: {}\n" &&
			n.RemoteConfigStatus != nil && strings.EqualFold(n.RemoteConfigStatus.Status, "failed")
	})
}

func agentID(t *testing.T, srv *opamp.Server, host string) string {
	t.Helper()
	for _, a := range srv.Agents() {
		if a.Host == host {
			return a.ID
		}
	}
	t.Fatalf("no agent on %s", host)
	return ""
}

// The shared storage of the distributed demo works on the S3 server.
func TestS3(t *testing.T) {
	ctx := context.Background()
	s, err := startS3(ctx, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer s.close()
	st, err := objstore.NewS3(storage.S3Config{
		Endpoint: s.addr, Bucket: s3Bucket, Region: "us-east-1", AccessKey: "demo", SecretKey: "demo-secret",
		Insecure: true, PathStyle: true,
	}, "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.Create(ctx, "a", []byte("one")); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Create(ctx, "a", []byte("two")); !errors.Is(err, objstore.ErrExists) {
		t.Errorf("second create: %v, want ErrExists", err)
	}
	if data, _, err := st.Get(ctx, "a", 10); err != nil || string(data) != "one" {
		t.Errorf("get: %q %v", data, err)
	}
	_, port, err := net.SplitHostPort(s.addr)
	if err != nil {
		t.Fatal(err)
	}
	if err := run(ctx, []string{"-kafka-port", "-1", "-opamp", "", "-s3-port", port}); err == nil {
		t.Error("a port in use is accepted")
	}
}

func TestRun(t *testing.T) {
	if err := run(context.Background(), []string{"-kafka-port", "0", "-s3-port", "0", "-opamp", "", "-http", "", "-arrow", "", "-duration", "300ms"}); err != nil {
		t.Fatal(err)
	}
	if err := run(context.Background(), []string{"-rate", "0"}); err == nil {
		t.Error("rate 0 accepted")
	}
	if err := run(context.Background(), []string{"-bad"}); err == nil {
		t.Error("bad flag accepted")
	}
	args := []string{
		"-kafka-port", "-1", "-s3-port", "-1", "-opamp", "ws://127.0.0.1:1/v1/opamp",
		"-http", "http://127.0.0.1:1", "-arrow", "127.0.0.1:1", "-duration", "100ms",
	}
	if err := run(context.Background(), args); err != nil {
		t.Fatal(err)
	}
}
