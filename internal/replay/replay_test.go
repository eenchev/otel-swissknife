package replay

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"
	"time"

	"google.golang.org/protobuf/proto"

	"github.com/eenchev/otel-swissknife/internal/capture"
	"github.com/eenchev/otel-swissknife/internal/compose"
	"github.com/eenchev/otel-swissknife/internal/flow"
	"github.com/eenchev/otel-swissknife/internal/jobs"
	"github.com/eenchev/otel-swissknife/internal/model"
	"github.com/eenchev/otel-swissknife/internal/testutil"
)

// records captures n requests of one span each, dt apart.
func records(t *testing.T, n int, dt time.Duration) []*capture.Record {
	t.Helper()
	m := capture.NewManager(100, "")
	for i := range n {
		req := flow.NewRequest(model.Traces, "grpc", "", "", 0, 1)
		model.WalkTraces(testutil.Traces("svc", testutil.Span(1, byte(i+1), 0, "s", 0, 1, false)), func(v *model.View) {
			m.Offer(v, req)
		})
	}
	_, recs, err := m.Items(capture.TailID(model.Traces), "", time.Time{}, time.Time{})
	if err != nil || len(recs) != n {
		t.Fatalf("%d records, %v", len(recs), err)
	}
	base := time.Now().Add(-time.Hour)
	for i, r := range recs {
		r.Captured = base.Add(time.Duration(i) * dt)
	}
	return recs
}

func TestSpeedAndShift(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		recs := records(t, 3, time.Second)
		var sent []time.Time
		send := func(context.Context, proto.Message, []byte, int) error {
			sent = append(sent, time.Now())
			return errors.New("refused")
		}
		r := run{jobs.NewRun("1", Status{Spec: Spec{Speed: 20, TimeShift: true, NewIDs: true}}, nil)}
		t0 := time.Now()
		if err := r.pass(t.Context(), model.Traces, group(recs), compose.SyncQueue(send)); err != nil {
			t.Fatal(err)
		}
		// 2 s of capture at 20x.
		if d := time.Since(t0); d != 100*time.Millisecond {
			t.Errorf("pass took %s", d)
		}
		if st := r.Status(); st.Requests != 3 || st.Errors != 3 || st.Error != "refused" {
			t.Errorf("status %+v", st)
		}
		if len(sent) != 3 {
			t.Errorf("%d sends", len(sent))
		}
	})
}

func TestGroupAndStop(t *testing.T) {
	recs := records(t, 2, 0)
	if b := group(recs); len(b) != 2 {
		t.Errorf("%d batches", len(b))
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	r := run{jobs.NewRun("1", Status{Spec: Spec{Speed: 1}}, nil)}
	r.play(ctx, model.Traces, group(recs), compose.SyncQueue(func(context.Context, proto.Message, []byte, int) error { return nil }))
	if st := r.Status(); st.State != StateStopped {
		t.Errorf("state %s", st.State)
	}
}

// The send that a stop ends is not an error of the replay.
func TestStopDuringSend(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	r := run{jobs.NewRun("1", Status{Spec: Spec{Speed: 1}}, nil)}
	r.play(ctx, model.Traces, group(records(t, 1, 0)), compose.SyncQueue(func(ctx context.Context, _ proto.Message, _ []byte, _ int) error {
		cancel()
		return ctx.Err()
	}))
	if st := r.Status(); st.State != StateStopped || st.Errors != 0 || st.Error != "" {
		t.Errorf("status %+v", st)
	}
}

// Only a running replay without an end stops with StopEndless.
func TestEndless(t *testing.T) {
	for _, c := range []struct {
		st   Status
		want bool
	}{
		{Status{State: StateRunning}, true},
		{Status{State: StateRunning, Spec: Spec{Loops: manyLoops + 1}}, true},
		{Status{State: StateRunning, Spec: Spec{Loops: 1}}, false},
		{Status{State: StateDone}, false},
	} {
		if got := c.st.Endless(); got != c.want {
			t.Errorf("%+v: %v", c.st, got)
		}
	}
	var m Manager
	start := func(loops int) string {
		ctx, cancel := context.WithCancel(t.Context())
		return m.runs.Start(cancel, func(id string) Status {
			return Status{ID: id, State: StateRunning, Spec: Spec{Loops: loops}}
		}, func(r *jobs.Run[Status]) {
			<-ctx.Done()
			r.Update(func(s *Status) { s.State = StateStopped })
		}).ID
	}
	ends, endless := start(1), start(0)
	m.StopEndless("no lease")
	for {
		if st, _ := m.Get(endless); st.State == StateStopped {
			if st.Error != "no lease" {
				t.Errorf("reason %q", st.Error)
			}
			break
		}
		time.Sleep(time.Millisecond)
	}
	if st, _ := m.Get(ends); st.State != StateRunning {
		t.Errorf("a replay that ends was stopped: %+v", st)
	}
	m.Close()
}
