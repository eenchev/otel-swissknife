package app

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/eenchev/otel-swissknife/internal/capture"
	"github.com/eenchev/otel-swissknife/internal/cluster"
	"github.com/eenchev/otel-swissknife/internal/compare"
	"github.com/eenchev/otel-swissknife/internal/compose"
	"github.com/eenchev/otel-swissknife/internal/config"
	"github.com/eenchev/otel-swissknife/internal/forwarder"
	"github.com/eenchev/otel-swissknife/internal/loadgen"
	"github.com/eenchev/otel-swissknife/internal/pipeline"
	"github.com/eenchev/otel-swissknife/internal/receiver"
	"github.com/eenchev/otel-swissknife/internal/replay"
	"github.com/eenchev/otel-swissknife/internal/semconv"
	"github.com/eenchev/otel-swissknife/internal/stats"
)

// newCore is a core with one black hole destination and a config file.
func newCore(t *testing.T) *Core {
	t.Helper()
	cfg := config.DefaultFor(config.RoleStandalone)
	cfg.Receivers.GRPC.Listen, cfg.Receivers.HTTP.Listen = "", ""
	cfg.Destinations = []config.Destination{{Name: "sink", Type: config.TypeBlackhole}}
	fwd, err := forwarder.NewManager(config.ModePrimary, cfg.Destinations)
	if err != nil {
		t.Fatal(err)
	}
	caps := capture.NewManager(10, "")
	p := pipeline.New(stats.NewRegistry(), caps, fwd, 10, 1)
	c := &Core{
		P: p, Receivers: receiver.New(p), Config: cfg, Registry: &semconv.Store{}, Composer: &compose.Sender{P: p},
		File: config.NewFile(filepath.Join(t.TempDir(), "c.yaml")), Loads: &loadgen.Manager{P: p},
		Replays: &replay.Manager{P: p, Caps: caps},
	}
	c.Init()
	t.Cleanup(func() { c.Loads.Close(); c.Replays.Close(); p.Close(); fwd.Close() })
	return c
}

// Only one comparison runs at a time.
func TestCompareOneAtATime(t *testing.T) {
	c := &Core{}
	c.comparing.Store(true)
	if _, err := c.Compare(t.Context(), compare.Spec{}); !errors.Is(err, ErrComparing) {
		t.Errorf("busy: %v", err)
	}
}

func TestExecutorStarting(t *testing.T) {
	e := NewExecutor(func() *Core { return nil })
	ctx := t.Context()
	for name, call := range map[string]func() error{
		"send":    func() error { _, err := e.Send(ctx, compose.SendRequest{}); return err },
		"test":    func() error { _, err := e.TestDestination(ctx, "sink"); return err },
		"batches": func() error { _, err := e.DestinationBatches("sink"); return err },
		"load":    func() error { _, err := e.StartLoad(nil); return err },
		"replay":  func() error { _, err := e.StartReplay(nil, cluster.ItemSet{}); return err },
		"compare": func() error { _, err := e.Compare(ctx, nil, cluster.ItemSet{}); return err },
		"stop":    func() error { _, err := e.StopRun(cluster.RunLoads, "1"); return err },
	} {
		if err := call(); !errors.Is(err, errStarting) {
			t.Errorf("%s: %v", name, err)
		}
	}
	e.StopEndless("x")
	if e.Endless() {
		t.Error("a replay runs before the start")
	}
}

func TestExecutorRuns(t *testing.T) {
	c := newCore(t)
	e := NewExecutor(func() *Core { return c })
	if _, err := e.TestDestination(t.Context(), "nope"); !errors.Is(err, forwarder.ErrNotFound) {
		t.Errorf("test of an unknown destination: %v", err)
	}
	for name, spec := range map[string]string{"unknown field": `{"nope":1}`, "bad JSON": `{`, "empty": ``} {
		if _, err := e.StartLoad(json.RawMessage(spec)); err == nil || !strings.HasPrefix(err.Error(), "spec: ") {
			t.Errorf("load, %s: %v", name, err)
		}
		if _, err := e.StartReplay(json.RawMessage(spec), cluster.ItemSet{}); err == nil || !strings.HasPrefix(err.Error(), "spec: ") {
			t.Errorf("replay, %s: %v", name, err)
		}
		if _, err := e.Compare(t.Context(), json.RawMessage(spec), cluster.ItemSet{}); err == nil {
			t.Errorf("compare, %s: no error", name)
		}
	}
	for _, run := range []string{cluster.RunLoads, cluster.RunReplays, "jobs"} {
		if _, err := e.StopRun(run, "404"); err == nil {
			t.Errorf("stopped an unknown run of %s", run)
		}
	}
	c.Loads, c.Replays = nil, nil
	if _, err := e.StartLoad(json.RawMessage(`{}`)); err == nil {
		t.Error("a load started without a load generator")
	}
	if _, err := e.StartReplay(json.RawMessage(`{}`), cluster.ItemSet{}); err == nil {
		t.Error("a replay started without a replay manager")
	}
	c.Loads, c.Replays = &loadgen.Manager{P: c.P}, &replay.Manager{P: c.P, Caps: c.P.Captures}
}

// A change is saved with autosave on; a failed one is not. Without a
// config file, the file calls say so.
func TestChangeAndFile(t *testing.T) {
	c := newCore(t)
	if err := c.SetAutosave(true); err != nil {
		t.Fatal(err)
	}
	mode := func(m string, err error) error {
		return c.Change(context.Background(), func() error { return errors.Join(c.P.Forward.SetMode(m), err) })
	}
	if err := mode(config.ModeAsync, nil); err != nil {
		t.Fatal(err)
	}
	if err := c.Reload(); err != nil {
		t.Fatal(err)
	}
	if m := c.P.Forward.Mode(); m != config.ModeAsync {
		t.Errorf("mode %s: the change was not saved", m)
	}
	if err := mode(config.ModePrimary, errors.New("no")); err == nil {
		t.Error("the error of the change is lost")
	}
	if err := c.Reload(); err != nil || c.P.Forward.Mode() != config.ModeAsync {
		t.Errorf("a failed change was saved: %v", err)
	}
	if err := c.SaveConfig("", false); err != nil {
		t.Error(err)
	}
	c.File = nil
	for _, err := range []error{c.Reload(), c.SaveConfig("", false), c.SetAutosave(true)} {
		if !errors.Is(err, ErrNoFile) {
			t.Errorf("no file: %v", err)
		}
	}
}

func TestPipelineParts(t *testing.T) {
	c := newCore(t)
	parts := c.PipelineParts()
	for _, k := range []string{
		PartReceivers, PartProcessors, PartSampling, PartDestinations, PartDraft, cluster.RunLoads, cluster.RunReplays,
	} {
		if len(parts[k]) == 0 {
			t.Errorf("no part %s", k)
		}
	}
	if !strings.Contains(string(parts[PartDestinations]), `"sink"`) {
		t.Errorf("destinations %s", parts[PartDestinations])
	}
}

func TestReadyWhileDraining(t *testing.T) {
	c := newCore(t)
	get := func() int {
		w := httptest.NewRecorder()
		c.OpsHandler("").ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/readyz", http.NoBody))
		return w.Code
	}
	if code := get(); code != http.StatusOK {
		t.Errorf("ready: %d", code)
	}
	c.SetDraining()
	if code := get(); code != http.StatusServiceUnavailable {
		t.Errorf("draining: %d", code)
	}
}
