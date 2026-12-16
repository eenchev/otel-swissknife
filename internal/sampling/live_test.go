package sampling

import (
	"strings"
	"sync"
	"testing"
	"time"

	coltracepb "go.opentelemetry.io/proto/otlp/collector/trace/v1"

	"github.com/eenchev/otel-swissknife/internal/config"
	"github.com/eenchev/otel-swissknife/internal/model"
	"github.com/eenchev/otel-swissknife/internal/testutil"
)

type sink struct {
	mu    sync.Mutex
	spans []string
}

func (s *sink) emit(r *coltracepb.ExportTraceServiceRequest) {
	s.mu.Lock()
	defer s.mu.Unlock()
	model.WalkTraces(r, func(v *model.View) { s.spans = append(s.spans, v.Name) })
}

func (s *sink) got() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.spans...)
}

var errorsOnly = []map[string]any{{
	"name": "errors", "type": "status_code", "status_code": map[string]any{"status_codes": []any{"ERROR"}},
}}

func names(r *coltracepb.ExportTraceServiceRequest) []string {
	var out []string
	model.WalkTraces(r, func(v *model.View) { out = append(out, v.Name) })
	return out
}

func TestHeadSampler(t *testing.T) {
	s, err := NewSampler(config.Sampling{Head: &config.HeadSampling{SamplingPercentage: 0}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if !s.Active() || s.Process(slowError().Request) != nil {
		t.Error("0% must drop all")
	}
	all, _ := NewSampler(config.Sampling{Head: &config.HeadSampling{SamplingPercentage: 100}}, nil)
	if got := names(all.Process(slowError().Request)); len(got) != 2 {
		t.Errorf("100%% kept %v", got)
	}
	if st := s.Stats(); st.HeadDroppedSpans != 2 || st.HeadKeptSpans != 0 {
		t.Errorf("stats %+v", st)
	}
	var off *Sampler
	if off.Active() {
		t.Error("nil sampler is active")
	}
}

func TestTailSampler(t *testing.T) {
	out := &sink{}
	cfg := config.Sampling{Tail: &config.TailSampling{
		DecisionWait: config.Duration(30 * time.Millisecond), Policies: errorsOnly,
	}}
	s, err := NewSampler(cfg, out.emit)
	if err != nil {
		t.Fatal(err)
	}
	if s.Process(slowError().Request) != nil || s.Process(fastOK().Request) != nil {
		t.Fatal("the tail stage must hold the spans")
	}
	if st := s.Stats(); st.TailBuffered != 2 {
		t.Errorf("buffered %+v", st)
	}
	deadline := time.Now().Add(2 * time.Second)
	for len(out.got()) < 2 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if got := out.got(); len(got) != 2 || !strings.Contains(strings.Join(got, ","), "GET /pay") {
		t.Fatalf("emitted %v", got)
	}
	// A late span of a kept trace goes out at once; of a dropped one, never.
	late := testutil.Traces("checkout", testutil.Span(1, 7, 1, "late", server, 1, false))
	if got := names(s.Process(late)); len(got) != 1 {
		t.Errorf("late kept span: %v", got)
	}
	lateDrop := testutil.Traces("cart", testutil.Span(2, 8, 3, "late2", server, 1, false))
	if s.Process(lateDrop) != nil {
		t.Error("late span of a dropped trace")
	}
	s.Close()
	st := s.Stats()
	if st.TailKeptTraces != 1 || st.TailDroppedTrace != 1 || st.TailKeptSpans != 3 || st.TailDroppedSpans != 2 {
		t.Errorf("stats %+v", st)
	}
	if s.Config().Tail.NumTraces != 50000 {
		t.Errorf("default num_traces %+v", s.Config().Tail)
	}
}

// A full buffer decides the oldest trace at once; Close decides the rest.
func TestTailSamplerFullAndClose(t *testing.T) {
	out := &sink{}
	cfg := config.Sampling{Tail: &config.TailSampling{
		DecisionWait: config.Duration(time.Hour), NumTraces: 1, Policies: errorsOnly,
	}}
	s, err := NewSampler(cfg, out.emit)
	if err != nil {
		t.Fatal(err)
	}
	s.Process(slowError().Request)
	s.Process(fastOK().Request) // evicts and decides the error trace
	if got := out.got(); len(got) != 2 {
		t.Errorf("after eviction %v", got)
	}
	s.Process(testutil.Traces("x", testutil.Span(5, 5, 0, "boom", server, 1, true)))
	s.Close()
	if got := out.got(); len(got) != 3 || got[2] != "boom" {
		t.Errorf("after close %v", got)
	}
}

func TestSamplerErrors(t *testing.T) {
	cases := map[string]config.Sampling{
		"percentage":    {Head: &config.HeadSampling{SamplingPercentage: 101}},
		"at least one":  {Tail: &config.TailSampling{}},
		"not supported": {Tail: &config.TailSampling{Policies: []map[string]any{{"name": "r", "type": "rate_limiting"}}}},
		"unknown":       {Tail: &config.TailSampling{Policies: []map[string]any{{"name": "r", "type": "nope"}}}},
	}
	for want, cfg := range cases {
		if _, err := NewSampler(cfg, nil); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v", want, err)
		}
	}
}

func TestPolicyMaps(t *testing.T) {
	ms, err := PolicyMaps("policies:\n  - {name: e, type: always_sample}\n")
	if err != nil || len(ms) != 1 || ms[0]["type"] != "always_sample" {
		t.Errorf("%v %v", ms, err)
	}
	if _, err := PolicyMaps("- {name: e, type: nope}"); err == nil {
		t.Error("bad policy")
	}
}
