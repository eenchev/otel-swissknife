package cluster

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/eenchev/otel-swissknife/internal/compose"
	"github.com/eenchev/otel-swissknife/internal/objstore"
	"github.com/eenchev/otel-swissknife/internal/registry"
)

// CommandVersion is the schema version of the command and result records.
const CommandVersion = 1

// maxCommand is the largest command or result object: the largest body of
// a send request.
const maxCommand = 32 << 20

// CommandTTL is how long a command can wait: an ingestor does not run an
// older one, and Main gives up on it.
const CommandTTL = time.Minute

// Command asks one ingestor to send a request (the Send page of Main).
// Only Main writes commands, each under the ingestor that runs it:
// cmd/v1/<tenant>/<ingestor>/<id>.json.
type Command struct {
	Version int                 `json:"version"`
	ID      string              `json:"id"`
	Created time.Time           `json:"created"`
	Send    compose.SendRequest `json:"send"`
}

// CommandResult is the answer of the ingestor, in its own namespace:
// res/v1/<tenant>/<ingestor>/<id>.json.
type CommandResult struct {
	Version  int             `json:"version"`
	ID       string          `json:"id"`
	Ingestor string          `json:"ingestor"`
	Done     time.Time       `json:"done"`
	Result   *compose.Result `json:"result,omitempty"`
	Error    string          `json:"error,omitempty"`
}

// Commands reads and writes the commands of one tenant.
type Commands struct {
	st     objstore.Store
	tenant string
}

// NewCommands returns the command store of tenant.
func NewCommands(st objstore.Store, tenant string) (*Commands, error) {
	if err := objstore.CheckPart("tenant", tenant); err != nil {
		return nil, err
	}
	return &Commands{st: st, tenant: tenant}, nil
}

func (c *Commands) cmdPrefix(ingestor string) string {
	return "cmd/v1/" + c.tenant + "/" + ingestor + "/"
}

func (c *Commands) resPrefix(ingestor string) string {
	return "res/v1/" + c.tenant + "/" + ingestor + "/"
}

// newID is sortable by time and unique: <unix nanos>-<random>.
func newID(now time.Time) string {
	b := make([]byte, 4)
	_, _ = rand.Read(b)
	return strconv.FormatInt(now.UnixNano(), 10) + "-" + hex.EncodeToString(b)
}

// Submit writes a command for ingestor (Main only) and returns its id.
func (c *Commands) Submit(
	ctx context.Context, ingestor string, req compose.SendRequest, now time.Time,
) (string, error) {
	if err := objstore.CheckPart("instance", ingestor); err != nil {
		return "", err
	}
	cmd := Command{Version: CommandVersion, ID: newID(now), Created: now.UTC(), Send: req}
	data, err := json.Marshal(cmd)
	if err != nil {
		return "", err
	}
	if len(data) > maxCommand {
		return "", fmt.Errorf("command: %d bytes, the limit is %d", len(data), maxCommand)
	}
	if _, err := c.st.Create(ctx, c.cmdPrefix(ingestor)+cmd.ID+".json", data); err != nil {
		return "", err
	}
	return cmd.ID, nil
}

// Wait reads the result of a command until it is there or ctx ends. Then
// it removes the command (Main owns it), also when it gives up.
func (c *Commands) Wait(ctx context.Context, ingestor, id string, poll time.Duration) (CommandResult, error) {
	defer func() {
		del, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		defer cancel()
		_ = c.st.Delete(del, c.cmdPrefix(ingestor)+id+".json")
	}()
	t := time.NewTicker(poll)
	defer t.Stop()
	for {
		data, _, err := c.st.Get(ctx, c.resPrefix(ingestor)+id+".json", maxCommand)
		if err == nil {
			var r CommandResult
			if err := json.Unmarshal(data, &r); err != nil {
				return CommandResult{}, fmt.Errorf("command result: %w", err)
			}
			return r, nil
		}
		if !errors.Is(err, objstore.ErrNotFound) {
			return CommandResult{}, err
		}
		select {
		case <-ctx.Done():
			return CommandResult{}, fmt.Errorf("ingestor %s did not answer: %w", ingestor, ctx.Err())
		case <-t.C:
		}
	}
}

// pending lists the commands of ingestor, oldest first.
func (c *Commands) pending(ctx context.Context, ingestor string) ([]string, error) {
	objs, err := c.st.List(ctx, c.cmdPrefix(ingestor), "", 100)
	if err != nil {
		return nil, err
	}
	out := make([]string, 0, len(objs))
	for _, o := range objs {
		out = append(out, strings.TrimSuffix(strings.TrimPrefix(o.Key, c.cmdPrefix(ingestor)), ".json"))
	}
	return out, nil
}

// Sender sends one request: compose.Sender in the ingestor.
type Sender interface {
	Send(ctx context.Context, req compose.SendRequest) (*compose.Result, error)
}

// Runner runs the commands of one ingestor: it reads them each Poll,
// sends each one once and writes its result.
type Runner struct {
	C        *Commands
	Ingestor string
	Sender   Sender
	Poll     time.Duration
	// done are the commands that this process ran or skipped, with the
	// time, to forget them after CommandTTL.
	done map[string]time.Time
}

// Run reads and runs the commands until ctx ends.
func (r *Runner) Run(ctx context.Context) {
	r.done = map[string]time.Time{}
	t := time.NewTicker(r.Poll)
	defer t.Stop()
	for {
		if err := r.Step(ctx, time.Now()); err != nil && ctx.Err() == nil {
			slog.WarnContext(ctx, "commands: read", "err", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// Step runs the new commands once, and removes the old results.
func (r *Runner) Step(ctx context.Context, now time.Time) error {
	if r.done == nil {
		r.done = map[string]time.Time{}
	}
	ids, err := r.C.pending(ctx, r.Ingestor)
	if err != nil {
		return err
	}
	for _, id := range ids {
		if _, ok := r.done[id]; ok {
			continue
		}
		r.done[id] = now
		r.run(ctx, id, now)
	}
	for id, at := range r.done {
		if now.Sub(at) > 2*CommandTTL {
			delete(r.done, id)
			_ = r.C.st.Delete(ctx, r.C.resPrefix(r.Ingestor)+id+".json")
		}
	}
	return nil
}

// run sends one command and writes its result. A command older than
// CommandTTL is skipped: Main gave up on it.
func (r *Runner) run(ctx context.Context, id string, now time.Time) {
	if objstore.CheckPart("command", id) != nil {
		return
	}
	data, _, err := r.C.st.Get(ctx, r.C.cmdPrefix(r.Ingestor)+id+".json", maxCommand)
	if err != nil {
		return
	}
	var cmd Command
	if err := json.Unmarshal(data, &cmd); err != nil || cmd.Version != CommandVersion {
		r.finish(ctx, CommandResult{ID: id, Error: "the command cannot be read"})
		return
	}
	if now.Sub(cmd.Created) > CommandTTL {
		return
	}
	send, cancel := context.WithTimeout(ctx, CommandTTL)
	defer cancel()
	res, err := r.Sender.Send(send, cmd.Send)
	out := CommandResult{ID: id, Result: res}
	if err != nil {
		out.Error = err.Error()
	}
	r.finish(ctx, out)
}

func (r *Runner) finish(ctx context.Context, out CommandResult) {
	out.Version, out.Ingestor, out.Done = CommandVersion, r.Ingestor, time.Now().UTC()
	data, err := json.Marshal(out)
	if err == nil {
		_, err = r.C.st.Put(ctx, r.C.resPrefix(r.Ingestor)+out.ID+".json", data)
	}
	if err != nil {
		slog.WarnContext(ctx, "commands: write the result", "command", out.ID, "err", err)
	}
}

// Remote sends the requests of Main through an ingestor: it picks a
// running ingestor that has the destination, writes the command and waits
// for the result.
type Remote struct {
	C    *Commands
	View *View
	Poll time.Duration
	// Settle prefers the ingestors whose boot runs for at least this time:
	// a boot that flaps does not get the commands while a settled one has
	// the destination.
	Settle time.Duration

	mu      sync.Mutex
	results []*compose.Result
}

// Send runs req on an ingestor.
func (m *Remote) Send(ctx context.Context, req compose.SendRequest) (*compose.Result, error) {
	now := time.Now()
	snap, err := m.View.Get(ctx, now)
	if err != nil {
		return nil, err
	}
	ing, err := pickIngestor(snap, req, now.Add(-m.Settle))
	if err != nil {
		return nil, err
	}
	id, err := m.C.Submit(ctx, ing, req, time.Now())
	if err != nil {
		return nil, err
	}
	wait, cancel := context.WithTimeout(ctx, CommandTTL)
	defer cancel()
	out, err := m.C.Wait(wait, ing, id, m.Poll)
	if err != nil {
		return nil, err
	}
	if out.Error != "" {
		return nil, fmt.Errorf("ingestor %s: %s", ing, out.Error)
	}
	if out.Result == nil {
		return nil, fmt.Errorf("ingestor %s: no result", ing)
	}
	res := out.Result
	res.Target += " via ingestor " + ing
	m.mu.Lock()
	m.results = append(m.results, res)
	if len(m.results) > 100 {
		m.results = m.results[len(m.results)-100:]
	}
	m.mu.Unlock()
	return res, nil
}

// Results are the newest results, newest first.
func (m *Remote) Results() []*compose.Result {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]*compose.Result, len(m.results))
	for i, r := range m.results {
		out[len(m.results)-1-i] = r
	}
	return out
}

// pickIngestor is the first running ingestor that has the destination of
// req (any running ingestor for the proxy route). It prefers a boot that
// started before settled; a newer boot gets the command only when no
// settled boot has the destination.
func pickIngestor(s *Snapshot, req compose.SendRequest, settled time.Time) (string, error) {
	dest := req.Target.Destination
	fresh := ""
	for _, in := range s.Instances {
		if in.Older || in.Health != registry.HealthUp || in.Details == nil || in.Details.Ingestor == nil {
			continue
		}
		if req.Route != "proxy" && !hasDestination(in.Details.Ingestor, dest) {
			continue
		}
		if !in.Started.After(settled) {
			return in.Instance, nil
		}
		if fresh == "" {
			fresh = in.Instance
		}
	}
	if fresh != "" {
		return fresh, nil
	}
	if dest == "" {
		return "", errors.New("no running ingestor")
	}
	return "", fmt.Errorf("no running ingestor has the destination %q", dest)
}

func hasDestination(d *IngestorDetails, name string) bool {
	for _, x := range d.Destinations {
		if x.Name == name {
			return true
		}
	}
	return false
}
