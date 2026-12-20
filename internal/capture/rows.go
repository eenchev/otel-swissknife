package capture

import (
	"cmp"
	"maps"
	"math"
	"slices"
	"time"

	"github.com/eenchev/otel-swissknife/internal/model"
)

// Row is the short form of a record for the item list: the fields of the
// list's columns only. GET .../items/{seq} gives the whole record.
type Row struct {
	Seq      uint64       `json:"seq"`
	Captured time.Time    `json:"captured"`
	Signal   model.Signal `json:"signal"`
	Service  string       `json:"service"`
	Name     string       `json:"name"`
	Type     string       `json:"type"`
	Error    bool         `json:"error"`
	TraceID  string       `json:"trace_id,omitempty"`
	// Status is the overall answer of the destinations to the request.
	Status string `json:"status"`
	// Item has only the item fields that the list shows: duration_ms,
	// status (code), value, count, sum, severity_text, samples,
	// top_functions (the first) and up to rowAttrs attributes.
	Item map[string]any `json:"item"`
}

// RowPage is a page of rows.
type RowPage struct {
	Items      []Row  `json:"items"`
	NextBefore uint64 `json:"next_before,omitempty"`
	Total      int    `json:"total"`
	Feed
}

// rowAttrs is the number of attributes that a row keeps (sorted by key).
const rowAttrs = 4

// rowKeys are the item fields that a row keeps as they are.
var rowKeys = []string{"duration_ms", "value", "count", "sum", "severity_text", "samples"}

// Row is the short form of the record.
func (r *Record) Row() Row {
	it := r.Item()
	out := map[string]any{}
	for _, k := range rowKeys {
		if v, ok := it[k]; ok {
			out[k] = v
		}
	}
	if st, ok := it["status"].(map[string]any); ok {
		out["status"] = map[string]any{"code": st["code"]}
	}
	switch top := it["top_functions"].(type) {
	case []map[string]any: // a live item
		if len(top) > 0 {
			out["top_functions"] = top[:1]
		}
	case []any: // an item loaded from disk
		if len(top) > 0 {
			out["top_functions"] = top[:1]
		}
	}
	if a, ok := it["attributes"].(map[string]any); ok && len(a) > 0 {
		keys := slices.Sorted(maps.Keys(a))
		short := make(map[string]any, rowAttrs)
		for _, k := range keys[:min(len(keys), rowAttrs)] {
			short[k] = a[k]
		}
		out["attributes"] = short
	}
	return Row{
		Seq: r.Seq, Captured: r.Captured, Signal: r.Signal, Service: r.Service, Name: r.Name,
		Type: r.Type, Error: r.Error, TraceID: r.TraceID, Status: r.Status(), Item: out,
	}
}

// Rows is the page as rows.
func (p Page) Rows() RowPage {
	out := RowPage{Items: make([]Row, len(p.Items)), NextBefore: p.NextBefore, Total: p.Total, Feed: p.Feed}
	for i, r := range p.Items {
		out.Items[i] = r.Row()
	}
	return out
}

// Group is a group of recent items with the same service and name.
type Group struct {
	Service string  `json:"service"`
	Name    string  `json:"name"`
	Count   int     `json:"count"`
	Errors  int     `json:"errors"` // items flagged as error
	Rate    float64 `json:"rate"`   // items per second
}

// Groups are the top groups of the recent items that match a query.
type Groups struct {
	// Window is the time in seconds that the groups count.
	Window float64 `json:"window"`
	Groups []Group `json:"groups"`
	// More is the number of groups that are not in the list.
	More int `json:"more"`
	Feed
}

// GroupWindow is the time over which Groups counts the items.
const GroupWindow = time.Minute

// Groups counts the items of the last GroupWindow that match q (its
// content filters) by service and name. It returns the limit largest
// groups.
func (s *Session) Groups(q Query, limit int) Groups {
	if limit <= 0 {
		limit = 20
	}
	type key struct{ service, name string }
	groups := map[key]*Group{}
	_, window := s.recent(q, GroupWindow, func(r *Record) {
		g := groups[key{r.Service, r.Name}]
		if g == nil {
			g = &Group{Service: r.Service, Name: r.Name}
			groups[key{r.Service, r.Name}] = g
		}
		g.Count++
		if r.Error {
			g.Errors++
		}
	})
	out := Groups{Window: window.Seconds(), Groups: make([]Group, 0, len(groups))}
	for _, g := range groups {
		g.Rate = math.Round(float64(g.Count)/window.Seconds()*10) / 10
		out.Groups = append(out.Groups, *g)
	}
	slices.SortFunc(out.Groups, func(a, b Group) int {
		return cmp.Or(b.Count-a.Count, cmp.Compare(a.Service, b.Service), cmp.Compare(a.Name, b.Name))
	})
	if len(out.Groups) > limit {
		out.More = len(out.Groups) - limit
		out.Groups = out.Groups[:limit]
	}
	out.Rate = s.Rate(q)
	return out
}
