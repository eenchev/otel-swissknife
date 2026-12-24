package api

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	tracepb "go.opentelemetry.io/proto/otlp/trace/v1"

	"github.com/eenchev/otel-swissknife/internal/app"
	"github.com/eenchev/otel-swissknife/internal/capture"
	"github.com/eenchev/otel-swissknife/internal/flow"
	"github.com/eenchev/otel-swissknife/internal/model"
	"github.com/eenchev/otel-swissknife/internal/pipeline"
	"github.com/eenchev/otel-swissknife/internal/testutil"
)

// hookWriter calls hook at the first write.
type hookWriter struct {
	*httptest.ResponseRecorder

	hook func()
}

func (w *hookWriter) Write(b []byte) (int, error) {
	if h := w.hook; h != nil {
		w.hook = nil
		h()
	}
	return w.ResponseRecorder.Write(b)
}

// An export has the items of its start, also when all of them get other
// numbers or go away during the download.
func TestExportIsASnapshot(t *testing.T) {
	const size = 2500
	caps := capture.NewManager(10, "")
	if _, err := caps.Create(capture.Definition{
		ID: "all", Name: "all", Signal: model.Traces, Limits: capture.Limits{MaxItems: size},
	}); err != nil {
		t.Fatal(err)
	}
	fill := func(name string) {
		req := flow.NewRequest(model.Traces, "grpc", "", "", 0, 100)
		for i := range size {
			span := testutil.Span(1, 1, 0, fmt.Sprintf("%s-%d", name, i), tracepb.Span_SPAN_KIND_SERVER, 1, false)
			model.WalkTraces(testutil.Traces("svc", span), func(v *model.View) { caps.Offer(v, req) })
		}
	}
	fill("old")
	s := &Server{Core: &app.Core{P: &pipeline.Pipeline{Captures: caps}}}
	w := &hookWriter{httptest.NewRecorder(), func() { fill("new") }}
	r := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", http.NoBody)
	r.SetPathValue("id", "all")
	s.exportCapture(w, r)
	n := 0
	for line := range strings.Lines(w.Body.String()) {
		if strings.Contains(line, `"name":"old-`) {
			n++
		}
	}
	if n != size {
		t.Errorf("the export has %d of the %d items", n, size)
	}
}
