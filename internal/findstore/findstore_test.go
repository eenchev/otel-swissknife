package findstore

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	colmetricspb "go.opentelemetry.io/proto/otlp/collector/metrics/v1"
	commonpb "go.opentelemetry.io/proto/otlp/common/v1"
	tracepb "go.opentelemetry.io/proto/otlp/trace/v1"
	"google.golang.org/protobuf/proto"

	"github.com/eenchev/otel-swissknife/internal/archive"
	"github.com/eenchev/otel-swissknife/internal/capture"
	"github.com/eenchev/otel-swissknife/internal/cardinality"
	"github.com/eenchev/otel-swissknife/internal/checks"
	"github.com/eenchev/otel-swissknife/internal/clockskew"
	"github.com/eenchev/otel-swissknife/internal/config"
	"github.com/eenchev/otel-swissknife/internal/duplicates"
	"github.com/eenchev/otel-swissknife/internal/forwarder"
	"github.com/eenchev/otel-swissknife/internal/model"
	"github.com/eenchev/otel-swissknife/internal/objstore"
	"github.com/eenchev/otel-swissknife/internal/objstore/objstoretest"
	"github.com/eenchev/otel-swissknife/internal/pii"
	"github.com/eenchev/otel-swissknife/internal/pipeline"
	"github.com/eenchev/otel-swissknife/internal/stats"
	"github.com/eenchev/otel-swissknife/internal/testutil"
)

var stream = archive.Stream{Ingestor: "ing-1", Boot: "boot-1"}

func newPipe(t *testing.T) *pipeline.Pipeline {
	t.Helper()
	fwd, err := forwarder.NewManager("async", []config.Destination{{Name: "hole", Type: config.TypeBlackhole}})
	if err != nil {
		t.Fatal(err)
	}
	p := pipeline.New(stats.NewRegistry(), capture.NewManager(10, ""), fwd, 10, 1)
	t.Cleanup(func() { p.Close(); fwd.Close() })
	return p
}

type env struct {
	dir string
	st  *objstoretest.Faulty
}

func newEnv(t *testing.T) *env {
	t.Helper()
	dir := t.TempDir()
	st, err := objstore.NewFile(dir)
	if err != nil {
		t.Fatal(err)
	}
	return &env{dir: dir, st: &objstoretest.Faulty{Store: st}}
}

func (e *env) store(t *testing.T) (*Store, *pipeline.Pipeline) {
	t.Helper()
	p := newPipe(t)
	s, err := New(e.st, "default", p, 4)
	if err != nil {
		t.Fatal(err)
	}
	return s, p
}

func lease(p int, epoch uint64, id string) *archive.Lease {
	return &archive.Lease{Partition: p, Epoch: epoch, Analyzer: archive.Instance{ID: id, Boot: "b1"}}
}

// feed sends a span with an e-mail address to the set of partition p.
func feed(t *testing.T, p *pipeline.Pipeline, s *Store, part int) {
	t.Helper()
	req := testutil.Traces("checkout",
		testutil.Span(1, 1, 0, "GET /pay", tracepb.Span_SPAN_KIND_SERVER, 30, true, testutil.Str("user.email", "jane@example.com")))
	raw, err := proto.Marshal(req)
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	p.Handle(model.Traces, req, raw, pipeline.Meta{
		Transport: "test", NoForward: true, Wait: true, Done: &wg, Detectors: s.Detectors(part),
	})
	wg.Wait()
}

func piiCount(d *pipeline.Detectors) uint64 {
	var n uint64
	for _, f := range d.PII.Report("").Findings {
		n += f.Count
	}
	return n
}

func TestCommitAndTakeover(t *testing.T) {
	e := newEnv(t)
	a, pa := e.store(t)
	if _, _, err := a.Claim(t.Context(), lease(0, 1, "an-a")); err != nil {
		t.Fatal(err)
	}
	feed(t, pa, a, 0)
	feed(t, pa, a, 0)
	if err := a.Commit(t.Context(), lease(0, 1, "an-a"), map[archive.Stream]uint64{stream: 7}); err != nil {
		t.Fatal(err)
	}
	if piiCount(pa.Detectors) != 0 || piiCount(a.Detectors(0)) != 2 {
		t.Fatal("the partition set must get the events, not the set of the pipeline")
	}

	// Another analyzer takes the partition with a higher epoch.
	b, _ := e.store(t)
	marks, _, err := b.Claim(t.Context(), lease(0, 2, "an-b"))
	if err != nil {
		t.Fatal(err)
	}
	if marks[stream] != 7 {
		t.Errorf("marks %v, want 7 for %v", marks, stream)
	}
	if got := piiCount(b.Detectors(0)); got != 2 {
		t.Errorf("the new holder has %d PII hits, want 2", got)
	}
	// The old holder is fenced: it cannot commit any more.
	err = a.Commit(t.Context(), lease(0, 1, "an-a"), map[archive.Stream]uint64{stream: 9})
	if !errors.Is(err, archive.ErrLeaseLost) {
		t.Fatalf("commit of the old holder: %v, want ErrLeaseLost", err)
	}
	c, _, _, err := ReadCommit(t.Context(), e.st, a.commitKey(0))
	if err != nil || c.Epoch != 2 || c.Marks[0].Seq != 7 || c.Resets != 2 {
		t.Errorf("commit record %+v, %v", c, err)
	}
	// A claim with an older epoch is refused.
	if _, _, err := a.Claim(t.Context(), lease(0, 1, "an-a")); !errors.Is(err, archive.ErrLeaseLost) {
		t.Errorf("claim with an old epoch: %v", err)
	}
}

func TestOneSnapshotStays(t *testing.T) {
	e := newEnv(t)
	a, _ := e.store(t)
	l := lease(1, 1, "an-a")
	if _, _, err := a.Claim(t.Context(), l); err != nil {
		t.Fatal(err)
	}
	for i := range 3 {
		if err := a.Commit(t.Context(), l, map[archive.Stream]uint64{stream: uint64(i)}); err != nil {
			t.Fatal(err)
		}
	}
	objs, err := e.st.List(t.Context(), a.snapDir(1), "", 10)
	if err != nil || len(objs) != 1 {
		t.Fatalf("snapshots %v, %v: want only the committed one", objs, err)
	}
	c, _, _, _ := ReadCommit(t.Context(), e.st, a.commitKey(1))
	if objs[0].Key != c.Snapshot {
		t.Errorf("kept %s, committed %s", objs[0].Key, c.Snapshot)
	}
}

func TestLostSnapshot(t *testing.T) {
	for _, tc := range []struct {
		name   string
		damage func(e *env, key string) error
	}{
		{"gone", func(e *env, key string) error { return e.st.Delete(t.Context(), key) }},
		{"bad", func(e *env, key string) error { _, err := e.st.Put(t.Context(), key, []byte("not gzip")); return err }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := newEnv(t)
			a, pa := e.store(t)
			l := lease(0, 1, "an-a")
			if _, _, err := a.Claim(t.Context(), l); err != nil {
				t.Fatal(err)
			}
			feed(t, pa, a, 0)
			if err := a.Commit(t.Context(), l, map[archive.Stream]uint64{stream: 3}); err != nil {
				t.Fatal(err)
			}
			c, _, _, _ := ReadCommit(t.Context(), e.st, a.commitKey(0))
			if err := tc.damage(e, c.Snapshot); err != nil {
				t.Fatal(err)
			}
			b, _ := e.store(t)
			lb := lease(0, 2, "an-b")
			marks, lost, err := b.Claim(t.Context(), lb)
			if err != nil {
				t.Fatal(err)
			}
			// The marks stay: the events that the lost snapshot had are not
			// counted again.
			if marks[stream] != 3 || piiCount(b.Detectors(0)) != 0 || !lost {
				t.Errorf("marks %v, hits %d, lost %v", marks, piiCount(b.Detectors(0)), lost)
			}
			// The next commit does not hide the loss, and does not remove the
			// damaged snapshot.
			if err := b.Commit(t.Context(), lb, map[archive.Stream]uint64{stream: 4}); err != nil {
				t.Fatal(err)
			}
			after, _, _, err := ReadCommit(t.Context(), e.st, a.commitKey(0))
			if err != nil || after.Lost == nil || after.Lost.Snapshot != c.Snapshot || after.Lost.Count != 1 ||
				after.Lost.Reason == "" || !after.Lost.Committed.Equal(c.Committed) {
				t.Fatalf("commit after the loss: %+v, lost %+v, %v", after, after.Lost, err)
			}
			_, herr := e.st.Head(t.Context(), c.Snapshot)
			if tc.name == "bad" && herr != nil {
				t.Errorf("the damaged snapshot is removed: %v", herr)
			}
			// A later claim keeps the note, but is no new loss.
			d, _ := e.store(t)
			if _, lost, err := d.Claim(t.Context(), lease(0, 3, "an-d")); err != nil || lost {
				t.Errorf("the next claim: lost %v, %v", lost, err)
			}
			if after, _, _, _ = ReadCommit(t.Context(), e.st, a.commitKey(0)); after.Lost == nil || after.Lost.Count != 1 {
				t.Errorf("the note after the next claim: %+v", after.Lost)
			}
		})
	}
}

func TestStorageErrors(t *testing.T) {
	e := newEnv(t)
	a, pa := e.store(t)
	l := lease(0, 1, "an-a")
	if _, _, err := a.Claim(t.Context(), l); err != nil {
		t.Fatal(err)
	}
	feed(t, pa, a, 0)
	if err := a.Commit(t.Context(), l, map[archive.Stream]uint64{stream: 3}); err != nil {
		t.Fatal(err)
	}
	for _, op := range []string{"create", "replace"} {
		e.st.SetFail(func(o, _ string) error {
			if o == op {
				return objstoretest.ErrInjected
			}
			return nil
		})
		if err := a.Commit(t.Context(), l, map[archive.Stream]uint64{stream: 8}); err == nil {
			t.Errorf("commit with a failed %s: no error", op)
		}
	}
	e.st.SetFail(nil)
	// The commit record still has the last good commit.
	c, _, _, _ := ReadCommit(t.Context(), e.st, a.commitKey(0))
	if c.Marks[0].Seq != 3 {
		t.Errorf("marks %+v after failed commits, want 3", c.Marks)
	}
	// The next commit removes the snapshots of the failed ones.
	if err := a.Commit(t.Context(), l, map[archive.Stream]uint64{stream: 9}); err != nil {
		t.Fatal(err)
	}
	if objs, _ := e.st.List(t.Context(), a.snapDir(0), "", 10); len(objs) != 1 {
		t.Errorf("snapshots %v", objs)
	}
	// A claim that cannot read the storage fails; the next one works.
	e.st.SetFail(func(o, _ string) error {
		if o == "get" {
			return objstoretest.ErrInjected
		}
		return nil
	})
	b, _ := e.store(t)
	if _, _, err := b.Claim(t.Context(), lease(0, 2, "an-b")); err == nil {
		t.Error("claim with a failed read: no error")
	}
	e.st.SetFail(nil)
	if _, _, err := b.Claim(t.Context(), lease(0, 2, "an-b")); err != nil {
		t.Fatal(err)
	}
}

func TestOrphanCleanup(t *testing.T) {
	e := newEnv(t)
	a, _ := e.store(t)
	l := lease(2, 1, "an-a")
	if _, _, err := a.Claim(t.Context(), l); err != nil {
		t.Fatal(err)
	}
	if err := a.Commit(t.Context(), l, map[archive.Stream]uint64{stream: 1}); err != nil {
		t.Fatal(err)
	}
	old, young := a.snapDir(2)+"old.json.gz", a.snapDir(2)+"young.json.gz"
	for _, k := range []string{old, young} {
		if _, err := e.st.Create(t.Context(), k, []byte("x")); err != nil {
			t.Fatal(err)
		}
	}
	past := time.Now().Add(-2 * time.Hour)
	if err := os.Chtimes(filepath.Join(e.dir, filepath.FromSlash(old)), past, past); err != nil {
		t.Fatal(err)
	}
	b, _ := e.store(t)
	if _, _, err := b.Claim(t.Context(), lease(2, 2, "an-b")); err != nil {
		t.Fatal(err)
	}
	objs, _ := e.st.List(t.Context(), a.snapDir(2), "", 10)
	keys := make([]string, 0, len(objs))
	for _, o := range objs {
		keys = append(keys, o.Key)
	}
	if len(keys) != 2 || strings.Contains(strings.Join(keys, " "), "old") || b.Stats.Orphans.Load() != 1 {
		t.Errorf("snapshots after the claim: %v", keys)
	}
}

func TestDropKeepsTotals(t *testing.T) {
	e := newEnv(t)
	a, pa := e.store(t)
	if _, _, err := a.Claim(t.Context(), lease(3, 1, "an-a")); err != nil {
		t.Fatal(err)
	}
	if len(pa.AllDetectors()) != 2 {
		t.Fatal("the claim adds a set")
	}
	feed(t, pa, a, 3)
	a.Drop(3)
	if len(pa.AllDetectors()) != 1 || a.Detectors(3) != nil {
		t.Fatal("the drop removes the set")
	}
	if pa.PII.Totals(model.Traces)["email"] != 1 {
		t.Errorf("the totals of the dropped set must stay: %v", pa.PII.Totals(model.Traces))
	}
	if piiCount(pa.Detectors) != 0 {
		t.Error("the drop adds totals only, no findings")
	}
}

func TestShareOfTheCaps(t *testing.T) {
	e := newEnv(t)
	a, pa := e.store(t)
	if err := pa.SetDuplicates(config.Duplicates{Window: config.Duration(time.Minute)}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := a.Claim(t.Context(), lease(0, 1, "an-a")); err != nil {
		t.Fatal(err)
	}
	u := UsageOf(a.Detectors(0))
	// 4 partitions: each set keeps a quarter of the rows.
	if u.PII.Cap != 125 || u.Checks.Cap != 125 || u.Cardinality.Cap != 500 {
		t.Errorf("caps %+v", u)
	}
	if a.Detectors(0).Dups.Settings().Window != config.Duration(time.Minute) {
		t.Error("a new set gets the settings of the pipeline")
	}
}

// feedKeys sends one span with n PII attributes of distinct keys to the
// set of partition part.
func feedKeys(t *testing.T, p *pipeline.Pipeline, s *Store, part, n int) {
	t.Helper()
	attrs := make([]*commonpb.KeyValue, n)
	for i := range n {
		attrs[i] = testutil.Str(fmt.Sprint("user.email.", i), "jane@example.com")
	}
	req := testutil.Traces("checkout", testutil.Span(1, 1, 0, "GET /pay", tracepb.Span_SPAN_KIND_SERVER, 30, true, attrs...))
	raw, err := proto.Marshal(req)
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	p.Handle(model.Traces, req, raw, pipeline.Meta{
		Transport: "test", NoForward: true, Wait: true, Done: &wg, Detectors: s.Detectors(part),
	})
	wg.Wait()
}

// One hot partition and three mostly idle ones: the hot one stops at its
// share of the cap and counts the rest as overflow; the idle ones keep
// their room (no redistribution). The total stays within the budget.
func TestHotAndIdlePartitions(t *testing.T) {
	e := newEnv(t)
	a, pa := e.store(t)
	for p := range 4 {
		if _, _, err := a.Claim(t.Context(), lease(p, 1, "an-a")); err != nil {
			t.Fatal(err)
		}
	}
	feedKeys(t, pa, a, 0, 400)
	for p := 1; p < 4; p++ {
		feedKeys(t, pa, a, p, 2)
	}
	hot := a.Detectors(0).PII.Usage()
	if hot.Rows != 125 || hot.Cap != 125 || hot.Overflow != 275 {
		t.Errorf("hot partition usage %+v, want 125 rows of 125 and 275 overflow", hot)
	}
	total := 0
	for p := range 4 {
		u := a.Detectors(p).PII.Usage()
		total += u.Rows
		if p > 0 && (u.Rows != 2 || u.Overflow != 0) {
			t.Errorf("idle partition %d usage %+v", p, u)
		}
	}
	if total > pii.MaxRows || total != 131 {
		t.Errorf("%d rows in all sets, budget %d", total, pii.MaxRows)
	}
	// The snapshot carries the usage for Main.
	if err := a.Commit(t.Context(), lease(0, 1, "an-a"), map[archive.Stream]uint64{stream: 1}); err != nil {
		t.Fatal(err)
	}
	c, _, _, _ := ReadCommit(t.Context(), e.st, a.commitKey(0))
	snap, err := ReadSnapshot(t.Context(), e.st, c.Snapshot, 0)
	if err != nil || snap.Usage.PII != hot {
		t.Errorf("snapshot usage %+v, %v", snap.Usage.PII, err)
	}
	// A restore keeps the overflow.
	b, _ := e.store(t)
	if _, _, err := b.Claim(t.Context(), lease(0, 2, "an-b")); err != nil {
		t.Fatal(err)
	}
	if u := b.Detectors(0).PII.Usage(); u != hot {
		t.Errorf("restored usage %+v, want %+v", u, hot)
	}
}

// Every detector comes back the same after a commit and a claim.
func TestRoundTrip(t *testing.T) {
	e := newEnv(t)
	a, pa := e.store(t)
	l := lease(0, 1, "an-a")
	if _, _, err := a.Claim(t.Context(), l); err != nil {
		t.Fatal(err)
	}
	old := testutil.Span(1, 1, 0, "GET /old", tracepb.Span_SPAN_KIND_SERVER, 30, true)
	old.StartTimeUnixNano, old.EndTimeUnixNano = 1e18, 1e18+1 // 2001: late
	for range 2 {                                             // two times: duplicates
		for _, req := range []proto.Message{
			testutil.Traces("", old), testutil.Gauge("checkout", "queue.size", 3),
		} {
			raw, err := proto.Marshal(req)
			if err != nil {
				t.Fatal(err)
			}
			var wg sync.WaitGroup
			sig := model.Traces
			if _, ok := req.(*colmetricspb.ExportMetricsServiceRequest); ok {
				sig = model.Metrics
			}
			pa.Handle(sig, req, raw, pipeline.Meta{Transport: "t", NoForward: true, Wait: true, Done: &wg, Detectors: a.Detectors(0)})
			wg.Wait()
		}
	}
	feed(t, pa, a, 0)
	if err := a.Commit(t.Context(), l, map[archive.Stream]uint64{stream: 1}); err != nil {
		t.Fatal(err)
	}
	b, _ := e.store(t)
	if _, _, err := b.Claim(t.Context(), lease(0, 2, "an-b")); err != nil {
		t.Fatal(err)
	}
	before, after := reports(a.Detectors(0)), reports(b.Detectors(0))
	// The window of recent keys starts empty: the counts stay.
	if after.Duplicates.Remembered != 0 || before.Duplicates.Remembered == 0 {
		t.Errorf("remembered %d before, %d after the claim", before.Duplicates.Remembered, after.Duplicates.Remembered)
	}
	before.Duplicates.Remembered = 0
	x, err := json.Marshal(before)
	if err != nil {
		t.Fatal(err)
	}
	y, err := json.Marshal(after)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(x, y) {
		t.Errorf("the findings changed:\n%s\n%s", x, y)
	}
	if len(before.Checks.Issues) == 0 || len(before.Duplicates.Sources) == 0 || len(before.ClockSkew.Sources) == 0 ||
		len(before.Cardinality.Metrics) == 0 {
		t.Errorf("the test data must find something in each detector: %+v", before)
	}
}

// allReports are the reports of all detectors of a set.
type allReports struct {
	Checks      checks.Report
	PII         pii.Report
	Duplicates  duplicates.Report
	ClockSkew   clockskew.Report
	Cardinality cardinality.Overview
	Metric      cardinality.Detail
}

func reports(d *pipeline.Detectors) allReports {
	m, _ := d.Cardinality.Detail("queue.size")
	return allReports{
		Checks: d.Checks.Report(""), PII: d.PII.Report(""), Duplicates: d.Dups.Report(""),
		ClockSkew: d.Clock.Report(""), Cardinality: d.Cardinality.Overview(), Metric: m,
	}
}

// lostAnswer does the replaces, but the answer of the next one is err.
type lostAnswer struct {
	objstore.Store
	err error
}

func (s *lostAnswer) Replace(ctx context.Context, key string, data []byte, etag string) (objstore.Object, error) {
	o, err := s.Store.Replace(ctx, key, data, etag)
	if err == nil && s.err != nil {
		err, s.err = s.err, nil
		return objstore.Object{}, err
	}
	return o, err
}

// The storage did the commit, but its answer was lost: a timeout, or a
// conflict when the S3 client repeats the write by itself. The findings
// must stay readable, and the holder goes on.
func TestCommitWithLostAnswer(t *testing.T) {
	for _, lost := range []error{context.DeadlineExceeded, objstore.ErrConflict} {
		t.Run(lost.Error(), func(t *testing.T) {
			e := newEnv(t)
			ls := &lostAnswer{Store: e.st.Store}
			e.st.Store = ls
			a, pa := e.store(t)
			l := lease(0, 1, "an-a")
			if _, _, err := a.Claim(t.Context(), l); err != nil {
				t.Fatal(err)
			}
			feed(t, pa, a, 0)
			ls.err = lost
			err := a.Commit(t.Context(), l, map[archive.Stream]uint64{stream: 3})
			if errors.Is(err, archive.ErrLeaseLost) {
				t.Fatalf("the holder lost its own partition: %v", err)
			}
			c, _, _, _ := ReadCommit(t.Context(), e.st, a.commitKey(0))
			if _, err := ReadSnapshot(t.Context(), e.st, c.Snapshot, 0); err != nil {
				t.Fatalf("the committed snapshot is gone: %v", err)
			}
			if err := a.Commit(t.Context(), l, map[archive.Stream]uint64{stream: 4}); err != nil {
				t.Fatalf("the next commit: %v", err)
			}
			if objs, _ := e.st.List(t.Context(), a.snapDir(0), "", 10); len(objs) != 1 {
				t.Errorf("snapshots %v, want one", objs)
			}
			b, _ := e.store(t)
			marks, _, err := b.Claim(t.Context(), lease(0, 2, "an-b"))
			if err != nil || marks[stream] != 4 || piiCount(b.Detectors(0)) != 1 {
				t.Errorf("claim: %v, marks %v", err, marks)
			}
		})
	}
}
