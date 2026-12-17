package e2e

import (
	"bytes"
	"net/http"
	"strings"
	"testing"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"

	"github.com/eenchev/otel-swissknife/internal/config"
)

func faulty(f config.Faults) config.Destination {
	return config.Destination{
		Name: "hole", Type: config.TypeBlackhole, Primary: true, Faults: &f,
		Timeout: config.Duration(300 * time.Millisecond),
	}
}

func httpExport(t *testing.T, addr string) int {
	t.Helper()
	b, _ := proto.Marshal(sampleTraces())
	res, err := http.Post("http://"+addr+"/v1/traces", "application/x-protobuf", bytes.NewReader(b))
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	return res.StatusCode
}

// Faults on the primary reach the exporter as a real backend's would.
func TestFaultInjection(t *testing.T) {
	proxy := start(t, "primary", faulty(config.Faults{ErrorPercent: 100, ErrorCode: "resource_exhausted"}))
	_, err := exportTraces(t, proxy.grpcAddr, sampleTraces())
	if status.Code(err) != codes.ResourceExhausted {
		t.Errorf("gRPC client got %v, want ResourceExhausted", err)
	}
	if code := httpExport(t, proxy.httpAddr); code != http.StatusTooManyRequests {
		t.Errorf("HTTP client got %d, want 429", code)
	}
	body := metricsBody(t, proxy.api.URL)
	for _, want := range []string{
		`otel_swissknife_destination_injected_faults_total{destination="hole",protocol="blackhole",kind="error"} 2`,
		`otel_swissknife_destination_health{destination="hole",protocol="blackhole",state="failing"} 1`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("metrics lack %s", want)
		}
	}

	update := func(f config.Faults) {
		t.Helper()
		if _, err := proxy.p.Forward.Update("hole", faulty(f)); err != nil {
			t.Fatal(err)
		}
	}
	update(config.Faults{PartialPercent: 100, PartialRejected: 5})
	resp, err := exportTraces(t, proxy.grpcAddr, sampleTraces())
	if err != nil || resp.GetPartialSuccess().GetRejectedSpans() != 2 {
		t.Errorf("want partial success with the 2 spans rejected, got %v %v", resp, err)
	}

	update(config.Faults{Latency: config.Duration(150 * time.Millisecond)})
	t0 := time.Now()
	if _, err := exportTraces(t, proxy.grpcAddr, sampleTraces()); err != nil {
		t.Errorf("with latency: %v", err)
	}
	if d := time.Since(t0); d < 150*time.Millisecond {
		t.Errorf("answered in %v, want at least the injected 150ms", d)
	}

	update(config.Faults{TimeoutPercent: 100})
	if _, err := exportTraces(t, proxy.grpcAddr, sampleTraces()); status.Code(err) != codes.DeadlineExceeded {
		t.Errorf("want DeadlineExceeded, got %v", err)
	}

	update(config.Faults{ErrorPercent: 100, Disabled: true})
	if _, err := exportTraces(t, proxy.grpcAddr, sampleTraces()); err != nil {
		t.Errorf("disabled faults still injected: %v", err)
	}
}

func TestFaultValidation(t *testing.T) {
	for _, f := range []config.Faults{{ErrorPercent: 101}, {ErrorCode: "teapot", ErrorPercent: 1}, {Latency: -1}} {
		d := faulty(f)
		if err := d.Normalize(); err == nil {
			t.Errorf("faults %+v accepted", f)
		}
	}
}
