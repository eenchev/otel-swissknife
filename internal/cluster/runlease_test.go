package cluster

import (
	"strings"
	"testing"
	"time"
)

// An endless replay runs as long as Main renews the lease, also with a
// lease in the past of another clock.
func TestRunLease(t *testing.T) {
	c, err := NewCommands(store(t), "default")
	if err != nil {
		t.Fatal(err)
	}
	f := &fakeSender{endless: true}
	r := &Runner{C: c, Ingestor: "ing-a", Exec: f, LeaseTTL: RunLease(time.Second)}
	now := time.Now()
	step := func(renew bool) {
		t.Helper()
		now = now.Add(MinRunLease / 2)
		if renew {
			if err := c.RenewRuns(t.Context(), now.Add(-time.Hour)); err != nil {
				t.Fatal(err)
			}
		}
		if err := r.Step(t.Context(), now); err != nil {
			t.Fatal(err)
		}
	}
	for range 5 {
		step(true)
	}
	if !f.endless {
		t.Fatalf("stopped with a renewed lease: %s", f.why)
	}
	step(false)
	step(false)
	if !f.endless {
		t.Fatal("stopped before the lease ended")
	}
	step(false)
	if f.endless || !strings.Contains(f.why, "did not renew") {
		t.Fatalf("the replay runs without a lease: %q", f.why)
	}
	// The next replay gets the full time again.
	step(false)
	f.endless = true
	step(false)
	step(false)
	if !f.endless {
		t.Fatal("a new replay got the old lease")
	}
}
