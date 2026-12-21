package capture

import (
	"testing"
	"time"

	tracepb "go.opentelemetry.io/proto/otlp/trace/v1"

	"github.com/eenchev/otel-swissknife/internal/flow"
	"github.com/eenchev/otel-swissknife/internal/model"
	"github.com/eenchev/otel-swissknife/internal/storage"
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
	if _, err := m.Create(Definition{ID: id, Signal: model.Traces, Persist: true, Match: match}); err != nil {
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
	full := savedSize(t, m)
	// Room for two items and the two headers: the two newest stay.
	limit := full * 3 / 4
	m.SetRetention(0, limit)
	if err := m.Save(); err != nil {
		t.Fatal(err)
	}
	a, b := savedNames(t, dir, "a", 0), savedNames(t, dir, "b", 0)
	if len(a) != 1 || a[0] != "a2" || len(b) != 1 || b[0] != "b2" {
		t.Errorf("a %v, b %v", a, b)
	}
	m2 := NewManager(10, dir)
	if err := m2.Load(); err != nil {
		t.Fatal(err)
	}
	if n := savedSize(t, m2); n > limit {
		t.Errorf("size %d, limit %d", n, limit)
	}
}

// savedSize is the size of the persisted captures as max_size counts it:
// the items before compression and the metadata.
func savedSize(t *testing.T, m *Manager) int64 {
	t.Helper()
	var n int64
	for _, d := range m.Definitions() {
		c, err := encodeSession(m.sessions[d.ID], 0, nil, Counts{}) // all records
		if err != nil {
			t.Fatal(err)
		}
		n += int64(len(c.Meta)) + 16 + itemBytes([]storage.Capture{c})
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

// Expire drops old raw items from memory, but not from imported captures.
func TestExpireInMemory(t *testing.T) {
	m := NewManager(10, "")
	if m.Expire(time.Now()) != 0 || !m.RawHorizon(time.Now()).IsZero() {
		t.Error("no age cap: something expired")
	}
	m.SetRetention(time.Hour, 0)
	fill(t, m, "c", "cold", "cmid", "cnew")
	age(t, m, "c", time.Minute, 2*time.Hour, 3*time.Hour)
	fill(t, m, "imp", "impold")
	age(t, m, "imp", 5*time.Hour)
	s, _ := m.Session("imp")
	s.imported = &Imported{}
	now := time.Now()
	// 2 of c and 2 of the live tail (the same records): the expiry stops at
	// the oldest item that stays.
	if n := m.Expire(now); n != 4 {
		t.Errorf("expired %d", n)
	}
	c, _ := m.Session("c")
	if got := c.Find(Query{}).Items; len(got) != 1 || got[0].Name != "cnew" {
		t.Errorf("left %v", got)
	}
	if len(s.records()) != 1 {
		t.Error("imported capture expired")
	}
	// New items still go in after an expiry.
	offerTraces(m, flowReq(), spanNamed("cnext"))
	if got := c.Find(Query{}).Items; len(got) != 2 || got[0].Name != "cnext" {
		t.Errorf("after expiry %v", got)
	}
	if h := m.RawHorizon(now); !h.Equal(now.Add(-time.Hour)) {
		t.Errorf("horizon %v", h)
	}
}
