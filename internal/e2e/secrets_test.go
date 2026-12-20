package e2e

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/eenchev/otel-swissknife/internal/api"
	"github.com/eenchev/otel-swissknife/internal/compose"
	"github.com/eenchev/otel-swissknife/internal/config"
	"github.com/eenchev/otel-swissknife/internal/model"
	"github.com/eenchev/otel-swissknife/internal/receiver"
)

// TestAPIHidesSecrets checks the secrets that the security review found
// in API answers: receiver tokens in the live config, and destination
// header values with a plain name in a direct Composer send.
func TestAPIHidesSecrets(t *testing.T) {
	const token, dsn = "receiver-token-0123456789", "https://dsnkey42@api.example.com/1"
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(backend.Close)
	d := httpDest("vendor", backend.URL)
	d.Primary = true
	d.Headers = map[string]string{"uptrace-dsn": dsn, "x-scope-orgid": "tenant-a"}
	n := startWith(t, config.ModePrimary, func(s *api.Server) {
		if err := s.Receivers.Apply(receiver.HTTP, config.Listener{Listen: "127.0.0.1:0", Tokens: []string{token}}); err != nil {
			t.Fatal(err)
		}
	}, d)
	base := n.api.URL + "/api/v1"

	res, err := http.Get(base + "/config")
	if err != nil {
		t.Fatal(err)
	}
	live, _ := io.ReadAll(res.Body)
	res.Body.Close()
	if strings.Contains(string(live), token) || !strings.Contains(string(live), "<redacted>") {
		t.Errorf("live config shows the receiver token:\n%s", live)
	}

	var tpl struct {
		OTLP string `json:"otlp"`
	}
	getJSON(t, base+"/compose/template?signal=traces", &tpl)
	code, out := postJSON(t, base+"/compose/send", compose.SendRequest{
		Signal: model.Traces, OTLP: tpl.OTLP, Route: "direct", Target: compose.Target{Destination: "vendor"},
	})
	if code != http.StatusOK {
		t.Fatalf("send: %d %s", code, out)
	}
	var sent compose.Result
	if err := json.Unmarshal(out, &sent); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(out), "dsnkey42") || strings.Contains(string(out), "tenant-a") {
		t.Errorf("send shows destination header values: %s", out)
	}
	if !strings.Contains(sent.Reproduce, "uptrace-dsn: <redacted>") {
		t.Errorf("reproduce: %q", sent.Reproduce)
	}
}

// TestBlackholeCannotReplaceDestination checks that the API cannot turn a
// destination of the config file into a black hole.
func TestBlackholeCannotReplaceDestination(t *testing.T) {
	n := start(t, config.ModePrimary, httpDest("real", "http://127.0.0.1:1"),
		config.Destination{Name: "hole", Type: config.TypeBlackhole})
	base := n.api.URL + "/api/v1/destinations/"
	hole := config.Destination{Name: "real", Type: config.TypeBlackhole}
	if code, out := putJSON(t, base+"real", hole); code != http.StatusForbidden {
		t.Errorf("real -> black hole: %d %s, want 403", code, out)
	}
	hole.Name = "hole"
	if code, out := putJSON(t, base+"hole", hole); code != http.StatusOK {
		t.Errorf("update a black hole: %d %s", code, out)
	}
}
