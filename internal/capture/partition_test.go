package capture

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"slices"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/johannesboyne/gofakes3"
	"github.com/johannesboyne/gofakes3/backend/s3mem"

	"github.com/eenchev/otel-swissknife/internal/flow"
	"github.com/eenchev/otel-swissknife/internal/model"
	"github.com/eenchev/otel-swissknife/internal/storage"
)

// sharedStores open stores of different writers on one backend: one
// folder, or one bucket (an S3-compatible server in the test).
func sharedStores(t *testing.T) map[string]func(storage.Identity) storage.Store {
	t.Helper()
	dir := t.TempDir()
	backend := s3mem.New()
	srv := httptest.NewServer(gofakes3.New(backend).Server())
	t.Cleanup(srv.Close)
	if err := backend.CreateBucket("osk"); err != nil {
		t.Fatal(err)
	}
	cfg := storage.S3Config{Endpoint: srv.URL, Bucket: "osk", AccessKey: "k", SecretKey: "s", PathStyle: true, Region: "us-east-1"}
	return map[string]func(storage.Identity) storage.Store{
		"file": func(id storage.Identity) storage.Store { return storage.NewFile(dir, id) },
		"s3": func(id storage.Identity) storage.Store {
			st, err := storage.OpenS3(cfg, id)
			if err != nil {
				t.Fatal(err)
			}
			return st
		},
	}
}

// ingestor is a manager with a store of the instance.
func ingestor(tb testing.TB, open func(storage.Identity) storage.Store, instance string) *Manager {
	tb.Helper()
	m := NewManager(100, "")
	m.SetStore(open(testID(tb, instance)))
	if err := m.Load(); err != nil {
		tb.Fatal(err)
	}
	return m
}

func sortedNames(recs []*Record) []string {
	out := make([]string, 0, len(recs))
	for _, r := range recs {
		out = append(out, r.Name)
	}
	slices.Sort(out)
	return out
}

func mustSave(tb testing.TB, m *Manager) {
	tb.Helper()
	if err := m.Save(); err != nil {
		tb.Fatal(err)
	}
}

// Two ingestors write one logical capture: each writes its partition, a
// reader combines them, and either can restart.
func TestTwoIngestorsOneCapture(t *testing.T) {
	for name, open := range sharedStores(t) {
		t.Run(name, func(t *testing.T) {
			a, b := ingestor(t, open, "ing-a"), ingestor(t, open, "ing-b")
			fill(t, a, "c", "c-a1", "c-a2")
			fill(t, b, "c", "c-b1", "c-b2", "c-b3") // the same seqs as a
			mustSave(t, a)
			mustSave(t, b)

			parts, err := a.Store().Partitions("c")
			if err != nil || len(parts) != 2 || parts[0].Ingestor != "ing-a" || parts[1].Ingestor != "ing-b" {
				t.Fatalf("partitions %+v %v", parts, err)
			}
			// The logical capture is the sum of the partitions.
			reader := ingestor(t, open, "reader")
			s, err := reader.Session("c")
			if err != nil {
				t.Fatal(err)
			}
			got := s.Find(Query{}).Items
			if fmt.Sprint(sortedNames(got)) != "[c-a1 c-a2 c-b1 c-b2 c-b3]" || s.Info().Stored != 5 || s.Info().Matched != 5 {
				t.Fatalf("merged %v %+v", sortedNames(got), s.Info())
			}
			if tr := reader.FindTrace(got[0].TraceID, 100); len(tr) != 5 { // same trace, same seqs, other origins
				t.Errorf("trace %d items", len(tr))
			}
			_, recs, err := a.Items("c", SourceStore, time.Time{}, time.Time{})
			if err != nil || len(recs) != 5 {
				t.Fatalf("store items %d %v", len(recs), err)
			}
			origins := map[string]bool{}
			for _, r := range recs {
				origins[r.Origin().Ingestor] = true
				b, err := json.Marshal(r)
				if err != nil {
					t.Fatal(err)
				}
				if !bytes.Contains(b, []byte(`"stored_by":{"tenant_id":"default","instance_id":"`+r.Origin().Ingestor+`"`)) || !bytes.Contains(b, []byte(`"boot_id"`)) {
					t.Errorf("record json %s", b)
				}
			}
			if len(origins) != 2 {
				t.Errorf("origins %v", origins)
			}

			// a restarts: it loads both partitions, writes only its new
			// items to a new partition, and the counters are not counted
			// twice.
			a2 := ingestor(t, open, "ing-a")
			offerTraces(a2, flowReq(), spanNamed("c-a3"))
			mustSave(t, a2)
			if s, _ := a2.Session("c"); s.Info().Stored != 6 {
				t.Errorf("restarted a: %+v", s.Info())
			}
			bParts, _ := b.Store().Partitions("c")
			if len(bParts) != 3 || bParts[2].Ingestor != "ing-b" || bParts[2].Items != 3 || bParts[1].Items+bParts[0].Items != 3 {
				t.Fatalf("partitions after restart %+v", bParts)
			}
			again := ingestor(t, open, "reader")
			s, _ = again.Session("c")
			if fmt.Sprint(sortedNames(s.Find(Query{}).Items)) != "[c-a1 c-a2 c-a3 c-b1 c-b2 c-b3]" || s.Info().Stored != 6 {
				t.Errorf("after restart %v %+v", sortedNames(s.Find(Query{}).Items), s.Info())
			}
			// b saves again: a's partitions do not change.
			offerTraces(b, flowReq(), spanNamed("c-b4"))
			mustSave(t, b)
			if s, _ := ingestor(t, open, "reader").Session("c"); s.Info().Stored != 7 {
				t.Errorf("after b's save %+v", s.Info())
			}
			// Delete removes the logical capture: all partitions.
			if err := a2.Delete("c"); err != nil {
				t.Fatal(err)
			}
			if caps, err := b.Store().Load(); err != nil || len(caps) != 0 {
				t.Errorf("after delete %d %v", len(caps), err)
			}
		})
	}
}

// The definition with the highest version wins; the counters add up.
func TestMergeDefinitions(t *testing.T) {
	open := sharedStores(t)["file"]
	a, b := ingestor(t, open, "ing-a"), ingestor(t, open, "ing-b")
	fill(t, a, "c", "c1")
	fill(t, b, "c", "c2")
	d, _ := b.Definition("c")
	d.Name = "newer"
	if _, err := b.Update("c", d); err != nil {
		t.Fatal(err)
	}
	mustSave(t, a)
	mustSave(t, b)
	r := ingestor(t, open, "reader")
	got, err := r.Definition("c")
	if err != nil || got.Name != "newer" {
		t.Errorf("definition %+v %v", got, err)
	}
}

// Writers that save at the same time lose no items and do not overwrite
// each other's manifests.
func TestConcurrentWriters(t *testing.T) {
	for name, open := range sharedStores(t) {
		t.Run(name, func(t *testing.T) {
			const writers, rounds = 3, 15
			var wg sync.WaitGroup
			errs := make(chan error, writers*rounds)
			ms := make([]*Manager, writers)
			for w := range writers {
				ms[w] = ingestor(t, open, fmt.Sprintf("ing-%d", w))
				fill(t, ms[w], "c")
			}
			for w, m := range ms {
				wg.Go(func() {
					for i := range rounds {
						offerTraces(m, flowReq(), spanNamed(fmt.Sprintf("c-%d-%d", w, i)))
						errs <- m.Save()
					}
				})
			}
			wg.Wait()
			close(errs)
			for err := range errs {
				if err != nil {
					t.Fatal(err)
				}
			}
			s, err := ingestor(t, open, "reader").Session("c")
			if err != nil {
				t.Fatal(err)
			}
			if n := len(s.Find(Query{Limit: 1000}).Items); n != writers*rounds || s.Info().Stored != writers*rounds {
				t.Errorf("%d items, %+v", n, s.Info())
			}
		})
	}
}

// Retention removes only partitions that the writer owns: its older
// boots. The expired partition of another instance stays.
func TestRetentionOwnPartitionsOnly(t *testing.T) {
	for name, open := range sharedStores(t) {
		t.Run(name, func(t *testing.T) {
			old := ingestor(t, open, "ing-a")
			fill(t, old, "c", "c-old")
			age(t, old, "c", 2*time.Hour)
			mustSave(t, old)
			other := ingestor(t, open, "ing-b") // loads c
			offerTraces(other, flowReq(), spanNamed("c-other"))
			age(t, other, "c", 2*time.Hour, 2*time.Hour)
			mustSave(t, other)

			a := ingestor(t, open, "ing-a") // a restart of ing-a
			a.SetRetention(time.Hour, 0)
			offerTraces(a, flowReq(), spanNamed("c-new"))
			mustSave(t, a)
			parts, err := a.Store().Partitions("c")
			if err != nil {
				t.Fatal(err)
			}
			var got []string
			for _, p := range parts {
				got = append(got, p.Ingestor+":"+strconv.FormatBool(p.Boot == a.Identity().Boot))
			}
			if fmt.Sprint(got) != "[ing-a:true ing-b:false]" {
				t.Errorf("partitions %v", got)
			}
		})
	}
}

// The size cap removes the older boots of this instance, the oldest
// first; the partitions of other instances stay.
func TestRetentionSizeOwnBoots(t *testing.T) {
	open := sharedStores(t)["file"]
	for i := range 3 {
		m := ingestor(t, open, "ing-a")
		fill(t, m, fmt.Sprintf("c%d", i), fmt.Sprintf("c%d-x", i))
		age(t, m, fmt.Sprintf("c%d", i), time.Duration(3-i)*time.Minute)
		mustSave(t, m)
	}
	other := ingestor(t, open, "ing-b") // loads c0
	offerTraces(other, flowReq(), spanNamed("c0-other"))
	mustSave(t, other)

	a := ingestor(t, open, "ing-a")
	a.SetRetention(0, 1<<30) // under the cap: nothing goes
	mustSave(t, a)
	if got := partitionsLeft(t, a); len(got) != 12 {
		t.Errorf("under the cap %v", got)
	}
	a.SetRetention(0, 1)
	offerTraces(a, flowReq(), spanNamed("c2-new"))
	mustSave(t, a)
	// All older boots of ing-a went; the current boot and ing-b stay.
	if got := partitionsLeft(t, a); fmt.Sprint(got) != "[c0:ing-a c0:ing-b c1:ing-a c1:ing-b c2:ing-a c2:ing-b]" {
		t.Errorf("left %v", got)
	}
}

func partitionsLeft(t *testing.T, m *Manager) []string {
	t.Helper()
	st, err := m.Store().Stats()
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, c := range st.Captures {
		for _, p := range c.Partitions {
			out = append(out, c.ID+":"+p.Ingestor)
		}
	}
	slices.Sort(out)
	return out
}

// After a lease takeover, two analyzers can save the items of one
// ingress event, each in its own partition. A reader keeps the items of
// each event from one partition only; items of other events stay.
func TestTakeoverDuplicatesDropped(t *testing.T) {
	for name, open := range sharedStores(t) {
		t.Run(name, func(t *testing.T) {
			old, next := ingestor(t, open, "an-a"), ingestor(t, open, "an-b")
			def := Definition{ID: "c", Signal: model.Traces, Persist: true}
			for _, m := range []*Manager{old, next} {
				if _, err := m.Create(def); err != nil {
					t.Fatal(err)
				}
			}
			event := func(id string) *flow.Request {
				r := flowReq()
				r.Source = &flow.Source{EventID: id, Ingestor: "ing-1", Boot: "b1"}
				return r
			}
			shared := event("ev-twice")
			offerTraces(old, shared, spanNamed("twice-1"), spanNamed("twice-2"))
			offerTraces(old, event("ev-old"), spanNamed("old-only"))
			offerTraces(next, event("ev-twice"), spanNamed("twice-1"), spanNamed("twice-2"))
			offerTraces(next, event("ev-next"), spanNamed("next-only"))
			offerTraces(next, flowReq(), spanNamed("standalone"))
			mustSave(t, old)
			mustSave(t, next)
			main := ingestor(t, open, "main")
			s, err := main.Session("c")
			if err != nil {
				t.Fatal(err)
			}
			got := sortedNames(s.Records())
			want := []string{"next-only", "old-only", "standalone", "twice-1", "twice-2"}
			if !slices.Equal(got, want) {
				t.Fatalf("items %v, want %v", got, want)
			}
		})
	}
}
