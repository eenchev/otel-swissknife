package dashgen

import (
	"bytes"
	"encoding/json"
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

var update = flag.Bool("update", false, "write the dashboards to dashboards/")

// The dashboards in dashboards/ are the output of Generate: run
// `make dashboards` after a change to source.json.
func TestDashboardsUpToDate(t *testing.T) {
	got, err := Generate()
	if err != nil {
		t.Fatal(err)
	}
	for path, want := range got {
		file := filepath.Join("..", "..", "dashboards", path)
		if *update {
			if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(file, want, 0o600); err != nil {
				t.Fatal(err)
			}
			continue
		}
		have, err := os.ReadFile(file)
		if err != nil || !bytes.Equal(have, want) {
			t.Errorf("dashboards/%s is not up to date (%v): run make dashboards", path, err)
		}
	}
}

type panel struct {
	Type    string             `json:"type"`
	Title   string             `json:"title"`
	GridPos struct{ Y, H int } `json:"gridPos"`
	Panels  []panel            `json:"panels"`
}

func decode(t *testing.T, b []byte) (out struct {
	UID    string  `json:"uid"`
	Panels []panel `json:"panels"`
},
) {
	t.Helper()
	if err := json.Unmarshal(b, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

// Each dashboard has the rows of its groups only, in order, with no gaps
// and no overlaps.
func TestRowsOfTheRole(t *testing.T) {
	got, _ := Generate()
	for _, d := range Dashboards {
		dash := decode(t, got[d.Path])
		if dash.UID != d.UID {
			t.Errorf("%s: uid %q", d.Path, dash.UID)
		}
		var groups []string
		bottom := 0
		for _, p := range dash.Panels {
			if p.Type == "row" {
				g, _, _ := strings.Cut(p.Title, ":")
				groups = append(groups, g)
				if p.GridPos.Y != bottom {
					t.Errorf("%s: row %q at y %d, want %d", d.Path, p.Title, p.GridPos.Y, bottom)
				}
				bottom = p.GridPos.Y + 1
				for _, c := range p.Panels { // a collapsed row: the panels when open
					if c.GridPos.Y < p.GridPos.Y {
						t.Errorf("%s: panel %q above its row", d.Path, c.Title)
					}
					bottom = max(bottom, c.GridPos.Y+c.GridPos.H)
				}
				continue
			}
			bottom = max(bottom, p.GridPos.Y+p.GridPos.H)
		}
		if strings.Join(groups, ",") != strings.Join(d.Groups, ",") {
			t.Errorf("%s: rows %v, want %v", d.Path, groups, d.Groups)
		}
	}
}

// Main can show one ingestor or analyzer; the roles without destinations
// have no variable for them.
func TestVariables(t *testing.T) {
	got, _ := Generate()
	for path, want := range map[string]string{
		"standalone/otel-swissknife.json": "datasource job instance destination",
		"distributed/main.json":           "datasource job instance process destination",
		"distributed/ingestor.json":       "datasource job instance",
		"distributed/analyzer.json":       "datasource job instance",
	} {
		var d struct {
			Templating struct {
				List []struct{ Name string } `json:"list"`
			} `json:"templating"`
		}
		if err := json.Unmarshal(got[path], &d); err != nil {
			t.Fatal(err)
		}
		names := make([]string, 0, len(d.Templating.List))
		for _, v := range d.Templating.List {
			names = append(names, v.Name)
		}
		if s := strings.Join(names, " "); s != want {
			t.Errorf("%s: variables %q, want %q", path, s, want)
		}
		if has := bytes.Contains(got[path], []byte("$process")); has != (path == "distributed/main.json") {
			t.Errorf("%s: uses $process: %v", path, has)
		}
	}
}

// "All" of job and instance must be the listed processes, not each process
// that Prometheus knows: the metrics of the groups runtime, persistence and
// control_plane are the same in all roles, and go_goroutines is in most
// programs. The duplicate ratio of an analyzer is a part of the items of
// all ingestors.
func TestOnlyProcessesOfTheRole(t *testing.T) {
	got, _ := Generate()
	for _, d := range Dashboards {
		var dash struct {
			Templating struct {
				List []struct{ Name, Definition, AllValue string } `json:"list"`
			} `json:"templating"`
		}
		if err := json.Unmarshal(got[d.Path], &dash); err != nil {
			t.Fatal(err)
		}
		for _, v := range dash.Templating.List {
			if v.Name != "job" && v.Name != "instance" {
				continue
			}
			if !strings.Contains(v.Definition, `role="`+d.Role+`"`) || v.AllValue != "" {
				t.Errorf("%s: variable %s: %q, all %q", d.Path, v.Name, v.Definition, v.AllValue)
			}
		}
	}
	const ratio = `/ sum by (signal) (rate(otel_swissknife_received_items_total{job=~\"$job\", instance=~\"$instance\"}[`
	if !bytes.Contains(got["distributed/main.json"], []byte(ratio)) {
		t.Error("the duplicate ratio on Main is not to the items of all ingestors")
	}
}

func TestMissingGroup(t *testing.T) {
	d := Dashboard{Path: "x.json", Groups: []string{"nope"}}
	if _, err := d.build(source); err == nil {
		t.Error("a group without a row was accepted")
	}
	if _, err := d.build([]byte("{")); err == nil {
		t.Error("bad JSON was accepted")
	}
}
