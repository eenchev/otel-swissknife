package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/eenchev/otel-swissknife/internal/capture"
	"github.com/eenchev/otel-swissknife/internal/cluster"
	"github.com/eenchev/otel-swissknife/internal/compare"
	"github.com/eenchev/otel-swissknife/internal/compose"
	"github.com/eenchev/otel-swissknife/internal/conntest"
	"github.com/eenchev/otel-swissknife/internal/forwarder"
	"github.com/eenchev/otel-swissknife/internal/loadgen"
	"github.com/eenchev/otel-swissknife/internal/model"
	"github.com/eenchev/otel-swissknife/internal/replay"
)

// ErrComparing is the answer while another comparison runs.
var ErrComparing = errors.New("a comparison is running; try again when it ends")

// Compare sends the same captured items to some destinations and compares
// the answers. A comparison sends up to 10000 items to each of 8
// backends: one at a time.
func (c *Core) Compare(ctx context.Context, spec compare.Spec) (compare.Result, error) {
	if !c.comparing.CompareAndSwap(false, true) {
		return compare.Result{}, ErrComparing
	}
	defer c.comparing.Store(false)
	return compare.Run(ctx, spec, c.P.Captures.Items, c.P.Forward.Config)
}

// NewExecutor returns the executor of the commands of Main in an
// ingestor or an analyzer (cluster.Runner): it runs them with the config destinations of
// the ingestor. get returns the core of the ingestor; nil while it starts.
func NewExecutor(get func() *Core) cluster.Executor { return executor{get} }

type executor struct{ get func() *Core }

// errStarting is the answer before the core is set.
var errStarting = errors.New("the process is starting")

func (e executor) core() (*Core, error) {
	if c := e.get(); c != nil {
		return c, nil
	}
	return nil, errStarting
}

func (e executor) Reload() (any, error) {
	c, err := e.core()
	if err != nil {
		return nil, err
	}
	if err := c.Reload(); err != nil {
		return nil, err
	}
	return cluster.ReloadReport{Fingerprint: fingerprint(c.deployment())}, nil
}

func (e executor) Send(ctx context.Context, req compose.SendRequest) (*compose.Result, error) {
	c, err := e.core()
	if err != nil {
		return nil, err
	}
	if c.Composer == nil {
		return nil, errStarting
	}
	return c.Composer.Send(ctx, req)
}

func (e executor) TestDestination(ctx context.Context, name string) (any, error) {
	c, err := e.core()
	if err != nil {
		return nil, err
	}
	d, ok := c.P.Forward.Config(name)
	if !ok {
		return nil, forwarder.ErrNotFound
	}
	return conntest.Run(ctx, d), nil
}

func (e executor) DestinationBatches(name string) (any, error) {
	c, err := e.core()
	if err != nil {
		return nil, err
	}
	b, err := c.P.Forward.Batches(name)
	return map[string]any{"batches": b}, err
}

func (e executor) StartLoad(raw json.RawMessage) (any, error) {
	c, err := e.core()
	if err != nil {
		return nil, err
	}
	if c.Loads == nil {
		return nil, errors.New("the load generator is not enabled")
	}
	spec, err := specOf[loadgen.Spec](raw)
	if err != nil {
		return nil, err
	}
	return c.Loads.Start(spec)
}

func (e executor) StartReplay(raw json.RawMessage) (any, error) {
	c, err := e.core()
	if err != nil {
		return nil, err
	}
	if c.Replays == nil {
		return nil, errors.New("replay is not enabled")
	}
	spec, err := specOf[replay.Spec](raw)
	if err != nil {
		return nil, err
	}
	return c.Replays.Start(spec)
}

func (e executor) Compare(ctx context.Context, raw json.RawMessage) (any, error) {
	c, err := e.core()
	if err != nil {
		return nil, err
	}
	spec, err := specOf[compare.Spec](raw)
	if err != nil {
		return nil, err
	}
	return c.Compare(ctx, spec)
}

func (e executor) StopRun(run, id string) (any, error) {
	c, err := e.core()
	if err != nil {
		return nil, err
	}
	switch {
	case run == cluster.RunLoads && c.Loads != nil:
		if err := c.Loads.Stop(id); err != nil {
			return nil, err
		}
		return c.Loads.Get(id)
	case run == cluster.RunReplays && c.Replays != nil:
		if err := c.Replays.Stop(id); err != nil {
			return nil, err
		}
		return c.Replays.Get(id)
	}
	return nil, fmt.Errorf("no runs of the kind %q", run)
}

// specOf reads the spec of a command; an unknown field is an error, as in
// the API.
func specOf[T any](raw json.RawMessage) (spec T, err error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&spec); err != nil {
		return spec, fmt.Errorf("spec: %w", err)
	}
	return spec, nil
}

// Import keeps the items (oldest first) as a paused capture.
func (e executor) Import(items cluster.ItemSet) (string, error) {
	c, err := e.core()
	if err != nil {
		return "", err
	}
	sig := model.Signal(items.Signal)
	recs := make([]*capture.Record, 0, len(items.Records))
	for i, raw := range items.Records {
		r := &capture.Record{}
		if err := json.Unmarshal(raw, r); err != nil {
			return "", fmt.Errorf("item %d: %w", i+1, err)
		}
		if _, err := r.OTLP(); err != nil {
			return "", fmt.Errorf("item %d: %w", i+1, err)
		}
		recs = append(recs, r)
	}
	slices.Reverse(recs) // Import takes the newest first
	info, err := c.P.Captures.Import(capture.Definition{Name: "Command of Main", Signal: sig}, recs, capture.Counts{},
		capture.Imported{Bundled: time.Now()})
	return info.ID, err
}

func (e executor) Drop(id string) {
	if c := e.get(); c != nil {
		_ = c.P.Captures.Delete(id)
	}
}
