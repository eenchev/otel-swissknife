package parity

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"maps"
	"net/http"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	tracepb "go.opentelemetry.io/proto/otlp/trace/v1"
	"google.golang.org/protobuf/proto"

	"github.com/eenchev/otel-swissknife/internal/testutil"
)

// workload is a kind of traffic for the measurement.
type workload struct {
	name    string
	spans   int // for each request
	pad     int // bytes of one attribute of each span
	clients int
	rate    int // requests/s of all clients; 0: as fast as the answers come
}

var workloads = []workload{
	{"small, full speed", 5, 100, 128, 0},
	{"small, 200/s", 5, 100, 128, 200},
	{"bulk, 40/s", 500, 100, 32, 40},
	{"bulk, full speed", 500, 100, 32, 0},
	{"large, full speed", 5000, 400, 8, 0},
}

// samples are times that many goroutines add.
type samples struct {
	mu  sync.Mutex
	all []time.Duration
}

func (s *samples) add(d time.Duration) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.all = append(s.all, d)
}

func (s *samples) clear() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.all = nil
}

// String is the p50, p95 and p99 in milliseconds.
func (s *samples) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.all) == 0 {
		return "none"
	}
	slices.Sort(s.all)
	q := func(p int) string { return fmt.Sprintf("%.1f", s.all[(len(s.all)-1)*p/100].Seconds()*1000) }
	return q(50) + " / " + q(95) + " / " + q(99)
}

// drive sends w for d. It returns the accepted and the refused requests and
// the bytes of one.
func (w workload) drive(t *testing.T, to []string, d time.Duration) (accepted, refused, size int, lat *samples) {
	t.Helper()
	spans := make([]*tracepb.Span, 0, w.spans)
	for i := range w.spans {
		spans = append(spans, testutil.Span(byte(i%250+1), byte(i%250+1), 0, fmt.Sprintf("GET /item/%d", i%20), 2, i%90, i%50 == 0,
			testutil.Str("http.route", "/item/{id}"), testutil.Str("item.id", strconv.Itoa(i)), testutil.Str("pad", strings.Repeat("x", w.pad))))
	}
	body, err := proto.Marshal(testutil.Traces("shop", spans...))
	if err != nil {
		t.Fatal(err)
	}
	var ok, bad atomic.Int64
	lat = &samples{}
	hc := &http.Client{Timeout: 30 * time.Second, Transport: &http.Transport{MaxIdleConnsPerHost: w.clients}}
	ctx, cancel := context.WithTimeout(t.Context(), d)
	defer cancel()
	var wg sync.WaitGroup
	for c := range w.clients {
		wg.Go(func() {
			var every <-chan time.Time
			if w.rate > 0 {
				gap := time.Second * time.Duration(w.clients) / time.Duration(w.rate)
				time.Sleep(gap * time.Duration(c) / time.Duration(w.clients))
				tick := time.NewTicker(gap)
				defer tick.Stop()
				every = tick.C
			}
			for i := c; ctx.Err() == nil; i++ {
				if every != nil {
					select {
					case <-every:
					case <-ctx.Done():
						return
					}
				}
				start := time.Now()
				resp, err := hc.Post(to[i%len(to)]+"/v1/traces", "application/x-protobuf", bytes.NewReader(body))
				if err != nil {
					bad.Add(1)
					continue
				}
				_, _ = io.Copy(io.Discard, resp.Body)
				resp.Body.Close()
				if resp.StatusCode != http.StatusOK {
					bad.Add(1)
					time.Sleep(100 * time.Millisecond) // as a client that backs off
					continue
				}
				ok.Add(1)
				lat.add(time.Since(start))
			}
		})
	}
	wg.Wait()
	return int(ok.Load()), int(bad.Load()), len(body), lat
}

// usage are the counters of a process.
type usage struct{ cpu, alloc, gc float64 }

func (f *fleet) usage(id string) usage {
	return usage{f.sum(id, "process_cpu_seconds_total"), f.sum(id, "go_memstats_alloc_bytes_total"), f.sum(id, "go_gc_cycles_total")}
}

// queries reads pages of the API until ctx ends.
func (f *fleet) queries(ctx context.Context) map[string]*samples {
	out := map[string]*samples{}
	for name, path := range map[string]string{
		"rows": "/captures/all/rows?limit=200", "text search": "/captures/all/rows?limit=200&q=item%2F7", "stats": "/stats/traces",
		"overview": "/stats/overview",
	} {
		s := &samples{}
		out[name] = s
		go func() {
			for ctx.Err() == nil {
				start := time.Now()
				if f.code(http.MethodGet, path, nil) == http.StatusOK { //nolint:contextcheck // the client has a timeout
					s.add(time.Since(start))
				}
				time.Sleep(500 * time.Millisecond)
			}
		}()
	}
	return out
}

// TestPerformance measures both deployments. It checks only that nothing
// fails; the numbers are for docs/performance.md. OSK_PERF is the time of
// each workload, for example 30s (make perf).
func TestPerformance(t *testing.T) {
	d, err := time.ParseDuration(os.Getenv("OSK_PERF"))
	if err != nil {
		t.Skip("set OSK_PERF to the time of each workload")
	}
	hole := func(otlp string) string {
		return fmt.Sprintf("receivers: {grpc: {disabled: true}, http: {listen: %q}}\n"+
			"destinations: [{name: hole, type: blackhole, primary: true}]\n", otlp)
	}
	const caps = "captures: [{id: all, name: all, signal: traces, persist: true, limits: {max_items: 100000}}]\n"
	for _, w := range workloads {
		if only := os.Getenv("OSK_PERF_ONLY"); only != "" && !strings.Contains(w.name, only) {
			continue
		}
		t.Run("standalone/"+w.name, func(t *testing.T) {
			f := newFleet(t, 8)
			ui, otlp := freeAddr(t), freeAddr(t)
			f.api = "http://" + ui
			f.nodes["standalone"] = f.run("standalone", f.api,
				fmt.Sprintf("ui: {listen: %q}\nstorage: {type: file, data_dir: %q}\n", ui, t.TempDir())+hole(otlp)+caps)
			f.measure(w, []string{"http://" + otlp}, d)
		})
		t.Run("cluster/"+w.name, func(t *testing.T) {
			f := newFleet(t, 8)
			f.main("main", false)
			to := make([]string, 0, 2)
			for _, id := range []string{"ing-1", "ing-2"} {
				otlp := freeAddr(t)
				f.headless("ingestor", id, hole(otlp))
				to = append(to, "http://"+otlp)
			}
			for _, id := range []string{"an-1", "an-2"} {
				f.headless("analyzer", id, "analyzer: {lease_ttl: 10s, compaction: {interval: 15s}}\n")
			}
			f.sharedBy("an-1", "an-2")
			f.faults(faults{latency: 10 * time.Millisecond}) // 10 to 20 ms, as S3
			f.measure(w, to, d)
		})
	}
}

func (f *fleet) measure(w workload, to []string, d time.Duration) {
	f.t.Helper()
	w.drive(f.t, to, 2*time.Second) // warm up
	before := map[string]usage{}
	for id := range f.nodes {
		before[id] = f.usage(id)
	}
	f.storage.reset()
	ctx, stop := context.WithCancel(f.t.Context())
	reads := f.queries(ctx)
	lag := 0.0
	start := time.Now()
	// The peak memory of each half: a leak shows as a larger second half.
	peaks := [2]map[string]int{{}, {}}
	sampled := make(chan struct{})
	go func() {
		defer close(sampled)
		for time.Since(start) < d {
			half := peaks[min(int(2*time.Since(start)/d), 1)]
			for id := range f.nodes {
				half[id] = max(half[id], f.rss(id))
			}
			time.Sleep(200 * time.Millisecond)
		}
	}()
	ok, bad, size, lat := w.drive(f.t, to, d)
	took := time.Since(start).Seconds()
	calls := f.storage.reset()
	<-sampled
	for id := range f.nodes {
		if strings.HasPrefix(id, "an-") {
			lag = max(lag, f.metric(id, "analyzer_lag_seconds"))
		}
	}
	items := float64(ok * w.spans)
	log := f.t.Logf
	log("%.0f requests/s, %.0f items/s, %.1f MiB/s, %d refused; answer ms p50/p95/p99 %s",
		float64(ok)/took, items/took, float64(ok*size)/took/(1<<20), bad, lat)
	for _, id := range slices.Sorted(maps.Keys(f.nodes)) {
		u, b := f.usage(id), before[id]
		log("  %s: %.2f cores, peak %d then %d MiB, %.0f MiB/s allocated, %.1f GC/s, %.1f µs CPU/item, dropped %.0f", id, (u.cpu-b.cpu)/took, peaks[0][id], peaks[1][id],
			(u.alloc-b.alloc)/took/(1<<20), (u.gc-b.gc)/took, (u.cpu-b.cpu)*1e6/max(items, 1), f.metric(id, "inspection_dropped_total"))
	}
	if len(f.paths) > 0 {
		start = time.Now()
		done := poll(5*time.Minute, func() bool {
			var c struct {
				Pending int `json:"pending_events"`
			}
			c.Pending = -1
			f.get("/cluster", &c)
			return c.Pending == 0
		})
		log("  storage: %s; analyzer lag at the end %.1f s, empty after %.0f s (%v)", calls, lag, time.Since(start).Seconds(), done)
	}
	stop()
	for _, name := range slices.Sorted(maps.Keys(reads)) {
		log("  API %s ms: %s", name, reads[name])
	}
}
