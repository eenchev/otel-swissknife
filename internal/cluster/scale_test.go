package cluster

import (
	"context"
	"crypto/md5" //nolint:gosec // an ETag, not security
	"encoding/hex"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/eenchev/otel-swissknife/internal/archive"
	"github.com/eenchev/otel-swissknife/internal/findstore"
	"github.com/eenchev/otel-swissknife/internal/objstore"
	"github.com/eenchev/otel-swissknife/internal/registry"
)

// memStore is a store in memory that counts its calls.
type memStore struct {
	mu    sync.Mutex
	objs  map[string]memObj
	keys  []string // sorted; nil after a new or a removed key
	calls map[string]int
}

type memObj struct {
	data []byte
	o    objstore.Object
}

func newMemStore() *memStore { return &memStore{objs: map[string]memObj{}, calls: map[string]int{}} }

// count counts a call under "op area", for example "get cp".
func (m *memStore) count(op, key string) {
	p := strings.Split(key, "/")
	area := p[0]
	if area == "ingress" && len(p) > 3 {
		area = p[3]
	}
	m.calls[op+" "+area]++
}

// taken returns the calls since the last one, and their sum.
func (m *memStore) taken() (calls map[string]int, n int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	calls, m.calls = m.calls, map[string]int{}
	for _, c := range calls {
		n += c
	}
	return calls, n
}

func (m *memStore) Get(_ context.Context, key string, _ int64) ([]byte, objstore.Object, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.count("get", key)
	x, ok := m.objs[key]
	if !ok {
		return nil, objstore.Object{}, objstore.ErrNotFound
	}
	return x.data, x.o, nil
}

func (m *memStore) Head(_ context.Context, key string) (objstore.Object, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.count("head", key)
	if x, ok := m.objs[key]; ok {
		return x.o, nil
	}
	return objstore.Object{}, objstore.ErrNotFound
}

func (m *memStore) put(op, key string, data []byte, allowed func(old memObj, ok bool) error) (objstore.Object, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.count(op, key)
	old, ok := m.objs[key]
	if err := allowed(old, ok); err != nil {
		return objstore.Object{}, err
	}
	if !ok {
		m.keys = nil
	}
	sum := md5.Sum(data) //nolint:gosec // an ETag, not security
	o := objstore.Object{Key: key, Size: int64(len(data)), Modified: time.Now(), ETag: hex.EncodeToString(sum[:])}
	m.objs[key] = memObj{slices.Clone(data), o}
	return o, nil
}

func (m *memStore) Put(_ context.Context, key string, data []byte) (objstore.Object, error) {
	return m.put("put", key, data, func(memObj, bool) error { return nil })
}

func (m *memStore) Create(_ context.Context, key string, data []byte) (objstore.Object, error) {
	return m.put("create", key, data, func(_ memObj, ok bool) error {
		if ok {
			return objstore.ErrExists
		}
		return nil
	})
}

func (m *memStore) Replace(_ context.Context, key string, data []byte, etag string) (objstore.Object, error) {
	return m.put("replace", key, data, func(old memObj, ok bool) error {
		if !ok || old.o.ETag != etag {
			return objstore.ErrConflict
		}
		return nil
	})
}

func (m *memStore) Delete(_ context.Context, key string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.count("delete", key)
	delete(m.objs, key)
	m.keys = nil
	return nil
}

// under returns the keys under prefix after the key after, in order. The
// caller holds mu.
func (m *memStore) under(prefix, after string) []string {
	if m.keys == nil {
		m.keys = slices.Sorted(maps.Keys(m.objs))
	}
	i, _ := slices.BinarySearch(m.keys, prefix)
	j := i
	for j < len(m.keys) && strings.HasPrefix(m.keys[j], prefix) {
		j++
	}
	ks := m.keys[i:j]
	n, ok := slices.BinarySearch(ks, after)
	if ok {
		n++
	}
	return ks[n:]
}

func (m *memStore) List(_ context.Context, prefix, startAfter string, limit int) ([]objstore.Object, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.count("list", prefix)
	var out []objstore.Object
	for _, k := range m.under(prefix, startAfter) {
		if len(out) == limit {
			break
		}
		out = append(out, m.objs[k].o)
	}
	return out, nil
}

func (m *memStore) Dirs(_ context.Context, prefix string) ([]string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.count("dirs", prefix)
	var out []string
	for _, k := range m.under(prefix, "") {
		d, _, ok := strings.Cut(strings.TrimPrefix(k, prefix), "/")
		if ok && (len(out) == 0 || out[len(out)-1] != d) {
			out = append(out, d)
		}
	}
	return out, nil
}

// putManifests writes the manifests 1 to n of stream s in partition p.
func putManifests(t *testing.T, st *memStore, p int, s archive.Stream, n int) {
	t.Helper()
	for seq := 1; seq <= n; seq++ {
		m := archive.Manifest{
			Version: 1, Tenant: "default", Partition: p, Stream: s, First: uint64(seq), Last: uint64(seq), Events: 10,
			Bytes: 100, Signals: map[string]int{"traces": 10}, FirstReceived: time.Now(),
		}
		b, _ := json.Marshal(m)
		key := fmt.Sprintf("ingress/v1/default/man/%04d/%s/%016x.json", p, s, seq)
		if _, err := st.Put(t.Context(), key, b); err != nil {
			t.Fatal(err)
		}
	}
}

// bigCluster is a store with the records of running ingestors and analyzers.
// Each ingestor wrote two segments to each partition; the analyzers processed
// the first one.
type bigCluster struct {
	st   *memStore
	ar   *archive.Archive
	view *View
	live *LiveView
}

func newBigCluster(t *testing.T, ings, ans, parts int, now time.Time) *bigCluster {
	t.Helper()
	st := newMemStore()
	ar, err := archive.Open(t.Context(), st, "default", parts)
	if err != nil {
		t.Fatal(err)
	}
	for i := range ings {
		id := fmt.Sprintf("ing-%03d", i)
		var ps []archive.Progress
		for p := range parts {
			putManifests(t, st, p, archive.Stream{Ingestor: id, Boot: "b1"}, 2)
			ps = append(ps, archive.Progress{Partition: p, Checkpoint: 1, Segments: 1, Events: 10, Bytes: 100, Oldest: now})
		}
		putStatus(t, st, registry.RoleIngestor, id, now, Details{Ingestor: &IngestorDetails{Progress: &ps}})
	}
	for i := range ans {
		putStatus(t, st, registry.RoleAnalyzer, fmt.Sprintf("an-%03d", i), now, Details{Analyzer: &AnalyzerDetails{}})
	}
	reg, err := registry.NewRegistry(st, "default")
	if err != nil {
		t.Fatal(err)
	}
	ls, err := NewLiveStore(st, "default")
	if err != nil {
		t.Fatal(err)
	}
	c := &bigCluster{st: st, ar: ar, view: NewView(reg, ar, time.Second), live: NewLiveView(ls, time.Second, time.Minute)}
	if c.live.Durable, err = findstore.NewReader(st, ar, "default"); err != nil {
		t.Fatal(err)
	}
	c.live.Durable.Backlogs = c.view.Backlogs
	return c
}

// putStatus writes the status and the live record of a process.
func putStatus(t *testing.T, st objstore.Store, role, id string, now time.Time, d Details) {
	t.Helper()
	b, err := json.Marshal(d)
	if err != nil {
		t.Fatal(err)
	}
	s := registry.Status{
		Version: registry.Version, Tenant: "default", Instance: id, Role: role, Boot: "b1", Updated: now,
		Interval: 10 * time.Second, State: registry.StateReady, Details: b,
	}
	if b, err = json.Marshal(s); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Put(t.Context(), "status/v1/default/"+role+"/"+id+"/b1.json", b); err != nil {
		t.Fatal(err)
	}
	ls, err := NewLiveStore(st, "default")
	if err == nil {
		err = ls.Publish(t.Context(), liveOf(id, now))
	}
	if err != nil {
		t.Fatal(err)
	}
}

// refresh is what Main reads for one refresh of all its views.
func (c *bigCluster) refresh(t *testing.T, at time.Time) *Snapshot {
	t.Helper()
	s, err := c.view.Get(t.Context(), at)
	if err != nil || len(s.Errors) > 0 {
		t.Fatal(s, err)
	}
	c.live.Durable.Read(t.Context(), at)
	if _, err := c.live.Get(t.Context(), at); err != nil {
		t.Fatal(err)
	}
	return s
}

// An ingestor or an analyzer more costs Main only its own records (its status
// and its live record), however many partitions there are.
func TestMainReadsGrowWithInstancesOnly(t *testing.T) {
	calls := func(ings, ans, parts int) (first, again int) {
		now := time.Now()
		c := newBigCluster(t, ings, ans, parts, now)
		c.st.taken()
		s := c.refresh(t, now)
		_, first = c.st.taken()
		if got := len(s.Partitions[parts-1].Streams); got != ings {
			t.Errorf("%d streams, want %d", got, ings)
		}
		pending := 0
		for _, p := range s.Partitions {
			pending += p.PendingEvents
		}
		if pending != 10*ings*parts {
			t.Errorf("%d pending events, want %d", pending, 10*ings*parts)
		}
		c.refresh(t, now.Add(10*time.Second)) // no record changed
		_, again = c.st.taken()
		return first, again
	}
	const lists = 2 // of the status and the live records
	for _, n := range [][3]int{{3, 3, 8}, {20, 10, 8}, {20, 10, 64}, {100, 50, 64}} {
		ings, ans, parts := n[0], n[1], n[2]
		first, again := calls(ings, ans, parts)
		t.Logf("%d ingestors, %d analyzers, %d partitions: %d calls, then %d", ings, ans, parts, first, again)
		// Each partition: its lease, its findings and two lists of its streams. One
		// more list looks for old live records, each hour.
		if want := 2*(ings+ans) + 4*parts + lists + 1; first != want {
			t.Errorf("%v: the first refresh has %d calls, want %d", n, first, want)
		}
		if want := 2*parts + lists; again != want {
			t.Errorf("%v: a refresh without changes has %d calls, want %d", n, again, want)
		}
	}
}

// Main reads the backlog of a boot that ended from the archive, until the
// analyzers processed it.
func TestBacklogOfEndedBoots(t *testing.T) {
	now := time.Now()
	c := newBigCluster(t, 2, 1, 2, now)
	pending := func(at time.Time) (events, streams int) {
		s := c.refresh(t, at)
		for _, p := range s.Partitions {
			events, streams = events+p.PendingEvents, streams+p.StreamCount
		}
		return events, streams
	}
	if ev, n := pending(now); ev != 40 || n != 4 {
		t.Fatalf("%d events in %d streams, want 40 in 4", ev, n)
	}
	// ing-000 goes on; ing-001 is gone. The archive has no checkpoint: both its
	// segments wait.
	later := now.Add(2 * time.Minute)
	putStatus(t, c.st, registry.RoleIngestor, "ing-000", later, Details{Ingestor: &IngestorDetails{Progress: &[]archive.Progress{
		{Partition: 0, Checkpoint: 2}, {Partition: 1, Checkpoint: 2}, {Partition: 99, Checkpoint: 1},
	}}})
	if ev, n := pending(later); ev != 40 || n != 4 {
		t.Errorf("ended with a backlog: %d events in %d streams, want 40 in 4", ev, n)
	}
	s := archive.Stream{Ingestor: "ing-001", Boot: "b1"}
	for p := range 2 {
		l, err := c.ar.Acquire(t.Context(), p, archive.Instance{ID: "an", Boot: "b"}, time.Hour, now)
		if err != nil {
			t.Fatal(err)
		}
		if err := c.ar.Advance(t.Context(), l, s, 2, 20, now); err != nil {
			t.Fatal(err)
		}
	}
	later = later.Add(10 * time.Second)
	if ev, n := pending(later); ev != 0 || n != 4 {
		t.Errorf("processed: %d events in %d streams, want 0 in 4", ev, n)
	}
	c.st.taken()
	pending(later.Add(10 * time.Second))
	if calls, _ := c.st.taken(); calls["get cp"]+calls["get man"] != 0 {
		t.Errorf("Main reads processed streams of an ended boot again: %v", calls)
	}
}

// An ingestor of an older version tells no backlog: Main reads it each time.
func TestBacklogOfOlderVersion(t *testing.T) {
	now := time.Now()
	c := newBigCluster(t, 1, 1, 2, now)
	putStatus(t, c.st, registry.RoleIngestor, "ing-000", now, Details{Ingestor: &IngestorDetails{}})
	for i := range 2 {
		c.st.taken()
		s := c.refresh(t, now.Add(time.Duration(i)*10*time.Second))
		calls, _ := c.st.taken()
		if s.Partitions[0].PendingEvents != 20 || calls["get cp"] != 2 {
			t.Errorf("refresh %d: %d events, %v", i, s.Partitions[0].PendingEvents, calls)
		}
	}
}
