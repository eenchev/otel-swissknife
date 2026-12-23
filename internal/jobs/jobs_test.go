package jobs

import (
	"context"
	"testing"
	"time"
)

type st struct {
	ID string
	N  int
}

func TestList(t *testing.T) {
	var l List[st]
	release := make(chan struct{})
	ctx, cancel := context.WithCancel(context.Background())
	r := l.Start(cancel, func(id string) st { return st{ID: id} }, func(r *Run[st]) {
		r.Update(func(s *st) { s.N = 1 })
		select {
		case <-release:
		case <-ctx.Done():
		}
	})
	if r.ID != "1" || l.Running() != 1 {
		t.Fatalf("id %s running %d", r.ID, l.Running())
	}
	if _, ok := l.Get("nope"); ok || l.Stop("nope") {
		t.Error("unknown id found")
	}
	if !l.Stop("1") {
		t.Fatal("stop failed")
	}
	if l.Running() != 0 {
		t.Error("the run did not end with the answer of Stop")
	}
	l.Close()
	if l.Running() != 0 {
		t.Errorf("running %d after close", l.Running())
	}
	if got, ok := l.Get("1"); !ok || got.N != 1 || got.ID != "1" {
		t.Errorf("get %+v %v", got, ok)
	}
	close(release)
}

// The list keeps the newest runs and drops the oldest ended one.
func TestListKeeps(t *testing.T) {
	var l List[st]
	for range keep + 5 {
		_, cancel := context.WithCancel(context.Background())
		l.Start(cancel, func(id string) st { return st{ID: id} }, func(*Run[st]) {})
		l.wg.Wait()
	}
	all := l.Statuses()
	if len(all) != keep || all[0].ID != "25" {
		t.Errorf("%d runs, newest %v", len(all), all[0])
	}
}

// A long run at the start of the list does not stop the cleanup.
func TestListKeepsLongRun(t *testing.T) {
	var l List[st]
	ctx, cancel := context.WithCancel(context.Background())
	l.Start(cancel, func(id string) st { return st{ID: id} }, func(*Run[st]) { <-ctx.Done() })
	for range keep + 5 {
		l.Start(func() {}, func(id string) st { return st{ID: id} }, func(*Run[st]) {})
		for l.Running() > 1 {
			time.Sleep(time.Millisecond)
		}
	}
	all := l.Statuses()
	if len(all) != keep || all[keep-1].ID != "1" {
		t.Errorf("%d runs, oldest %v", len(all), all[len(all)-1])
	}
	l.Close()
}

func TestSleepUntil(t *testing.T) {
	if !SleepUntil(context.Background(), time.Now().Add(-time.Second)) {
		t.Error("a past time does not return at once")
	}
	if !SleepUntil(context.Background(), time.Now().Add(5*time.Millisecond)) {
		t.Error("short sleep failed")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if SleepUntil(ctx, time.Now().Add(time.Hour)) {
		t.Error("a canceled context sleeps")
	}
	if r := NewRun("x", st{}, nil); r.Status().ID != "" {
		t.Error("NewRun status")
	}
}
