package capture

import (
	"encoding/json"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/eenchev/otel-swissknife/internal/flow"
	"github.com/eenchev/otel-swissknife/internal/model"
	"github.com/eenchev/otel-swissknife/internal/storage"
)

func all(string) bool  { return true }
func none(string) bool { return false }

// offerEvent captures one span of an event that an ingestor forwarded.
func offerEvent(m *Manager, name string) {
	r := flowReq()
	r.Source = &flow.Source{EventID: "ev-" + name}
	r.Await()
	offerTraces(m, r, spanNamed(name))
}

func delivery(name, state string) []flow.Delivery {
	one := 1
	return []flow.Delivery{{
		EventID: "ev-" + name, Signal: model.Traces, Forwarded: &one,
		Results: []flow.DestResult{{Destination: "main", Result: flow.Result{State: state, Code: "Internal"}}},
	}}
}

func statuses(s *Session) map[string]string {
	out := map[string]string{}
	for _, r := range s.Records() {
		out[r.Name] = r.Status()
	}
	return out
}

// The answers of the destinations reach the items on Main: before the
// first save, after it, and from an analyzer that took the partition over.
func TestDeliverToMain(t *testing.T) {
	dir := t.TempDir()
	open := func(id storage.Identity) storage.Store { return storage.NewFile(dir, id) }
	a, b := ingestor(t, open, "an-a"), ingestor(t, open, "an-b")
	fill(t, a, "c")
	fill(t, b, "c")
	for _, n := range []string{"c-early", "c-late", "c-moved", "c-open"} {
		offerEvent(a, n)
	}
	a.Deliver(delivery("c-early", flow.StateOK), all)
	mustSave(t, a)
	mustSave(t, b)

	main := NewManager(100, "")
	main.SetStore(open(testID(t, "main")))
	mustSync(t, main, catalogDef("c", 1))
	mustRefresh(t, main)
	s, _ := main.Session("c")
	check := func(when string, want map[string]string) {
		t.Helper()
		got := statuses(s)
		for n, st := range want {
			if got[n] != st {
				t.Errorf("%s: %s is %q, want %q", when, n, got[n], st)
			}
		}
		if len(got) != len(want) {
			t.Errorf("%s: %d items, want %d: %v", when, len(got), len(want), got)
		}
	}
	check("before", map[string]string{"c-early": "ok", "c-late": "pending", "c-moved": "pending", "c-open": "pending"})

	a.Deliver(delivery("c-late", flow.StateError), all)
	a.Deliver(delivery("c-not-captured", flow.StateOK), all)
	b.Deliver(delivery("c-moved", flow.StatePartial), none)
	mustSave(t, a)
	mustSave(t, b)
	mustRefresh(t, main)
	want := map[string]string{"c-early": "ok", "c-late": "error", "c-moved": "partial", "c-open": "pending"}
	check("after", want)
	mustRefresh(t, main) // the updates come without data now
	check("again", want)
	if p := s.Find(Query{Status: "error"}); len(p.Items) != 1 || p.Items[0].Name != "c-late" {
		t.Errorf("the filter for error found %d items", len(p.Items))
	}
	js, err := s.Find(Query{Status: "error"}).Items[0].MarshalJSON()
	if err != nil {
		t.Fatal(err)
	}
	for _, part := range []string{`"status":"error"`, `"code":"Internal"`, `"forwarded_items":1`, `"event_id":"ev-c-late"`} {
		if !strings.Contains(string(js), part) {
			t.Errorf("the item lacks %s: %s", part, js)
		}
	}
	st, waiting := a.DeliveryStats()
	if st.Joined.Load() != 2 || st.Orphans.Load() != 0 || waiting != 2 {
		t.Errorf("joined %d, orphans %d, waiting %d", st.Joined.Load(), st.Orphans.Load(), waiting)
	}

	// A new start of Main, and of the analyzer, has the same answers.
	main = NewManager(100, "")
	main.SetStore(open(testID(t, "main")))
	mustSync(t, main, catalogDef("c", 1))
	mustRefresh(t, main)
	s, _ = main.Session("c")
	check("restart of Main", want)
	s, _ = ingestor(t, open, "an-a").Session("c")
	check("restart of the analyzer", want)
}

// Two analyzers processed one event after a takeover, and only the copy
// that Main does not show got the answer.
func TestAnswerOfTheOtherCopy(t *testing.T) {
	dir := t.TempDir()
	open := func(id storage.Identity) storage.Store { return storage.NewFile(dir, id) }
	a, b := ingestor(t, open, "an-a"), ingestor(t, open, "an-b")
	fill(t, a, "c")
	fill(t, b, "c")
	main := NewManager(100, "")
	main.SetStore(open(testID(t, "main")))
	mustSync(t, main, catalogDef("c", 1))
	check := func(when, want string) {
		t.Helper()
		mustRefresh(t, main)
		s, _ := main.Session("c")
		if got := statuses(s); len(got) != 2 || got["c-1"] != want || got["c-2"] != "pending" {
			t.Errorf("%s: %v, want c-1 %s and c-2 pending", when, got, want)
		}
	}
	for _, n := range []string{"c-1", "c-2"} {
		offerEvent(a, n)
	}
	mustSave(t, a)
	check("before the takeover", "pending")

	for _, n := range []string{"c-1", "c-2"} {
		offerEvent(b, n)
	}
	b.Deliver(delivery("c-1", flow.StateError), all)
	mustSave(t, b) // b saves its copy with the answer, thus there is no update
	check("after the takeover", "error")
	check("again", "error")
	main = NewManager(100, "")
	main.SetStore(open(testID(t, "main")))
	mustSync(t, main, catalogDef("c", 1))
	check("restart of Main", "error")
}

// Without an answer, an item on Main becomes unknown, never ok. An answer
// that comes later still counts.
func TestUnknownDelivery(t *testing.T) {
	dir := t.TempDir()
	open := func(id storage.Identity) storage.Store { return storage.NewFile(dir, id) }
	a := ingestor(t, open, "an-a")
	fill(t, a, "c")
	offerEvent(a, "c1")
	age(t, a, "c", UnknownAfter+time.Minute)
	mustSave(t, a)
	main := NewManager(100, "")
	main.SetStore(open(testID(t, "main")))
	mustSync(t, main, catalogDef("c", 1))
	mustRefresh(t, main)
	s, _ := main.Session("c")
	if got := statuses(s)["c1"]; got != flow.StateUnknown {
		t.Fatalf("status %q, want unknown", got)
	}
	var v struct {
		Request flow.RequestView `json:"request"`
	}
	js, _ := s.Records()[0].MarshalJSON()
	if err := json.Unmarshal(js, &v); err != nil || v.Request.Status != flow.StateUnknown || v.Request.Transport != "grpc" {
		t.Errorf("request %+v, error %v", v.Request, err)
	}
	a.Deliver(delivery("c1", flow.StateOK), all)
	mustSave(t, a)
	mustRefresh(t, main)
	if got := statuses(s)["c1"]; got != flow.StateOK {
		t.Errorf("status %q after the answer, want ok", got)
	}
}

// The updates go when their items leave the buffer, and the memory for the
// waiting events has a limit.
func TestUpdatesFollowTheBuffer(t *testing.T) {
	m := NewManager(10, t.TempDir())
	d := catalogDef("c", 1)
	d.Limits.MaxItems = 2
	mustSync(t, m, d)
	s, _ := m.Session("c")
	for _, n := range []string{"c1", "c2", "c3", "c4"} {
		offerEvent(m, n)
		mustSave(t, m)
		m.Deliver(delivery(n, flow.StateOK), all)
	}
	mustSave(t, m)
	if n := len(s.updates); n != 2 {
		t.Errorf("%d updates for 2 items", n)
	}
	for range maxWaiting + 5 {
		r := flowReq()
		r.Source = &flow.Source{EventID: "w" + time.Now().String() + string(rune(r.ID))}
		r.Await()
		m.deliveries.wait(s, &Record{}, r)
	}
	if st, waiting := m.DeliveryStats(); waiting != maxWaiting || st.Lost.Load() != 5 {
		t.Errorf("%d events wait, %d lost; want %d and 5", waiting, st.Lost.Load(), maxWaiting)
	}
}

// An event with more items than the buffer: its first items leave the buffer
// before the save, and the saved ones still get the answer.
func TestDeliverLargeEvent(t *testing.T) {
	for _, savedAt := range []int{3, 4, 6} { // after so many of the 6 items
		dir := t.TempDir()
		open := func(id storage.Identity) storage.Store { return storage.NewFile(dir, id) }
		d := catalogDef("c", 1)
		d.Limits.MaxItems = 2
		a := NewManager(100, "")
		a.SetStore(open(testID(t, "an-a")))
		mustSync(t, a, d)
		r := flowReq()
		r.Source = &flow.Source{EventID: "ev-c"}
		r.Await()
		for i := range 6 {
			offerTraces(a, r, spanNamed("c"+strconv.Itoa(i)))
			if i+1 == savedAt {
				mustSave(t, a)
			}
		}
		main := NewManager(100, "")
		main.SetStore(open(testID(t, "main")))
		mustSync(t, main, d)
		mustRefresh(t, main)
		a.Deliver(delivery("c", flow.StateOK), all)
		mustSave(t, a)
		mustRefresh(t, main)
		s, _ := main.Session("c")
		if got := statuses(s); len(got) != 2 || got["c4"] != flow.StateOK || got["c5"] != flow.StateOK {
			t.Errorf("saved after %d items: %v, want ok for c4 and c5", savedAt, got)
		}
	}
}

// The delivery of an event that another analyzer captured stays until the
// buffer is full of newer items. Then it goes: it must not keep the old
// segments in the store.
func TestOrphansLeaveTheStore(t *testing.T) {
	m := NewManager(100, "")
	st := storage.NewFile(t.TempDir(), testID(t, "an-a"))
	m.SetStore(st)
	d := catalogDef("c", 1)
	d.Limits.MaxItems = 20
	mustSync(t, m, d)
	m.Deliver(delivery("c-other", flow.StateOK), none)
	stored := func() int {
		caps, err := st.Load()
		if err != nil || len(caps) != 1 {
			t.Fatalf("%d captures, error %v", len(caps), err)
		}
		return len(caps[0].Items)
	}
	for i := range 200 {
		offerTraces(m, flowReq(), spanNamed("c"+strconv.Itoa(i)))
		if i%5 != 4 {
			continue
		}
		mustSave(t, m)
		if i == 14 && stored() != 16 {
			t.Fatalf("%d stored records, want 15 items and the orphan", stored())
		}
	}
	if s, _ := m.Session("c"); len(s.updates) != 0 {
		t.Errorf("%d orphans stay behind a full buffer", len(s.updates))
	}
	if n := stored(); n > 60 {
		t.Errorf("the store has %d records for a buffer of 20", n)
	}
}
