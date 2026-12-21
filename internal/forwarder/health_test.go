package forwarder

import (
	"sync"
	"testing"

	"github.com/eenchev/otel-swissknife/internal/config"
	"github.com/eenchev/otel-swissknife/internal/flow"
)

// Rejected items make a destination failing; a warning does not.
func TestPartialSuccessHealth(t *testing.T) {
	for want, rejected := range map[string]int64{"ok": 0, "failing": 2} {
		d := batchDest(t, config.Batch{})
		d.record(payload(t, 3, false, nil), Outcome{
			ErrorMessage: "slow down", Result: flow.Result{State: flow.StatePartial, Rejected: rejected},
		})
		if st := d.status(); st.Health != want || st.LastError != "partial success: slow down" {
			t.Errorf("rejected %d: health %q, error %q", rejected, st.Health, st.LastError)
		}
		d.stop()
	}
}

// Run with -race: the status of an update is read under the lock.
func TestUpdateWhileSwitching(t *testing.T) {
	cfg := config.Destination{Name: "hole", Type: config.TypeBlackhole}
	m, err := NewManager("async", []config.Destination{cfg})
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	var wg sync.WaitGroup
	for i := range 20 {
		wg.Go(func() { _ = m.SetDisabled("hole", i%2 == 0) })
		wg.Go(func() { _, _ = m.Update("hole", cfg) })
	}
	wg.Wait()
}
