package bundle

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	tracepb "go.opentelemetry.io/proto/otlp/trace/v1"

	"github.com/eenchev/otel-swissknife/internal/capture"
	"github.com/eenchev/otel-swissknife/internal/flow"
	"github.com/eenchev/otel-swissknife/internal/model"
	"github.com/eenchev/otel-swissknife/internal/pii"
	"github.com/eenchev/otel-swissknife/internal/testutil"
)

// session captures three spans: two with an e-mail, one with an error.
func session(t *testing.T) *capture.Session {
	t.Helper()
	m := capture.NewManager(10, "")
	info, err := m.Create(capture.Definition{
		Name: "checkout", Signal: model.Traces,
		Any: []capture.Rule{
			{Field: "name", Op: "contains", Value: "op"},
			{Field: "attributes.user", Value: "jane@example.com"},
			{Field: "resource.db.password", Op: "in", Values: []string{"s3cret-1", "s3cret-2"}},
			{Field: "attributes.tenant", Op: "eq", Value: "acme-corp"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	req := flow.NewRequest(model.Traces, "grpc", "10.0.0.7:5000", "curl", 0, 3)
	req.Set("backend", flow.Result{State: flow.StateOK})
	model.WalkTraces(testutil.Traces("shop",
		testutil.Span(1, 1, 0, "op-a", tracepb.Span_SPAN_KIND_SERVER, 1, false, testutil.Str("user", "jane@example.com")),
		testutil.Span(1, 2, 1, "op-b", tracepb.Span_SPAN_KIND_CLIENT, 1, true, testutil.Str("db.password", "hunter2")),
		testutil.Span(2, 3, 0, "op-c jane@example.com", tracepb.Span_SPAN_KIND_SERVER, 1, false),
	), func(v *model.View) { m.Offer(v, req) })
	s, err := m.Session(info.ID)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestMakeRedacts(t *testing.T) {
	s := session(t)
	b, err := Make(s, Options{Redact: true, Keys: []string{"span.kind ", "", "tenant"}, From: "1.2.3"})
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(b)
	if err != nil {
		t.Fatal(err)
	}
	text := string(raw)
	for _, leak := range []string{"jane@example.com", "hunter2", "10.0.0.7", "s3cret", "acme-corp"} {
		if strings.Contains(text, leak) {
			t.Errorf("the bundle has %q", leak)
		}
	}
	if b.Format != Format || b.Version != Version || b.From != "1.2.3" || !b.Redaction.Enabled || b.Redaction.Masked < 6 {
		t.Errorf("header %+v", b.Redaction)
	}
	st := b.Stats
	if st.Items != 3 || st.Errors != 1 || st.Requests != 1 || st.First == nil || st.Last.Before(*st.First) ||
		st.Services[0] != (Count{"shop", 3}) || st.Statuses[0] != (Count{"ok", 3}) || len(st.Types) != 2 ||
		st.Types[0].Items != 2 {
		t.Errorf("stats %+v", st)
	}
	if b.Capture.Any[1].Value != pii.Mask || b.Counts.Matched != 3 {
		t.Errorf("capture %+v %+v", b.Capture, b.Counts)
	}
	// The live capture keeps its data and its filter.
	if live := s.Info().Definition; live.Any[2].Values[1] != "s3cret-2" || live.Any[3].Value != "acme-corp" {
		t.Errorf("live filter changed: %+v", live.Any)
	}
	if p := s.Find(capture.Query{Text: "jane@example.com"}); len(p.Items) != 2 {
		t.Errorf("live capture changed: %d items", len(p.Items))
	}
}

func TestMakePlainAndLimit(t *testing.T) {
	s := session(t)
	b, err := Make(s, Options{Limit: 2})
	if err != nil {
		t.Fatal(err)
	}
	if len(b.Items) != 2 || b.Stats.Items != 2 || b.Redaction.Enabled || b.Redaction.Masked != 0 ||
		!strings.Contains(string(b.Items[0]), "jane@example.com") {
		t.Errorf("bundle %d items %+v", len(b.Items), b.Redaction)
	}
}

func TestImport(t *testing.T) {
	s := session(t)
	b, err := Make(s, Options{Redact: true, From: "1.2.3"})
	if err != nil {
		t.Fatal(err)
	}
	// Through the file format.
	raw, err := json.Marshal(b)
	if err != nil {
		t.Fatal(err)
	}
	var back Bundle
	if err := json.Unmarshal(raw, &back); err != nil {
		t.Fatal(err)
	}
	m := capture.NewManager(10, "")
	info, err := Import(m, &back)
	if err != nil {
		t.Fatal(err)
	}
	if info.Name != "Imported: checkout" || !info.Paused || info.Buffered != 3 || info.Matched != 3 ||
		info.Imported == nil || info.Imported.From != "1.2.3" || !info.Imported.Redacted {
		t.Fatalf("info %+v", info)
	}
	is, _ := m.Session(info.ID)
	recs := is.Records()
	if recs[0].Name != "op-c "+pii.Mask || recs[2].Name != "op-a" || recs[0].Service != "shop" {
		t.Errorf("names %q %q", recs[0].Name, recs[2].Name)
	}
	if recs[0].Seq <= recs[1].Seq || recs[2].Status() != flow.StateOK {
		t.Errorf("seq %d %d, status %q", recs[0].Seq, recs[1].Seq, recs[2].Status())
	}
	if a, _ := recs[2].Item()["attributes"].(map[string]any); a["user"] != pii.Mask {
		t.Errorf("item %v", recs[2].Item())
	}
	if _, err := capture.BuildRequest(model.Traces, recs); err != nil {
		t.Errorf("the items do not make a request: %v", err)
	}
	// A bundle of the import has the same items.
	again, err := Make(is, Options{})
	if err != nil || len(again.Items) != 3 {
		t.Errorf("again: %v", err)
	}
	// Import keeps the import info through an update.
	spec := info.Definition
	spec.Name = "x"
	if up, err := m.Update(info.ID, spec); err != nil || up.Imported == nil {
		t.Errorf("update: %+v %v", up, err)
	}
}

func TestImportRefuses(t *testing.T) {
	s := session(t)
	good, _ := Make(s, Options{})
	m := capture.NewManager(10, "")
	for name, edit := range map[string]func(b *Bundle){
		"format":  func(b *Bundle) { b.Format = "x" },
		"version": func(b *Bundle) { b.Version = Version + 1 },
		"signal":  func(b *Bundle) { b.Capture.Signal = "nope" },
		"item":    func(b *Bundle) { b.Items = []json.RawMessage{json.RawMessage(`[1]`)} },
		"no otlp": func(b *Bundle) { b.Items = []json.RawMessage{json.RawMessage(`{"seq":1}`)} },
		"mixed":   func(b *Bundle) { b.Capture.Signal = model.Logs },
		"filter":  func(b *Bundle) { b.Capture.Match = []capture.Rule{{Field: "nope", Value: "x"}} },
	} {
		b := *good
		b.Capture.Match = nil
		edit(&b)
		if _, err := Import(m, &b); err == nil {
			t.Errorf("%s: imported", name)
		}
	}
	b := *good
	b.Items = make([]json.RawMessage, capture.MaxImport+1)
	if _, err := b.Read(); err == nil || !strings.Contains(err.Error(), "at most") {
		t.Errorf("too many items: %v", err)
	}
	b = *good
	b.Format = "x"
	if _, err := Import(m, &b); !errors.Is(err, ErrFormat) {
		t.Errorf("format error: %v", err)
	}
	if len(m.List("")) != len(model.AllSignals) { // the live tails only
		t.Error("a refused bundle made a capture")
	}
}
