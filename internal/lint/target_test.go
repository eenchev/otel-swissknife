package lint

import (
	"os"
	"slices"
	"strings"
	"testing"
)

const targetConfig = `receivers:
  otlp:
    protocols: {grpc: {}}
  filelog: {include: [/var/log/*.log]}
processors:
  memory_limiter: {check_interval: 1s, limit_mib: 100, ballast_size_mib: 10}
  batch: {}
  delta_to_cumulative: {}
exporters:
  otlphttp: {endpoint: http://x:4318}
  debug: {loglevel: debug}
  kafka: {}
  my_vendor: {endpoint: x}
service:
  pipelines:
    traces: {receivers: [otlp, filelog], processors: [memory_limiter, batch], exporters: [otlphttp, debug, kafka, my_vendor]}
    metrics: {receivers: [otlp], processors: [delta_to_cumulative], exporters: [debug]}
`

func messages(ds []Diagnostic) string {
	out := make([]string, 0, len(ds))
	for _, d := range ds {
		out = append(out, d.Severity+": "+d.Message)
	}
	return strings.Join(out, "\n")
}

// newest is the newest catalog version of a distribution. The tests use
// it, thus a new Collector release in the catalog needs no test change.
func newest(t *testing.T, dist string) string {
	t.Helper()
	cats, err := Catalogs()
	if err != nil {
		t.Fatal(err)
	}
	vs := cats[dist].Versions
	return vs[len(vs)-1]
}

// withCatalogs puts test catalogs in place of the embedded ones.
func withCatalogs(t *testing.T, cats map[string]*Catalog) {
	t.Helper()
	if _, err := Catalogs(); err != nil {
		t.Fatal(err)
	}
	old := catalogs
	catalogs = cats
	t.Cleanup(func() { catalogs = old })
}

func TestCatalogWindow(t *testing.T) {
	cats, err := Catalogs()
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range []string{"otelcol", "otelcol-contrib", "otelcol-k8s", "otelcol-otlp"} {
		c := cats[d]
		if c == nil {
			t.Fatalf("no catalog for %s", d)
		}
		if n := len(c.Versions); n < 2 || n > 11 {
			t.Errorf("%s: %d versions, want the current one plus up to 10 before it", d, n)
		}
		if !slices.IsSortedFunc(c.Versions, func(a, b string) int {
			if versionLess(a, b) {
				return -1
			}
			return 1
		}) {
			t.Errorf("%s: versions not in order: %v", d, c.Versions)
		}
		// Every version of the window has the OTLP receiver.
		for _, v := range c.Versions {
			if _, ok := c.at(secReceivers, "otlp", v); !ok {
				t.Errorf("%s %s: no otlp receiver", d, v)
			}
		}
	}
	if len(Distributions()) != 4*len(cats["otelcol"].Versions) {
		t.Errorf("distributions: %v", Distributions())
	}
}

// Each version of the window: a config of the core components has no
// target findings, and the contrib-only findings name the distribution.
func TestLintForEachVersion(t *testing.T) {
	cats, _ := Catalogs()
	core := "receivers: {otlp: {protocols: {grpc: {}}}}\nexporters: {debug: {}}\n" +
		"service: {pipelines: {traces: {receivers: [otlp], exporters: [debug]}}}\n"
	for _, v := range cats["otelcol"].Versions {
		ds, err := LintFor(core, Target{"otelcol", v})
		if err != nil || len(ds) != 0 {
			t.Errorf("otelcol %s: %v\n%s", v, err, messages(ds))
		}
		ds, _ = LintFor(strings.ReplaceAll(core, "debug", "kafka"), Target{"otelcol-otlp", v})
		if !strings.Contains(messages(ds), "is not in otelcol-otlp; it is in otelcol, otelcol-contrib") {
			t.Errorf("otelcol-otlp %s:\n%s", v, messages(ds))
		}
	}
}

func TestLintForFindings(t *testing.T) {
	tgt := Target{"otelcol", newest(t, "otelcol")}
	ds, err := LintFor(targetConfig, tgt)
	if err != nil {
		t.Fatal(err)
	}
	got := messages(ds)
	for _, want := range []string{
		`warning: TARGET: "filelog" is an old name of the receiver "file_log"; use "file_log"`,
		`warning: TARGET: "otlphttp" is an old name of the exporter "otlp_http"`,
		`error: TARGET does not accept memory_limiter.ballast_size_mib`,
		`error: TARGET does not accept debug.loglevel`,
		`error: TARGET: the processor "delta_to_cumulative" is not in otelcol; it is in otelcol-contrib`,
		`warning: TARGET: the exporter "my_vendor" is not in the catalog`,
	} {
		want = strings.ReplaceAll(want, "TARGET", tgt.String())
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in:\n%s", want, got)
		}
	}
	// The file_log receiver has no traces.
	ds, _ = LintFor(strings.ReplaceAll(targetConfig, "filelog", "file_log"), tgt)
	if !strings.Contains(messages(ds), `the receiver "file_log" does not support traces`) {
		t.Errorf("signal check:\n%s", messages(ds))
	}
}

func TestLintForAddedRemovedDeprecated(t *testing.T) {
	cfg := func(p string) string {
		return "receivers: {otlp: {protocols: {grpc: {}}}}\nprocessors: {" + p + ": {}}\nexporters: {debug: {}}\n" +
			"service: {pipelines: {metrics: {receivers: [otlp], processors: [" + p + "], exporters: [debug]}}}\n"
	}
	ds, _ := LintFor(cfg("deltatocumulative"), Target{"otelcol-contrib", newest(t, "otelcol-contrib")})
	if !strings.Contains(messages(ds), `"deltatocumulative" is an old name of the processor "delta_to_cumulative"`) {
		t.Errorf("renamed:\n%s", messages(ds))
	}
	// Added, removed and deprecated components come and go with the
	// window, thus a test catalog checks them.
	all := []Range{{From: "1.0.0", To: "1.2.0", Stability: map[string]string{"metrics": "Stable"}}}
	withCatalogs(t, map[string]*Catalog{"test": {
		Distribution: "test",
		Versions:     []string{"1.0.0", "1.1.0", "1.2.0"},
		Components: map[string]map[string][]Range{
			secReceivers: {"otlp": all},
			secProcessors: {
				"batch":               {{From: "1.0.0", To: "1.2.0", Stability: map[string]string{"metrics": "Deprecated"}}},
				"delta_to_cumulative": {{From: "1.1.0", To: "1.2.0", Stability: map[string]string{"metrics": "Alpha"}}},
			},
			secExporters: {"debug": all, "mezmo": {{From: "1.0.0", To: "1.0.0", Stability: map[string]string{"metrics": "Beta"}}}},
		},
	}})
	ds, _ = LintFor(cfg("delta_to_cumulative"), Target{"test", "1.0.0"})
	if !strings.Contains(messages(ds), `"delta_to_cumulative" is not in this version; it was added in 1.1.0`) {
		t.Errorf("added:\n%s", messages(ds))
	}
	ds, _ = LintFor(strings.ReplaceAll(cfg("batch"), "debug", "mezmo"), Target{"test", "1.2.0"})
	if !strings.Contains(messages(ds), `the exporter "mezmo" was removed; the last version with it is 1.0.0`) {
		t.Errorf("removed:\n%s", messages(ds))
	}
	if !strings.Contains(messages(ds), `test 1.2.0: the processor "batch" is deprecated`) {
		t.Errorf("deprecated:\n%s", messages(ds))
	}
}

func TestLintForTargets(t *testing.T) {
	if ds, err := LintFor(targetConfig, Target{}); err != nil || len(ds) == 0 {
		t.Errorf("no target: %v %d", err, len(ds))
	}
	if _, err := LintFor(targetConfig, Target{"nope", "1.0.0"}); err == nil {
		t.Error("no error for an unknown distribution")
	}
	if _, err := LintFor(targetConfig, Target{"otelcol", "0.1.0"}); err == nil {
		t.Error("no error for a version out of the window")
	}
	if ds, err := LintFor("{", Target{"otelcol", newest(t, "otelcol")}); err != nil || len(ds) != 1 {
		t.Errorf("bad YAML: %v %v", err, ds)
	}
}

func TestLintForExample(t *testing.T) {
	b, err := os.ReadFile("../../examples/collector-compatibility/collector.yaml")
	if err != nil {
		t.Fatal(err)
	}
	ds, err := LintFor(string(b), Target{"otelcol", newest(t, "otelcol")})
	if err != nil {
		t.Fatal(err)
	}
	got := messages(ds)
	for _, want := range []string{"does not accept memory_limiter.ballast_size_mib", `"delta_to_cumulative" is not in otelcol`, `"otlphttp" is an old name`} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in:\n%s", want, got)
		}
	}
}
