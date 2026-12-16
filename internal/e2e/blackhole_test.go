package e2e

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/eenchev/otel-swissknife/internal/compose"
	"github.com/eenchev/otel-swissknife/internal/config"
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
