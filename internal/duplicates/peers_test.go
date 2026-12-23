package duplicates

import (
	"strings"
	"testing"
	"time"

	"github.com/eenchev/otel-swissknife/internal/config"
	"github.com/eenchev/otel-swissknife/internal/model"
	"github.com/eenchev/otel-swissknife/internal/testutil"
)

// process is an analyzer with one partition.
func process(partition int) *Detector {
	d := New()
	d.Exchange()
	d.SetPartition(partition)
	return d
}

func copies(d *Detector) uint64 {
	n := uint64(0)
	for _, s := range d.Report("").Sources {
		n += s.Duplicates
	}
	return n
}

// Of three copies in two processes, two are duplicates, in any order of the
// items and of the exchange.
func TestExchange(t *testing.T) {
	req := testutil.Traces("api", span(1))
	at := func(s int) time.Time { return base.Add(time.Duration(s) * time.Second) }
	for name, run := range map[string]func(a, b *Detector) []int{
		"the later copy is counted late": func(a, b *Detector) []int {
			feed(a, req, at(0))
			feed(b, req, at(1))
			feed(b, req, at(2))
			ka, kb := a.TakeKeys(), b.TakeKeys()
			if got := a.AddKeys(kb); got != nil {
				t.Errorf("the first copy changed partitions %v", got)
			}
			return b.AddKeys(ka)
		},
		"the keys arrive before the copy": func(a, b *Detector) []int {
			feed(a, req, at(0))
			b.AddKeys(a.TakeKeys())
			feed(b, req, at(1))
			feed(b, req, at(2))
			return []int{2}
		},
		"the first copy is read last": func(a, b *Detector) []int {
			feed(b, req, at(1))
			feed(b, req, at(2))
			a.AddKeys(b.TakeKeys())
			feed(a, req, at(0))
			return b.AddKeys(a.TakeKeys())
		},
	} {
		t.Run(name, func(t *testing.T) {
			a, b := process(1), process(2)
			if got := run(a, b); len(got) != 1 || got[0] != 2 {
				t.Errorf("changed partitions %v, want 2", got)
			}
			// A second exchange of the same keys counts nothing again.
			b.AddKeys([]Key{{Key: a.win.queue0(t), At: at(0).UnixNano(), Partition: 1}})
			if copies(a) != 0 || copies(b) != 2 || b.Total(model.Traces) != 2 {
				t.Errorf("duplicates %d and %d, want 0 and 2", copies(a), copies(b))
			}
		})
	}
}

func (w *window) queue0(t *testing.T) uint64 {
	t.Helper()
	if len(w.queue) == 0 {
		t.Fatal("the window is empty")
	}
	return w.queue[0].key
}

// After a takeover, the events since the last commit come again. They are
// not duplicates of themselves, but later copies are.
func TestExchangeReplay(t *testing.T) {
	old, next := process(1), process(1)
	req := testutil.Traces("api", span(1))
	feed(old, req, base)
	next.AddKeys(old.TakeKeys())
	feed(next, req, base)
	if copies(next) != 0 {
		t.Errorf("%d duplicates after a replay", copies(next))
	}
	feed(next, req, base.Add(time.Second))
	if copies(next) != 1 {
		t.Errorf("%d duplicates, want 1", copies(next))
	}
}

// An analyzer that gives a partition away still knows its items.
func TestExchangeAfterForget(t *testing.T) {
	all, a, b := process(0), New(), New()
	a.SetPartition(1)
	b.SetPartition(2)
	a.ShareWindow(all)
	b.ShareWindow(all)
	req := testutil.Traces("api", span(1))
	feed(a, req, base)
	a.Forget()
	feed(b, req, base.Add(time.Second))
	if copies(b) != 1 {
		t.Errorf("%d duplicates, want 1", copies(b))
	}
}

func TestExchangeLimits(t *testing.T) {
	a, b := process(1), process(2)
	for _, d := range []*Detector{a, b} {
		if err := d.SetSettings(config.Duplicates{Window: config.Duration(time.Minute), MaxItems: 2}); err != nil {
			t.Fatal(err)
		}
	}
	name := strings.Repeat("ю", 200)
	feed(a, testutil.Logs("api", 9, name), base)
	feed(b, testutil.Logs("api", 9, name), base.Add(2*time.Minute))
	if b.AddKeys(a.TakeKeys()) != nil || copies(b) != 0 {
		t.Error("a copy after the window is a duplicate")
	}
	feed(a, testutil.Logs("api", 9, name), base.Add(119*time.Second))
	b.AddKeys(a.TakeKeys())
	if copies(b) != 1 {
		t.Errorf("%d duplicates, want 1", copies(b))
	}
	if ex := b.Report("").Sources[0].Example; len(ex) > maxName || !strings.HasPrefix(name, ex) || ex == "" {
		t.Errorf("example %q", ex)
	}
	feed(a, testutil.Traces("api", span(1), span(2), span(3)), base.Add(3*time.Minute))
	ks := a.TakeKeys()
	if len(ks) != 2 {
		t.Errorf("%d keys, want max_items", len(ks))
	}
	a.GiveBack(ks)
	if got := a.TakeKeys(); len(got) != 2 {
		t.Errorf("%d keys after GiveBack", len(got))
	}
	b.AddKeys([]Key{{Key: 1, At: 1}, {Key: 2, At: 2}, {Key: 3, At: 3}})
	if n := len(b.win.ex.others); n > 2 {
		t.Errorf("%d keys of others, want at most 2", n)
	}
	b.Reset("")
	if len(b.win.ex.others) != 0 || len(b.win.ex.open) != 0 {
		t.Error("a reset keeps keys")
	}
}
