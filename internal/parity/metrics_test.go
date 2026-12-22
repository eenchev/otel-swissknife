package parity

import (
	"crypto/tls"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/eenchev/otel-swissknife/internal/config"
	"github.com/eenchev/otel-swissknife/internal/selftel"
	"github.com/eenchev/otel-swissknife/internal/testutil"
)

// series are the samples of a /metrics answer, by series.
type series map[string]float64

func scrape(t *testing.T, url string) series {
	t.Helper()
	code, body := request(t, http.MethodGet, url+"/metrics", nil)
	if code != http.StatusOK {
		t.Fatalf("%s/metrics: %d", url, code)
	}
	out := series{}
	for l := range strings.Lines(string(body)) {
		l = strings.TrimSpace(l)
		if i := strings.LastIndexByte(l, ' '); i > 0 && l[0] != '#' {
			v, err := strconv.ParseFloat(l[i+1:], 64)
			if err != nil {
				t.Fatalf("%q: %v", l, err)
			}
			out[l[:i]] = v
		}
	}
	return out
}

// sum adds the samples of a metric whose labels hold each text of labels.
func (s series) sum(name string, labels ...string) float64 {
	var out float64
	for k, v := range s {
		if k == name || strings.HasPrefix(k, name+"{") {
			if !slices.ContainsFunc(labels, func(l string) bool { return !strings.Contains(k, l) }) {
				out += v
			}
		}
	}
	return out
}

// groups are the self-metric groups that have a series.
func (s series) groups() map[string]bool {
	out := map[string]bool{}
	for k := range s {
		name, _, _ := strings.Cut(k, "{")
		out[selftel.GroupOf(name)] = true
	}
	return out
}

// selfMetrics: Main exports the metrics of the telemetry as a standalone
// process does, with the same totals.
func selfMetrics(d *deployment) any {
	if code := d.code(http.MethodPut, "/self-metrics", m{"groups": m{"destination_histograms": true}}); code != http.StatusOK {
		d.t.Fatalf("groups: %d", code)
	}
	for i := range byte(3) {
		d.send(traces(i+1, "GET /pay", testutil.Str("user.email", "jane@example.com")))
	}
	out := m{}
	d.wait("the self-metrics", func() bool {
		s := scrape(d.t, d.api)
		out = m{
			"requests": s.sum("otel_swissknife_received_requests_total", `transport="http"`),
			"items":    s.sum("otel_swissknife_received_items_total", `signal="traces"`),
			"rejected": s.sum("otel_swissknife_rejected_requests_total"),
			"sent":     s.sum("otel_swissknife_destination_sent_items_total", `destination="backend"`),
			"latency":  s.sum("otel_swissknife_destination_send_latency_seconds_count", `destination="backend"`),
			"captured": s.sum("otel_swissknife_capture_matched_total", `capture="all"`),
			"pii":      s.sum("otel_swissknife_pii_findings_total", `kind="email"`),
			"services": s.sum("otel_swissknife_active_services", `signal="traces"`),
		}
		return out["sent"] == 3.0 && out["latency"] == 3.0 && out["captured"] == 3.0 && out["pii"] == 3.0
	})
	has := scrape(d.t, d.api).groups()
	names := []string{}
	for _, g := range config.GroupsOf(config.RoleStandalone) {
		if has[g] && g != "persistence" && g != "arrow" { // Main stores nothing; arrow has rows only with Arrow
			names = append(names, g)
		}
	}
	out["groups"] = names
	return out
}

// cardinalityLimits: a metric over the limits is a finding that names the
// attribute, and a self-metric when its group is on.
func cardinalityLimits(d *deployment) any {
	if code := d.code(http.MethodPut, "/self-metrics", m{"groups": m{"cardinality": true}}); code != http.StatusOK {
		d.t.Fatalf("groups: %d", code)
	}
	limits := m{"max_metric_series": 3.0, "max_attribute_values": 4.0}
	out := m{
		"set":      d.code(http.MethodPut, "/limits", limits),
		"too high": d.code(http.MethodPut, "/limits", m{"max_metric_series": 10001}),
	}
	d.wait("the limits", func() bool {
		got := m{}
		d.get("/limits", &got)
		return reflect.DeepEqual(got, limits)
	})
	d.export("/v1/metrics", testutil.Gauge("checkout", "orders", 6))
	type row struct {
		Rule, Subject, Detail, Cause string
		Max, Count                   int
	}
	d.wait("the findings", func() bool {
		var rep struct{ Issues []row }
		d.get("/checks?signal=metrics", &rep)
		over := slices.DeleteFunc(rep.Issues, func(r row) bool { return !strings.HasPrefix(r.Rule, "too_many_") })
		out["findings"] = over
		return len(over) == 2
	})
	d.wait("the self-metric", func() bool {
		s := scrape(d.t, d.api)
		out["series"] = s.sum("otel_swissknife_cardinality_over_limit", `metric="orders"`, `attribute="idx"`)
		out["values"] = s.sum("otel_swissknife_cardinality_over_limit", `metric=""`, `attribute="idx"`)
		return out["series"] == 6.0 && out["values"] == 6.0
	})
	return out
}

// The ingestors and the analyzers export only their own health. The
// counters on Main stay the same when Main starts again; a new boot of an
// ingestor or an analyzer starts at zero, as each process does, and is
// one series with the old one.
func TestMetricsOfTheRoles(t *testing.T) {
	if testing.Short() || raceEnabled {
		t.Skip("runs the real binary: not with -short, and the race detector does not see it")
	}
	t.Parallel()
	d := newCluster(t)
	d.send(traces(1, "GET /pay", testutil.Str("user.email", "jane@example.com")))
	d.send(traces(2, "GET /pay"))
	const items, pii = "otel_swissknife_received_items_total", "otel_swissknife_pii_findings_total"
	on := func(wantItems, wantPII float64) func() bool {
		return func() bool {
			s := scrape(t, d.api)
			return s.sum(items, `instance_id="ing-1"`) == wantItems && s.sum(pii) == wantPII
		}
	}
	if !poll(waitFor, on(2, 1)) {
		s := scrape(t, d.api)
		t.Fatalf("Main: %v items, %v findings; groups %v", s.sum(items), s.sum(pii), s.groups())
	}
	if s := scrape(t, d.api); s.sum(items, `instance_id="ing-2"`) != 0 || len(s) == 0 {
		t.Error("ing-2 has items")
	}

	for id, own := range map[string]string{partData: "ingest", partAnalysis: "analyzer"} {
		s := scrape(t, d.procs[id].url)
		for g := range s.groups() {
			if !slices.Contains([]string{config.GroupCore, "runtime", "persistence", own}, g) {
				t.Errorf("%s exports the group %s", own, g)
			}
		}
		if s.sum("otel_swissknife_role", `role=`) != 1 || !s.groups()[own] {
			t.Errorf("%s has no role or no own metrics", own)
		}
	}

	d.restart(partAPI)
	d.wait("the metrics after a restart of Main", on(2, 1))
	d.restart(partData)
	d.send(traces(3, "GET /pay", testutil.Str("user.email", "joe@example.com")))
	d.wait("the metrics after a restart of the ingestor", on(1, 2))
	d.restart(partAnalysis)
	d.send(traces(4, "GET /pay", testutil.Str("user.email", "joe@example.com")))
	d.wait("the metrics after a restart of the analyzer", on(2, 1))
}

// The opt-in groups of the control plane and the storage are switched on
// for each process, from Main.
func TestOptInGroups(t *testing.T) {
	if testing.Short() || raceEnabled {
		t.Skip("runs the real binary: not with -short, and the race detector does not see it")
	}
	t.Parallel()
	d := newCluster(t)
	on := m{"groups": m{"shared_storage": true, "control_plane": true, "api": true}}
	for path, p := range map[string]*process{
		"/self-metrics": d.procs[partAPI], "/self-metrics?instance=ing-1": d.procs[partData],
		"/self-metrics?instance=an-1": d.procs[partAnalysis],
	} {
		if s := scrape(t, p.url).groups(); s["shared_storage"] || s["control_plane"] || s["api"] {
			t.Errorf("%s: an opt-in group is on by default", path)
		}
		if code := d.code(http.MethodPut, path, on); code != http.StatusOK {
			t.Fatalf("%s: %d", path, code)
		}
		d.wait("the opt-in groups "+path, func() bool {
			s := scrape(t, p.url)
			return s.sum("otel_swissknife_shared_storage_requests_total", `result="ok"`) > 0 &&
				s.sum("otel_swissknife_shared_storage_bytes_total") > 0 &&
				s.sum("otel_swissknife_control_tasks_total", `task="status"`, `result="ok"`) > 0
		})
	}
	s := scrape(t, d.api)
	if s.sum("otel_swissknife_api_requests_total", `area="self-metrics"`, `method="PUT"`, `code="200"`) != 3 {
		t.Error("the API requests are not counted")
	}
	if s.sum("otel_swissknife_control_settings_publishes_total", `result="ok"`) != 2 {
		t.Error("the published settings are not counted")
	}
}

// The metrics listener with TLS and a token: the probes stay open. The log
// lines are JSON, also the last error.
func TestMetricsListenerAuth(t *testing.T) {
	if testing.Short() || raceEnabled {
		t.Skip("runs the real binary: not with -short, and the race detector does not see it")
	}
	t.Parallel()
	certs := testutil.NewCerts(t)
	const token = "0123456789abcdef-token"
	d := &deployment{t: t, procs: map[string]*process{}}
	ui, ops := freeAddr(t), freeAddr(t)
	p := d.run("standalone", "http://"+ui, fmt.Sprintf(`
ui: {listen: %q}
receivers: {grpc: {disabled: true}, http: {disabled: true}}
telemetry:
  logs: {format: json}
  metrics:
    prometheus:
      listen: %q
      tls: {cert_file: %q, key_file: %q}
      auth: {tokens: [%q]}
`, ui, ops, certs.ServerCert, certs.ServerKey, token))
	hc := &http.Client{Transport: &http.Transport{
		TLSClientConfig: &tls.Config{InsecureSkipVerify: true},
	}}
	get := func(path, auth string) (int, string) {
		req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "https://"+ops+path, http.NoBody)
		req.RequestURI = ""
		if auth != "" {
			req.Header.Set("Authorization", auth)
		}
		resp, err := hc.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(b)
	}
	for path, want := range map[string]int{"/livez": 200, "/readyz": 200, "/metrics": 401} {
		if code, _ := get(path, ""); code != want {
			t.Errorf("%s without a token: %d, want %d", path, code, want)
		}
	}
	if code, _ := get("/metrics", "Bearer wrong"); code != http.StatusUnauthorized {
		t.Errorf("wrong token: %d", code)
	}
	if code, body := get("/metrics", "Bearer "+token); code != http.StatusOK || !strings.Contains(body, "build_info") {
		t.Errorf("good token: %d", code)
	}
	if _, cfg := request(t, http.MethodGet, "http://"+ui+"/api/v1/config", nil); strings.Contains(string(cfg), token) {
		t.Error("the live config shows the token")
	}
	p.stop()
	for l := range strings.Lines(p.log.String()) {
		if !strings.HasPrefix(l, "{") {
			t.Errorf("a log line is not JSON: %s", l)
		}
	}
}
