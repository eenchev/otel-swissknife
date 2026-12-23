package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/eenchev/otel-swissknife/internal/cluster"
)

// Main shows the answer to a start or a stop until the live record of the
// ingestor is newer.
func TestRunMemory(t *testing.T) {
	run := func(id, state, started string) liveRun {
		return liveRun{"ing-1", json.RawMessage(`{"id":"` + id + `","state":"` + state + `","started":"` + started + `"}`)}
	}
	done := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	var m runMemory
	m.add("loads", run("1", "stopped", "2026-01-01T11:00:00Z"), done)
	m.add("loads", run("2", "running", "2026-01-01T12:00:00Z"), done)
	list := func(kind string, updated time.Time) string {
		runs := m.merge(kind, []liveRun{run("1", "running", "2026-01-01T11:00:00Z")},
			[]cluster.Live{{Instance: "ing-1", Updated: updated}})
		out := make([]string, 0, len(runs))
		for _, r := range runs {
			out = append(out, string(r.raw[7:8])+" "+strings.Split(string(r.raw), `"`)[7])
		}
		return strings.Join(out, ", ")
	}
	if got := list("loads", done.Add(-time.Second)); got != "2 running, 1 stopped" {
		t.Errorf("old record: %s", got)
	}
	if got := list("replays", done); got != "1 running" {
		t.Errorf("the other kind: %s", got)
	}
	if got := list("loads", done.Add(time.Second)); got != "1 running" {
		t.Errorf("new record: %s", got)
	}
	if len(m.runs) != 0 {
		t.Errorf("%d answers left", len(m.runs))
	}
}

// An error of an ingestor has the status and the text of the standalone role.
func TestCommandErrorAnswer(t *testing.T) {
	for reason, want := range map[string]int{
		"": http.StatusBadRequest, cluster.ReasonNotFound: http.StatusNotFound, cluster.ReasonBusy: http.StatusConflict,
	} {
		w := httptest.NewRecorder()
		writeErr(w, remoteFailed(&cluster.CommandError{
			Instance: "ing-1", Status: cluster.StatusFailed, Reason: reason, Msg: "no",
		}))
		if got := strings.TrimSpace(w.Body.String()); w.Code != want || got != `{"error":"no","ingestor":"ing-1"}` {
			t.Errorf("%q: %d %s", reason, w.Code, got)
		}
	}
	w := httptest.NewRecorder()
	writeErr(w, remoteFailed(errors.New("no running ingestor")))
	if w.Code != http.StatusBadRequest {
		t.Errorf("no ingestor: %d", w.Code)
	}
}
