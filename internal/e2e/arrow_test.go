package e2e

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/eenchev/otel-swissknife/internal/arrow"
	"github.com/eenchev/otel-swissknife/internal/compose"
	"github.com/eenchev/otel-swissknife/internal/config"
	"github.com/eenchev/otel-swissknife/internal/mcpserver"
	"github.com/eenchev/otel-swissknife/internal/model"
	"github.com/eenchev/otel-swissknife/internal/receiver"
)

// arrowAddr starts the Arrow receiver of n and returns its address.
func arrowAddr(t *testing.T, n *node) string {
	t.Helper()
	if err := n.recv.Apply(receiver.Arrow, config.Listener{Listen: "127.0.0.1:0"}); err != nil {
		t.Fatal(err)
	}
	for _, s := range n.recv.Status() {
		if s.Kind == receiver.Arrow && s.Running {
			return s.Address
		}
	}
	t.Fatal("the arrow receiver does not run")
	return ""
}

func arrowDest(name, addr string) config.Destination {
	return config.Destination{
		Name: name, Type: config.TypeArrow, Endpoint: addr, TLS: config.TLS{Insecure: true}, Primary: true,
		Timeout: config.Duration(2 * time.Second), Headers: map[string]string{"x-api-key": "k"},
		ForwardHeaders: []string{"tenant"}, Compression: "zstd",
	}
}

func arrowRows(t *testing.T, base, query string) []arrow.SizeRow {
	t.Helper()
	var rep struct {
		Rows []arrow.SizeRow `json:"rows"`
	}
	getJSON(t, base+"/arrow"+query, &rep)
	return rep.Rows
}

// The proxy sends over an Arrow stream to the Arrow receiver of a backend.
func TestArrowForward(t *testing.T) {
	arrow.Sizes.Reset() // of the whole process
	backend := start(t, "async")
	addr := arrowAddr(t, backend)
	proxy := start(t, "primary", arrowDest("arrow-out", addr))
	for range 3 {
		if _, err := exportTraces(t, proxy.grpcAddr, sampleTraces(), "tenant", "a"); err != nil {
			t.Fatalf("export: %v", err)
		}
	}
	eventually(t, "the backend gets the spans over arrow", func() bool {
		sum := backend.p.Stats.Get(model.Traces).Summary()
		return sum.Items == 6 && sum.ByTransport["arrow"] == 3
	})
	reqs := backend.p.Requests[model.Traces].Recent(10)
	if len(reqs) == 0 || reqs[0].Headers["tenant"] == "" || reqs[0].Headers["x-api-key"] == "" {
		t.Errorf("headers at the backend: %+v", reqs)
	}
	// The Arrow port also takes plain OTLP/gRPC.
	if _, err := exportTraces(t, addr, sampleTraces()); err != nil {
		t.Errorf("plain OTLP on the arrow port: %v", err)
	}

	base := proxy.api.URL + "/api/v1"
	// A composed request through the Arrow destination.
	var tpl struct {
		OTLP string `json:"otlp"`
	}
	getJSON(t, base+"/compose/template?signal=metrics", &tpl)
	code, out := postJSON(t, base+"/compose/send", compose.SendRequest{
		Signal: model.Metrics, OTLP: tpl.OTLP, Target: compose.Target{Destination: "arrow-out"},
	})
	var res compose.Result
	if code != http.StatusOK || json.Unmarshal(out, &res) != nil || len(res.Attempts) != 1 ||
		res.Attempts[0].State != "ok" || res.Reproduce != "" {
		t.Errorf("compose: %d %s", code, out)
	}

	var dest *arrow.SizeRow
	for _, r := range arrowRows(t, base, "?signal=traces") {
		if r.Side == arrow.SideDestination && r.Name == "arrow-out" {
			dest = &r
		}
	}
	if dest == nil || dest.Batches != 3 || dest.ArrowBytes == 0 || dest.OTLPBytes == 0 {
		t.Errorf("destination sizes: %+v", dest)
	}
	if code, _ := sendJSON(t, http.MethodGet, base+"/arrow?signal=nope", nil); code != http.StatusBadRequest {
		t.Errorf("bad signal: %d", code)
	}
	if m := get(t, proxy.api.URL+"/metrics"); !strings.Contains(m,
		`otel_swissknife_arrow_bytes_total{side="destination",destination="arrow-out",signal="traces",encoding="arrow"}`) {
		t.Error("the arrow metric is missing")
	}

	_, rep := testConnection(t, proxy.api.URL, "arrow-out")
	if !rep.OK {
		t.Errorf("connection test: %+v", rep)
	}

	hs, _ := mcpServer(t, func(c *mcpserver.Config) { c.Proxy.URL = proxy.api.URL })
	cs := mcpSession(t, hs.URL)
	if text, isErr := callText(t, cs, "get_arrow_sizes", map[string]any{"signal": "traces"}); isErr ||
		!strings.Contains(text, "arrow-out") {
		t.Errorf("get_arrow_sizes: %v %s", isErr, text)
	}
	if _, isErr := callText(t, cs, "reset_arrow_sizes", nil); isErr {
		t.Error("reset_arrow_sizes")
	}
	if rows := arrowRows(t, base, ""); len(rows) != 0 {
		t.Errorf("after reset: %+v", rows)
	}
}

// The Arrow receiver passes the answer of the primary destination back.
func TestArrowPrimaryError(t *testing.T) {
	dead := grpcDest("dead", "127.0.0.1:1")
	dead.Timeout = config.Duration(500 * time.Millisecond)
	backend := start(t, "primary", dead)
	proxy := start(t, "primary", arrowDest("arrow-out", arrowAddr(t, backend)))
	_, err := exportTraces(t, proxy.grpcAddr, sampleTraces())
	if status.Code(err) != codes.Unavailable {
		t.Fatalf("got %v, want unavailable", err)
	}
	// Arrow destinations cannot be added at runtime, and their endpoint
	// comes from the file.
	base := proxy.api.URL + "/api/v1"
	d := arrowDest("other", "127.0.0.1:2")
	if code, _ := postJSON(t, base+"/destinations", d); code != http.StatusForbidden {
		t.Errorf("add: %d", code)
	}
	d.Name, d.Endpoint = "arrow-out", "127.0.0.1:3"
	if code, _ := putJSON(t, base+"/destinations/arrow-out", d); code != http.StatusForbidden {
		t.Errorf("move: %d", code)
	}
}
