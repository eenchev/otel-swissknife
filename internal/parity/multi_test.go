package parity

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/twmb/franz-go/pkg/kfake"
	"github.com/twmb/franz-go/pkg/kgo"
	"google.golang.org/protobuf/proto"

	"github.com/eenchev/otel-swissknife/internal/testutil"
)

// The multi-instance tests: several analyzers, ingestors and Mains on one S3
// storage, with failures while clients send. Each one ends with
// fleet.settle: no accepted span is lost or shown two times, the findings
// are exact, and nothing waits.

func multi(t *testing.T) {
	t.Helper()
	if testing.Short() || raceEnabled {
		t.Skip("runs the real binary: not with -short, and the race detector does not see it")
	}
	t.Parallel()
}

// readAll exports the capture until the returned function runs. An item
// that was there must not go away or show two times.
func (f *fleet) readAll() (stop func()) {
	end, done := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		var before map[string]int
		reads := 0
		for {
			select {
			case <-end:
				f.t.Logf("%d full reads of the capture under load", reads)
				return
			case <-time.After(20 * time.Millisecond):
			}
			now, _, err := f.export()
			if err != nil {
				f.t.Errorf("read under load: %v", err)
				return
			}
			reads++
			var bad []string
			for name := range before {
				if now[name] != 1 {
					bad = append(bad, name)
				}
			}
			if len(bad) > 0 {
				slices.Sort(bad)
				f.t.Errorf("%s: %d of %d items of the capture are not there one time (now it has %d), for example %s %d times",
					time.Now().UTC().Format(time.StampMilli), len(bad), len(before), len(now), bad[0], now[bad[0]])
				return
			}
			before = now
		}
	}()
	return sync.OnceFunc(func() { close(end); <-done })
}

// Three analyzers share six partitions. One is killed, one hangs longer
// than its leases and comes back, and the killed one starts again. The
// captures are read all the time, while the compaction runs.
func TestFleetAnalyzerFaults(t *testing.T) {
	multi(t)
	f := newFleet(t, 6)
	f.main("main", false)
	for _, id := range []string{"ing-1", "ing-2"} {
		f.ingestor(id, "")
	}
	for _, id := range []string{"an-1", "an-2", "an-3"} {
		f.analyzer(id)
	}
	f.sharedBy("an-1", "an-2", "an-3")
	stop := f.clients(40, 20*time.Millisecond, "ing-2", "ing-1")
	defer stop()
	stopReads := f.readAll()
	defer stopReads()

	start := time.Now()
	f.kill("an-1")
	f.sharedBy("an-2", "an-3")
	t.Logf("killed analyzer: takeover after %s", time.Since(start).Round(time.Millisecond))

	start = time.Now()
	f.signal("an-2", syscall.SIGSTOP)
	f.sharedBy("an-3")
	t.Logf("hanging analyzer: takeover after %s", time.Since(start).Round(time.Millisecond))
	f.signal("an-2", syscall.SIGCONT)
	f.start(f.nodes["an-1"])
	f.sharedBy("an-1", "an-2", "an-3")

	f.wait("a compaction", func() bool {
		return f.metric("an-3", "analyzer_compacted_segments_total")+f.metric("an-3", "analyzer_archived_segments_total") > 0
	})
	stop()
	stopReads()
	f.settle()
}

type runState struct {
	ID    string `json:"id"`
	State string `json:"state"`
}

// loading tells whether Main shows a load that runs.
func (f *fleet) loading() bool {
	f.t.Helper()
	var l struct {
		Loads []runState `json:"loads"`
	}
	f.get("/loads", &l)
	return slices.ContainsFunc(l.Loads, func(r runState) bool { return r.State == "running" })
}

// load starts a load on ing-1, also when Main or ing-1 just started.
func (f *fleet) load() runState {
	f.t.Helper()
	var r runState
	f.wait("the load to start", func() bool {
		code, b := f.call(http.MethodPost, "/loads?instance=ing-1", m{
			"signal": "traces", "route": "proxy", "rate": 20, "duration_s": 60, "capture": false,
			"otlp": `{"resourceSpans":[{"scopeSpans":[{"spans":[{"traceId":"0102030405060708090a0b0c0d0e0f10",` +
				`"spanId":"0102030405060708","name":"load","startTimeUnixNano":"1","endTimeUnixNano":"2"}]}]}]}`,
		})
		return code == http.StatusOK && json.Unmarshal(b, &r) == nil
	})
	return r
}

// An ingestor stops normally, then a second time without a warning, while
// clients send and a load runs on it. The clients go on at the other one.
func TestFleetIngestorRestart(t *testing.T) {
	multi(t)
	f := newFleet(t, 4)
	f.main("main", false)
	f.ingestor("ing-1", "")
	f.ingestor("ing-2", "")
	f.analyzer("an-1")
	f.analyzer("an-2")
	f.sharedBy("an-1", "an-2")
	stop := f.clients(40, 20*time.Millisecond, "ing-1", "ing-2")
	defer stop()

	for _, how := range []string{"stop", "kill"} {
		f.load()
		f.wait("the load on Main", func() bool { return f.loading() })
		if how == "stop" {
			f.nodes["ing-1"].stop()
		} else {
			f.kill("ing-1")
		}
		before, _ := f.ledger.copy()
		f.wait("the clients at the other ingestor", func() bool { now, _ := f.ledger.copy(); return len(now) > len(before)+100 })
		f.start(f.nodes["ing-1"])
		// A run ends with its process: Main must not show it as running.
		f.wait("no running load after "+how, func() bool { return !f.loading() })
	}
	stop()
	f.settle("ing-1")
}

// The storage is slow, then slow with errors and lost answers while an
// analyzer is killed, then away for all processes. The clients get errors, never a wrong success, the
// memory stays bounded, and all work is done soon after.
func TestFleetBadStorage(t *testing.T) {
	multi(t)
	f := newFleet(t, 4)
	f.main("main", false)
	f.ingestor("ing-1", "")
	f.ingestor("ing-2", "")
	f.analyzer("an-1")
	f.analyzer("an-2")
	f.sharedBy("an-1", "an-2")
	pause := 5 * time.Millisecond
	if f.kafka != "" {
		pause = 60 * time.Millisecond // the answers do not wait for the slow storage
	}
	stop := f.clients(60, pause, "ing-1", "ing-2")
	defer stop()
	hold := func(what string, x faults, d time.Duration) {
		before, bad := f.ledger.copy()
		f.faults(x)
		time.Sleep(d)
		now, worse := f.ledger.copy()
		rss := m{}
		for id := range f.nodes {
			if rss[id] = f.rss(id); f.rss(id) > 400 {
				t.Errorf("%s: %s uses %d MiB", what, id, f.rss(id))
			}
		}
		t.Logf("%s for %s: %d accepted, %d not, MiB %v", what, d, len(now)-len(before), len(worse)-len(bad), rss)
	}
	hold("good storage", faults{}, 3*time.Second)
	hold("slow", faults{latency: 60 * time.Millisecond}, 8*time.Second)
	f.kill("an-1")
	hold("slow with errors, one analyzer killed", faults{latency: 30 * time.Millisecond, fail: 0.05, lose: 0.03}, 10*time.Second)
	f.start(f.nodes["an-1"])
	hold("away", faults{down: true}, 13*time.Second) // longer than ingest.timeout
	hold("good again", faults{}, 3*time.Second)
	stop()
	f.settle()
}

// One Kafka partition has most of the events, thus one archive partition
// has them. The other partitions do not wait for it, and it does not wait
// for ever.
func TestFleetUnevenPartitions(t *testing.T) {
	multi(t)
	kafka, err := kfake.NewCluster(kfake.NumBrokers(1), kfake.SeedTopics(1, "spans"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(kafka.Close)
	cl, err := kgo.NewClient(kgo.SeedBrokers(kafka.ListenAddrs()...))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(cl.Close)
	f := newFleet(t, 4)
	f.main("main", false)
	f.ingestor("ing-1", fmt.Sprintf("  kafka: {brokers: [%q], initial_offset: earliest, topics: {traces: spans}}\n", kafka.ListenAddrs()[0]))
	f.ingestor("ing-2", "")
	f.analyzer("an-1")
	f.analyzer("an-2")
	f.sharedBy("an-1", "an-2")

	const hot = 20_000
	pad := testutil.Str("pad", string(make([]byte, 400)))
	recs := make([]*kgo.Record, 0, hot)
	for i := range hot {
		name := "hot-" + strconv.Itoa(i)
		b, err := proto.Marshal(testutil.Traces("hot", testutil.Span(byte(i%250+1), 1, 0, name, 0, 5, false,
			testutil.Str("user.email", "jane@example.com"), pad)))
		if err != nil {
			t.Fatal(err)
		}
		recs = append(recs, &kgo.Record{Topic: "spans", Value: b})
		f.ledger.note(name, true)
	}
	if err := cl.ProduceSync(t.Context(), recs...).FirstErr(); err != nil {
		t.Fatal(err)
	}
	// While the hot partition has a backlog, a span of another one shows
	// after some seconds.
	f.wait("the hot events", func() bool { return f.metric("ing-1", "ingest_accepted_events_total") > 1000 })
	start := time.Now()
	for i := range 8 {
		if !f.post(t.Context(), f.otlps["ing-2"], "cold-"+strconv.Itoa(i), i) {
			t.Error("a cold span was refused")
		}
		time.Sleep(250 * time.Millisecond) // a segment of its own, thus the next partition
	}
	f.wait("the cold spans", func() bool {
		var page struct {
			Items []item `json:"items"`
		}
		f.get("/captures/all/items?limit=100&service=shop", &page)
		return len(page.Items) == 8
	})
	took := time.Since(start)
	t.Logf("8 cold spans on Main after %s, hot events handled: %.0f and %.0f", took.Round(time.Millisecond),
		f.metric("an-1", "analyzer_events_total"), f.metric("an-2", "analyzer_events_total"))
	f.settle()
}

// Many users change the settings at the same time, on two Mains, while the
// leader is killed. Each version has one winner and one audit record, and
// all ingestors run the last one, also one that was away.
func TestFleetConcurrentSettings(t *testing.T) {
	multi(t)
	f := newFleet(t, 4)
	f.main("main-a", true)
	f.wait("a leader", func() bool { return leadsNow(t.Context(), f.nodes["main-a"]) })
	f.main("main-b", true)
	for _, id := range []string{"ing-1", "ing-2", "ing-3"} {
		f.ingestor(id, "")
	}
	f.analyzer("an-1")
	f.analyzer("an-2")
	f.sharedBy("an-1", "an-2")
	stop := f.clients(20, 20*time.Millisecond, "ing-1", "ing-2", "ing-3")
	defer stop()

	type settings struct {
		Version  uint64 `json:"version"`
		Settings struct {
			ServiceAttributes []string `json:"service_attributes"`
		} `json:"settings"`
	}
	const users, each = 6, 5
	var mu sync.Mutex
	won := map[uint64]string{} // version: the attribute of its writer
	var conflicts, unclear atomic.Int32
	var wg sync.WaitGroup
	for u := range users {
		wg.Go(func() {
			done := 0
			for try := 0; done < each && try < 400; try++ {
				url := f.nodes[[]string{"main-a", "main-b"}[(u+try)%2]].url + "/api/v1/cluster/settings"
				ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
				var now struct {
					Cluster settings `json:"cluster"`
				}
				if code := callJSON(ctx, http.MethodGet, url, nil, &now); code == http.StatusOK {
					attr := fmt.Sprintf("u%d.%d", u, try)
					var got settings
					code := callJSON(ctx, http.MethodPut, url, m{
						"version": now.Cluster.Version, "settings": m{"service_attributes": []string{attr, "service.name"}},
					}, &got)
					switch code {
					case http.StatusOK:
						mu.Lock()
						if other, ok := won[got.Version]; ok {
							t.Errorf("version %d: %s and %s", got.Version, other, attr)
						}
						won[got.Version] = attr
						mu.Unlock()
						done++
					case http.StatusConflict:
						conflicts.Add(1)
					default:
						unclear.Add(1)
					}
				}
				cancel()
				time.Sleep(20 * time.Millisecond)
			}
			if done < each {
				t.Errorf("user %d: only %d changes", u, done)
			}
		})
	}
	f.wait("some changes", func() bool { mu.Lock(); defer mu.Unlock(); return len(won) >= 5 })
	run := f.load()
	f.kill("ing-3")
	f.kill("main-a")
	f.api = f.nodes["main-b"].url
	f.wait("main-b to lead", func() bool { return leadsNow(t.Context(), f.nodes["main-b"]) })
	f.start(f.nodes["main-a"])
	// The new leader has the load that the old one started.
	f.wait("the load on the new leader", func() bool { return f.loading() })
	if code := f.code(http.MethodPost, "/loads/"+run.ID+"/stop?instance=ing-1", nil); code != http.StatusOK {
		t.Errorf("stop the load: %d", code)
	}
	f.wait("the load to stop", func() bool { return !f.loading() })
	wg.Wait()
	f.start(f.nodes["ing-3"])

	var view struct {
		Cluster   settings `json:"cluster"`
		Instances []struct {
			Instance string `json:"instance"`
			State    string `json:"state"`
		} `json:"instances"`
	}
	f.wait("all ingestors to run the last settings", func() bool {
		f.get("/cluster/settings", &view)
		return len(view.Instances) == 3 && !slices.ContainsFunc(view.Instances, func(i struct {
			Instance string `json:"instance"`
			State    string `json:"state"`
		},
		) bool {
			return i.State != "applied"
		})
	})
	last := view.Cluster.Settings.ServiceAttributes[0]
	if want, ok := won[view.Cluster.Version]; ok && want != last {
		t.Errorf("version %d has %s, its writer set %s", view.Cluster.Version, last, want)
	}
	for _, id := range []string{"ing-1", "ing-2", "ing-3"} {
		f.wait(id+" to run "+last, func() bool { return f.runs(id, last) })
	}
	var audit []struct {
		Version uint64 `json:"version"`
	}
	f.get("/cluster/settings/changes?limit=500", &audit)
	seen := map[uint64]int{}
	for _, c := range audit {
		seen[c.Version]++
	}
	for v := uint64(1); v <= view.Cluster.Version; v++ {
		if seen[v] != 1 {
			t.Errorf("version %d has %d audit records", v, seen[v])
		}
	}
	t.Logf("%d versions, %d conflicts, %d other answers", view.Cluster.Version, conflicts.Load(), unclear.Load())
	stop()
	f.settle("ing-3")
}
