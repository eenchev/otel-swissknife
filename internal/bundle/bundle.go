// Package bundle makes and reads capture bundles: one JSON file with the
// items of a capture, its filter, its counters and summary stats, with
// sensitive values masked. A bundle is for a bug report: another proxy
// imports it to show the items again.
package bundle

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"google.golang.org/protobuf/proto"

	"github.com/eenchev/otel-swissknife/internal/capture"
	"github.com/eenchev/otel-swissknife/internal/model"
	"github.com/eenchev/otel-swissknife/internal/otlpjson"
	"github.com/eenchev/otel-swissknife/internal/pii"
)

// Format names the file format. Version is its version.
const (
	Format  = "otel-swissknife-bundle"
	Version = 1
)

// Options set what a bundle has.
type Options struct {
	// Redact masks sensitive values (see pii.ScrubMessage).
	Redact bool
	// Keys are more attribute keys whose values are masked.
	Keys []string
	// Limit keeps only the newest items (0: all).
	Limit int
	// From is the version of otel-swissknife.
	From string
}

// Redaction tells what the redaction did.
type Redaction struct {
	Enabled bool     `json:"enabled"`
	Keys    []string `json:"keys,omitempty"`
	// Masked counts the masked values.
	Masked int `json:"masked"`
}

// Bundle is the file.
type Bundle struct {
	Format    string    `json:"format"`
	Version   int       `json:"version"`
	Created   time.Time `json:"created"`
	From      string    `json:"from,omitempty"`
	Redaction Redaction `json:"redaction"`
	// Capture is the filter of the capture.
	Capture capture.Definition `json:"capture"`
	Counts  capture.Counts     `json:"counts"`
	Stats   Stats              `json:"stats"`
	// Items are the captured items, newest first, each with its OTLP data
	// and its request.
	Items []json.RawMessage `json:"items"`
}

// Make makes a bundle of the items of a session.
func Make(s *capture.Session, o Options) (*Bundle, error) {
	info := s.Info()
	recs := s.Records()
	if o.Limit > 0 && len(recs) > o.Limit {
		recs = recs[:o.Limit]
	}
	keys := keySet(o.Keys)
	b := &Bundle{
		Format: Format, Version: Version, Created: time.Now().UTC(), From: o.From,
		Redaction: Redaction{Enabled: o.Redact, Keys: o.Keys},
		Capture:   info.Definition,
		Counts:    capture.Counts{Created: info.Created, Matched: info.Matched, Stored: info.Stored, Skipped: info.Skipped},
		Stats:     statsOf(recs),
		Items:     make([]json.RawMessage, 0, len(recs)),
	}
	b.Capture.Paused, b.Capture.Persist = false, false
	if o.Redact {
		n, err := scrubSpec(&b.Capture, keys)
		if err != nil {
			return nil, err
		}
		b.Redaction.Masked += n
	}
	for _, r := range recs {
		raw, n, err := encode(r, o.Redact, keys)
		if err != nil {
			return nil, fmt.Errorf("item %d: %w", r.Seq, err)
		}
		b.Redaction.Masked += n
		b.Items = append(b.Items, raw)
	}
	return b, nil
}

func keySet(keys []string) map[string]bool {
	m := map[string]bool{}
	for _, k := range keys {
		if k = strings.TrimSpace(k); k != "" {
			m[k] = true
		}
	}
	return m
}

// scrubSpec masks values in the match rules of the filter. A rule on an
// attribute with a secret key, or a key in keys, has its values masked.
func scrubSpec(spec *capture.Definition, keys map[string]bool) (int, error) {
	spec.Match, spec.Any = slices.Clone(spec.Match), slices.Clone(spec.Any)
	n := scrubRules(spec.Match, keys) + scrubRules(spec.Any, keys)
	raw, err := json.Marshal(spec)
	if err != nil {
		return 0, err
	}
	var tree any
	if err := json.Unmarshal(raw, &tree); err != nil {
		return 0, err
	}
	tree, c := pii.ScrubJSON(tree, keys)
	if raw, err = json.Marshal(tree); err != nil {
		return 0, err
	}
	*spec = capture.Definition{}
	return n + c, json.Unmarshal(raw, spec)
}

// attrPrefixes are the field prefixes of the attribute rules.
var attrPrefixes = []string{"resource.", "scope.attributes.", "attributes."}

// scrubRules masks the values of the rules on secret attributes. The
// rules share their arrays with the live capture: a changed rule gets
// a new Values array, and the caller has a copy of the list.
func scrubRules(rules []capture.Rule, keys map[string]bool) (n int) {
	for i := range rules {
		r := &rules[i]
		key, ok := "", false
		for _, p := range attrPrefixes {
			if key, ok = strings.CutPrefix(r.Field, p); ok {
				break
			}
		}
		if !ok || (!pii.IsSecretKey(key) && !keys[key]) {
			continue
		}
		if r.Value != "" && r.Value != pii.Mask {
			r.Value = pii.Mask
			n++
		}
		r.Values = slices.Clone(r.Values)
		for j := range r.Values {
			if r.Values[j] != pii.Mask {
				r.Values[j] = pii.Mask
				n++
			}
		}
	}
	return n
}

// encode writes a record as the store keeps it. With redact, it masks
// the OTLP data and the request, and makes the item fields again from the
// masked OTLP data.
func encode(r *capture.Record, redact bool, keys map[string]bool) (out json.RawMessage, masked int, err error) {
	raw, err := r.Saved()
	if err != nil || !redact {
		return raw, 0, err
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var m map[string]any
	if err := dec.Decode(&m); err != nil {
		return nil, 0, err
	}
	msg, err := r.OTLP()
	if err != nil {
		return nil, 0, err
	}
	msg = proto.Clone(msg) // the live capture keeps its data
	n := pii.ScrubMessage(msg, keys)
	otlp, err := otlpjson.Marshal(msg)
	if err != nil {
		return nil, 0, err
	}
	m["otlp"] = json.RawMessage(otlp)
	model.Walk(msg, func(v *model.View) {
		m["service"], m["name"] = v.Service(), shorten(v.Name)
		m["resource"], m["scope"], m["item"] = model.AttrsToMap(v.Resource.GetAttributes()), v.ScopeMap(), v.Item()
	})
	if req, ok := m["request"]; ok {
		var c int
		m["request"], c = pii.ScrubJSON(req, keys)
		n += c
	}
	out, err = json.Marshal(m)
	return out, n, err
}

// shorten cuts long names as the capture does.
func shorten(s string) string {
	if len(s) > 300 {
		return s[:300] + "…"
	}
	return s
}

// ErrFormat is returned for a file that is not a bundle.
var ErrFormat = errors.New("not an otel-swissknife bundle")

// Read decodes the items of a bundle.
func (b *Bundle) Read() ([]*capture.Record, error) {
	if b.Format != Format {
		return nil, ErrFormat
	}
	if b.Version < 1 || b.Version > Version {
		return nil, fmt.Errorf("bundle version %d is not supported (this version reads 1 to %d)", b.Version, Version)
	}
	if _, err := model.ParseSignal(string(b.Capture.Signal)); err != nil {
		return nil, err
	}
	// Check the count before the items are decoded: a big file of small
	// items must not fill the memory.
	if len(b.Items) > capture.MaxImport {
		return nil, fmt.Errorf("a bundle can have at most %d items", capture.MaxImport)
	}
	recs := make([]*capture.Record, 0, len(b.Items))
	for i, raw := range b.Items {
		r := &capture.Record{}
		if err := json.Unmarshal(raw, r); err != nil {
			return nil, fmt.Errorf("item %d: %w", i+1, err)
		}
		if _, err := r.OTLP(); err != nil {
			return nil, fmt.Errorf("item %d: %w", i+1, err)
		}
		recs = append(recs, r)
	}
	return recs, nil
}

// Import adds the bundle to m as a new paused capture.
func Import(m *capture.Manager, b *Bundle) (capture.Info, error) {
	recs, err := b.Read()
	if err != nil {
		return capture.Info{}, err
	}
	spec := b.Capture
	name := spec.Name
	if name == "" {
		name = spec.ID
	}
	spec.Name = "Imported: " + name
	return m.Import(spec, recs, b.Counts, capture.Imported{
		Bundled: b.Created, From: b.From, Redacted: b.Redaction.Enabled, Masked: b.Redaction.Masked,
	})
}

// Stats summarize the items of a bundle.
type Stats struct {
	Items    int `json:"items"`
	Errors   int `json:"errors"`
	Requests int `json:"requests"`
	// First and Last are the capture times of the oldest and the newest
	// item.
	First *time.Time `json:"first,omitempty"`
	Last  *time.Time `json:"last,omitempty"`
	// Services, Types and Statuses count the items by service, by item
	// type and by request status.
	Services []Count `json:"services"`
	Types    []Count `json:"types"`
	Statuses []Count `json:"statuses"`
}

// Count is one value and how many items have it.
type Count struct {
	Value string `json:"value"`
	Items int    `json:"items"`
}

// statsOf summarizes records (newest first).
func statsOf(recs []*capture.Record) Stats {
	out := Stats{Items: len(recs)}
	svc, typ, status := map[string]int{}, map[string]int{}, map[string]int{}
	reqs := map[string]bool{}
	for _, r := range recs {
		if r.Error {
			out.Errors++
		}
		if id := r.RequestKey(); id != "" {
			reqs[id] = true
		}
		svc[r.Service]++
		typ[r.Type]++
		st := r.Status()
		if st == "" {
			st = "none"
		}
		status[st]++
	}
	if len(recs) > 0 {
		first, last := recs[len(recs)-1].Captured, recs[0].Captured
		out.First, out.Last = &first, &last
	}
	out.Requests = len(reqs)
	out.Services, out.Types, out.Statuses = counts(svc), counts(typ), counts(status)
	return out
}

// counts sorts the values by count, most first.
func counts(m map[string]int) []Count {
	out := make([]Count, 0, len(m))
	for v, n := range m {
		out = append(out, Count{Value: v, Items: n})
	}
	slices.SortFunc(out, func(a, b Count) int {
		if a.Items != b.Items {
			return b.Items - a.Items
		}
		return strings.Compare(a.Value, b.Value)
	})
	return out
}
