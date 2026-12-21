package e2e

import (
	"net/http"
	"strings"
	"testing"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/eenchev/otel-swissknife/internal/config"
	"github.com/eenchev/otel-swissknife/internal/receiver"
)

// The self-metric groups are listed, refused when wrong, and switch the
// families on /metrics.
func TestSelfMetricGroups(t *testing.T) {
	proxy := start(t, "primary", config.Destination{Name: "hole", Type: config.TypeBlackhole})
	base := proxy.api.URL + "/api/v1/self-metrics"
	var list struct {
		Groups []struct {
			Name    string
			Enabled bool
			Always  bool
		}
	}
	getJSON(t, base, &list)
	// Only the groups of the role: the standalone role has no ingest, analyzer
	// and cluster groups.
	if len(list.Groups) != len(config.GroupsOf(config.RoleStandalone)) || list.Groups[0].Name != config.GroupCore || !list.Groups[0].Always {
		t.Fatalf("groups %+v", list.Groups)
	}
	if body := metricsBody(t, proxy.api.URL); !strings.Contains(body, "go_goroutines ") {
		t.Fatalf("runtime group missing by default:\n%s", body)
	}
	for _, bad := range []map[string]bool{{"nope": true}, {config.GroupCore: false}} {
		if code, _ := putJSON(t, base, config.SelfMetrics{Groups: bad}); code != http.StatusBadRequest {
			t.Errorf("groups %v: %d, want 400", bad, code)
		}
	}
	off := config.SelfMetrics{Groups: map[string]bool{"runtime": false, "destinations": false}}
	if code, out := putJSON(t, base, off); code != http.StatusOK {
		t.Fatalf("set: %d %s", code, out)
	}
	body := metricsBody(t, proxy.api.URL)
	for _, gone := range []string{"go_goroutines", "otel_swissknife_destination_health"} {
		if strings.Contains(body, gone) {
			t.Errorf("%s still exported", gone)
		}
	}
	if !strings.Contains(body, "otel_swissknife_build_info") {
		t.Error("core group missing")
	}
}

// Turning the group destination_histograms on in the UI starts the
// histograms at once, without a restart.
func TestHistogramGroupAppliesAtOnce(t *testing.T) {
	proxy := start(t, "primary", config.Destination{Name: "hole", Type: config.TypeBlackhole})
	base := proxy.api.URL + "/api/v1/self-metrics"
	on := config.SelfMetrics{Groups: map[string]bool{"destination_histograms": true}}
	if code, out := putJSON(t, base, on); code != http.StatusOK {
		t.Fatalf("set: %d %s", code, out)
	}
	if _, err := exportTraces(t, proxy.grpcAddr, sampleTraces()); err != nil {
		t.Fatal(err)
	}
	if body := metricsBody(t, proxy.api.URL); !strings.Contains(body, "otel_swissknife_destination_send_latency_seconds_count") {
		t.Errorf("no histogram after the group was turned on:\n%s", body)
	}
	if code, out := putJSON(t, base, config.SelfMetrics{}); code != http.StatusOK {
		t.Fatalf("set: %d %s", code, out)
	}
	if body := metricsBody(t, proxy.api.URL); strings.Contains(body, "otel_swissknife_destination_send_latency_seconds") {
		t.Error("histogram still exported after the group was turned off")
	}
	var dests struct {
		Destinations []struct {
			Histograms any `json:"histograms"`
		} `json:"destinations"`
	}
	getJSON(t, proxy.api.URL+"/api/v1/destinations", &dests)
	if len(dests.Destinations) != 1 || dests.Destinations[0].Histograms != nil {
		t.Errorf("histograms still kept: %+v", dests)
	}
}

// A request without a valid receiver token is refused and counted as rejected, with
// the reason unauthenticated, on HTTP and on gRPC.
func TestUnauthenticatedCounted(t *testing.T) {
	proxy := start(t, "async")
	tokens := config.Listener{Listen: "127.0.0.1:0", Tokens: []string{"0123456789abcdef-token"}}
	for _, k := range []string{receiver.GRPC, receiver.HTTP} {
		if err := proxy.recv.Apply(k, tokens); err != nil {
			t.Fatal(err)
		}
	}
	st := proxy.recv.Status()
	if code := httpExport(t, st[1].Address); code != http.StatusUnauthorized {
		t.Errorf("HTTP without a token: %d", code)
	}
	if _, err := exportTraces(t, st[0].Address, sampleTraces()); status.Code(err) != codes.Unauthenticated {
		t.Errorf("gRPC without a token: %v", err)
	}
	body := metricsBody(t, proxy.api.URL)
	if _, err := exportTraces(t, st[0].Address, sampleTraces(), "authorization", "Bearer 0123456789abcdef-token"); err != nil {
		t.Errorf("gRPC with the token: %v", err)
	}
	{
		want := `otel_swissknife_rejected_requests_total{signal="traces",reason="unauthenticated"} 2`
		if !strings.Contains(body, want) {
			t.Errorf("metrics lack %s", want)
		}
	}
}
