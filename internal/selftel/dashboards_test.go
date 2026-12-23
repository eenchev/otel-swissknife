package selftel

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/eenchev/otel-swissknife/internal/analyzer"
	"github.com/eenchev/otel-swissknife/internal/archive"
	"github.com/eenchev/otel-swissknife/internal/capture"
	"github.com/eenchev/otel-swissknife/internal/cluster"
	"github.com/eenchev/otel-swissknife/internal/config"
	"github.com/eenchev/otel-swissknife/internal/dashgen"
	"github.com/eenchev/otel-swissknife/internal/findstore"
	"github.com/eenchev/otel-swissknife/internal/forwarder"
	"github.com/eenchev/otel-swissknife/internal/history"
	"github.com/eenchev/otel-swissknife/internal/leader"
	"github.com/eenchev/otel-swissknife/internal/mcpserver"
	"github.com/eenchev/otel-swissknife/internal/opampclient"
	"github.com/eenchev/otel-swissknife/internal/pipeline"
	"github.com/eenchev/otel-swissknife/internal/procstat"
	"github.com/eenchev/otel-swissknife/internal/stats"
	"github.com/eenchev/otel-swissknife/internal/storage"
)

// The Grafana dashboards in dashboards/ (docs/dashboards.md). The test checks
// the format, and that the dashboards and the code agree on the metric names
// in both directions: a query cannot use a name that does not exist, and a
// new metric fails the test until a dashboard shows it.

type dashPanel struct {
	ID         int    `json:"id"`
	Type       string `json:"type"`
	Title      string `json:"title"`
	Collapsed  *bool  `json:"collapsed"`
	Datasource *struct {
		Type string `json:"type"`
		UID  string `json:"uid"`
	} `json:"datasource"`
	GridPos     *struct{ H, W, X, Y int } `json:"gridPos"`
	FieldConfig struct {
		Defaults struct {
			Unit       string `json:"unit"`
			Thresholds *struct {
				Steps []struct{ Color string } `json:"steps"`
			} `json:"thresholds"`
		} `json:"defaults"`
	} `json:"fieldConfig"`
	Targets []struct {
		RefID string `json:"refId"`
		Expr  string `json:"expr"`
	} `json:"targets"`
	Panels []dashPanel `json:"panels"`
}

type dashboard struct {
	UID           string      `json:"uid"`
	Title         string      `json:"title"`
	Description   string      `json:"description"`
	SchemaVersion int         `json:"schemaVersion"`
	Tags          []string    `json:"tags"`
	Panels        []dashPanel `json:"panels"`
	Templating    struct {
		List []struct {
			Name, Type string
			Query      any
			AllValue   string
		} `json:"list"`
	} `json:"templating"`
}

const mcpDashboard = "mcp/otel-swissknife-mcp.json"

var metricName = regexp.MustCompile(`\b(?:otel_swissknife|go|process)_[a-z0-9_]+`)

// selfMetricNames are the series names that /metrics can show, with every
// opt-in family turned on.
func selfMetricNames(t *testing.T) map[string]bool {
	t.Helper()
	fwd, err := forwarder.NewManager("async", []config.Destination{{Name: "hole", Type: config.TypeBlackhole}})
	if err != nil {
		t.Fatal(err)
	}
	fwd.SetHistograms(true)
	p := pipeline.New(stats.NewRegistry(), capture.NewManager(10, ""), fwd, 10, 1)
	t.Cleanup(func() { p.Close(); fwd.Close() })
	names := map[string]bool{}
	hist, err := history.New(p.Stats, storage.NewMemHistory(), []history.Level{{Step: time.Minute, Keep: time.Hour}}, 1)
	if err != nil {
		t.Fatal(err)
	}
	fams := append(ProcessFamilies(p, "v", "r"), OpAMPFamilies(nil)...)
	fams = append(fams, TrafficFamilies([]Traffic{LocalTraffic(p)})...)
	fams = append(fams, ServicesFamily(nil, time.Now()), CardinalityFamily(nil, time.Now()))
	fams = append(fams, StorageFamilies()...)
	fams = append(fams, ControlFamilies()...)
	fams = append(fams, APIFamilies()...)
	fams = append(fams, IngestFamilies(&archive.WriterStats{})...)
	fams = append(fams, AnalyzerFamilies(&analyzer.Stats{})...)
	fams = append(fams, DeliveryFamilies(&capture.DeliveryStats{}, 0)...)
	fams = append(fams, RoleFamily("standalone"))
	fams = append(fams, SettingsFamily(&cluster.Applier{})...)
	fams = append(fams, ClusterFamilies(&cluster.Snapshot{}, time.Now())...)
	fams = append(fams, LeaderFamilies(leader.Stats{})...)
	fams = append(fams, OpAMPClientFamilies(opampclient.Status{Connected: true}, 1)...)
	fams = append(fams, FindingFamilies([]findstore.Partition{}, time.Now())...)
	for _, f := range append(fams, HistoryFamilies(hist)...) {
		if f.Hists == nil {
			names[f.Name] = true
			continue
		}
		for _, s := range []string{"_bucket", "_sum", "_count"} {
			names[f.Name+s] = true
		}
	}
	for _, n := range procstat.OnlyOnLinux {
		names[n] = true
	}
	return names
}

// mcpMetricNames are the series names of the MCP server's /metrics. Only
// otel-swissknife-mcp.json shows them.
func mcpMetricNames() map[string]bool {
	names := map[string]bool{}
	for _, n := range mcpserver.MetricNames() {
		names[n] = true
	}
	for _, f := range runtimeFamilies() { // the opt-in group runtime
		names[f.Name] = true
	}
	return names
}

func loadDashboards(t *testing.T) map[string]dashboard {
	t.Helper()
	files, err := filepath.Glob("../../dashboards/*/*.json")
	if err != nil || len(files) == 0 {
		t.Fatalf("no dashboards: %v", err)
	}
	out := map[string]dashboard{}
	for _, f := range files {
		raw, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		out[filepath.Base(filepath.Dir(f))+"/"+filepath.Base(f)] = decodeDashboard(t, f, raw)
	}
	return out
}

func decodeDashboard(t *testing.T, name string, raw []byte) dashboard {
	t.Helper()
	var d dashboard
	if err := json.Unmarshal(raw, &d); err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	return d
}

func TestDashboards(t *testing.T) {
	proxyNames, mcpNames := selfMetricNames(t), mcpMetricNames()
	used := map[string]bool{}
	uids := map[string]string{}
	dashes := loadDashboards(t)
	if _, ok := dashes[mcpDashboard]; !ok {
		t.Error("the MCP dashboard " + mcpDashboard + " is missing")
	}
	for file, d := range dashes {
		known := proxyNames
		if file == mcpDashboard {
			known = mcpNames
		}
		if other, ok := uids[d.UID]; ok {
			t.Errorf("%s: uid %q also in %s", file, d.UID, other)
		}
		uids[d.UID] = file
		checkDashboard(t, file, d)
		for _, p := range flatPanels(d.Panels) {
			for _, tg := range p.Targets {
				for _, m := range metricName.FindAllString(tg.Expr, -1) {
					used[m] = true
					if !known[m] {
						t.Errorf("%s: panel %q uses %s, which the code does not export", file, p.Title, m)
					}
				}
			}
		}
	}
	for m := range mcpNames {
		proxyNames[m] = true
	}
	for m := range proxyNames {
		base := strings.TrimSuffix(strings.TrimSuffix(strings.TrimSuffix(m, "_bucket"), "_sum"), "_count")
		if !used[m] && !used[base+"_bucket"] && !used[base+"_sum"] && !used[base+"_count"] {
			t.Errorf("no dashboard shows %s: add a panel (docs/dashboards.md)", m)
		}
	}
}

// allPanels returns the rows and every panel, also those in collapsed rows.
func allPanels(ps []dashPanel) []dashPanel {
	var out []dashPanel
	for _, p := range ps {
		out = append(out, p)
		out = append(out, p.Panels...)
	}
	return out
}

// flatPanels returns every non-row panel, also those in collapsed rows.
func flatPanels(ps []dashPanel) []dashPanel {
	var out []dashPanel
	for _, p := range ps {
		if p.Type == "row" {
			out = append(out, p.Panels...)
			continue
		}
		out = append(out, p)
	}
	return out
}

func checkDashboard(t *testing.T, file string, d dashboard) {
	t.Helper()
	if d.UID == "" || len(d.UID) > 40 || d.Title == "" || d.Description == "" {
		t.Errorf("%s: uid (1-40 chars), title and description are necessary", file)
	}
	if d.SchemaVersion < 36 || !slices.Contains(d.Tags, "otel-swissknife") {
		t.Errorf("%s: schemaVersion %d < 36 or tag otel-swissknife missing", file, d.SchemaVersion)
	}
	hasDS := false
	for _, v := range d.Templating.List {
		// Prometheus also scrapes other programs with go_ and process_ metrics.
		if (v.Name == "job" || v.Name == "instance") && v.AllValue != "" {
			t.Errorf("%s: the variable %s must select only the listed values", file, v.Name)
		}
		hasDS = hasDS || (v.Name == "datasource" && v.Type == "datasource" && v.Query == "prometheus")
	}
	if !hasDS {
		t.Errorf("%s: a Prometheus variable named datasource is necessary", file)
	}
	checkRows(t, file, d.Panels)
	ids := map[int]bool{}
	for _, p := range allPanels(d.Panels) {
		if p.ID <= 0 || ids[p.ID] {
			t.Errorf("%s: panel %q: id %d is not unique and positive", file, p.Title, p.ID)
		}
		ids[p.ID] = true
		checkPanel(t, file, p)
	}
}

// checkRows makes sure that each panel is in a row, so that a row can be
// collapsed or removed as one unit.
func checkRows(t *testing.T, file string, ps []dashPanel) {
	t.Helper()
	if len(ps) == 0 || ps[0].Type != "row" {
		t.Errorf("%s: the first panel must be a row", file)
	}
	titles := map[string]bool{}
	for _, p := range ps {
		if p.Type != "row" {
			continue
		}
		if p.Title == "" || titles[p.Title] || p.Collapsed == nil {
			t.Errorf("%s: row %q: a unique title and the collapsed field are necessary", file, p.Title)
		}
		titles[p.Title] = true
		if !*p.Collapsed && len(p.Panels) > 0 {
			t.Errorf("%s: row %q is open, but holds panels: put them after the row", file, p.Title)
		}
	}
}

var panelTypes = []string{"row", "timeseries", "state-timeline", "stat", "text", "table", "heatmap", "bargauge", "gauge"}

// A query that is a sum of rates needs a unit per second, and no other
// query has one.
var (
	sumOfRate = regexp.MustCompile(`^sum( by \([a-z_, ]+\) )?\(rate\([^()]*\)\)$`)
	rateUnits = []string{"ops", "reqps", "Bps"}
	// CPU seconds per second are cores, and the feed rate is a gauge.
	unitExceptions = regexp.MustCompile(`process_cpu_seconds_total|otel_swissknife_capture_feed_rate`)
)

func checkPanel(t *testing.T, file string, p dashPanel) {
	t.Helper()
	g := p.GridPos
	if g == nil || g.W <= 0 || g.H <= 0 || g.X < 0 || g.Y < 0 || g.X+g.W > 24 {
		t.Errorf("%s: panel %q: gridPos %+v is not in the 24-column grid", file, p.Title, g)
	}
	if !slices.Contains(panelTypes, p.Type) || p.Title == "" {
		t.Errorf("%s: panel %q: type %q unknown or title missing", file, p.Title, p.Type)
	}
	if p.Type == "row" || p.Type == "text" {
		return
	}
	if p.Datasource == nil || p.Datasource.UID != "${datasource}" || len(p.Targets) == 0 {
		t.Errorf("%s: panel %q: use datasource ${datasource} and at least one query", file, p.Title)
	}
	if p.Type == "stat" && p.FieldConfig.Defaults.Thresholds == nil {
		t.Errorf("%s: panel %q: set thresholds: by default, each value of 80 or more is red", file, p.Title)
	}
	for _, tg := range p.Targets {
		if isRate := sumOfRate.MatchString(tg.Expr); isRate != slices.Contains(rateUnits, p.FieldConfig.Defaults.Unit) &&
			!unitExceptions.MatchString(tg.Expr) {
			t.Errorf("%s: panel %q: the unit %q is wrong for %q", file, p.Title, p.FieldConfig.Defaults.Unit, tg.Expr)
		}
		if tg.RefID == "" || !metricName.MatchString(tg.Expr) {
			t.Errorf("%s: panel %q: query %q needs a refId and a self-metric", file, p.Title, tg.Expr)
		}
		if strings.Count(tg.Expr, "(") != strings.Count(tg.Expr, ")") ||
			strings.Count(tg.Expr, "{") != strings.Count(tg.Expr, "}") {
			t.Errorf("%s: panel %q: brackets do not agree in %q", file, p.Title, tg.Expr)
		}
		if strings.Contains(tg.Expr, "rate(") && !strings.Contains(tg.Expr, "[$__rate_interval]") {
			t.Errorf("%s: panel %q: use [$__rate_interval] in %q", file, p.Title, tg.Expr)
		}
	}
}

// TestDashboardRowsAreGroups checks that each row of the source of the
// proxy dashboards (internal/dashgen) is one self-metric group: its title
// starts with "<group>:", and its panels use only the metrics of that
// group (a ratio can use the received items). Each group has a row.
func TestDashboardRowsAreGroups(t *testing.T) {
	d := decodeDashboard(t, "source.json", dashgen.Source())
	seen := map[string]bool{}
	var group string
	check := func(p dashPanel) {
		for _, tg := range p.Targets {
			for _, m := range metricName.FindAllString(tg.Expr, -1) {
				if g := GroupOf(m); g != group && g != config.GroupCore && g != "received" {
					t.Errorf("row %s: panel %q uses %s of the group %s", group, p.Title, m, g)
				}
			}
		}
	}
	for _, p := range d.Panels {
		if p.Type != "row" {
			check(p)
			continue
		}
		group, _, _ = strings.Cut(p.Title, ":")
		if !slices.ContainsFunc(config.MetricGroups, func(g config.MetricGroup) bool { return g.Name == group }) {
			t.Errorf("row %q: the title must start with a group name and a colon", p.Title)
		}
		seen[group] = true
		for _, c := range p.Panels {
			check(c)
		}
	}
	for _, g := range config.MetricGroups {
		if !seen[g.Name] {
			t.Errorf("no row for the group %s", g.Name)
		}
	}
}
