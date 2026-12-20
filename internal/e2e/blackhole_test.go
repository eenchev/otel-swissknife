package e2e

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/eenchev/otel-swissknife/internal/compose"
	"github.com/eenchev/otel-swissknife/internal/config"
	"github.com/eenchev/otel-swissknife/internal/forwarder"
	"github.com/eenchev/otel-swissknife/internal/model"
)

func TestBlackholePrimary(t *testing.T) {
	backend := start(t, "async")
	proxy := start(t, "primary",
		config.Destination{Name: "hole", Type: config.TypeBlackhole, Primary: true},
		httpDest("mirror", "http://"+backend.httpAddr))
	// The mirror is not primary: the black hole answers the client.
	if c, ok := proxy.p.Forward.Config("mirror"); !ok || c.Primary {
		t.Fatalf("mirror config %+v", c)
	}

	resp, err := exportTraces(t, proxy.grpcAddr, sampleTraces())
	if err != nil {
		t.Fatalf("export through black hole: %v", err)
	}
	if resp.GetPartialSuccess() != nil {
		t.Errorf("unexpected partial success %v", resp.GetPartialSuccess())
	}
	// Counted at the proxy and still mirrored.
	eventually(t, "mirror copy", func() bool { return backend.p.Stats.Get(model.Traces).Summary().Items == 2 })
	eventually(t, "black hole sent items", func() bool {
		for _, d := range proxy.p.Forward.List() {
			if d.Config.Name == "hole" {
				return d.SentItems == 2
			}
		}
		return false
	})

	// A resend straight to the black hole is answered OK, with no command to reproduce.
	base := proxy.api.URL + "/api/v1"
	var tpl struct {
		OTLP string `json:"otlp"`
	}
	getJSON(t, base+"/compose/template?signal=metrics", &tpl)
	code, out := postJSON(t, base+"/compose/send", compose.SendRequest{
		Signal: model.Metrics, OTLP: tpl.OTLP, Target: compose.Target{Destination: "hole"},
	})
	if code != http.StatusOK {
		t.Fatalf("send: %d %s", code, out)
	}
	var res compose.Result
	if err := json.Unmarshal(out, &res); err != nil {
		t.Fatal(err)
	}
	if len(res.Attempts) != 1 || res.Attempts[0].State != "ok" || res.Reproduce != "" {
		t.Errorf("send to black hole %+v", res)
	}
}

func TestNoDestinationsAnswersOK(t *testing.T) {
	proxy := start(t, "primary")
	if _, err := exportTraces(t, proxy.grpcAddr, sampleTraces()); err != nil {
		t.Fatalf("export with no destinations: %v", err)
	}
	eventually(t, "both spans counted", func() bool { return proxy.p.Stats.Get(model.Traces).Summary().Items == 2 })
}

// Opt-in destination histograms show in the status and, when exported, in /metrics.
func TestDestinationHistograms(t *testing.T) {
	proxy := start(t, "primary", config.Destination{Name: "hole", Type: config.TypeBlackhole})
	proxy.p.Forward.SetHistograms(true)
	if _, err := exportTraces(t, proxy.grpcAddr, sampleTraces()); err != nil {
		t.Fatal(err)
	}
	// The batch and payload samples are taken after the answer, one after
	// the other: wait for both.
	var h *forwarder.DestHistograms
	eventually(t, "the histograms", func() bool {
		var list struct{ Destinations []forwarder.Status }
		getJSON(t, proxy.api.URL+"/api/v1/destinations", &list)
		h = list.Destinations[0].Histograms
		return h != nil && h.Batch.Count == 1 && h.Payload.Count == 1
	})
	if h.Latency.Count != 1 || h.Batch.P50 == 0 || h.Payload.Count != 1 {
		t.Fatalf("histograms %+v", h)
	}
	// The histograms are a self-metric group that is off by default.
	if body := metricsBody(t, proxy.api.URL); strings.Contains(body, "otel_swissknife_destination_batch_items") {
		t.Fatal("histograms exported with the group off")
	}
	on := config.SelfMetrics{Groups: map[string]bool{"destination_histograms": true}}
	if code, out := putJSON(t, proxy.api.URL+"/api/v1/self-metrics", on); code != http.StatusOK {
		t.Fatalf("set groups: %d %s", code, out)
	}
	body := metricsBody(t, proxy.api.URL)
	if !strings.Contains(body, `otel_swissknife_destination_batch_items_bucket{destination="hole",protocol="blackhole",le="2"} 1`) {
		t.Errorf("metrics:\n%s", body)
	}
}

func metricsBody(t *testing.T, base string) string {
	t.Helper()
	res, err := http.Get(base + "/metrics")
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(res.Body)
	res.Body.Close()
	return string(body)
}
