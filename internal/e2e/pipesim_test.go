package e2e

import (
	"bytes"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/eenchev/otel-swissknife/internal/model"
	"github.com/eenchev/otel-swissknife/internal/pipesim"
)

type simAnswer struct {
	Items   int             `json:"items"`
	Current *pipesim.Report `json:"current"`
	Draft   *pipesim.Report `json:"draft"`
}

func postSim(t *testing.T, n *node, body map[string]string) (code int, ans simAnswer, raw string) {
	t.Helper()
	b, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	res, err := http.Post(n.api.URL+"/api/v1/pipeline/simulate", "application/json", bytes.NewReader(b))
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	var buf bytes.Buffer
	_, _ = buf.ReadFrom(res.Body)
	_ = json.Unmarshal(buf.Bytes(), &ans)
	return res.StatusCode, ans, buf.String()
}

// The simulation replays the live tails through the live and a draft
// pipeline, and sends nothing to the destination.
func TestPipelineSimulation(t *testing.T) {
	b := newFakeBackend(t, nil)
	dest := backendDest(b, tGRPC, "", false)
	dest.Headers = map[string]string{"authorization": "Bearer secret"}
	n := start(t, "primary", dest)
	expectOK(t, b, model.Traces, sendOTLP(t, n, tGRPC, model.Traces, sample(model.Traces), ""))
	expectOK(t, b, model.Logs, sendOTLP(t, n, tGRPC, model.Logs, sample(model.Logs), ""))
	eventually(t, "the tails to hold the items", func() bool {
		_, a, _ := postSim(t, n, map[string]string{})
		return a.Items == 6
	})

	var tmpl struct{ Draft string }
	getJSON(t, n.api.URL+"/api/v1/pipeline/simulate/draft", &tmpl)
	if !strings.Contains(tmpl.Draft, "name: backend") || strings.Contains(tmpl.Draft, "secret") {
		t.Fatalf("draft template:\n%s", tmpl.Draft)
	}

	draft := `processors:
  - name: drop-b
    type: filter
    signal: traces
    conditions: ['span.name == "b"']
destinations:
  - {name: backend, endpoint: x:4317, signals: [traces]}
`
	code, a, raw := postSim(t, n, map[string]string{"draft": draft})
	if code != http.StatusOK {
		t.Fatalf("status %d: %s", code, raw)
	}
	if got := a.Current.Stages[3].Out.Items; got != 6 {
		t.Errorf("current routed %d items, want 6", got)
	}
	if got := a.Draft.Stages[1].Out.Items; got != 5 {
		t.Errorf("draft after the filter: %d items, want 5", got)
	}
	if d := a.Draft.Destinations[0]; d.Routed.Items != 2 || len(d.Reasons) != 1 {
		t.Errorf("draft destination: %+v", d)
	}
	time.Sleep(100 * time.Millisecond)
	if at, _ := b.counts(model.Traces); at != 1 {
		t.Errorf("the simulation sent data: %d attempts at the backend", at)
	}
	for _, bad := range []string{"nope: 1", "processors: [{type: filter, signal: traces, conditions: ['bad(']}]", ":"} {
		if code, _, _ := postSim(t, n, map[string]string{"draft": bad}); code != http.StatusBadRequest {
			t.Errorf("draft %q: status %d, want 400", bad, code)
		}
	}
	if code, _, _ := postSim(t, n, map[string]string{"capture": "nope"}); code != http.StatusNotFound {
		t.Errorf("unknown capture: status %d", code)
	}
}
