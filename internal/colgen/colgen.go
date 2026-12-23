// Package colgen turns the proxy's settings into an OpenTelemetry Collector
// (contrib) config: receivers, OTTL processors, sampling, batching,
// exporters and one pipeline per signal. Settings without a Collector
// equivalent become notes. Header values are never copied: the config
// refers to environment variables instead.
package colgen

import (
	"bytes"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"go.yaml.in/yaml/v3"

	"github.com/eenchev/otel-swissknife/internal/config"
	"github.com/eenchev/otel-swissknife/internal/lint"
	"github.com/eenchev/otel-swissknife/internal/model"
)

// Result is a generated Collector config, its notes and the findings of
// the Collector config linter.
type Result struct {
	YAML        string            `json:"yaml"`
	Notes       []string          `json:"notes"`
	Diagnostics []lint.Diagnostic `json:"diagnostics"`
}

// doc is the Collector config, with the sections in the usual order.
type doc struct {
	Receivers  map[string]any `yaml:"receivers"`
	Processors map[string]any `yaml:"processors,omitempty"`
	Connectors map[string]any `yaml:"connectors,omitempty"`
	Exporters  map[string]any `yaml:"exporters"`
	Service    service        `yaml:"service"`
}

type service struct {
	Pipelines map[string]pipeline `yaml:"pipelines"`
}

type pipeline struct {
	Receivers  []string `yaml:"receivers"`
	Processors []string `yaml:"processors,omitempty"`
	Exporters  []string `yaml:"exporters"`
}

// gen collects the parts of the config.
type gen struct {
	doc
	// recvSignals are the signals that each receiver gives.
	recvSignals map[string][]model.Signal
	// procs are the processor ids of each signal, in order.
	procs map[model.Signal][]string
	notes []note
}

// note is one note of the config. A destination note lists all the
// destinations that have the same text.
type note struct {
	dests []string
	text  string
}

func (n note) String() string {
	switch len(n.dests) {
	case 0:
		return n.text
	case 1:
		return "Destination " + n.dests[0] + ": " + n.text
	}
	return "Destinations " + strings.Join(n.dests, ", ") + ": " + n.text
}

func (g *gen) note(format string, args ...any) {
	g.notes = append(g.notes, note{text: fmt.Sprintf(format, args...)})
}

// destNote adds a note about a destination. Destinations with the same
// text share one note.
func (g *gen) destNote(dest, format string, args ...any) {
	text := fmt.Sprintf(format, args...)
	name := strconv.Quote(dest)
	for i := range g.notes {
		if n := &g.notes[i]; n.dests != nil && n.text == text {
			n.dests = append(n.dests, name)
			return
		}
	}
	g.notes = append(g.notes, note{dests: []string{name}, text: text})
}

// noteTexts gives the notes as text, in the order they were added.
func (g *gen) noteTexts() []string {
	out := make([]string, 0, len(g.notes))
	for _, n := range g.notes {
		out = append(out, strings.ReplaceAll(n.String(), "\n", " "))
	}
	return out
}

// Generate makes a Collector config from the proxy's config. The input is
// not changed.
func Generate(cfg *config.Config) Result {
	g := &gen{
		doc: doc{
			Receivers: map[string]any{}, Processors: map[string]any{}, Connectors: map[string]any{},
			Exporters: map[string]any{}, Service: service{Pipelines: map[string]pipeline{}},
		},
		recvSignals: map[string][]model.Signal{}, procs: map[model.Signal][]string{},
	}
	g.receivers(&cfg.Receivers)
	g.processors(cfg.Processors)
	g.sampling(cfg.Sampling)
	g.pipelines(cfg)
	g.otherNotes(cfg)
	out := g.render()
	ds := lint.Lint(out)
	if ds == nil {
		ds = []lint.Diagnostic{}
	}
	return Result{YAML: out, Notes: g.noteTexts(), Diagnostics: ds}
}

// render writes the YAML, with the notes as comments on top.
func (g *gen) render() string {
	var b bytes.Buffer
	b.WriteString("# OpenTelemetry Collector (contrib) config, made by otel-swissknife from its settings.\n")
	notes := g.noteTexts()
	if len(notes) > 0 {
		b.WriteString("#\n# Notes: settings that the Collector does not do in the same way.\n")
	}
	for _, n := range notes {
		b.WriteString(comment(n))
	}
	enc := yaml.NewEncoder(&b)
	enc.SetIndent(2)
	d := g.doc
	d.Receivers, d.Processors, d.Exporters = escapedMap(d.Receivers), escapedMap(d.Processors), escapedMap(d.Exporters)
	_ = enc.Encode(d) // maps of plain values always encode
	_ = enc.Close()
	return b.String()
}

// commentWidth is the line width of the note comments.
const commentWidth = 100

// comment gives a note as a YAML comment list item, wrapped at commentWidth.
func comment(text string) string {
	var b strings.Builder
	line := "# -"
	for _, w := range strings.Fields(text) {
		if len(line)+1+len(w) > commentWidth && len(line) > 4 {
			b.WriteString(line + "\n")
			line = "#  "
		}
		line += " " + w
	}
	b.WriteString(line + "\n")
	return b.String()
}

// pipelines makes the exporters and one pipeline per signal.
func (g *gen) pipelines(cfg *config.Config) {
	ids := map[string]string{} // destination name → exporter id
	for i := range cfg.Destinations {
		d := &cfg.Destinations[i]
		if d.Disabled {
			g.destNote(d.Name, "disabled, thus not in the config.")
			continue
		}
		ids[d.Name] = g.exporter(d, cfg.ResponseMode)
	}
	for _, sig := range model.AllSignals {
		g.signalPipelines(sig, cfg.Destinations, ids)
	}
	if len(g.Service.Pipelines) == 0 {
		g.fallback()
	}
}

// signalPipelines makes the pipelines of one signal. When the destinations
// batch in different ways, a forward connector fans the data out to one
// pipeline per destination, each with its own batch processor.
func (g *gen) signalPipelines(sig model.Signal, dests []config.Destination, ids map[string]string) {
	var exps []string
	var batched []*config.Destination
	for i := range dests {
		d := &dests[i]
		if bool(d.Disabled) || !slices.Contains(d.Signals, sig) || !exporterTakes(d, sig) {
			continue
		}
		exps = append(exps, ids[d.Name])
		batched = append(batched, d)
	}
	if len(exps) == 0 {
		return
	}
	recvs := g.receiversFor(sig)
	if len(recvs) == 0 {
		g.note("No receiver gives %s: the config has no %s pipeline.", sig, sig)
		return
	}
	if sig == model.Profiles {
		g.note("The profiles pipeline needs the feature gate: run the Collector with " +
			"--feature-gates=service.profilesSupport.")
	}
	procs := slices.Clone(g.procs[sig])
	if key := batchKey(batched[0].Batch); allSameBatch(batched) {
		if key != "" {
			procs = append(procs, g.batch(batched[0]))
		}
		g.Service.Pipelines[string(sig)] = pipeline{Receivers: recvs, Processors: procs, Exporters: exps}
		return
	}
	fwd := "forward/" + string(sig)
	g.Connectors[fwd] = map[string]any{}
	g.Service.Pipelines[string(sig)] = pipeline{Receivers: recvs, Processors: procs, Exporters: []string{fwd}}
	for i, d := range batched {
		p := pipeline{Receivers: []string{fwd}, Exporters: []string{exps[i]}}
		if d.Batch.Active() {
			p.Processors = []string{g.batch(d)}
		}
		g.Service.Pipelines[string(sig)+"/"+idName(d.Name)] = p
	}
}

// fallback sends every signal to the debug exporter when the proxy has no
// destination.
func (g *gen) fallback() {
	g.Exporters["debug"] = map[string]any{}
	for _, sig := range model.StableSignals {
		if recvs := g.receiversFor(sig); len(recvs) > 0 {
			g.Service.Pipelines[string(sig)] = pipeline{
				Receivers: recvs, Processors: slices.Clone(g.procs[sig]), Exporters: []string{"debug"},
			}
		}
	}
	g.note("The proxy has no enabled destination: the pipelines send to the debug exporter.")
}

func (g *gen) receiversFor(sig model.Signal) []string {
	var out []string
	for id, sigs := range g.recvSignals {
		if slices.Contains(sigs, sig) {
			out = append(out, id)
		}
	}
	slices.Sort(out)
	return out
}

// otherNotes tells about settings that have no Collector equivalent.
func (g *gen) otherNotes(cfg *config.Config) {
	if len(cfg.Captures) > 0 {
		g.note("Captures, stats, checks and the detectors are proxy features: the Collector has no equivalent.")
	}
	for i := range cfg.Destinations {
		d := &cfg.Destinations[i]
		if d.Faults.Active() {
			g.destNote(d.Name, "fault injection. The Collector has no equivalent.")
		}
		if len(d.ForwardHeaders) > 0 {
			g.destNote(d.Name, "forwards the inbound headers %s. Use the headers_setter extension with "+
				"include_metadata: true on the receiver.", strings.Join(d.ForwardHeaders, ", "))
		}
	}
}

var nonID = regexp.MustCompile(`[^0-9A-Za-z_.-]+`)

// idName makes a name usable after the slash of a component id.
func idName(s string) string {
	if s = nonID.ReplaceAllString(s, "_"); s == "" {
		return "_"
	}
	return s
}

var nonEnv = regexp.MustCompile(`[^0-9A-Z]+`)

// envRef is a ${env:NAME} placeholder made of the parts.
func envRef(parts ...string) string {
	name := strings.Trim(nonEnv.ReplaceAllString(strings.ToUpper(strings.Join(parts, "_")), "_"), "_")
	if name == "" || name[0] >= '0' && name[0] <= '9' {
		name = "OSK_" + name
	}
	return "${env:" + name + "}"
}
