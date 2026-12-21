// Package dashgen makes the Grafana dashboards in dashboards/standalone
// and dashboards/distributed from one source, source.json, that has a row
// for each self-metric group (docs/dashboards.md). Each dashboard keeps
// the rows of the groups that its role has. Run `make dashboards` after a
// change to source.json; a test fails when the files are not up to date.
package dashgen

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"
)

//go:embed source.json
var source []byte

// Dashboard is one dashboard that Generate makes.
type Dashboard struct {
	// Path is the file under dashboards/.
	Path string
	// Role is the runtime role; empty for the standalone dashboard, which
	// shows all processes.
	Role  string
	UID   string
	Title string
	// Groups are the self-metric groups of the role, in the order of the
	// rows of the source.
	Groups []string
}

// Dashboards are the dashboards that Generate makes.
var Dashboards = []Dashboard{
	{
		Path: "standalone/otel-swissknife.json", UID: "otel-swissknife", Title: "OTEL SwissKnife",
		Groups: []string{
			core, runtime, "destinations", "destination_histograms", "transforms", "captures", "sampling",
			"checks", "limits", "clock_skew", "pii", "duplicates", "pipeline_map", "arrow", "opamp",
		},
	},
	{
		Path: "distributed/main.json", Role: "main", UID: "otel-swissknife-main",
		Title:  "OTEL SwissKnife distributed: main",
		Groups: []string{core, runtime, "captures", "cluster", "opamp"},
	},
	{
		Path: "distributed/ingestor.json", Role: "ingestor", UID: "otel-swissknife-ingestor",
		Title: "OTEL SwissKnife distributed: ingestor",
		Groups: []string{
			core, runtime, "destinations", "destination_histograms", "transforms", "sampling", "arrow", "ingest",
		},
	},
	{
		Path: "distributed/analyzer.json", Role: "analyzer", UID: "otel-swissknife-analyzer",
		Title: "OTEL SwissKnife distributed: analyzer",
		Groups: []string{
			core, runtime, "captures", "checks", "limits", "clock_skew", "pii", "duplicates", "pipeline_map",
			"analyzer",
		},
	},
}

// Source is the source dashboard, with the rows of all groups.
func Source() []byte { return source }

// Generate returns the content of each dashboard, by path.
func Generate() (map[string][]byte, error) {
	out := make(map[string][]byte, len(Dashboards))
	for _, d := range Dashboards {
		b, err := d.build(source)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", d.Path, err)
		}
		out[d.Path] = b
	}
	return out, nil
}

type object = map[string]any

// The groups that all dashboards have.
const (
	core    = "core"
	runtime = "runtime"
)

func (d Dashboard) build(src []byte) ([]byte, error) {
	dec := json.NewDecoder(bytes.NewReader(src))
	dec.UseNumber()
	var dash object
	if err := dec.Decode(&dash); err != nil {
		return nil, err
	}
	panels, _ := dash["panels"].([]any)
	kept, err := d.rows(panels)
	if err != nil {
		return nil, err
	}
	dash["panels"], dash["uid"], dash["title"] = kept, d.UID, d.Title
	if d.Role != "" {
		dash["description"] = "Self-metrics of the " + d.Role + " role of a distributed setup " +
			"(docs/roles.md). Each row is one self-metric group (self_metrics.groups); a row of a group " +
			"that is off stays empty. See docs/self-metrics.md and docs/dashboards.md."
		dash["tags"] = []any{"otel-swissknife", "distributed", d.Role}
		d.filterTargets(dash)
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(dash); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// rows keeps the rows of the groups of d, with the panels after an open
// row, and lays the kept rows out again: each row starts below the last
// panel of the row before it, so that the rows do not overlap.
func (d Dashboard) rows(panels []any) ([]any, error) {
	var out []any
	seen := map[string]bool{}
	keep, delta, bottom := false, 0, 0
	for _, p := range panels {
		po, _ := p.(object)
		if po["type"] == "row" {
			title, _ := po["title"].(string)
			group, _, _ := strings.Cut(title, ":")
			keep = slices.Contains(d.Groups, group)
			if !keep {
				continue
			}
			seen[group] = true
			delta = bottom - y(po)
			bottom++
		}
		if !keep {
			continue
		}
		for _, c := range append(children(po), po) {
			move(c, delta)
			if c["type"] != "row" {
				bottom = max(bottom, y(c)+height(c))
			}
		}
		out = append(out, po)
	}
	for _, g := range d.Groups {
		if !seen[g] {
			return nil, fmt.Errorf("the source has no row for the group %s", g)
		}
	}
	return out, nil
}

func children(p object) []object {
	list, _ := p["panels"].([]any)
	out := make([]object, 0, len(list))
	for _, c := range list {
		if co, ok := c.(object); ok {
			out = append(out, co)
		}
	}
	return out
}

func gridPos(p object) object {
	g, _ := p["gridPos"].(object)
	return g
}

func y(p object) int {
	n, _ := gridPos(p)["y"].(json.Number)
	v, _ := n.Int64()
	return int(v)
}

func height(p object) int {
	n, _ := gridPos(p)["h"].(json.Number)
	v, _ := n.Int64()
	return int(v)
}

func move(p object, delta int) {
	if g := gridPos(p); g != nil && delta != 0 {
		g["y"] = json.Number(strconv.Itoa(y(p) + delta))
	}
}

// filterTargets makes the job and instance variables list only the
// processes of the role.
func (d Dashboard) filterTargets(dash object) {
	tmpl, _ := dash["templating"].(object)
	list, _ := tmpl["list"].([]any)
	role := `otel_swissknife_role{role="` + d.Role + `"`
	for _, v := range list {
		vo, _ := v.(object)
		var def string
		switch vo["name"] {
		case "job":
			def = "label_values(" + role + "}, job)"
		case "instance":
			def = "label_values(" + role + `, job=~"$job"}, instance)`
		default:
			continue
		}
		vo["definition"] = def
		if q, ok := vo["query"].(object); ok {
			q["query"] = def
		}
	}
}
