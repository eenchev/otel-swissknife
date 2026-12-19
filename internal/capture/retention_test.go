package capture

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	tracepb "go.opentelemetry.io/proto/otlp/trace/v1"

	"github.com/eenchev/otel-swissknife/internal/flow"
	"github.com/eenchev/otel-swissknife/internal/model"
	"github.com/eenchev/otel-swissknife/internal/testutil"
)

// saved returns the names of the items a new manager loads from dir.
func savedNames(t *testing.T, dir, id string, maxAge time.Duration) []string {
	t.Helper()
	m := NewManager(10, dir)
	m.SetRetention(maxAge, 0)
	if err := m.Load(); err != nil {
		t.Fatal(err)
	}
	s, err := m.Session(id)
	if err != nil {
		t.Fatal(err)
	}
	items := s.Find(Query{}).Items
	out := make([]string, 0, len(items))
	for _, r := range items {
		out = append(out, r.Name)
	}
	return out
}

func fill(t *testing.T, m *Manager, id string, names ...string) {
	t.Helper()
	match := []Rule{{Field: "name", Op: "prefix", Value: id}}
	if _, err := m.Create(Spec{ID: id, Signal: model.Traces, Persist: true, Match: match}); err != nil {
		t.Fatal(err)
	}
	for _, n := range names {
		offerTraces(m, flowReq(), spanNamed(n))
	}
}

// age sets the capture time of a capture's items, newest first.
func age(t *testing.T, m *Manager, id string, ages ...time.Duration) {
	t.Helper()
	s, _ := m.Session(id)
	for i, r := range s.records() {
		r.Captured = time.Now().Add(-ages[i])
	}
}

func TestRetentionAge(t *testing.T) {
	dir := t.TempDir()
	m := NewManager(10, dir)
	m.SetRetention(time.Hour, 0)
	fill(t, m, "c", "cold", "cnew")
	age(t, m, "c", time.Minute, 2*time.Hour)
	if err := m.Save(); err != nil {
		t.Fatal(err)
	}
	if got := savedNames(t, dir, "c", 0); len(got) != 1 || got[0] != "cnew" {
		t.Errorf("saved %v", got)
	}
	// Items that expire while the proxy is stopped are not loaded.
	m.SetRetention(0, 0)
	_ = m.Save()
	if got := savedNames(t, dir, "c", 30*time.Minute); len(got) != 1 {
		t.Errorf("loaded %v", got)
	}
	if got := savedNames(t, dir, "c", time.Second); len(got) != 0 {
		t.Errorf("loaded expired %v", got)
	}
}

func TestRetentionSize(t *testing.T) {
	dir := t.TempDir()
	m := NewManager(10, dir)
	fill(t, m, "a", "a1", "a2")
	fill(t, m, "b", "b1", "b2")
	age(t, m, "a", 2*time.Minute, 4*time.Minute) // a2, a1
	age(t, m, "b", 1*time.Minute, 3*time.Minute) // b2, b1
	if err := m.Save(); err != nil {
		t.Fatal(err)
	}
	full := dirSize(t, dir)
	// Room for two items and the two file headers: the two newest stay.
	limit := full * 3 / 4
	m.SetRetention(0, limit)
	if err := m.Save(); err != nil {
		t.Fatal(err)
	}
	a, b := savedNames(t, dir, "a", 0), savedNames(t, dir, "b", 0)
	if len(a) != 1 || a[0] != "a2" || len(b) != 1 || b[0] != "b2" {
		t.Errorf("a %v, b %v", a, b)
	}
	if dirSize(t, dir) > limit {
		t.Errorf("size %d, limit %d", dirSize(t, dir), limit)
	}
}

func dirSize(t *testing.T, dir string) int64 {
	t.Helper()
	files, _ := filepath.Glob(filepath.Join(dir, "captures", "*.json"))
	var n int64
	for _, f := range files {
		st, err := os.Stat(f)
		if err != nil {
			t.Fatal(err)
		}
		n += st.Size()
	}
	return n
}

func flowReq() *flow.Request { return flow.NewRequest(model.Traces, "grpc", "", "", 0, 1) }

func spanNamed(n string) *tracepb.Span { return testutil.Span(1, 1, 0, n, 0, 1, false) }

// When the metadata alone is over max_size, the captures stay (with their
// definition and counters), but they keep no items.
func TestRetentionMetadataOverSize(t *testing.T) {
	dir := t.TempDir()
	m := NewManager(10, dir)
	fill(t, m, "a", "a1", "a2")
	m.SetRetention(0, 10) // 10 bytes: less than the metadata
	if err := m.Save(); err != nil {
		t.Fatal(err)
	}
	if got := savedNames(t, dir, "a", 0); len(got) != 0 {
		t.Errorf("items kept: %v", got)
	}
	m2 := NewManager(10, dir)
	if err := m2.Load(); err != nil {
		t.Fatal(err)
	}
	if _, err := m2.Session("a"); err != nil {
		t.Errorf("the capture definition is gone: %v", err)
	}
}
