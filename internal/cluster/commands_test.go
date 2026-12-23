package cluster

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/eenchev/otel-swissknife/internal/archive"
	"github.com/eenchev/otel-swissknife/internal/auth"
	"github.com/eenchev/otel-swissknife/internal/compose"
	"github.com/eenchev/otel-swissknife/internal/forwarder"
	"github.com/eenchev/otel-swissknife/internal/objstore"
	"github.com/eenchev/otel-swissknife/internal/objstore/objstoretest"
	"github.com/eenchev/otel-swissknife/internal/registry"
)

// fakeSender answers each request with a result that names its
// destination, or with err.
type fakeSender struct {
	n   atomic.Int32
	err error
	// endless is set while an endless replay runs; why is the reason of
	// its stop.
	endless bool
	why     string
	// slow holds a compare until it closes.
	slow chan struct{}
}

func (f *fakeSender) Send(_ context.Context, req compose.SendRequest) (*compose.Result, error) {
	f.n.Add(1)
	if f.err != nil {
		return nil, f.err
	}
	return &compose.Result{Target: req.Target.Destination, Items: 1}, nil
}

func (f *fakeSender) TestDestination(_ context.Context, name string) (any, error) {
	f.n.Add(1)
	return map[string]any{"destination": name, "ok": true}, f.err
}

func (f *fakeSender) DestinationBatches(name string) (any, error) {
	f.n.Add(1)
	return map[string]any{"batches": []string{name}}, f.err
}

func (f *fakeSender) called(call string, body any) (any, error) {
	f.n.Add(1)
	return map[string]any{"call": call, "body": body}, f.err
}

func (f *fakeSender) StartLoad(b json.RawMessage) (any, error) { return f.called("load", b) }
func (f *fakeSender) StartReplay(b json.RawMessage, _ ItemSet) (any, error) {
	return f.called("replay", b)
}

func (f *fakeSender) Endless() bool { return f.endless }

func (f *fakeSender) StopEndless(why string) { f.endless, f.why = false, why }

func (f *fakeSender) StopRun(run, id string) (any, error) {
	if id == "none" {
		return nil, WithReason(errors.New("load run not found"), ReasonNotFound)
	}
	return f.called("stop", run+"/"+id)
}

func (f *fakeSender) Compare(_ context.Context, b json.RawMessage, _ ItemSet) (any, error) {
	if f.slow != nil {
		<-f.slow
	}
	return f.called("compare", b)
}

func (f *fakeSender) Reload() (any, error) { return ReloadReport{Fingerprint: "f1"}, f.err }

// An analyzer runs only the reload.
func TestReloadCommand(t *testing.T) {
	st := store(t)
	ar, err := archive.Open(t.Context(), st, "default", 1)
	if err != nil {
		t.Fatal(err)
	}
	publishUp(t, st, "analyzer", "an-1", Details{Analyzer: &AnalyzerDetails{}})
	publishUp(t, st, "analyzer", "an-2", Details{Analyzer: &AnalyzerDetails{CommandsDisabled: true}})
	reg, _ := registry.NewRegistry(st, "default")
	c, _ := NewCommands(st, "default")
	r := &Runner{C: c, Ingestor: "an-1", Exec: &fakeSender{}, Only: []string{KindReload}, Poll: time.Millisecond}
	go r.Run(t.Context())
	m := &Remote{C: c, View: NewView(reg, ar, time.Millisecond), Poll: time.Millisecond}
	rep, err := m.Reload(t.Context(), "an-1")
	if err != nil || rep.Fingerprint != "f1" {
		t.Fatalf("%+v %v", rep, err)
	}
	if _, err := m.Do(t.Context(), "an-1", sendCmd("backend")); err == nil || !strings.Contains(err.Error(), `does not run "send"`) {
		t.Fatalf("a send in an analyzer: %v", err)
	}
	if _, err := m.Reload(t.Context(), "an-2"); err == nil || !strings.Contains(err.Error(), "cluster.commands.enabled") {
		t.Fatalf("an analyzer without commands: %v", err)
	}
}

func sendCmd(dest string) Command {
	return Command{Kind: KindSend, Send: &compose.SendRequest{Target: compose.Target{Destination: dest}}}
}

func TestRunnerRunsEachCommandOnce(t *testing.T) {
	st := store(t)
	c, err := NewCommands(st, "default")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	id, err := c.Submit(t.Context(), "ing-a", sendCmd("backend"), now)
	if err != nil {
		t.Fatal(err)
	}
	old, _ := c.Submit(t.Context(), "ing-a", sendCmd(""), now.Add(-3*CommandTTL))
	other, _ := c.Submit(t.Context(), "ing-b", sendCmd(""), now)
	f := &fakeSender{}
	r := &Runner{C: c, Ingestor: "ing-a", Exec: f}
	for range 2 {
		if err := r.Step(t.Context(), now); err != nil {
			t.Fatal(err)
		}
	}
	if f.n.Load() != 1 {
		t.Fatalf("%d sends, want 1 (the old command and the one of ing-b are not run)", f.n.Load())
	}
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	res, err := c.Wait(ctx, "ing-a", id, time.Millisecond)
	if err != nil || res.Result == nil || res.Result.Target != "backend" || res.Ingestor != "ing-a" {
		t.Fatalf("result %+v %v", res, err)
	}
	// Main removed its command; the ingestor removes its result later.
	if _, err := st.Head(t.Context(), "cmd/v1/default/ing-a/"+id+".json"); !errors.Is(err, objstore.ErrNotFound) {
		t.Errorf("command kept: %v", err)
	}
	if err := r.Step(t.Context(), now.Add(resultKeep+time.Minute)); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Head(t.Context(), "res/v1/default/ing-a/"+id+".json"); !errors.Is(err, objstore.ErrNotFound) {
		t.Errorf("result kept: %v", err)
	}
	short, cancel2 := context.WithTimeout(t.Context(), 20*time.Millisecond)
	defer cancel2()
	if _, err := c.Wait(short, "ing-b", other, time.Millisecond); err == nil {
		t.Error("a command with no runner has a result")
	}
	if _, err := c.Wait(short, "ing-a", old, time.Millisecond); err == nil {
		t.Error("an old command was run")
	}
	if _, err := c.Submit(t.Context(), "../x", sendCmd(""), now); err == nil {
		t.Error("a bad ingestor id was accepted")
	}
}

func TestRunnerReportsErrors(t *testing.T) {
	st := store(t)
	c, _ := NewCommands(st, "default")
	id, _ := c.Submit(t.Context(), "ing-a", sendCmd(""), time.Now())
	r := &Runner{C: c, Ingestor: "ing-a", Exec: &fakeSender{err: errors.New("unknown destination")}}
	if err := r.Step(t.Context(), time.Now()); err != nil {
		t.Fatal(err)
	}
	res, err := c.Wait(t.Context(), "ing-a", id, time.Millisecond)
	if err != nil || res.Error != "unknown destination" || res.Status != StatusFailed {
		t.Fatalf("result %+v %v", res, err)
	}
	// A command that cannot be read gets an error result.
	bad := strconv.FormatInt(time.Now().UnixNano(), 10) + "-bad"
	if _, err := st.Put(t.Context(), "cmd/v1/default/ing-a/"+bad+".json", []byte("{")); err != nil {
		t.Fatal(err)
	}
	if err := r.Step(t.Context(), time.Now()); err != nil {
		t.Fatal(err)
	}
	data, _, err := st.Get(t.Context(), "res/v1/default/ing-a/"+bad+".json", 1<<20)
	if err != nil || !strings.Contains(string(data), "cannot be read") || !strings.Contains(string(data), StatusRefused) {
		t.Fatalf("bad command result %s %v", data, err)
	}
}

// publishUp publishes a running instance until the test ends.
func publishUp(t *testing.T, st objstore.Store, role, id string, d Details) {
	t.Helper()
	b, err := json.Marshal(d)
	if err != nil {
		t.Fatal(err)
	}
	p, err := registry.NewPublisher(st, registry.Status{
		Tenant: "default", Instance: id, Role: role, Boot: "b1", Started: time.Now(), State: registry.StateReady,
		Live: true, Ready: true, Details: b,
	}, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = p.Close(context.Background()) })
	// Wait for the first write: a fixed sleep is too short under -race.
	reg, err := registry.NewRegistry(st, "default")
	if err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
		es, _, err := reg.Load(t.Context(), time.Now())
		if err == nil && slices.ContainsFunc(es, func(e registry.Entry) bool { return e.Instance == id }) {
			return
		}
	}
	t.Fatalf("the status of %s is not in the registry", id)
}

// Main sends through the running ingestor that has the destination.
func TestRemoteSend(t *testing.T) {
	st := store(t)
	ar, err := archive.Open(t.Context(), st, "default", 1)
	if err != nil {
		t.Fatal(err)
	}
	publishUp(t, st, "ingestor", "ing-a", Details{Ingestor: &IngestorDetails{Destinations: []Destination{{Name: "a"}}}})
	publishUp(t, st, "ingestor", "ing-b", Details{Ingestor: &IngestorDetails{Destinations: []Destination{{Name: "b"}}}})
	reg, _ := registry.NewRegistry(st, "default")
	c, _ := NewCommands(st, "default")
	m := &Remote{C: c, View: NewView(reg, ar, time.Millisecond), Poll: time.Millisecond}
	runners := map[string]*Runner{}
	for _, id := range []string{"ing-a", "ing-b"} {
		runners[id] = &Runner{C: c, Ingestor: id, Exec: &fakeSender{}, Poll: time.Millisecond}
		ctx, cancel := context.WithCancel(t.Context())
		t.Cleanup(cancel)
		go runners[id].Run(ctx)
	}
	res, err := m.Send(t.Context(), compose.SendRequest{Target: compose.Target{Destination: "b"}})
	if err != nil || res.Target != "b via ingestor ing-b" {
		t.Fatalf("result %+v %v", res, err)
	}
	if got := m.Results(); len(got) != 1 || got[0] != res {
		t.Errorf("results %+v", got)
	}
	if _, err := m.Send(t.Context(), compose.SendRequest{Target: compose.Target{Destination: "nope"}}); err == nil ||
		!errors.Is(err, forwarder.ErrNotFound) {
		t.Errorf("unknown destination: %v", err)
	}
	if _, err := m.Send(t.Context(), compose.SendRequest{Route: "proxy"}); err != nil {
		t.Errorf("proxy route: %v", err)
	}
}

// Main sends to a boot that runs for the settle time first: a boot that
// just started (it can flap) gets the command only when no settled boot
// has the destination.
func TestPickSettledIngestor(t *testing.T) {
	now := time.Now()
	ing := func(id string, started time.Time, dests ...string) Instance {
		d := &IngestorDetails{}
		for _, n := range dests {
			d.Destinations = append(d.Destinations, Destination{Name: n})
		}
		e := registry.Entry{Health: registry.HealthUp}
		e.Instance, e.Started = id, started
		return Instance{Entry: e, Details: &Details{Ingestor: d}}
	}
	snap := &Snapshot{Instances: []Instance{
		ing("fresh", now.Add(-time.Second), "a", "b"),
		ing("old", now.Add(-time.Hour), "a"),
	}}
	settled := now.Add(-time.Minute)
	req := func(dest string) compose.SendRequest {
		var r compose.SendRequest
		r.Target.Destination = dest
		return r
	}
	for dest, want := range map[string]string{"a": "old", "b": "fresh"} {
		if got, err := pickIngestor(snap, req(dest), settled); err != nil || got != want {
			t.Errorf("%s: %s %v, want %s", dest, got, err, want)
		}
	}
	if _, err := pickIngestor(snap, req("c"), settled); err == nil {
		t.Error("no ingestor has c")
	}
	// An ingestor with commands off gets no command.
	snap.Instances[1].Details.Ingestor.CommandsDisabled = true
	if got, err := pickIngestor(snap, req("a"), settled); err != nil || got != "fresh" {
		t.Errorf("a with old off: %s %v, want fresh", got, err)
	}
	snap.Instances[0].Details.Ingestor.CommandsDisabled = true
	if _, err := pickIngestor(snap, req("a"), settled); err == nil || !strings.Contains(err.Error(), "cluster.commands.enabled") {
		t.Errorf("all off: %v", err)
	}
	if !snap.commandsOff("old") || snap.commandsOff("gone") {
		t.Error("commandsOff")
	}
}

// A storage that fails for a moment, or loses the answer of a write, does
// not lose a command and does not run it two times.
func TestCommandStorageTrouble(t *testing.T) {
	now := time.Now()
	once := func(op, part string) func(string, string) error {
		var n atomic.Int32
		return func(o, key string) error {
			if o == op && strings.HasPrefix(key, part) && n.Add(1) == 1 {
				return objstoretest.ErrInjected
			}
			return nil
		}
	}
	for name, set := range map[string]func(*objstoretest.Faulty){
		"submit fails":       func(f *objstoretest.Faulty) { f.SetFail(once("create", "cmd/")) },
		"submit answer lost": func(f *objstoretest.Faulty) { f.SetLose(once("create", "cmd/")) },
		"command read fails": func(f *objstoretest.Faulty) { f.SetFail(once("get", "cmd/")) },
		"claim fails":        func(f *objstoretest.Faulty) { f.SetFail(once("create", "res/")) },
		"claim answer lost":  func(f *objstoretest.Faulty) { f.SetLose(once("create", "res/")) },
	} {
		t.Run(name, func(t *testing.T) {
			st := &objstoretest.Faulty{Store: store(t)}
			set(st)
			c, _ := NewCommands(st, "default")
			id, err := c.Submit(t.Context(), "ing-a", sendCmd("a"), now)
			if err != nil {
				t.Fatal(err)
			}
			f := &fakeSender{}
			r := &Runner{C: c, Ingestor: "ing-a", Boot: "b1", Exec: f}
			for range 3 {
				if err := r.Step(t.Context(), now); err != nil {
					t.Fatal(err)
				}
			}
			st.SetFail(once("get", "res/")) // one read of Main fails too
			res, err := c.Wait(t.Context(), "ing-a", id, time.Millisecond)
			if err != nil || res.Status != StatusOK || f.n.Load() != 1 {
				t.Errorf("%+v, %v, %d runs", res, err, f.n.Load())
			}
		})
	}
}

// A command that ends when the ingestor stops still gets its result and
// its audit record.
func TestCommandResultAtStop(t *testing.T) {
	c, _ := NewCommands(store(t), "default")
	now := time.Now()
	id, err := c.Submit(t.Context(), "ing-a", sendCmd("a"), now)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	r := &Runner{C: c, Ingestor: "ing-a", Exec: stopSender{&fakeSender{err: context.Canceled}, cancel}}
	_ = r.Step(ctx, now)
	res, err := c.Result(t.Context(), "ing-a", id)
	if err != nil || res.Status != StatusFailed {
		t.Errorf("%+v %v, want failed", res, err)
	}
	if a, err := c.Audit(t.Context(), []string{"ing-a"}, 10); err != nil || len(a) != 1 {
		t.Errorf("audit %v %v", a, err)
	}
}

// stopSender stops the ingestor during a send.
type stopSender struct {
	*fakeSender
	stop context.CancelFunc
}

func (s stopSender) Send(ctx context.Context, req compose.SendRequest) (*compose.Result, error) {
	s.stop()
	return s.fakeSender.Send(ctx, req)
}

// A command runs once: also when Main writes it again, or a new boot of
// the ingestor reads it (the result is the claim).
func TestCommandRunsOnce(t *testing.T) {
	st := store(t)
	c, _ := NewCommands(st, "default")
	now := time.Now()
	cmd := sendCmd("a")
	cmd.ID = newID(now)
	for range 2 {
		if _, err := c.Submit(t.Context(), "ing-a", cmd, now); err != nil {
			t.Fatal(err)
		}
	}
	f := &fakeSender{}
	for range 2 { // two boots: each has an empty memory
		r := &Runner{C: c, Ingestor: "ing-a", Exec: f}
		if err := r.Step(t.Context(), now); err != nil {
			t.Fatal(err)
		}
	}
	if f.n.Load() != 1 {
		t.Fatalf("%d runs, want 1", f.n.Load())
	}
}

// The ingestor refuses unknown kinds and expired commands, writes an
// audit record for each command, and removes old records.
func TestCommandLimitsAndAudit(t *testing.T) {
	st := store(t)
	c, _ := NewCommands(st, "default")
	now := time.Now()
	if _, err := c.Submit(t.Context(), "ing-a", Command{Kind: "exec"}, now); err == nil {
		t.Error("Main wrote an unknown kind")
	}
	if _, err := c.Submit(t.Context(), "ing-a", Command{Kind: KindDestinationTest}, now); err == nil {
		t.Error("Main wrote a test with no destination")
	}
	// A record of an unknown kind from the storage is refused.
	id := newID(now)
	raw, err := json.Marshal(Command{Version: CommandVersion, ID: id, Kind: "exec", Created: now, Expires: now.Add(time.Minute)})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.Put(t.Context(), "cmd/v1/default/ing-a/"+id+".json", raw); err != nil {
		t.Fatal(err)
	}
	expired, _ := c.Submit(t.Context(), "ing-a", sendCmd("a"), now.Add(-CommandTTL-time.Second))
	ctx := auth.WithUser(t.Context(), &auth.User{Name: "evgeni", Method: "basic"})
	cmd := Command{Kind: KindDestinationTest, Destination: "a", Actor: Actor(ctx)}
	test, _ := c.Submit(t.Context(), "ing-a", cmd, now)
	f := &fakeSender{}
	r := &Runner{C: c, Ingestor: "ing-a", Exec: f}
	if err := r.Step(t.Context(), now); err != nil {
		t.Fatal(err)
	}
	for want, id := range map[string]string{StatusRefused: id, StatusExpired: expired, StatusOK: test} {
		res, err := c.Result(t.Context(), "ing-a", id)
		if err != nil || res.Status != want {
			t.Errorf("%s: %+v %v", want, res, err)
		}
	}
	if f.n.Load() != 1 {
		t.Errorf("%d runs, want 1", f.n.Load())
	}
	recs, err := c.Audit(t.Context(), []string{"ing-a"}, 10)
	if err != nil || len(recs) != 3 {
		t.Fatalf("audit %+v %v", recs, err)
	}
	for _, a := range recs {
		if a.ID == test && (a.Actor != "basic:evgeni" || a.Target != "a" || a.Kind != KindDestinationTest) {
			t.Errorf("audit of the test %+v", a)
		}
	}
	// After the keep times, the sweep removes the records.
	if err := r.Step(t.Context(), now.Add(AuditKeep+time.Hour)); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{"cmd/v1/", "res/v1/", "audit/v1/"} {
		if objs, _ := st.List(t.Context(), p, "", 10); len(objs) != 0 {
			t.Errorf("%s kept %d records", p, len(objs))
		}
	}
}

// Main runs a destination test on the ingestor that has the destination.
func TestRemoteDestination(t *testing.T) {
	st := store(t)
	ar, err := archive.Open(t.Context(), st, "default", 1)
	if err != nil {
		t.Fatal(err)
	}
	publishUp(t, st, "ingestor", "ing-a", Details{Ingestor: &IngestorDetails{Destinations: []Destination{{Name: "a"}}}})
	reg, _ := registry.NewRegistry(st, "default")
	c, _ := NewCommands(st, "default")
	m := &Remote{C: c, View: NewView(reg, ar, time.Millisecond), Poll: time.Millisecond}
	r := &Runner{C: c, Ingestor: "ing-a", Exec: &fakeSender{}, Poll: time.Millisecond}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	go r.Run(ctx)
	ing, rep, err := m.Destination(t.Context(), KindDestinationBatches, "", "a")
	if err != nil || ing != "ing-a" || !strings.Contains(string(rep), `"batches":["a"]`) {
		t.Fatalf("%s %s %v", ing, rep, err)
	}
	if _, _, err := m.Destination(t.Context(), KindDestinationTest, "", "nope"); err == nil {
		t.Error("no ingestor has nope")
	}
	// The error of the ingestor keeps its text, and tells why and where.
	_, err = m.Do(t.Context(), "ing-a", Command{Kind: KindRunStop, Run: RunLoads, RunID: "none"})
	ce, ok := errors.AsType[*CommandError](err)
	if !ok || *ce != (CommandError{Instance: "ing-a", Status: StatusFailed, Reason: ReasonNotFound, Msg: "load run not found"}) ||
		err.Error() != "load run not found" {
		t.Errorf("error %#v", err)
	}
}

// A slow compare does not hold up the other commands.
func TestCompareRunsBeside(t *testing.T) {
	c, _ := NewCommands(store(t), "default")
	f := &fakeSender{slow: make(chan struct{})}
	r := &Runner{C: c, Ingestor: "ing-a", Exec: f}
	now := time.Now()
	slow, err := c.Submit(t.Context(), "ing-a", Command{
		Kind: KindCompare, Spec: json.RawMessage(`{}`), Items: &ItemSet{Records: []json.RawMessage{json.RawMessage(`{}`)}},
	}, now)
	if err != nil {
		t.Fatal(err)
	}
	quick, err := c.Submit(t.Context(), "ing-a", sendCmd("a"), now.Add(time.Millisecond))
	if err != nil {
		t.Fatal(err)
	}
	if err := r.Step(t.Context(), now); err != nil {
		t.Fatal(err)
	}
	for id, want := range map[string]string{slow: StatusRunning, quick: StatusOK} {
		if res, err := c.Result(t.Context(), "ing-a", id); err != nil || res.Status != want {
			t.Errorf("%s: %+v %v, want %s", res.Kind, res, err, want)
		}
	}
	close(f.slow)
	if res, err := c.Wait(t.Context(), "ing-a", slow, time.Millisecond); err != nil || res.Status != StatusOK {
		t.Errorf("the compare: %+v %v", res, err)
	}
	r.beside.Wait()
}

// Each run kind calls its own function of the ingestor, with the spec of
// the user.
func TestRunKinds(t *testing.T) {
	st := store(t)
	c, _ := NewCommands(st, "default")
	now := time.Now()
	items := &ItemSet{Signal: "traces", Records: []json.RawMessage{json.RawMessage(`{}`)}}
	ids := map[string]string{}
	for kind, cmd := range map[string]Command{
		KindLoadStart:   {Kind: KindLoadStart, Spec: json.RawMessage(`{"rate":1}`)},
		KindReplayStart: {Kind: KindReplayStart, Spec: json.RawMessage(`{"capture":"c","from":"2026-01-01T00:00:00Z"}`), Items: items},
		KindCompare:     {Kind: KindCompare, Spec: json.RawMessage(`{"capture":"c"}`), Items: items},
		KindRunStop:     {Kind: KindRunStop, Run: RunLoads, RunID: "7"},
	} {
		id, err := c.Submit(t.Context(), "ing-a", cmd, now)
		if err != nil {
			t.Fatal(kind, err)
		}
		ids[kind] = id
	}
	for _, bad := range []Command{
		{Kind: KindReplayStart, Spec: json.RawMessage(`{}`)},
		{Kind: KindLoadStart},
		{Kind: KindRunStop, Run: "jobs", RunID: "1"},
		{Kind: KindRunStop, Run: RunLoads, RunID: "../x"},
	} {
		if _, err := c.Submit(t.Context(), "ing-a", bad, now); err == nil {
			t.Errorf("accepted %+v", bad)
		}
	}
	r := &Runner{C: c, Ingestor: "ing-a", Exec: &fakeSender{}}
	if err := r.Step(t.Context(), now); err != nil {
		t.Fatal(err)
	}
	r.beside.Wait()
	for kind, want := range map[string]string{
		KindLoadStart:   `"call":"load"`,
		KindReplayStart: `"body":{"capture":"c","from":"2026-01-01T00:00:00Z"},"call":"replay"`,
		KindCompare:     `"body":{"capture":"c"},"call":"compare"`,
		KindRunStop:     `"body":"loads/7","call":"stop"`,
	} {
		res, err := c.Result(t.Context(), "ing-a", ids[kind])
		if err != nil || res.Status != StatusOK || !strings.Contains(string(res.Report), want) {
			t.Errorf("%s: %+v %s %v", kind, res, res.Report, err)
		}
	}
}
