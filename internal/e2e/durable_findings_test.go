package e2e

import (
	"strings"
	"testing"
	"time"

	"github.com/eenchev/otel-swissknife/internal/analyzer"
	"github.com/eenchev/otel-swissknife/internal/api"
	"github.com/eenchev/otel-swissknife/internal/archive"
	"github.com/eenchev/otel-swissknife/internal/clockskew"
	"github.com/eenchev/otel-swissknife/internal/cluster"
	"github.com/eenchev/otel-swissknife/internal/config"
	"github.com/eenchev/otel-swissknife/internal/duplicates"
	"github.com/eenchev/otel-swissknife/internal/findstore"
	"github.com/eenchev/otel-swissknife/internal/objstore/objstoretest"
	"github.com/eenchev/otel-swissknife/internal/pii"
	"github.com/eenchev/otel-swissknife/internal/receiver"
	"github.com/eenchev/otel-swissknife/internal/storage"
)

// durable is an analyzer with a findings store, stepped by the test.
type durable struct {
	rd *reader
	fs *findstore.Store
	an *analyzer.Analyzer
}

func newDurable(t *testing.T, sh *shared, id string) *durable {
	t.Helper()
	rd := startReader(t, sh)
	fs, err := findstore.New(sh.st, storage.DefaultTenant, rd.p, sh.ar.Partitions())
	if err != nil {
		t.Fatal(err)
	}
	an := analyzer.New(sh.ar, archive.Instance{ID: id, Boot: "boot-1"}, pipeHandler{p: rd.p, sets: fs},
		analyzer.Config{CommitEvery: time.Nanosecond, LeaseTTL: time.Second, Batch: 100, Results: fs})
	return &durable{rd: rd, fs: fs, an: an}
}

// emails is the PII count of the live record of the analyzer.
func (d *durable) emails() uint64 {
	var n uint64
	for _, f := range cluster.AnalyzerLive(d.rd.p, time.Now()).Findings.PII.Findings {
		n += f.Count
	}
	return n
}

func sendPII(t *testing.T, addr string, n int) {
	t.Helper()
	for range n {
		if _, err := exportTraces(t, addr, piiTraces()); err != nil {
			t.Fatal(err)
		}
	}
}

// All analyzers restart: the new ones load the committed findings, and
// nothing is counted two times.
func TestFindingsSurviveRestart(t *testing.T) {
	sh := newShared(t)
	in := startIngestor(t, sh)
	sendPII(t, in.addr[receiver.GRPC], 3)
	a := newDurable(t, sh, "an-a")
	eventually(t, "3 events checkpointed", func() bool {
		a.an.Step(t.Context(), time.Now())
		return checkpointEvents(t, sh.ar) == 3
	})
	if a.emails() != 3 {
		t.Fatalf("%d e-mail hits before the restart, want 3", a.emails())
	}
	// The process stops; a new one starts in its place.
	b := newDurable(t, sh, "an-b")
	b.an.Step(t.Context(), time.Now().Add(time.Minute)) // a's leases expired
	b.an.Step(t.Context(), time.Now().Add(time.Minute))
	if b.emails() != 3 {
		t.Errorf("%d e-mail hits after the restart, want 3", b.emails())
	}
	sendPII(t, in.addr[receiver.GRPC], 2)
	eventually(t, "5 events checkpointed", func() bool {
		b.an.Step(t.Context(), time.Now().Add(time.Minute))
		return checkpointEvents(t, sh.ar) == 5
	})
	if b.emails() != 5 || b.an.Stats.Claims.Load() == 0 {
		t.Errorf("%d e-mail hits, want 5", b.emails())
	}
}

// An analyzer commits its findings and crashes before its checkpoints
// move: the new holder captures the events again, but its findings count
// them once.
func TestTakeoverAfterCommitCountsOnce(t *testing.T) {
	sh := newShared(t)
	in := startIngestor(t, sh)
	sendPII(t, in.addr[receiver.GRPC], 4)
	a := newDurable(t, sh, "an-a")
	sh.st.SetFail(func(op, key string) error {
		if (op == "create" || op == "replace") && strings.Contains(key, "/cp/") {
			return objstoretest.ErrInjected
		}
		return nil
	})
	eventually(t, "4 events handled and committed", func() bool {
		a.an.Step(t.Context(), time.Now())
		return a.an.Stats.Events.Load() == 4 && a.emails() == 4
	})
	a.an.Step(t.Context(), time.Now()) // commits the last step
	sh.st.SetFail(nil)
	if checkpointEvents(t, sh.ar) != 0 || a.an.Stats.Commits.Load() == 0 {
		t.Fatalf("checkpoint %d, commits %d", checkpointEvents(t, sh.ar), a.an.Stats.Commits.Load())
	}
	b := newDurable(t, sh, "an-b")
	eventually(t, "4 events checkpointed by the new holder", func() bool {
		b.an.Step(t.Context(), time.Now().Add(time.Minute))
		return checkpointEvents(t, sh.ar) == 4
	})
	if b.emails() != 4 || b.an.Stats.Replayed.Load() == 0 {
		t.Errorf("%d e-mail hits after the takeover, want 4 (replayed %d)", b.emails(), b.an.Stats.Replayed.Load())
	}
	// The old holder comes back: its commits are fenced.
	a.an.Step(t.Context(), time.Now().Add(time.Minute))
	if a.an.Stats.LeasesLost.Load() == 0 {
		t.Error("the old holder must lose its leases")
	}
}

// Main shows the committed findings of the partitions, with their state,
// also after the analyzer that wrote them is gone.
func TestMainReadsCommittedFindings(t *testing.T) {
	sh := newShared(t)
	in := startIngestor(t, sh)
	sendPII(t, in.addr[receiver.GRPC], 3)
	a := newDurable(t, sh, "an-a")
	eventually(t, "3 events checkpointed", func() bool {
		a.an.Step(t.Context(), time.Now())
		return checkpointEvents(t, sh.ar) == 3
	})
	ls, err := cluster.NewLiveStore(sh.st, "default")
	if err != nil {
		t.Fatal(err)
	}
	rd, err := findstore.NewReader(sh.st, sh.ar, storage.DefaultTenant)
	if err != nil {
		t.Fatal(err)
	}
	ts := mainAPI(t, sh, func(s *api.Server) {
		s.Live = cluster.NewLiveView(ls, time.Millisecond, time.Minute)
		s.Live.Durable = rd
	})
	var p pii.Report
	getStatus(t, ts.URL+"/api/v1/pii?signal=traces", &p)
	if len(p.Findings) != 1 || p.Findings[0].Count != 3 {
		t.Fatalf("pii on Main: %+v", p)
	}
	// The settings are the ones that the analyzer uses.
	if err := a.rd.p.SetDuplicates(config.Duplicates{Window: config.Duration(2 * time.Minute)}); err != nil {
		t.Fatal(err)
	}
	if err := a.rd.p.SetClockSkew(config.ClockSkew{MaxDelay: config.Duration(time.Hour)}); err != nil {
		t.Fatal(err)
	}
	live := cluster.AnalyzerLive(a.rd.p, time.Now())
	live.Instance, live.Boot = "an-a", "boot-1"
	if err := ls.Publish(t.Context(), live); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the settings of the analyzer", func() bool {
		var dups duplicates.Report
		var skew clockskew.Report
		getStatus(t, ts.URL+"/api/v1/duplicates?signal=traces", &dups)
		getStatus(t, ts.URL+"/api/v1/clockskew?signal=traces", &skew)
		return dups.Settings.Window.D() == 2*time.Minute && skew.Settings.MaxDelay.D() == time.Hour
	})
	var list struct {
		Partitions []findstore.Partition `json:"partitions"`
	}
	getStatus(t, ts.URL+"/api/v1/cluster/findings", &list)
	states := map[string]int{}
	for _, part := range list.Partitions {
		states[part.State]++
		if part.State == findstore.StateOK && (part.Committed.IsZero() || part.Usage == nil) {
			t.Errorf("partition %+v", part)
		}
	}
	if len(list.Partitions) != 4 || states[findstore.StateOK] == 0 {
		t.Errorf("states %v", states)
	}
}
