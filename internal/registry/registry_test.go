package registry

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/eenchev/otel-swissknife/internal/objstore"
	"github.com/eenchev/otel-swissknife/internal/objstore/objstoretest"
)

var ctx = context.Background()

func status(role, instance, boot string) Status {
	return Status{
		Tenant: "default", Role: role, Instance: instance, Boot: boot, AppVersion: "0.1.9",
		Started: time.Now().UTC(), Live: true, Ready: true, State: StateReady,
		SelfMetrics: map[string]bool{"core": true, "runtime": false},
	}
}

func forEach(t *testing.T, test func(t *testing.T, st *objstoretest.Faulty)) {
	t.Helper()
	for name, open := range objstoretest.Backends(t) {
		t.Run(name, func(t *testing.T) { test(t, &objstoretest.Faulty{Store: open()}) })
	}
}

func waitWrites(t *testing.T, p *Publisher, n int64) {
	t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	for time.Now().Before(deadline) {
		p.mu.Lock()
		w := p.Stats.Writes
		p.mu.Unlock()
		if w >= n {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("fewer than %d writes", n)
}

// Each process writes its own key; Main rebuilds the registry from the
// store alone and judges the health of each instance.
func TestPublishAndLoad(t *testing.T) {
	forEach(t, func(t *testing.T, st *objstoretest.Faulty) {
		t.Helper()
		ing, err := NewPublisher(st, status(RoleIngestor, "ing-a", "b1"), 20*time.Millisecond)
		if err != nil {
			t.Fatal(err)
		}
		ana, _ := NewPublisher(st, status(RoleAnalyzer, "ana-x", "b1"), 20*time.Millisecond)
		details, err := json.Marshal(map[string]any{
			"receivers": []any{map[string]any{"kind": "grpc", "token": "s3cr3t"}},
			"password":  "x", "accepted": 10,
		})
		if err != nil {
			t.Fatal(err)
		}
		s := status(RoleIngestor, "other", "other")
		s.Details, s.AppVersion = details, ""
		ing.Update(s)
		waitWrites(t, ing, 2)
		waitWrites(t, ana, 1)
		reg, _ := NewRegistry(st, "default")
		es, bad, err := reg.Load(ctx, time.Now())
		if err != nil || len(bad) != 0 || len(es) != 2 {
			t.Fatalf("load: %+v %v %v", es, bad, err)
		}
		e := es[1]
		if e.Role != RoleIngestor || e.Instance != "ing-a" || e.Boot != "b1" || e.Health != HealthUp ||
			e.AppVersion != "0.1.9" {
			t.Fatalf("ingestor entry %+v (identity must stay)", e)
		}
		if d := string(e.Details); strings.Contains(d, "s3cr3t") || strings.Contains(d, "password") ||
			!strings.Contains(d, `"accepted":10`) {
			t.Fatalf("details not scrubbed: %s", d)
		}
		// The heartbeat stops: stale, then offline.
		_ = ana.Close(ctx)
		if err := ing.Close(ctx); err != nil {
			t.Fatal(err)
		}
		es, _, _ = reg.Load(ctx, time.Now())
		for _, e := range es {
			if e.Health != HealthOffline || e.State != StateStopped {
				t.Fatalf("after close: %+v", e)
			}
		}
	})
}

func TestHealth(t *testing.T) {
	forEach(t, func(t *testing.T, st *objstoretest.Faulty) {
		t.Helper()
		p, _ := NewPublisher(st, status(RoleMain, "main-1", "b1"), time.Minute)
		waitWrites(t, p, 1)
		reg, _ := NewRegistry(st, "default")
		for after, want := range map[time.Duration]Health{
			time.Minute: HealthUp, 5 * time.Minute: HealthStale, 20 * time.Minute: HealthOffline,
		} {
			es, _, _ := reg.Load(ctx, time.Now().Add(after))
			if len(es) != 1 || es[0].Health != want {
				t.Errorf("after %s: %+v, want %s", after, es, want)
			}
		}
		es, _, _ := reg.Load(ctx, time.Now().Add(time.Hour))
		if n, err := reg.Prune(ctx, es, 30*time.Minute); err != nil || n != 1 {
			t.Fatalf("prune: %d %v", n, err)
		}
		if es, _, _ := reg.Load(ctx, time.Now()); len(es) != 0 {
			t.Fatalf("after prune: %+v", es)
		}
		p.quitOnly()
	})
}

// quitOnly stops the loop without the last write.
func (p *Publisher) quitOnly() { close(p.quit); <-p.done }

// A failing store never blocks Update, and the publisher recovers.
func TestStoreFailure(t *testing.T) {
	forEach(t, func(t *testing.T, st *objstoretest.Faulty) {
		t.Helper()
		st.SetFail(func(string, string) error { return objstoretest.ErrInjected })
		start := time.Now() // before the first write
		p, _ := NewPublisher(st, status(RoleAnalyzer, "ana-x", "b1"), 20*time.Millisecond)
		for range 10000 {
			p.Update(status(RoleAnalyzer, "ana-x", "b1"))
		}
		if time.Since(start) > 10*time.Second {
			t.Fatal("Update blocks")
		}
		time.Sleep(50 * time.Millisecond)
		p.mu.Lock()
		fails := p.Stats.Failures
		p.mu.Unlock()
		// One write at the start, then one after each backoff of 20 ms.
		if most := int64(time.Since(start)/(20*time.Millisecond)) + 1; fails == 0 || fails > most {
			t.Fatalf("%d failures, want 1 to %d: no bounded backoff", fails, most)
		}
		st.SetFail(nil)
		waitWrites(t, p, 1)
		p.quitOnly()
	})
}

// A snapshot in the key of another process, a bad schema version or an
// oversized one is refused.
func TestLoadRefuses(t *testing.T) {
	forEach(t, func(t *testing.T, st *objstoretest.Faulty) {
		t.Helper()
		s := status(RoleIngestor, "ing-a", "b1")
		s.Version = Version
		data, err := json.Marshal(s)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = st.Put(ctx, key("default", RoleIngestor, "ing-b", "b1"), data)
		s.Version = 99
		data, err = json.Marshal(s)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = st.Put(ctx, key("default", RoleIngestor, "ing-a", "b1"), data)
		_, _ = st.Put(ctx, key("default", RoleAnalyzer, "x", "y"), []byte("{"))
		reg, _ := NewRegistry(st, "default")
		es, bad, err := reg.Load(ctx, time.Now())
		if err != nil || len(es) != 0 || len(bad) != 3 {
			t.Fatalf("load: %+v %v %v", es, bad, err)
		}
		if _, err := NewPublisher(st, status("boss", "a", "b"), time.Second); err == nil {
			t.Fatal("unknown role accepted")
		}
		if _, err := NewPublisher(st, status(RoleMain, "../a", "b"), time.Second); err == nil {
			t.Fatal("bad instance id accepted")
		}
		if _, err := NewRegistry(st, "a/b"); err == nil {
			t.Fatal("bad tenant accepted")
		}
		big := status(RoleMain, "m", "b")
		big.Version = Version
		big.Details = json.RawMessage(`{"x":"` + strings.Repeat("a", MaxSnapshot) + `"}`)
		out, err := encode(big)
		if err != nil || len(out) > MaxSnapshot || !strings.Contains(string(out), "status details over") {
			t.Fatalf("oversized: %d bytes %v", len(out), err)
		}
		if _, err := Scrub(json.RawMessage("{")); err == nil {
			t.Fatal("bad details accepted")
		}
	})
}

// Two boots of one instance: the older is marked.
func TestOlderBoots(t *testing.T) {
	forEach(t, func(t *testing.T, st *objstoretest.Faulty) {
		t.Helper()
		for i, boot := range []string{"b1", "b2"} {
			s := status(RoleIngestor, "ing-a", boot)
			s.Version, s.Updated, s.Interval = Version, time.Now(), time.Minute
			s.Started = time.Now().Add(time.Duration(i) * time.Second)
			data, err := json.Marshal(s)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := st.Put(ctx, key("default", RoleIngestor, "ing-a", boot), data); err != nil {
				t.Fatal(err)
			}
		}
		reg, _ := NewRegistry(st, "default")
		es, _, _ := reg.Load(ctx, time.Now())
		if len(es) != 2 || es[0].Boot != "b2" || es[0].Older || !es[1].Older {
			t.Fatalf("entries %+v", es)
		}
		if _, _, err := reg.Load(ctx, time.Now()); errors.Is(err, objstore.ErrNotFound) {
			t.Fatal(err)
		}
	})
}
