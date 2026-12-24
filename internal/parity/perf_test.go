package parity

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"os"
	"os/exec"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"google.golang.org/protobuf/proto"

	"github.com/eenchev/otel-swissknife/internal/model"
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

// driveEnv has the job of a client process.
const driveEnv = "OSK_PERF_DRIVE"

// job is the work of a client process, and answers what it saw.
type (
	job struct {
		Spans, Pad, Clients, Rate int
		To                        []string
		For                       time.Duration
	}
	answers struct {
		Accepted, Refused, Size int
		Times                   []time.Duration
	}
)

// perfSignal is the signal of the load: OSK_PERF_SIGNAL, or the traces.
func perfSignal() model.Signal {
	return model.Signal(cmp.Or(os.Getenv("OSK_PERF_SIGNAL"), string(model.Traces)))
}

// drive sends w for d from a process of its own: the load does not share the
// memory and the garbage collection of the storage.
func (w workload) drive(t *testing.T, to []string, d time.Duration) (a answers, cpu float64) {
	t.Helper()
	b, err := json.Marshal(job{Spans: w.spans, Pad: w.pad, Clients: w.clients, Rate: w.rate, To: to, For: d})
	if err != nil {
		t.Fatal(err)
	}
	args := append(onCPU("client"), os.Args[0])
	cmd := exec.CommandContext(t.Context(), args[0], args[1:]...)
	cmd.Env = append(os.Environ(), driveEnv+"="+string(b))
	cmd.Stderr = os.Stderr
	out, err := cmd.Output()
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(out, &a); err != nil {
		t.Fatal(err)
	}
	return a, (cmd.ProcessState.UserTime() + cmd.ProcessState.SystemTime()).Seconds()
}

// driveProcess is the client process: it does the job and prints the answers.
func driveProcess(text string) error {
	var j job
	if err := json.Unmarshal([]byte(text), &j); err != nil {
		return err
	}
	sig := perfSignal()
	bodies := make([][]byte, 50)
	for i := range bodies {
		var err error
		if bodies[i], err = proto.Marshal(perfBody(sig, i, j.Spans, j.Pad)); err != nil {
			return err
		}
	}
	hc := &http.Client{Timeout: 30 * time.Second, Transport: &http.Transport{MaxIdleConnsPerHost: j.Clients}}
	ctx, cancel := context.WithTimeout(context.Background(), j.For)
	defer cancel()
	var bad atomic.Int64
	var lat samples
	var wg sync.WaitGroup
	for c := range j.Clients {
		wg.Go(func() {
			tick := j.pace(c)
			for i := c; tick(ctx); i++ {
				start := time.Now()
				if err := post(hc, j.To[i%len(j.To)]+sig.HTTPPath(), bodies[i%len(bodies)]); err != nil {
					bad.Add(1)
					time.Sleep(100 * time.Millisecond) // as a client that backs off
					continue
				}
				lat.add(time.Since(start))
			}
		})
	}
	wg.Wait()
	return json.NewEncoder(os.Stdout).Encode(answers{
		Accepted: len(lat.all), Refused: int(bad.Load()), Size: len(bodies[0]), Times: lat.all,
	})
}

// pace returns the wait before each request of client c: false at the end.
func (j job) pace(c int) func(context.Context) bool {
	if j.Rate == 0 {
		return func(ctx context.Context) bool { return ctx.Err() == nil }
	}
	gap := time.Second * time.Duration(j.Clients) / time.Duration(j.Rate)
	time.Sleep(gap * time.Duration(c) / time.Duration(j.Clients))
	tick := time.NewTicker(gap)
	return func(ctx context.Context) bool {
		select {
		case <-tick.C:
			return true
		case <-ctx.Done():
			return false
		}
	}
}

func post(hc *http.Client, url string, body []byte) error {
	resp, err := hc.Post(url, "application/x-protobuf", bytes.NewReader(body))
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, resp.Body)
	if resp.StatusCode != http.StatusOK {
		return errors.New(resp.Status)
	}
	return nil
}

// onCPU is the start of a command that keeps a process on its own CPU, when
// OSK_PERF_SPLIT is 1: the clients on 0, the storage (this process) on 1,
// the ingestors or the standalone process on 2, Main and the analyzers on 3.
func onCPU(id string) []string {
	if os.Getenv("OSK_PERF_SPLIT") != "1" {
		return nil
	}
	cpu := "3"
	switch {
	case id == "client":
		cpu = "0"
	case id == "storage":
		cpu = "1"
	case id == "standalone", strings.HasPrefix(id, "ing-"):
		cpu = "2"
	}
	return []string{"taskset", "-c", cpu}
}

// split moves this process, which has the storage, to its own CPU.
func split(t *testing.T) {
	t.Helper()
	on := onCPU("storage")
	if on == nil {
		return
	}
	if runtime.NumCPU() < 4 {
		t.Skip("OSK_PERF_SPLIT needs 4 CPUs")
	}
	out, err := exec.CommandContext(t.Context(), "taskset", "-acp", on[2], strconv.Itoa(os.Getpid())).CombinedOutput()
	if err != nil {
		t.Fatalf("taskset: %v: %s", err, out)
	}
	runtime.GOMAXPROCS(1)
}

// usage is a scrape of a process.
type usage string

func (f *fleet) usage(id string) usage {
	_, body := f.status(f.nodes[id], "/metrics")
	return usage(body)
}

// since is how much a counter grew after before.
func (u usage) since(before usage, name, label string) float64 {
	return sample(string(u), name, label) - sample(string(before), name, label)
}

// process tells the CPU, the memory and the garbage collection of a process.
func (u usage) process(b usage, took, items float64) string {
	const cpu = "process_cpu_seconds_total"
	return fmt.Sprintf("%.2f cores, %.0f MiB heap, %.0f MiB/s allocated, %.1f GC/s, %.2f µs CPU/item, dropped %.0f",
		u.since(b, cpu, "")/took, sample(string(u), "go_memstats_heap_inuse_bytes", "")/(1<<20),
		u.since(b, "go_memstats_alloc_bytes_total", "")/took/(1<<20),
		u.since(b, "go_gc_cycles_total", "")/took, u.since(b, cpu, "")*1e6/max(items, 1),
		sample(string(u), "otel_swissknife_inspection_dropped_total", ""))
}

// segments tells how an ingestor wrote its segments and where their time went.
func (u usage) segments(b usage, took float64) string {
	const ar, st = "otel_swissknife_ingest_archive_", "otel_swissknife_shared_storage_request_duration_seconds"
	segs := max(u.since(b, ar+"segments_total", ""), 1)
	var out strings.Builder
	fmt.Fprintf(&out, "%.1f segments/s of %.1f events, %.0f KiB (%.0f KiB stored); ms for each:",
		segs/took, u.since(b, ar+"events_total", "")/segs, u.since(b, ar+"raw_bytes_total", "")/segs/1024, u.since(b, ar+"bytes_total", "")/segs/1024)
	for _, stage := range []string{"fill", "encode", "upload", "order", "manifest", "kafka"} {
		l := fmt.Sprintf("stage=%q", stage)
		fmt.Fprintf(&out, " %s %.1f", stage, u.since(b, ar+"stage_duration_seconds_sum", l)*1000/max(u.since(b, ar+"stage_duration_seconds_count", l), 1))
	}
	for _, op := range []string{"create", "get", "list"} {
		l := fmt.Sprintf("op=%q", op)
		n := u.since(b, st+"_count", l)
		fmt.Fprintf(&out, "; %s %.1f/s of %.1f ms", op, n/took, u.since(b, st+"_sum", l)*1000/max(n, 1))
	}
	return out.String()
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
		return fmt.Sprintf("receivers: {grpc: {enabled: false}, http: {listen: %q}}\n"+
			"destinations: [{name: hole, type: blackhole, primary: true}]\n", otlp)
	}
	split(t)
	caps := fmt.Sprintf("captures: [{id: all, name: all, signal: %s, persist: true, limits: {max_items: 100000}}]\n", perfSignal())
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
			f.groups = "runtime: true, shared_storage: true, analyzer: true"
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

// peaks are the largest values during a workload. A leak shows as a larger
// memory in the second half.
type peaks struct {
	rss             [2]map[string]int
	pending         float64 // bytes that wait in one ingestor
	backlog, oldest float64 // events, and the age of the oldest one in seconds
}

// watch samples the processes for d.
func (f *fleet) watch(d time.Duration) *peaks {
	p := &peaks{rss: [2]map[string]int{{}, {}}}
	start := time.Now()
	for i := 0; time.Since(start) < d; i++ {
		half := p.rss[min(int(2*time.Since(start)/d), 1)]
		for id := range f.nodes {
			half[id] = max(half[id], f.rss(id))
		}
		if i%5 == 0 && len(f.paths) > 0 {
			f.backlog(p)
		}
		time.Sleep(200 * time.Millisecond)
	}
	return p
}

// backlog adds what waits in the ingestors and for the analyzers.
func (f *fleet) backlog(p *peaks) {
	for id := range f.nodes {
		if strings.HasPrefix(id, "ing-") {
			p.pending = max(p.pending, f.metric(id, "ingest_archive_pending_bytes"))
		}
	}
	events := 0
	for _, x := range f.partitionsNow() {
		events += x.Pending
		for _, s := range x.Streams {
			if s.Pending > 0 && !s.Oldest.IsZero() {
				p.oldest = max(p.oldest, time.Since(s.Oldest).Seconds())
			}
		}
	}
	p.backlog = max(p.backlog, float64(events))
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
	var top *peaks
	watched := make(chan struct{})
	go func() { defer close(watched); top = f.watch(d) }()
	start := time.Now()
	a, cpu := w.drive(f.t, to, d)
	took := time.Since(start).Seconds()
	calls := f.storage.reset()
	<-watched
	var processed, cores float64 // of the analyzers
	for id := range f.nodes {
		if strings.HasPrefix(id, "an-") {
			u := f.usage(id)
			processed += u.since(before[id], "otel_swissknife_analyzer_events_total", "") * float64(w.spans) / took
			cores += u.since(before[id], "process_cpu_seconds_total", "") / took
		}
	}
	items, lat := float64(a.Accepted*w.spans), &samples{all: a.Times}
	log := f.t.Logf
	log("%.0f requests/s, %.0f items/s, %.1f MiB/s, %d refused; answer ms p50/p95/p99 %s; clients %.2f cores",
		float64(a.Accepted)/took, items/took, float64(a.Accepted*a.Size)/took/(1<<20), a.Refused, lat, cpu/took)
	if processed > 0 {
		log("  the analyzers processed %.0f items/s with %.2f cores, %.2f µs CPU/item", processed, cores, cores/processed*1e6)
	}
	for _, id := range slices.Sorted(maps.Keys(f.nodes)) {
		u := f.usage(id)
		log("  %s: peak %d then %d MiB, %s", id, top.rss[0][id], top.rss[1][id], u.process(before[id], took, items))
		if strings.HasPrefix(id, "ing-") {
			log("    %s", u.segments(before[id], took))
		}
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
		log("  storage: %s", calls)
		log("  at most %.1f MiB pending in an ingestor, %.0f events and %.1f s behind; empty after %.0f s (%v)",
			top.pending/(1<<20), top.backlog, top.oldest, time.Since(start).Seconds(), done)
	}
	stop()
	for _, name := range slices.Sorted(maps.Keys(reads)) {
		log("  API %s ms: %s", name, reads[name])
	}
}
