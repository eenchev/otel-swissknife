package duplicates

import (
	"testing"
	"time"

	"github.com/eenchev/otel-swissknife/internal/config"
	"github.com/eenchev/otel-swissknife/internal/model"
	"github.com/eenchev/otel-swissknife/internal/testutil"
)

// The detectors of the partitions of one analyzer find the copies that went
// to another partition.
func TestShareWindow(t *testing.T) {
	all, a, b := New(), New(), New()
	a.ShareWindow(all)
	b.ShareWindow(all)
	req := testutil.Traces("api", span(1), span(2))
	dups := func(d *Detector) uint64 {
		if s := find(d.Report(""), model.Traces, "api"); s != nil {
			return s.Duplicates
		}
		return 0
	}
	feed(a, req, base)
	feed(b, req, base.Add(time.Second))
	if dups(a) != 0 || dups(b) != 2 {
		t.Errorf("duplicates: %d and %d, want 0 and 2", dups(a), dups(b))
	}
	if ra, rb := a.Report("").Remembered, b.Report("").Remembered; ra != 2 || rb != 0 {
		t.Errorf("remembered: %d and %d, want 2 and 0", ra, rb)
	}

	// The analyzer gives the partition of a back and gets it again: its
	// events, read a second time, are no duplicates. The keys of b stay.
	feed(b, testutil.Traces("api", span(3)), base)
	a.Forget()
	a = New()
	a.ShareWindow(all)
	feed(a, req, base)
	if dups(a) != 0 {
		t.Errorf("%d duplicates after the partition came back", dups(a))
	}
	feed(a, testutil.Traces("api", span(3)), base)
	if dups(a) != 1 {
		t.Errorf("%d duplicates of the other partition, want 1", dups(a))
	}
}

// The cap is for all detectors of the window together.
func TestShareWindowCap(t *testing.T) {
	a, b := New(), New()
	b.ShareWindow(a)
	for _, d := range []*Detector{a, b} {
		if err := d.SetSettings(config.Duplicates{Window: config.Duration(time.Hour), MaxItems: 2}); err != nil {
			t.Fatal(err)
		}
	}
	feed(a, testutil.Traces("api", span(1), span(2)), base)
	feed(b, testutil.Traces("api", span(3)), base)
	ra, rb := a.Report(""), b.Report("")
	if ra.Remembered != 1 || rb.Remembered != 1 || rb.Forgotten != 1 {
		t.Errorf("a remembers %d, b %d and forgot %d", ra.Remembered, rb.Remembered, rb.Forgotten)
	}
}
