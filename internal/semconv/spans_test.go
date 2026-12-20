package semconv

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	tracepb "go.opentelemetry.io/proto/otlp/trace/v1"

	"github.com/eenchev/otel-swissknife/internal/model"
	tu "github.com/eenchev/otel-swissknife/internal/testutil"
)

const spansV1 = `groups:
  - id: registry.web
    type: attribute_group
    attributes:
      - {id: web.method, type: string}
      - {id: web.route, type: string}
      - {id: web.peer, type: string}
  - id: attributes.web.common
    type: attribute_group
    attributes:
      - {ref: web.method, requirement_level: required}
  - id: span.web.server
    type: span
    extends: attributes.web.common
    span_kind: server
    attributes:
      - {ref: web.route, requirement_level: required}
      - {ref: web.peer}
`

const spansV2 = `file_format: definition/2
spans:
  - type: web.client
    kind: client
    attributes:
      - {ref: web.method, requirement_level: required}
      - {ref: web.peer, requirement_level: recommended}
span_refinements:
  - id: web.client.retry
    ref: web.client
    attributes:
      - {ref: web.route, requirement_level: required}
  - id: web.client.retry.slow
    ref: web.client.retry
  - id: web.server.special
    ref: web.server
`

func spanRegistry(t *testing.T) *Registry {
	t.Helper()
	dir := t.TempDir()
	// The refinement file comes first: the kind of its base still applies.
	for name, text := range map[string]string{"a-v2.yaml": spansV2, "b-v1.yaml": spansV1} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	r, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func TestSpans(t *testing.T) {
	r := spanRegistry(t)
	ids := []string{"span.web.server", "web.client", "web.client.retry", "web.client.retry.slow", "web.server.special"}
	if got := r.SpanIDs(); !slices.Equal(got, ids) {
		t.Fatalf("spans %v", got)
	}
	srv := r.Span("web.server") // the span. prefix is optional
	want := []Ref{{"web.method", LevelRequired}, {"web.route", LevelRequired}, {"web.peer", LevelRecommended}}
	if srv == nil || srv.Kind != "server" || !slices.Equal(srv.Attrs, want) {
		t.Fatalf("v1 span %+v", srv)
	}
	retry := r.Span("web.client.retry")
	if retry.Kind != "client" || len(retry.Attrs) != 3 {
		t.Errorf("refinement %+v", retry)
	}
	if s := r.Span("web.client.retry.slow"); s.Kind != "client" || len(s.Attrs) != 3 {
		t.Errorf("refinement of a refinement %+v", s)
	}
	// A refinement of a span group, without the span. prefix.
	if s := r.Span("web.server.special"); s.Kind != "server" || len(s.Attrs) != 3 {
		t.Errorf("refinement of a span group %+v", s)
	}
	if r.Span("nope") != nil || r.Summary().Spans != 5 {
		t.Errorf("summary %+v", r.Summary())
	}
}

func TestCheckSpan(t *testing.T) {
	r := spanRegistry(t)
	sp := tu.Span(1, 2, 0, "GET", tracepb.Span_SPAN_KIND_CLIENT, 1, false, tu.Str("web.method", "GET"))
	v := view(t, func(fn func(*model.View)) { model.WalkTraces(tu.Traces("s", sp), fn) })
	check := func(o Options) []string {
		var out []string
		r.Check(v, o, func(check, field, detail string) { out = append(out, check+" "+field+": "+detail) })
		return out
	}
	if got := check(Options{Span: r.Span("web.client")}); len(got) != 0 {
		t.Errorf("client: %v", got)
	}
	want := []string{"recommended attributes.web.peer: is recommended by span web.client"}
	if got := check(Options{Span: r.Span("web.client"), Recommended: true}); !slices.Equal(got, want) {
		t.Errorf("recommended: %v", got)
	}
	want = []string{
		"kind kind: is client, want server for span span.web.server",
		"require attributes.web.route: is required by span span.web.server",
	}
	if got := check(Options{Span: r.Span("web.server")}); !slices.Equal(got, want) {
		t.Errorf("server: %v", got)
	}
}
