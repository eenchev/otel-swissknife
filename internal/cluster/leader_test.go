package cluster

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/eenchev/otel-swissknife/internal/capture"
	"github.com/eenchev/otel-swissknife/internal/model"
	"github.com/eenchev/otel-swissknife/internal/objstore"
)

// An ingestor refuses the late command of a Main that does not lead any
// more, and does not run a command before it knows the leader.
func TestCommandOfOldLeader(t *testing.T) {
	c, _ := NewCommands(store(t), "default")
	f := &fakeSender{}
	var epoch uint64
	var readErr error
	r := &Runner{C: c, Ingestor: "ing-a", Exec: f, LeaderEpoch: func(context.Context) (uint64, error) {
		return epoch, readErr
	}}
	submit := func(by uint64) CommandResult {
		t.Helper()
		c.Epoch = by
		id, err := c.Submit(t.Context(), "ing-a", sendCmd("backend"), time.Now())
		if err != nil {
			t.Fatal(err)
		}
		if err := r.Step(t.Context(), time.Now()); err != nil {
			t.Fatal(err)
		}
		res, err := c.Result(t.Context(), "ing-a", id)
		if err != nil && !errors.Is(err, objstore.ErrNotFound) {
			t.Fatal(err)
		}
		return res
	}
	epoch = 2
	if res := submit(1); res.Status != StatusRefused || !strings.Contains(res.Error, "does not lead") || f.n.Load() != 0 {
		t.Errorf("command of the old leader: %+v", res)
	}
	if res := submit(2); res.Status != StatusOK {
		t.Errorf("command of the leader: %+v", res)
	}
	if res := submit(0); res.Status != StatusOK {
		t.Errorf("command without a leader election: %+v", res)
	}
	readErr = errors.New("no answer")
	if res := submit(2); res.Status != "" || f.n.Load() != 2 {
		t.Errorf("command with an unknown leader: %+v", res)
	}
	readErr = nil
	if err := r.Step(t.Context(), time.Now()); err != nil || f.n.Load() != 3 {
		t.Errorf("the command does not run later: %v", err)
	}
}

// raced publishes with other between the read and the write of a catalog.
type raced struct {
	objstore.Store
	other func()
}

func (r *raced) before() {
	if f := r.other; f != nil {
		r.other = nil
		f()
	}
}

func (r *raced) Create(ctx context.Context, key string, data []byte) (objstore.Object, error) {
	r.before()
	return r.Store.Create(ctx, key, data)
}

func (r *raced) Replace(ctx context.Context, key string, data []byte, etag string) (objstore.Object, error) {
	r.before()
	return r.Store.Replace(ctx, key, data, etag)
}

// The late catalog of an old leader does not overwrite the one of the new
// leader.
func TestCatalogOfOldLeader(t *testing.T) {
	ctx := t.Context()
	st := store(t)
	slow := &raced{Store: st}
	oldMain, _ := NewCatalogs(slow, "default")
	newMain, _ := NewCatalogs(st, "default")
	def := func(id string) []capture.Definition {
		return []capture.Definition{{ID: id, Name: id, Signal: model.Traces, Version: 1}}
	}
	for i, id := range []string{"first", "second"} { // a create, then a replace
		slow.other = func() {
			if _, err := newMain.Publish(ctx, def(id), time.Now()); err != nil {
				t.Error(err)
			}
		}
		if rev, err := oldMain.Publish(ctx, def("late"), time.Now()); err == nil {
			t.Errorf("the late catalog is revision %d", rev)
		}
		cat, _, err := newMain.Read(ctx)
		if err != nil || cat.Revision != uint64(i+1) || cat.Definitions[0].ID != id {
			t.Errorf("catalog: %+v %v", cat, err)
		}
	}
}
