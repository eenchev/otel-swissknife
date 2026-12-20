package api

import (
	"testing"

	"github.com/eenchev/otel-swissknife/internal/capture"
)

func TestToSpanEvents(t *testing.T) {
	ev := map[string]any{"name": "exception", "attributes": map[string]any{"exception.type": "IO"}}
	for _, events := range []any{[]map[string]any{ev}, []any{ev, "bad"}} {
		sp := toSpan(&capture.Record{Item: map[string]any{
			"name": "a", "events": events, "trace_id": "01", "start_time": "2026-12-20T10:00:00Z", "end_time": "x",
		}})
		if len(sp.Events) != 1 || sp.Events[0].Attrs["exception.type"] != "IO" || sp.TraceID != "01" ||
			sp.Start == 0 || sp.End != 0 {
			t.Errorf("span %+v", sp)
		}
	}
	if objects(nil) != nil {
		t.Error("objects(nil)")
	}
}

func TestToSpanScopeAndTraceState(t *testing.T) {
	sp := toSpan(&capture.Record{
		Scope: map[string]any{"name": "db", "version": "1.2"},
		Item:  map[string]any{"name": "q", "trace_state": "ot=th:8"},
	})
	if sp.ScopeName != "db" || sp.ScopeVersion != "1.2" || sp.TraceState != "ot=th:8" {
		t.Errorf("span %+v", sp)
	}
}
