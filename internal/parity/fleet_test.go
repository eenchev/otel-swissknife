package parity

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"maps"
	"math/rand/v2"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/johannesboyne/gofakes3"
	"github.com/johannesboyne/gofakes3/backend/s3mem"
	"google.golang.org/protobuf/proto"

	"github.com/eenchev/otel-swissknife/internal/testutil"
)

// fleet is a cluster of real processes with more analyzers and partitions
// than the parity topology. They share an S3 server in the test process.
// Each one reaches it through its own path, which can be slow, fail or be
// away for this process alone.
type fleet struct {
	*deployment
	s3         *httptest.Server
	partitions int
	paths      map[string]*faultyPath
	nodes      map[string]*process
	otlps      map[string]string // the OTLP receiver of each ingestor
	ledger     ledger
	storage    storageCalls
	// groups are the metric groups that the headless roles turn on.
	groups string
	// kafka is the kafka_log section of all roles.
	kafka string
}

// faults are the problems of one path to the storage.
type faults struct {
	latency time.Duration // plus the same time at random
	fail    float64       // share of the calls that get 503
	lose    float64       // share of the writes that are done but get no answer
	down    bool
}

type faultyPath struct{ now atomic.Pointer[faults] }

// storageCalls counts the calls of all paths.
type storageCalls struct {
	mu        sync.Mutex
	n         map[string]int
	in, out   int64
	since     time.Time
	durations samples
}

func (c *storageCalls) note(method string, in, out int64, took time.Duration) {
	c.durations.add(took)
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.n == nil {
		c.n = map[string]int{}
	}
	c.n[method]++
	c.in += max(in, 0)
	c.out += out
}

// reset starts a new count and returns the old one as text.
func (c *storageCalls) reset() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	took := time.Since(c.since).Seconds()
	out := fmt.Sprintf("%.0f PUT/s, %.0f GET/s, %.1f MiB/s written, %.1f MiB/s read, call ms p50/p95/p99 %s",
		float64(c.n[http.MethodPut])/took, float64(c.n[http.MethodGet])/took,
		float64(c.in)/took/(1<<20), float64(c.out)/took/(1<<20), &c.durations)
	c.n, c.in, c.out, c.since = nil, 0, 0, time.Now()
	c.durations.clear()
	return out
}

// counted counts the bytes of an answer.
type counted struct {
	http.ResponseWriter
	n int64
}

func (c *counted) Write(b []byte) (int, error) {
	c.n += int64(len(b))
	return c.ResponseWriter.Write(b)
}

func (p *faultyPath) set(f faults) { p.now.Store(&f) }

func (f *fleet) faults(x faults) {
	for _, p := range f.paths {
		p.set(x)
	}
}

// path returns the address of a new path to the storage.
func (f *fleet) path(id string) string {
	f.t.Helper()
	to, err := url.Parse(f.s3.URL)
	if err != nil {
		f.t.Fatal(err)
	}
	p := &faultyPath{}
	p.set(faults{})
	f.paths[id] = p
	quiet := log.New(io.Discard, "", 0)
	proxy := &httputil.ReverseProxy{
		Transport: &http.Transport{MaxIdleConnsPerHost: 64}, ErrorLog: quiet,
		Rewrite: func(r *httputil.ProxyRequest) { r.SetURL(to); r.Out.Host = r.In.Host },
	}
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		x, start := *p.now.Load(), time.Now()
		if x.latency > 0 {
			time.Sleep(x.latency + rand.N(x.latency))
		}
		write := r.Method == http.MethodPut || r.Method == http.MethodDelete
		switch {
		case x.down:
			panic(http.ErrAbortHandler)
		case rand.Float64() < x.fail:
			_, _ = io.Copy(io.Discard, r.Body)
			w.Header().Set("Content-Type", "application/xml")
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = io.WriteString(w, `<?xml version="1.0"?><Error><Code>SlowDown</Code><Message>slow down</Message></Error>`)
		case write && rand.Float64() < x.lose:
			proxy.ServeHTTP(httptest.NewRecorder(), r)
			panic(http.ErrAbortHandler)
		default:
			c := &counted{ResponseWriter: w}
			proxy.ServeHTTP(c, r)
			f.storage.note(r.Method, r.ContentLength, c.n, time.Since(start))
		}
	}))
	srv.Config.ErrorLog = quiet
	srv.Start()
	f.t.Cleanup(srv.Close)
	return strings.TrimPrefix(srv.URL, "http://")
}

func newFleet(t *testing.T, partitions int) *fleet {
	t.Helper()
	store := s3mem.New()
	if err := store.CreateBucket("osk"); err != nil {
		t.Fatal(err)
	}
	f := &fleet{
		deployment: &deployment{t: t, backend: newBackend(t), procs: map[string]*process{}}, partitions: partitions, kafka: kafkaLog(t, partitions),
		s3: httptest.NewUnstartedServer(gofakes3.New(store).Server()), paths: map[string]*faultyPath{},
		nodes: map[string]*process{}, otlps: map[string]string{},
	}
	f.s3.Config.ErrorLog = log.New(io.Discard, "", 0)
	f.s3.Start()
	t.Cleanup(f.s3.Close)
	return f
}

// base is the config that all roles have; more goes below cluster.
func (f *fleet) base(role, id, more string) string {
	return fmt.Sprintf(`
role: %s
shared_storage:
  type: s3
  partitions: %d
  s3: {endpoint: %q, bucket: osk, access_key: k, secret_key: s, insecure: true, path_style: true, region: us-east-1}
instance_id: %s
storage: {data_dir: %q}
cluster:
  status_interval: 1s
  settle_time: 2s
  commands: {poll_interval: 200ms}
  settings: {editors: [anonymous], traffic_editors: [anonymous]}
%s%s`, role, f.partitions, f.path(id), id, f.t.TempDir(), more, f.kafka)
}

func (f *fleet) headless(role, id, more string) {
	ops := freeAddr(f.t)
	f.nodes[id] = f.run(id, "http://"+ops, f.base(role, id, "")+
		fmt.Sprintf("telemetry: {metrics: {prometheus: {listen: %q}, groups: {%s}}}\n", ops, f.groups)+more)
}

// ingestor starts an ingestor; more goes below receivers.
// fleetQueue is more than the requests of a burst.
const fleetQueue = 25_000

func (f *fleet) ingestor(id, more string) {
	otlp := freeAddr(f.t)
	f.otlps[id] = "http://" + otlp
	cfg := fmt.Sprintf(pipelineConfig, otlp, f.backend.url)
	// The tests expect an answer of the backend for each request: a burst on
	// a busy machine must not fill the queue, because a full queue drops.
	cfg = strings.Replace(cfg, "retry: {", fmt.Sprintf("queue: {size: %d}, retry: {", fleetQueue), 1)
	f.headless("ingestor", id, strings.Replace(cfg, "receivers:\n", "receivers:\n"+more, 1))
}

// leaseTTL is long enough for the slow storage of the tests.
const leaseTTL = 4 * time.Second

func (f *fleet) analyzer(id string) {
	f.headless("analyzer", id, fmt.Sprintf(
		"analyzer: {lease_ttl: %s, checkpoint_interval: 300ms, poll_interval: 100ms, compaction: {interval: 1s}}\n", leaseTTL))
}

func (f *fleet) main(id string, election bool) {
	ui := freeAddr(f.t)
	more := ""
	if election {
		more = "  leader_election: {enabled: true, " + quick + "}\n"
	}
	cfg := f.base("main", id, more) + fmt.Sprintf(`
ui: {listen: %q}
captures:
  - {id: all, name: all, signal: %s, persist: true, limits: {max_items: 100000}}
`, ui, perfSignal())
	f.nodes[id] = f.run(id, "http://"+ui, cfg)
	if f.api == "" {
		f.api = "http://" + ui
	}
}

func (f *fleet) kill(id string) {
	f.t.Helper()
	p := f.nodes[id]
	if err := p.cmd.Process.Kill(); err != nil {
		f.t.Fatal(err)
	}
	_ = p.cmd.Wait()
}

func (f *fleet) signal(id string, s syscall.Signal) { //nolint:unparam // any process
	f.t.Helper()
	if err := f.nodes[id].cmd.Process.Signal(s); err != nil {
		f.t.Fatal(err)
	}
}

type partition struct {
	Partition int    `json:"partition"`
	Leased    bool   `json:"leased"`
	Holder    string `json:"holder"`
	Pending   int    `json:"pending_events"`
	Streams   []struct {
		Pending int       `json:"pending_events"`
		Oldest  time.Time `json:"oldest_pending"`
	} `json:"streams"`
}

func (f *fleet) partitionsNow() []partition {
	var ps struct {
		Partitions []partition `json:"partitions"`
	}
	f.get("/cluster/partitions", &ps)
	return ps.Partitions
}

// holders are the count of the leased partitions of each analyzer.
func (f *fleet) holders() map[string]int {
	f.t.Helper()
	out := map[string]int{}
	for _, p := range f.partitionsNow() {
		if p.Leased {
			out[p.Holder]++
		}
	}
	return out
}

// sharedBy waits until the analyzers ids have all partitions, each one a part.
func (f *fleet) sharedBy(ids ...string) {
	f.t.Helper()
	if !poll(2*time.Minute, func() bool {
		h, sum := f.holders(), 0
		for _, id := range ids {
			if h[id] == 0 {
				return false
			}
			sum += h[id]
		}
		return sum == f.partitions
	}) {
		f.t.Fatalf("%v do not share the partitions: %v", ids, f.holders())
	}
}

// ledger has the names of the spans that clients sent. An accepted span
// must be in the captures one time. The answer of an uncertain one was an
// error or got lost: it can be there one time or not at all.
type ledger struct {
	mu                  sync.Mutex
	accepted, uncertain map[string]bool
}

func (l *ledger) note(name string, ok bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.accepted == nil {
		l.accepted, l.uncertain = map[string]bool{}, map[string]bool{}
	}
	if ok {
		l.accepted[name] = true
	} else {
		l.uncertain[name] = true
	}
}

func (l *ledger) copy() (accepted, uncertain map[string]bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return maps.Clone(l.accepted), maps.Clone(l.uncertain)
}

// fleetClient gives up after the ingest timeout of an ingestor.
var fleetClient = &http.Client{Timeout: 12 * time.Second, Transport: &http.Transport{MaxIdleConnsPerHost: 64}}

// post exports one span. A client that a load balancer sends to an other
// ingestor uses an other name for each try, so the ledger is exact.
func (f *fleet) post(ctx context.Context, to, name string, id int) bool {
	req := testutil.Traces("shop", testutil.Span(byte(id%250+1), byte(id%250+1), 0, name, 0, 5, false,
		testutil.Str("user.email", "jane@example.com")))
	b, err := proto.Marshal(req)
	if err != nil {
		f.t.Error(err)
		return false
	}
	r, err := http.NewRequestWithContext(ctx, http.MethodPost, to+"/v1/traces", bytes.NewReader(b))
	if err != nil {
		f.t.Error(err)
		return false
	}
	r.Header.Set("Content-Type", "application/x-protobuf")
	resp, err := fleetClient.Do(r)
	if err == nil {
		_, _ = io.Copy(io.Discard, resp.Body)
		resp.Body.Close()
	}
	ok := err == nil && resp.StatusCode == http.StatusOK
	f.ledger.note(name, ok)
	return ok
}

// clients send spans until the returned function runs. Each one tries the
// next ingestor when a request fails, as behind a load balancer.
func (f *fleet) clients(n int, pause time.Duration, ingestors ...string) (stop func()) {
	end := make(chan struct{})
	var wg sync.WaitGroup
	for c := range n {
		wg.Go(func() {
			at := c
			for i := 0; ; i++ {
				select {
				case <-end:
					return
				case <-time.After(pause):
				}
				for try := range 20 {
					// Not the context of the test: the request ends by itself.
					if f.post(context.Background(), f.otlps[ingestors[at%len(ingestors)]], fmt.Sprintf("c%d.%d.%d", c, i, try), i) {
						break
					}
					at++
					time.Sleep(50 * time.Millisecond)
				}
			}
		})
	}
	return sync.OnceFunc(func() { close(end); wg.Wait() })
}

// export returns the names in the capture on Main, from the export.
// done has the names whose item has an answer; true: the backend took it.
func (f *fleet) export() (got map[string]int, done map[string]bool, err error) {
	r, err := http.NewRequestWithContext(f.t.Context(), http.MethodGet, f.api+"/api/v1/captures/all/export", http.NoBody)
	if err != nil {
		return nil, nil, err
	}
	resp, err := fleetClient.Do(r)
	if err != nil {
		return nil, nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, nil, fmt.Errorf("export: %s", resp.Status)
	}
	got, done = map[string]int{}, map[string]bool{}
	lines := bufio.NewScanner(resp.Body)
	lines.Buffer(nil, 1<<20)
	for lines.Scan() {
		var it item
		if err := json.Unmarshal(lines.Bytes(), &it); err != nil {
			return nil, nil, err
		}
		got[it.Name]++
		if it.Request.Status != "pending" {
			done[it.Name] = it.Request.Status == "ok"
		}
	}
	return got, done, lines.Err()
}

// settle waits until Main shows all accepted spans, then checks each
// result that a user sees against the ledger. The counters and the last
// answers of a killed ingestor are gone with it: killed leaves them out.
func (f *fleet) settle(killed ...string) {
	f.t.Helper()
	accepted, uncertain := f.ledger.copy()
	var got map[string]int
	missing := func() (n int, first string) {
		for name := range accepted {
			if got[name] == 0 {
				n, first = n+1, name
			}
		}
		return n, first
	}
	start := time.Now()
	if !poll(90*time.Second, func() bool {
		var err error
		got, _, err = f.export()
		n, _ := missing()
		return err == nil && n == 0
	}) {
		n, first := missing()
		f.t.Fatalf("%d of %d accepted spans are not on Main, for example %s", n, len(accepted), first)
	}
	unknown := 0
	for name, n := range got {
		if n != 1 {
			f.t.Errorf("%s is on Main %d times", name, n)
		}
		if uncertain[name] {
			unknown++
		} else if !accepted[name] {
			f.t.Errorf("%s was not sent", name)
		}
	}
	if len(killed) == 0 {
		f.settleResults(accepted)
	}
	// The findings are exact: a takeover or a replay counts no event twice.
	var pii struct {
		Findings []struct {
			Count int `json:"count"`
		} `json:"findings"`
	}
	count := 0
	if !poll(waitFor, func() bool {
		f.get("/pii", &pii)
		count = 0
		for _, x := range pii.Findings {
			count += x.Count
		}
		return count == len(got)
	}) {
		f.t.Errorf("%d PII findings for %d captured spans", count, len(got))
	}
	pending := -1
	if !poll(waitFor, func() bool {
		var c struct {
			Pending int `json:"pending_events"`
		}
		c.Pending = -1
		f.get("/cluster", &c)
		pending = c.Pending
		return pending == 0
	}) {
		f.t.Errorf("%d events are pending at the end", pending)
	}
	f.t.Logf("%d accepted, %d uncertain (%d of them stored), complete on Main after %s",
		len(accepted), len(uncertain), unknown, time.Since(start).Round(time.Millisecond))
}

// settleResults checks the counters of the ingestors and the answers of the
// backend. An item whose request was refused tells that.
func (f *fleet) settleResults(accepted map[string]bool) {
	f.t.Helper()
	var wrong []string
	if !poll(waitFor, func() bool {
		got, done, err := f.export()
		wrong = nil
		for name := range got {
			if ok, answered := done[name]; !answered || ok != accepted[name] {
				wrong = append(wrong, name)
			}
		}
		return err == nil && len(wrong) == 0
	}) {
		f.t.Errorf("%d items have no answer or a wrong one, for example %s", len(wrong), wrong[0])
	}
	var stats struct {
		Items int `json:"items"`
	}
	if !poll(waitFor, func() bool { f.get("/stats/traces", &stats); return stats.Items == len(accepted) }) {
		f.t.Errorf("the statistics have %d items, the clients sent %d", stats.Items, len(accepted))
	}
}

// metric is the sum of the samples of an own metric of one process.
func (f *fleet) metric(id, name string) float64 {
	f.t.Helper()
	return f.sum(id, "otel_swissknife_"+name)
}

func (f *fleet) sum(id, name string) float64 {
	f.t.Helper()
	_, body := f.status(f.nodes[id], "/metrics")
	return sample(body, name, "")
}

// sample is the sum of the samples of a metric in a scrape that have label
// (for example `op="get"`; empty: all).
func sample(body, name, label string) float64 {
	sum := 0.0
	for l := range strings.Lines(body) {
		if rest, ok := strings.CutPrefix(l, name); ok && (rest[0] == ' ' || rest[0] == '{') && strings.Contains(l, label) {
			fields := strings.Fields(l)
			v, _ := strconv.ParseFloat(fields[len(fields)-1], 64)
			sum += v
		}
	}
	return sum
}

// rss is the resident memory of a process in MiB; 0 when the system does
// not tell it.
func (f *fleet) rss(id string) int {
	b, _ := os.ReadFile(fmt.Sprintf("/proc/%d/statm", f.nodes[id].cmd.Process.Pid))
	fields := strings.Fields(string(b))
	if len(fields) < 2 {
		return 0
	}
	pages, _ := strconv.Atoi(fields[1])
	return pages * os.Getpagesize() >> 20
}

// callJSON is a request to the API that can fail: it returns 0 when no
// answer comes.
func callJSON(ctx context.Context, method, to string, body, into any) int {
	b, err := json.Marshal(body)
	if err != nil {
		return 0
	}
	req, err := http.NewRequestWithContext(ctx, method, to, bytes.NewReader(b))
	if err != nil {
		return 0
	}
	resp, err := fleetClient.Do(req)
	if err != nil {
		return 0
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusOK && json.NewDecoder(resp.Body).Decode(into) != nil {
		return 0
	}
	return resp.StatusCode
}
