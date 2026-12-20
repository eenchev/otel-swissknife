package semconv

import (
	"os"
	"testing"
)

// TestLatestSemconv loads the model of a semantic-conventions release.
// `make semconv-latest` gets the latest release and sets
// OSK_SEMCONV_MODEL; CI runs it, so a new release that the loader cannot
// read shows at once.
func TestLatestSemconv(t *testing.T) {
	dir := os.Getenv("OSK_SEMCONV_MODEL")
	if dir == "" {
		t.Skip("set OSK_SEMCONV_MODEL to the model directory of semantic-conventions")
	}
	r, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	s := r.Summary()
	t.Logf("%+v", s)
	if s.Attributes < 500 || s.Metrics < 100 || s.Events < 10 || s.Spans < 20 {
		t.Errorf("too few definitions: %+v", s)
	}
	if a := r.Lookup("http.request.method"); a == nil || a.Type != "enum" {
		t.Errorf("http.request.method %+v", a)
	}
	if m := r.Metrics["http.server.request.duration"]; m == nil || m.Instrument != "histogram" || m.Unit != "s" {
		t.Errorf("http.server.request.duration %+v", m)
	}
	sp := r.Span("http.client.request")
	if sp == nil || sp.Kind != "client" || len(sp.Attrs) == 0 {
		t.Errorf("http.client.request span %+v", sp)
	}
	for id, def := range r.Spans {
		if def.Kind == "" {
			t.Errorf("span %s has no kind", id)
		}
	}
}
