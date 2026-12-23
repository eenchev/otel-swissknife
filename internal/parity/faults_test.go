package parity

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
)

// leadsNow asks one replica, also a paused one that does not answer.
func leadsNow(ctx context.Context, p *process) bool {
	ctx, cancel := context.WithTimeout(ctx, 100*time.Millisecond)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, p.url+"/leaderz", http.NoBody)
	if err != nil {
		return false
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return false
	}
	resp.Body.Close()
	return resp.StatusCode == http.StatusOK
}

// watchLeaders looks for two leaders at the same time until ctx ends: a
// replica that leads before and after the other one leads.
func watchLeaders(ctx context.Context, a, b *process) (split *atomic.Int32, done <-chan struct{}) {
	split = &atomic.Int32{}
	end := make(chan struct{})
	go func() {
		defer close(end)
		for ctx.Err() == nil {
			if leadsNow(ctx, a) && leadsNow(ctx, b) && leadsNow(ctx, a) {
				split.Add(1)
			}
			time.Sleep(5 * time.Millisecond)
		}
	}()
	return split, end
}

// traffic sends one span each 50 ms until ctx ends. accepted counts the
// spans that the ingestor took, refused the other ones.
type traffic struct {
	accepted, refused atomic.Int32
	done              chan struct{}
}

func (d *deployment) traffic(ctx context.Context) *traffic {
	f := &traffic{done: make(chan struct{})}
	go func() {
		defer close(f.done)
		for i := 0; ctx.Err() == nil; i++ {
			//nolint:contextcheck // it ends with the test
			if d.send(traces(byte(i%250+1), fmt.Sprintf("span-%d", i))) == http.StatusOK {
				f.accepted.Add(1)
			} else {
				f.refused.Add(1)
			}
			time.Sleep(50 * time.Millisecond)
		}
	}()
	return f
}

// setAttributes publishes cluster-wide settings through p.
func (d *deployment) setAttributes(p *process, name string) (code int, body string) {
	c, b := request(d.t, http.MethodPut, p.url+"/api/v1/settings", m{"service_attributes": []string{name}})
	return c, string(b)
}

// attributes are the cluster-wide settings as p shows them.
func (d *deployment) attributes(p *process) string {
	_, body := d.status(p, "/api/v1/settings")
	return body
}

// Two replicas of Main with an ingestor and an analyzer under traffic. The
// leader is killed, paused and cut off from the storage, then the storage
// fails for all. There is never more than one leader, an old leader cannot
// change anything, and no accepted span is lost.
func TestMainFaults(t *testing.T) {
	if testing.Short() || raceEnabled {
		t.Skip("runs the real binary: not with -short, and the race detector does not see it")
	}
	t.Parallel()
	d := &deployment{t: t, backend: newBackend(t)}
	store := filepath.Join(d.shared(), "store")
	if err := os.MkdirAll(store, 0o700); err != nil {
		t.Fatal(err)
	}
	// Each replica has its own path to the storage, which can break alone.
	way := func(id string) string {
		link := filepath.Join(d.shared(), id)
		if err := os.MkdirAll(filepath.Dir(link), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(store, link); err != nil {
			t.Fatal(err)
		}
		return link
	}
	mains := map[string]*process{"main-a": d.replica("main-a", way("main-a")), "main-b": d.replica("main-b", way("main-b"))}
	// roles returns the replica that leads and the other one.
	roles := func() (leader, standby string) {
		d.wait("a leader", func() bool {
			for id, p := range mains {
				if leadsNow(t.Context(), p) {
					leader, standby = id, map[string]string{"main-a": "main-b", "main-b": "main-a"}[id]
				}
			}
			return leader != ""
		})
		return leader, standby
	}
	takeover := func(why, id string) {
		t.Helper()
		start := time.Now()
		d.wait(id+" to lead: "+why, func() bool { return leadsNow(t.Context(), mains[id]) })
		took := time.Since(start)
		t.Logf("%s: takeover after %s", why, took)
		if took > 6*time.Second { // 2.1 s, one look, and the start of Main
			t.Errorf("%s: the takeover took %s", why, took)
		}
	}
	otlp := d.worker("ingestor", "ing-1", store, true)
	d.worker("analyzer", "an-1", store, false)
	d.otlp = otlp

	ctx, stop := context.WithCancel(t.Context())
	defer stop()
	split, watched := watchLeaders(ctx, mains["main-a"], mains["main-b"])
	flow := d.traffic(ctx)
	works := func(why string) {
		t.Helper()
		before := flow.accepted.Load()
		d.wait("traffic "+why, func() bool { return flow.accepted.Load() >= before+10 })
		if n := flow.refused.Load(); n > 0 {
			t.Errorf("%s: the ingestor refused %d requests", why, n)
		}
	}
	works("at the start")

	// Killed.
	old, next := roles()
	if err := mains[old].cmd.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	takeover("killed leader", next)
	_ = mains[old].cmd.Wait()
	d.start(mains[old])
	works("after a killed leader")

	// Paused. It wakes up with a request that came while it slept.
	old, next = roles()
	d.wait("the ingestor for the settings", func() bool {
		code, _ := d.setAttributes(mains[old], "before")
		return code == http.StatusOK
	})
	if err := mains[old].cmd.Process.Signal(syscall.SIGSTOP); err != nil {
		t.Fatal(err)
	}
	type answer struct {
		code int
		body string
	}
	late := make(chan answer, 1)
	go func() {
		code, body := d.setAttributes(mains[old], "late")
		late <- answer{code, body}
	}()
	takeover("paused leader", next)
	if err := mains[old].cmd.Process.Signal(syscall.SIGCONT); err != nil {
		t.Fatal(err)
	}
	// It gets the answer of the standby or of the storage, or no answer when
	// the server stops first: only a success is wrong.
	if got := <-late; got.code == http.StatusOK {
		t.Errorf("the old leader answered %d %s", got.code, got.body)
	}
	if s := d.attributes(mains[next]); !strings.Contains(s, "before") || strings.Contains(s, "late") {
		t.Errorf("the settings after the late change: %s", s)
	}
	works("after a paused leader")

	// Cut off: only the leader loses the storage.
	old, next = roles()
	link := filepath.Join(d.shared(), old)
	if err := os.Rename(link, link+".away"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(link, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	takeover("leader without storage", next)
	if code, _ := d.status(mains[old], "/"); code != http.StatusTeapot {
		t.Errorf("the leader without storage answers %d", code)
	}
	if err := os.Rename(link+".away", link); err != nil { // replaces the file
		t.Fatal(err)
	}
	works("after a leader without storage")
	if now, _ := roles(); now != next {
		t.Errorf("the leader changed back to %s", now)
	}

	// The storage fails for all processes, longer than the lease.
	restore := breakStore(t, store)
	d.wait("no leader", func() bool { return !leadsNow(t.Context(), mains["main-a"]) && !leadsNow(t.Context(), mains["main-b"]) })
	time.Sleep(3 * time.Second)
	restore()
	start := time.Now()
	roles()
	t.Logf("storage outage: a leader %s after its end", time.Since(start))
	before := flow.accepted.Load()
	d.wait("traffic after the outage", func() bool { return flow.accepted.Load() >= before+10 })

	stop()
	<-watched
	<-flow.done
	if n := split.Load(); n > 0 {
		t.Errorf("two leaders at the same time, seen %d times", n)
	}
	last, _ := roles()
	d.api = mains[last].url
	want := int(flow.accepted.Load())
	got := map[string]bool{}
	d.wait(fmt.Sprintf("the %d accepted spans in the capture", want), func() bool {
		clear(got)
		var page struct {
			Items []item `json:"items"`
		}
		d.get("/captures/all/items?limit=1000", &page)
		for _, it := range page.Items {
			got[it.Name] = true
		}
		return len(got) >= want
	})
	t.Logf("%d spans accepted, %d refused in the outage, %d captured", want, flow.refused.Load(), len(got))
}

// worker starts an ingestor or an analyzer on store, and returns the URL of
// its OTLP receiver.
func (d *deployment) worker(role, id, store string, receives bool) string {
	d.t.Helper()
	ops, otlp := freeAddr(d.t), freeAddr(d.t)
	c := fmt.Sprintf(`
role: %s
shared_storage: {type: file, dir: %q, partitions: 2}
cluster: {status_interval: 1s, settle_time: 1s, commands: {poll_interval: 100ms}}
storage: {data_dir: %q}
instance_id: %s
telemetry: {metrics: {prometheus: {listen: %q}}}
`, role, store, d.t.TempDir(), id, ops)
	if receives {
		c += fmt.Sprintf(pipelineConfig, otlp, d.backend.url)
	} else {
		c += "analyzer: {checkpoint_interval: 200ms, poll_interval: 100ms}\n"
	}
	d.run(id, "http://"+ops, c)
	return "http://" + otlp
}
