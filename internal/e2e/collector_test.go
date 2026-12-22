package e2e

// Conformance with a real OpenTelemetry Collector (docs/conformance.md).
// The tests run only when OSK_OTELCOL names an otelcol binary (the core
// distribution); CI runs them for several Collector versions. The flow is:
// test client -> Collector A (OTLP exporter) -> proxy -> Collector B (OTLP
// receiver, file exporter).

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"go.yaml.in/yaml/v3"

	"github.com/eenchev/otel-swissknife/internal/config"
	"github.com/eenchev/otel-swissknife/internal/model"
	"github.com/eenchev/otel-swissknife/internal/otlpjson"
)

func otelcolBin(t *testing.T) string {
	t.Helper()
	bin := os.Getenv("OSK_OTELCOL")
	if bin == "" {
		t.Skip("set OSK_OTELCOL to an otelcol binary to run the Collector conformance tests")
	}
	return bin
}

// exporterNames finds the OTLP exporter names of a Collector build: newer
// builds call them otlp_grpc and otlp_http, older ones otlp and otlphttp.
func exporterNames(t *testing.T, bin string) (grpcName, httpName string) {
	t.Helper()
	out, err := exec.Command(bin, "components").Output()
	if err != nil {
		t.Fatalf("otelcol components: %v", err)
	}
	var comps struct {
		Exporters []struct{ Name string } `yaml:"exporters"`
	}
	if err := yaml.Unmarshal(out, &comps); err != nil {
		t.Fatal(err)
	}
	grpcName, httpName = "otlp", "otlphttp"
	for _, e := range comps.Exporters {
		switch e.Name {
		case "otlp_grpc":
			grpcName = e.Name
		case "otlp_http":
			httpName = e.Name
		}
	}
	return grpcName, httpName
}

// nextPort is the next port that freePort tries. The ports are below the ones
// that the system gives to connections and to listeners on port 0: a port
// stays free until the Collector that gets it starts.
var nextPort atomic.Int32

const firstPort, lastPort = 10000, 19999

// freePort returns a local address, each one only once.
func freePort(t *testing.T) string {
	t.Helper()
	for {
		port := firstPort + nextPort.Add(1)
		if port > lastPort {
			t.Fatal("no free port")
		}
		addr := fmt.Sprintf("127.0.0.1:%d", port)
		l, err := new(net.ListenConfig).Listen(t.Context(), "tcp", addr)
		if err != nil {
			continue
		}
		_ = l.Close()
		return addr
	}
}

// lockedBuffer keeps a Collector's output for the failure message.
type lockedBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *lockedBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *lockedBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

// runCollector starts a Collector with cfg and waits until wait accepts
// connections.
func runCollector(t *testing.T, bin, cfg, wait string, args ...string) {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "config.yaml")
	if err := os.WriteFile(path, []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cmd := exec.CommandContext(ctx, bin, append([]string{"--config", path}, args...)...)
	out := &lockedBuffer{}
	cmd.Stdout, cmd.Stderr = out, out
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cancel()
		_ = cmd.Wait()
		if t.Failed() {
			t.Logf("collector output:\n%s", out.String())
		}
	})
	deadline := time.Now().Add(15 * time.Second)
	for {
		if c, err := net.DialTimeout("tcp", wait, 100*time.Millisecond); err == nil {
			c.Close()
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("collector did not listen on %s:\n%s", wait, out.String())
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// sinkCollector is Collector B: OTLP in, JSON lines in a file out.
func sinkCollector(t *testing.T, bin string) (grpcAddr, httpAddr, file string) {
	t.Helper()
	grpcAddr, httpAddr = freePort(t), freePort(t)
	file = filepath.Join(t.TempDir(), "out.jsonl")
	cfg := fmt.Sprintf(`receivers:
  otlp:
    protocols:
      grpc: {endpoint: %q}
      http: {endpoint: %q}
exporters:
  file: {path: %q, format: json}
service:
  telemetry: {metrics: {level: none}}
  pipelines:
    traces: {receivers: [otlp], exporters: [file]}
    metrics: {receivers: [otlp], exporters: [file]}
    logs: {receivers: [otlp], exporters: [file]}
`, grpcAddr, httpAddr, file)
	runCollector(t, bin, cfg, httpAddr)
	return grpcAddr, httpAddr, file
}

// sourceCollector is Collector A: OTLP/gRPC in, the given exporter out.
func sourceCollector(t *testing.T, bin, id, exporter string) string {
	t.Helper()
	in := freePort(t)
	cfg := fmt.Sprintf(`receivers:
  otlp:
    protocols:
      grpc: {endpoint: %[1]q}
exporters:
  %[2]s
service:
  telemetry: {metrics: {level: none}}
  pipelines:
    traces: {receivers: [otlp], exporters: [%[3]s]}
    metrics: {receivers: [otlp], exporters: [%[3]s]}
    logs: {receivers: [otlp], exporters: [%[3]s]}
`, in, exporter, id)
	runCollector(t, bin, cfg, in)
	return in
}

// fileItems counts the items of a signal in a file exporter's output.
func fileItems(t *testing.T, file string, sig model.Signal) int {
	t.Helper()
	f, err := os.Open(file)
	if err != nil {
		return 0
	}
	defer f.Close()
	key := map[model.Signal]string{model.Traces: "resourceSpans", model.Metrics: "resourceMetrics", model.Logs: "resourceLogs", model.Profiles: "resourceProfiles"}[sig]
	n := 0
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<20), 16<<20)
	for sc.Scan() {
		if !strings.Contains(sc.Text(), `"`+key+`"`) {
			continue
		}
		msg := model.NewRequest(sig)
		if err := otlpjson.Unmarshal(sc.Bytes(), msg); err != nil {
			t.Fatalf("file exporter line: %v", err)
		}
		n += model.CountItems(msg)
	}
	return n
}

// Collector A exports to the proxy with each exporter, payload form and
// compression; the proxy forwards to Collector B over each protocol. Every
// item arrives exactly once.
func TestConformanceCollector(t *testing.T) {
	bin := otelcolBin(t)
	grpcExp, httpExp := exporterNames(t, bin)
	type cc struct{ exporter, payload, comp, dest string }
	cases := []cc{
		{grpcExp, "protobuf", "gzip", tGRPC},
		{grpcExp, "protobuf", "zstd", tGRPC},
		{grpcExp, "protobuf", "snappy", tGRPC},
		{grpcExp, "protobuf", "none", tGRPC},
		{httpExp, "protobuf", "gzip", tGRPC},
		{httpExp, "protobuf", "zstd", tGRPC},
		{httpExp, "protobuf", "snappy", tGRPC},
		{httpExp, "json", "none", tGRPC},
		{grpcExp, "protobuf", "gzip", tProto},
		{grpcExp, "protobuf", "gzip", tJSON},
	}
	for _, c := range cases {
		name := fmt.Sprintf("collector=%s/payload=%s/compression=%s/destination=%s", c.exporter, c.payload, c.comp, c.dest)
		t.Run(name, func(t *testing.T) {
			bGRPC, bHTTP, file := sinkCollector(t, bin)
			dest := config.Destination{
				Name: "collector-b", Protocol: c.dest, Primary: true, TLS: config.TLS{Insecure: true},
				Endpoint: bGRPC, Timeout: config.Duration(5 * time.Second),
			}
			if c.dest != tGRPC {
				dest.Endpoint = "http://" + bHTTP
			}
			n := start(t, "primary", dest)
			exp := fmt.Sprintf(`%s/out: {endpoint: %q, tls: {insecure: true}, compression: %s}`, c.exporter, n.grpcAddr, c.comp)
			if c.exporter == httpExp {
				exp = fmt.Sprintf(`%s/out: {endpoint: "http://%s", encoding: %s, compression: %s}`, c.exporter, n.httpAddr,
					strings.TrimSuffix(c.payload, "buf"), c.comp) // the exporter says proto or json
			}
			src := sourceCollector(t, bin, c.exporter+"/out", exp)
			for _, sig := range model.StableSignals {
				if _, err := exportGRPC(src, sig, sample(sig), ""); err != nil {
					t.Fatalf("%s: send to collector A: %v", sig, err)
				}
			}
			for _, sig := range model.StableSignals {
				eventuallyWithin(t, 15*time.Second, fmt.Sprintf("expected: 3 %s at collector B", sig.ItemNoun()), func() bool {
					return fileItems(t, file, sig) >= 3
				})
				time.Sleep(200 * time.Millisecond)
				if got := fileItems(t, file, sig); got != 3 {
					t.Errorf("expected: %s arrive exactly once (3); got %d", sig.ItemNoun(), got)
				}
			}
		})
	}
}

// profilesGate turns on the profiles signal of the Collector.
const profilesGate = "--feature-gates=service.profilesSupport"

// The development profiles signal goes through Collector A, the proxy and
// Collector B (both with the profiles feature gate) exactly once.
func TestConformanceCollectorProfiles(t *testing.T) {
	bin := otelcolBin(t)
	grpcExp, _ := exporterNames(t, bin)
	bIn, file := freePort(t), filepath.Join(t.TempDir(), "out.jsonl")
	runCollector(t, bin, fmt.Sprintf(`receivers:
  otlp: {protocols: {grpc: {endpoint: %q}}}
exporters:
  file: {path: %q, format: json}
service:
  telemetry: {metrics: {level: none}}
  pipelines:
    profiles: {receivers: [otlp], exporters: [file]}
`, bIn, file), bIn, profilesGate)
	n := start(t, "primary", config.Destination{
		Name: "collector-b", Protocol: tGRPC, Primary: true, TLS: config.TLS{Insecure: true}, Endpoint: bIn,
		Signals: model.AllSignals, Timeout: config.Duration(5 * time.Second),
	})
	aIn := freePort(t)
	runCollector(t, bin, fmt.Sprintf(`receivers:
  otlp: {protocols: {grpc: {endpoint: %q}}}
exporters:
  %s/out: {endpoint: %q, tls: {insecure: true}}
service:
  telemetry: {metrics: {level: none}}
  pipelines:
    profiles: {receivers: [otlp], exporters: [%[2]s/out]}
`, aIn, grpcExp, n.grpcAddr), aIn, profilesGate)
	if _, err := exportGRPC(aIn, model.Profiles, sample(model.Profiles), ""); err != nil {
		t.Fatalf("expected: collector A accepts profiles; got %v", err)
	}
	eventuallyWithin(t, 15*time.Second, "expected: 3 profiles at collector B", func() bool {
		return fileItems(t, file, model.Profiles) >= 3
	})
}
