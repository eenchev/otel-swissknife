package cluster

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"path"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/eenchev/otel-swissknife/internal/auth"
	"github.com/eenchev/otel-swissknife/internal/caller"
	"github.com/eenchev/otel-swissknife/internal/compare"
	"github.com/eenchev/otel-swissknife/internal/compose"
	"github.com/eenchev/otel-swissknife/internal/forwarder"
	"github.com/eenchev/otel-swissknife/internal/objstore"
	"github.com/eenchev/otel-swissknife/internal/opstat"
	"github.com/eenchev/otel-swissknife/internal/par"
	"github.com/eenchev/otel-swissknife/internal/registry"
)

// CommandVersion is the schema version of the command and result records.
const CommandVersion = 2

// maxCommand is the largest command or result object: the largest body of
// a send request.
const maxCommand = 32 << 20

// CommandTTL is how long a command can wait: an ingestor does not run an
// older one, and Main gives up on it.
const CommandTTL = time.Minute

// AuditKeep is how long an ingestor keeps the audit records of the
// commands that it ran.
const AuditKeep = 7 * 24 * time.Hour

// The command kinds: a closed list. An ingestor refuses other kinds.
const (
	// KindSend sends a request (Send a sample on Main).
	KindSend = "send"
	// KindDestinationTest tests the connection to a destination.
	KindDestinationTest = "destination_test"
	// KindDestinationBatches reads the recent batches of a destination.
	KindDestinationBatches = "destination_batches"
	// KindLoadStart starts a load-generator run (Spec: loadgen.Spec).
	KindLoadStart = "load_start"
	// KindReplayStart starts a replay of Items (Spec: replay.Spec).
	KindReplayStart = "replay_start"
	// KindCompare compares destinations on Items (Spec: compare.Spec).
	KindCompare = "compare"
	// KindRunStop stops a run (Run, RunID).
	KindRunStop = "run_stop"
	// KindReload reads the config file of the process again, as SIGHUP
	// does. An analyzer runs only this kind.
	KindReload = "reload"
)

// The runs of KindRunStop.
const (
	RunLoads   = "loads"
	RunReplays = "replays"
)

// kindDeadline limits the run of each kind.
var kindDeadline = map[string]time.Duration{
	KindSend:               CommandTTL,
	KindDestinationTest:    30 * time.Second,
	KindDestinationBatches: 10 * time.Second,
	KindLoadStart:          10 * time.Second,
	KindReplayStart:        30 * time.Second,
	KindCompare:            compare.MaxDuration + 15*time.Second,
	KindRunStop:            10 * time.Second,
	KindReload:             30 * time.Second,
}

// The states of a result.
const (
	StatusRunning = "running"
	StatusOK      = "ok"
	StatusFailed  = "failed"
	StatusRefused = "refused"
	StatusExpired = "expired"
)

// Command asks one ingestor to do one thing of a closed list of kinds.
// Only Main writes commands, each under the ingestor that runs it:
// cmd/v1/<tenant>/<ingestor>/<id>.json. The id makes a command run at
// most once, also when Main writes it again or the ingestor restarts.
type Command struct {
	Version int    `json:"version"`
	ID      string `json:"id"`
	Kind    string `json:"kind"`
	// Actor is the user of Main that asked ("anonymous" without sign-in).
	Actor   string    `json:"actor"`
	Created time.Time `json:"created"`
	// Expires is the last time that the ingestor starts the command.
	Expires time.Time `json:"expires"`
	// LeaderEpoch is the term of the Main that wrote the command; 0 without
	// a leader election.
	LeaderEpoch uint64 `json:"leader_epoch,omitempty"`
	// Send is the request of KindSend.
	Send *compose.SendRequest `json:"send,omitempty"`
	// Destination is the config destination of the destination kinds.
	Destination string `json:"destination,omitempty"`
	// Spec is the body of the API call of the run kinds, as in the
	// standalone role (it names only config destinations).
	Spec json.RawMessage `json:"spec,omitempty"`
	// Items are the captured items of a replay or a compare: Main has the
	// captures, the ingestor has the destinations.
	Items *ItemSet `json:"items,omitempty"`
	// Run and RunID name the run of KindRunStop.
	Run   string `json:"run,omitempty"`
	RunID string `json:"run_id,omitempty"`
}

// ItemSet are captured items, oldest first, each as the capture store
// keeps it (capture.Record Saved).
type ItemSet struct {
	Signal  string            `json:"signal"`
	Records []json.RawMessage `json:"records"`
}

// maxName is the longest destination name in a command.
const maxName = 256

// check tells whether the ingestor can run the command.
func (c Command) check() error {
	if _, ok := kindDeadline[c.Kind]; !ok {
		return fmt.Errorf("unknown command kind %q", c.Kind)
	}
	switch c.Kind {
	case KindSend:
		if c.Send == nil {
			return errors.New("a send command needs send")
		}
	case KindDestinationTest, KindDestinationBatches:
		return checkName(c.Destination)
	case KindLoadStart, KindReplayStart, KindCompare:
		return c.checkSpec()
	case KindRunStop:
		if (c.Run != RunLoads && c.Run != RunReplays) || objstore.CheckPart("run", c.RunID) != nil {
			return errors.New("the command needs a run (loads or replays) and a run id")
		}
	}
	return nil
}

// checkName tells whether name is a usable destination name.
func checkName(name string) error {
	if name == "" || len(name) > maxName || strings.ContainsAny(name, "\x00\n") {
		return errors.New("the command needs a destination name")
	}
	return nil
}

// checkSpec tells whether a run command has its spec and items.
func (c Command) checkSpec() error {
	if len(c.Spec) == 0 || !json.Valid(c.Spec) {
		return errors.New("the command needs a spec")
	}
	if c.Kind != KindLoadStart && (c.Items == nil || len(c.Items.Records) == 0) {
		return errors.New("the command needs the items")
	}
	return nil
}

// target names what the command acts on, for the audit.
func (c Command) target() string {
	if c.Run != "" {
		return c.Run + "/" + c.RunID
	}
	if len(c.Spec) > 0 {
		var d struct {
			Destination  string   `json:"destination"`
			Destinations []string `json:"destinations"`
		}
		_ = json.Unmarshal(c.Spec, &d)
		if len(d.Destinations) > 0 {
			return strings.Join(d.Destinations, ",")
		}
		return d.Destination
	}
	if c.Send != nil {
		if c.Send.Route == "proxy" {
			return "proxy route"
		}
		return c.Send.Target.Destination
	}
	return c.Destination
}

// CommandResult is the answer of the ingestor, in its own namespace:
// res/v1/<tenant>/<ingestor>/<id>.json. The ingestor writes it first with
// the status running (only when no result exists: the claim), then with
// the outcome.
type CommandResult struct {
	Version  int    `json:"version"`
	ID       string `json:"id"`
	Ingestor string `json:"ingestor"`
	// Boot is the boot of the ingestor that claimed the command.
	Boot    string    `json:"boot,omitempty"`
	Kind    string    `json:"kind"`
	Actor   string    `json:"actor"`
	Status  string    `json:"status"`
	Created time.Time `json:"created"`
	Started time.Time `json:"started,omitzero"`
	Done    time.Time `json:"done,omitzero"`
	// Result is the answer of KindSend.
	Result *compose.Result `json:"result,omitempty"`
	// Report is the answer of the destination kinds (the JSON of the API
	// answer of the standalone role).
	Report json.RawMessage `json:"report,omitempty"`
	Error  string          `json:"error,omitempty"`
	// Reason tells Main which status the API of the standalone role has for
	// the error; empty for a wrong request.
	Reason string `json:"reason,omitempty"`
}

// The reasons of a failed command.
const (
	ReasonNotFound = "not_found"
	ReasonBusy     = "busy"
)

// reasonError is an error of an Executor with its reason.
type reasonError struct {
	error
	reason string
}

func (e reasonError) Unwrap() error { return e.error }

// WithReason gives an error of an Executor a reason.
func WithReason(err error, reason string) error { return reasonError{err, reason} }

// CommandError tells that an instance did not do a command. Its text is the
// text of the standalone role when the instance ran the command.
type CommandError struct {
	Instance, Status, Reason, Msg string
}

func (e *CommandError) Error() string {
	if e.Status == StatusFailed {
		return e.Msg
	}
	return fmt.Sprintf("instance %s: %s: %s", e.Instance, e.Status, e.Msg)
}

// AuditRecord tells who asked an ingestor for what, and the outcome, with
// no payload: audit/v1/<tenant>/<ingestor>/<id>.json, kept AuditKeep.
type AuditRecord struct {
	ID       string    `json:"id"`
	Ingestor string    `json:"ingestor"`
	Kind     string    `json:"kind"`
	Actor    string    `json:"actor"`
	Target   string    `json:"target,omitempty"`
	Status   string    `json:"status"`
	Created  time.Time `json:"created"`
	Started  time.Time `json:"started,omitzero"`
	Done     time.Time `json:"done"`
	// Error is the start of the error (at most 300 bytes).
	Error string `json:"error,omitempty"`
}

// Commands reads and writes the commands of one tenant.
type Commands struct {
	st     objstore.Store
	tenant string
	// Epoch is the term of this Main; 0 without a leader election.
	Epoch uint64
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

func (c *Commands) auditPrefix(ingestor string) string {
	return "audit/v1/" + c.tenant + "/" + ingestor + "/"
}

// newID is sortable by time and unique: <unix nanos>-<random>.
func newID(now time.Time) string {
	b := make([]byte, 4)
	_, _ = rand.Read(b)
	return strconv.FormatInt(now.UnixNano(), 10) + "-" + hex.EncodeToString(b)
}

// idTime is the time in an id; zero for another key.
func idTime(id string) time.Time {
	n, err := strconv.ParseInt(strings.SplitN(id, "-", 2)[0], 10, 64)
	if err != nil {
		return time.Time{}
	}
	return time.Unix(0, n)
}

// Submit writes a command for ingestor (Main only) and returns its id. It
// sets the version, a new id (when cmd has none), the times and the
// actor "anonymous" when cmd has none. Submit of a command id that exists
// changes nothing: the command runs once.
func (c *Commands) Submit(ctx context.Context, ingestor string, cmd Command, now time.Time) (string, error) {
	if err := objstore.CheckPart("instance", ingestor); err != nil {
		return "", err
	}
	if err := cmd.check(); err != nil {
		return "", err
	}
	cmd.Version, cmd.Created, cmd.Expires = CommandVersion, now.UTC(), now.UTC().Add(CommandTTL)
	cmd.LeaderEpoch = c.Epoch
	if cmd.ID == "" {
		cmd.ID = newID(now)
	}
	if err := objstore.CheckPart("command", cmd.ID); err != nil {
		return "", err
	}
	if cmd.Actor == "" {
		cmd.Actor = "anonymous"
	}
	data, err := json.Marshal(cmd)
	if err != nil {
		return "", err
	}
	if len(data) > maxCommand {
		return "", fmt.Errorf("command: %d bytes, the limit is %d", len(data), maxCommand)
	}
	key := c.cmdPrefix(ingestor) + cmd.ID + ".json"
	// The storage can have a write whose answer was lost: the second try
	// then finds the command.
	for try := 1; ; try++ {
		_, err := c.st.Create(ctx, key, data)
		if err == nil || errors.Is(err, objstore.ErrExists) {
			return cmd.ID, nil
		}
		if try == 2 || ctx.Err() != nil {
			c.withdraw(ctx, key)
			return "", err
		}
	}
}

// withdraw removes a command, also when ctx ended: the ingestor must not
// run it after Main gave up.
func (c *Commands) withdraw(ctx context.Context, key string) {
	del, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	_ = c.st.Delete(del, key)
}

// Wait reads the result of a command until it is complete or ctx ends.
// Then it removes the command (Main owns it), also when it gives up. A
// failed read does not end the wait: the ingestor can run the command.
func (c *Commands) Wait(ctx context.Context, ingestor, id string, poll time.Duration) (CommandResult, error) {
	defer c.withdraw(ctx, c.cmdPrefix(ingestor)+id+".json")
	t := time.NewTicker(poll)
	defer t.Stop()
	// The instance has CommandTTL to start, then the time of the kind.
	limit := time.NewTimer(CommandTTL + waitMargin)
	defer limit.Stop()
	started := false
	var readErr error
	for {
		r, err := c.Result(ctx, ingestor, id)
		if err == nil && r.Status != StatusRunning {
			return r, nil
		}
		if err == nil && !started {
			started = true
			limit.Reset(kindDeadline[r.Kind] + waitMargin)
		}
		if err != nil && !errors.Is(err, objstore.ErrNotFound) && ctx.Err() == nil {
			readErr = fmt.Errorf("last read error: %w", err)
		}
		select {
		case <-ctx.Done():
			return CommandResult{}, fmt.Errorf("instance %s did not answer: %w", ingestor, errors.Join(ctx.Err(), readErr))
		case <-limit.C:
			return CommandResult{}, fmt.Errorf("instance %s did not answer in time: %w", ingestor,
				errors.Join(context.DeadlineExceeded, readErr))
		case <-t.C:
		}
	}
}

// waitMargin is the time for the storage in the limits of Wait.
const waitMargin = 5 * time.Second

// Result reads the result of a command: objstore.ErrNotFound before the
// ingestor claims it.
func (c *Commands) Result(ctx context.Context, ingestor, id string) (CommandResult, error) {
	data, _, err := c.st.Get(ctx, c.resPrefix(ingestor)+id+".json", maxCommand)
	if err != nil {
		return CommandResult{}, err
	}
	var r CommandResult
	if err := json.Unmarshal(data, &r); err != nil {
		return CommandResult{}, fmt.Errorf("command result: %w", err)
	}
	return r, nil
}

// auditParallel is the most ingestors, and the most records, that Audit reads
// at the same time.
const auditParallel = 32

// Audit reads the newest audit records of the ingestors together, newest
// first, at most limit. The error names the ingestors that it could not read;
// the records of the others are in the result.
func (c *Commands) Audit(ctx context.Context, ingestors []string, limit int) ([]AuditRecord, error) {
	keys, errs := make([][]string, len(ingestors)), make([]error, len(ingestors))
	par.Each(len(ingestors), auditParallel, func(i int) {
		ids, err := c.keys(ctx, c.auditPrefix(ingestors[i]))
		if err != nil {
			errs[i] = fmt.Errorf("%s: %w", ingestors[i], err)
		}
		for _, id := range ids[max(len(ids)-limit, 0):] {
			keys[i] = append(keys[i], c.auditPrefix(ingestors[i])+id+".json")
		}
	})
	// An id starts with its time: the newest ones are the last ones.
	all := slices.Concat(keys...)
	slices.SortFunc(all, func(a, b string) int { return strings.Compare(path.Base(b), path.Base(a)) })
	all = all[:min(len(all), limit)]
	recs, rerrs := make([]*AuditRecord, len(all)), make([]error, len(all))
	par.Each(len(all), auditParallel, func(i int) {
		data, _, err := c.st.Get(ctx, all[i], 64<<10)
		if err != nil {
			if !errors.Is(err, objstore.ErrNotFound) {
				rerrs[i] = err
			}
			return
		}
		var a AuditRecord
		if json.Unmarshal(data, &a) == nil {
			recs[i] = &a
		}
	})
	out := []AuditRecord{}
	for _, r := range recs {
		if r != nil {
			out = append(out, *r)
		}
	}
	return out, errors.Join(errors.Join(errs...), errors.Join(rerrs...))
}

// pendingMax is the most commands that one read of an ingestor lists.
const pendingMax = 100

// pending lists the commands of ingestor, oldest first.
func (c *Commands) pending(ctx context.Context, ingestor string) ([]string, error) {
	objs, err := c.st.List(ctx, c.cmdPrefix(ingestor), "", pendingMax)
	if err != nil {
		return nil, err
	}
	out := make([]string, 0, len(objs))
	for _, o := range objs {
		out = append(out, strings.TrimSuffix(strings.TrimPrefix(o.Key, c.cmdPrefix(ingestor)), ".json"))
	}
	return out, nil
}

// commandListPage is the page size of keys.
const commandListPage = 1000

// keys lists the ids under prefix, oldest first (all pages).
func (c *Commands) keys(ctx context.Context, prefix string) ([]string, error) {
	var out []string
	after := ""
	for {
		objs, err := c.st.List(ctx, prefix, after, commandListPage)
		if err != nil {
			return out, err
		}
		for _, o := range objs {
			out = append(out, strings.TrimSuffix(strings.TrimPrefix(o.Key, prefix), ".json"))
		}
		if len(objs) < commandListPage {
			return out, nil
		}
		after = objs[len(objs)-1].Key
	}
}

// Executor does the commands in the ingestor, with its own config
// destinations only.
type Executor interface {
	Send(ctx context.Context, req compose.SendRequest) (*compose.Result, error)
	// TestDestination and DestinationBatches return the API answer of the
	// standalone role.
	TestDestination(ctx context.Context, name string) (any, error)
	DestinationBatches(name string) (any, error)
	// StartLoad, StartReplay and Compare take the spec of the API call,
	// StopRun a run of RunLoads or RunReplays; they return its answer. The
	// items are the ones that the spec names on Main.
	StartLoad(spec json.RawMessage) (any, error)
	StartReplay(spec json.RawMessage, items ItemSet) (any, error)
	Compare(ctx context.Context, spec json.RawMessage, items ItemSet) (any, error)
	StopRun(run, id string) (any, error)
	// Endless tells whether a replay that repeats until stopped runs;
	// StopEndless stops these replays.
	Endless() bool
	StopEndless(why string)
	// Reload reads the config file again and returns a ReloadReport.
	Reload() (any, error)
}

// ReloadReport is the answer of KindReload: the fingerprint of the config
// file without its secrets.
type ReloadReport struct {
	Fingerprint string `json:"fingerprint"`
}

// Runner runs the commands of one ingestor: it reads them each Poll and
// runs them one at a time, each once. A compare can take minutes: it runs
// beside the other commands (the Executor runs one compare at a time).
type Runner struct {
	C        *Commands
	Ingestor string
	// Boot is the boot id of the process: it knows its own claims by it.
	Boot string
	Exec Executor
	Poll time.Duration
	// Only are the kinds that the process runs; empty is all.
	Only []string
	// LeaseTTL is how long a replay that repeats until stopped runs after
	// the last renewal of Main; 0 is MinRunLease.
	LeaseTTL time.Duration
	// LeaderEpoch reads the term of the Main that leads now. A command of
	// an earlier term is refused.
	LeaderEpoch func(context.Context) (uint64, error)
	lease       leaseWatch
	// done are the commands that this process ran or skipped, with the
	// time, to read each one once.
	done map[string]time.Time
	// swept is the time of the last removal of old records.
	swept time.Time
	// beside are the compares that run.
	beside sync.WaitGroup
}

// Run reads and runs the commands until ctx ends.
func (r *Runner) Run(ctx context.Context) {
	defer r.beside.Wait()
	t := time.NewTicker(r.Poll)
	defer t.Stop()
	for {
		err := opstat.Task(ctx, "commands", func() error { return r.Step(ctx, time.Now()) })
		if err != nil && ctx.Err() == nil {
			slog.WarnContext(ctx, "commands: read", "err", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// Step runs the new commands once, and removes the old records.
func (r *Runner) Step(ctx context.Context, now time.Time) error {
	start := time.Now()
	if r.done == nil {
		r.done = map[string]time.Time{}
	}
	r.watchLease(ctx, now)
	ids, err := r.C.pending(ctx, r.Ingestor)
	if err != nil {
		return err
	}
	for _, id := range ids {
		if _, ok := r.done[id]; ok {
			continue
		}
		// A command before this one can take a minute: the expiry needs the
		// time of now.
		if r.run(ctx, id, now.Add(time.Since(start))) {
			r.done[id] = now
		}
	}
	for id, at := range r.done {
		if now.Sub(at) > 2*CommandTTL {
			delete(r.done, id)
		}
	}
	if now.Sub(r.swept) >= CommandTTL {
		r.swept = now
		r.sweep(ctx, now)
	}
	return nil
}

// resultKeep is how long an ingestor keeps a result: longer than the
// longest command.
const resultKeep = 10 * time.Minute

// sweep removes the results older than resultKeep, the commands that
// Main left (it crashed) and the audit records older than AuditKeep. The
// ids hold the time: it reads no objects.
func (r *Runner) sweep(ctx context.Context, now time.Time) {
	for _, s := range []struct {
		prefix string
		keep   time.Duration
	}{
		{r.C.resPrefix(r.Ingestor), resultKeep},
		{r.C.cmdPrefix(r.Ingestor), 2 * CommandTTL},
		{r.C.auditPrefix(r.Ingestor), AuditKeep},
	} {
		ids, err := r.C.keys(ctx, s.prefix)
		if err != nil {
			slog.WarnContext(ctx, "commands: list old records", "err", err)
			continue
		}
		for _, id := range ids {
			if t := idTime(id); t.IsZero() || now.Sub(t) <= s.keep {
				break // oldest first
			}
			_ = r.C.st.Delete(ctx, s.prefix+id+".json")
		}
	}
}

// run claims one command, runs it and writes its result and audit record.
// A command that a result exists for ran before (or runs in another boot
// of this ingestor): it is not run again. False when the storage did not
// answer before the run: the next step tries again.
func (r *Runner) run(ctx context.Context, id string, now time.Time) bool {
	if objstore.CheckPart("command", id) != nil {
		return true
	}
	data, _, err := r.C.st.Get(ctx, r.C.cmdPrefix(r.Ingestor)+id+".json", maxCommand)
	if err != nil {
		return errors.Is(err, objstore.ErrNotFound) // Main withdrew it
	}
	out := CommandResult{ID: id, Ingestor: r.Ingestor, Boot: r.Boot, Created: idTime(id).UTC()}
	var cmd Command
	if err := json.Unmarshal(data, &cmd); err != nil || cmd.Version != CommandVersion {
		r.finish(ctx, cmd, out, StatusRefused, errors.New("the command cannot be read"))
		return true
	}
	out.Kind, out.Actor, out.Created = cmd.Kind, cmd.Actor, cmd.Created
	switch {
	case cmd.ID != id:
		r.finish(ctx, cmd, out, StatusRefused, errors.New("the command id does not match its key"))
		return true
	case now.Sub(cmd.Expires) > CommandTTL:
		return true // Main gave up long ago; the sweep removes it
	case now.After(cmd.Expires):
		r.finish(ctx, cmd, out, StatusExpired, errors.New("the command expired before it started"))
		return true
	}
	late, err := r.late(ctx, cmd)
	if err != nil {
		slog.WarnContext(ctx, "commands: read the leader of Main", "command", id, "err", err)
		return false
	}
	if err := errors.Join(cmd.check(), r.runs(cmd.Kind), late); err != nil {
		r.finish(ctx, cmd, out, StatusRefused, err)
		return true
	}
	out.Status, out.Started = StatusRunning, time.Now().UTC()
	if ok, err := r.claim(ctx, out); err != nil {
		slog.WarnContext(ctx, "commands: claim", "command", id, "err", err)
		return false
	} else if !ok {
		return true
	}
	if cmd.Kind == KindCompare {
		r.beside.Go(func() { r.do(ctx, cmd, out) })
	} else {
		r.do(ctx, cmd, out)
	}
	return true
}

// do runs a command that this process claimed.
func (r *Runner) do(ctx context.Context, cmd Command, out CommandResult) {
	run, cancel := context.WithTimeout(ctx, kindDeadline[cmd.Kind])
	defer cancel()
	err := r.exec(run, cmd, &out)
	status := StatusOK
	if err != nil {
		status = StatusFailed
	}
	r.finish(ctx, cmd, out, status, err)
}

// runs tells whether this process runs the commands of kind.
func (r *Runner) runs(kind string) error {
	if len(r.Only) > 0 && !slices.Contains(r.Only, kind) {
		return fmt.Errorf("this process does not run %q", kind)
	}
	return nil
}

// late is an error for a command of a Main that does not lead any more. err
// tells that the leader is not known.
func (r *Runner) late(ctx context.Context, cmd Command) (late, err error) {
	if cmd.LeaderEpoch == 0 || r.LeaderEpoch == nil {
		return nil, nil
	}
	epoch, err := r.LeaderEpoch(ctx)
	if err != nil {
		return nil, err
	}
	if epoch > cmd.LeaderEpoch {
		return errors.New("the command is from a Main that does not lead any more"), nil
	}
	return nil, nil
}

// claim writes the running result if no result exists; false when another
// boot has the command. A failed write can be in the storage (a lost
// answer): the result there is then the claim of this process, with its
// Boot.
func (r *Runner) claim(ctx context.Context, out CommandResult) (bool, error) {
	out.Version = CommandVersion
	data, err := json.Marshal(out)
	if err != nil {
		return false, err
	}
	_, err = r.C.st.Create(ctx, r.C.resPrefix(r.Ingestor)+out.ID+".json", data)
	if err == nil {
		return true, nil
	}
	cur, rerr := r.C.Result(ctx, r.Ingestor, out.ID)
	switch {
	case rerr == nil:
		return cur.Status == StatusRunning && cur.Boot != "" && cur.Boot == r.Boot, nil
	case errors.Is(rerr, objstore.ErrNotFound):
		return false, err // not written: the next step tries again
	}
	return false, rerr
}

func (r *Runner) exec(ctx context.Context, cmd Command, out *CommandResult) error {
	var rep any
	var err error
	switch cmd.Kind {
	case KindSend:
		out.Result, err = r.Exec.Send(ctx, *cmd.Send)
		return err
	case KindDestinationTest:
		rep, err = r.Exec.TestDestination(ctx, cmd.Destination)
	case KindDestinationBatches:
		rep, err = r.Exec.DestinationBatches(cmd.Destination)
	case KindLoadStart:
		rep, err = r.Exec.StartLoad(cmd.Spec)
	case KindRunStop:
		rep, err = r.Exec.StopRun(cmd.Run, cmd.RunID)
	case KindReload:
		rep, err = r.Exec.Reload()
	case KindReplayStart:
		rep, err = r.Exec.StartReplay(cmd.Spec, *cmd.Items)
	case KindCompare:
		rep, err = r.Exec.Compare(ctx, cmd.Spec, *cmd.Items)
	}
	if err != nil {
		return err
	}
	out.Report, err = json.Marshal(rep)
	return err
}

// finish writes the result and the audit record, also when the ingestor
// stops during the run.
func (r *Runner) finish(parent context.Context, cmd Command, out CommandResult, status string, err error) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(parent), 10*time.Second)
	defer cancel()
	out.Version, out.Status, out.Done = CommandVersion, status, time.Now().UTC()
	observeCommand(out.Kind, status, out.Done.Sub(out.Started))
	if err != nil {
		out.Error = err.Error()
		if re, ok := errors.AsType[reasonError](err); ok {
			out.Reason = re.reason
		}
	}
	data, merr := json.Marshal(out)
	if merr == nil {
		_, merr = r.C.st.Put(ctx, r.C.resPrefix(r.Ingestor)+out.ID+".json", data)
	}
	if merr != nil {
		slog.WarnContext(ctx, "commands: write the result", "command", out.ID, "err", merr)
	}
	a := AuditRecord{
		ID: out.ID, Ingestor: r.Ingestor, Kind: out.Kind, Actor: out.Actor, Target: cmd.target(), Status: status,
		Created: out.Created, Started: out.Started, Done: out.Done, Error: out.Error,
	}
	if len(a.Error) > 300 {
		a.Error = a.Error[:300]
	}
	data, merr = json.Marshal(a)
	if merr == nil {
		_, merr = r.C.st.Put(ctx, r.C.auditPrefix(r.Ingestor)+out.ID+".json", data)
	}
	if merr != nil {
		slog.WarnContext(ctx, "commands: write the audit record", "command", out.ID, "err", merr)
	}
	slog.InfoContext(ctx, "command", "id", out.ID, "kind", out.Kind, "actor", out.Actor, "target", a.Target,
		"status", status)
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

// Actor is who the audit shows for a request of Main: the signed-in user
// and, when it is the MCP server, the caller that it acts for. Use SignedIn
// to check permissions, because a client can write any caller.
func Actor(ctx context.Context) string {
	if c := caller.Of(ctx); c != "" {
		return SignedIn(ctx) + " for " + c
	}
	return SignedIn(ctx)
}

// SignedIn is the signed-in user of the request of Main.
func SignedIn(ctx context.Context) string {
	if u := auth.UserOf(ctx); u != nil {
		return u.Method + ":" + u.Name
	}
	return "anonymous"
}

// Do writes cmd for ingestor ing and waits for its result. A failed
// command is an error.
func (m *Remote) Do(ctx context.Context, ing string, cmd Command) (CommandResult, error) {
	start, status := time.Now(), opstat.Error
	defer func() { observeCommand(cmd.Kind, status, time.Since(start)) }()
	cmd.Actor = Actor(ctx)
	id, err := m.C.Submit(ctx, ing, cmd, start)
	if err != nil {
		return CommandResult{}, err
	}
	out, err := m.C.Wait(ctx, ing, id, m.Poll)
	if err != nil {
		return out, err
	}
	status = out.Status
	if status != StatusOK {
		return out, &CommandError{Instance: ing, Status: out.Status, Reason: out.Reason, Msg: out.Error}
	}
	return out, nil
}

// observeCommand counts a command. The kind can come from the shared
// storage: an unknown one is "other".
func observeCommand(kind, status string, d time.Duration) {
	if _, ok := kindDeadline[kind]; !ok {
		kind = "other"
	}
	opstat.Commands.Observe(max(d, 0), kind, status)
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
	out, err := m.Do(ctx, ing, Command{Kind: KindSend, Send: &req})
	if err != nil {
		return nil, err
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

// Destination runs a destination kind (KindDestinationTest,
// KindDestinationBatches) on ingestor ing, or on a running ingestor that
// has the destination when ing is empty. It returns the ingestor and
// the report (the JSON of the standalone answer).
func (m *Remote) Destination(ctx context.Context, kind, ing, name string) (id string, rep json.RawMessage, err error) {
	ing, err = m.Target(ctx, ing, name)
	if err != nil {
		return "", nil, err
	}
	out, err := m.Do(ctx, ing, Command{Kind: kind, Destination: name})
	return ing, out.Report, err
}

// Reload makes the ingestor or analyzer id read its config file again.
func (m *Remote) Reload(ctx context.Context, id string) (ReloadReport, error) {
	var rep ReloadReport
	id, err := m.Target(ctx, id, "")
	if err != nil {
		return rep, err
	}
	out, err := m.Do(ctx, id, Command{Kind: KindReload})
	if err != nil {
		return rep, err
	}
	err = json.Unmarshal(out.Report, &rep)
	return rep, err
}

// Target is the ingestor of a command: ing when it is set, else a running
// ingestor that has the destination dest (any one for an empty dest).
func (m *Remote) Target(ctx context.Context, ing, dest string) (string, error) {
	if ing != "" {
		if err := objstore.CheckPart("instance", ing); err != nil {
			return "", err
		}
	}
	now := time.Now()
	snap, err := m.View.Get(ctx, now)
	if ing != "" {
		if err == nil && snap.commandsOff(ing) {
			return "", errCommandsOff(ing)
		}
		return ing, nil // the ingestor answers, also when the view fails
	}
	if err != nil {
		return "", err
	}
	var req compose.SendRequest
	req.Target.Destination = dest
	if dest == "" {
		req.Route = "proxy"
	}
	return pickIngestor(snap, req, now.Add(-m.Settle))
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
// settled boot has the destination. An ingestor with
// shared_storage.disable_commands never gets one.
func pickIngestor(s *Snapshot, req compose.SendRequest, settled time.Time) (string, error) {
	dest := req.Target.Destination
	running, fresh, off := false, "", ""
	for _, in := range s.Instances {
		if in.Older || in.Health != registry.HealthUp || in.Details == nil || in.Details.Ingestor == nil {
			continue
		}
		running = true
		if req.Route != "proxy" && !hasDestination(in.Details.Ingestor, dest) {
			continue
		}
		if in.Details.Ingestor.CommandsDisabled {
			off = in.Instance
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
	if off != "" {
		return "", errCommandsOff(off)
	}
	if !running {
		return "", errors.New("no running ingestor")
	}
	return "", forwarder.ErrNotFound
}

func errCommandsOff(ingestor string) error {
	return fmt.Errorf("ingestor %s does not take commands (shared_storage.disable_commands)", ingestor)
}

// commandsOff tells whether the current boot of the ingestor has
// shared_storage.disable_commands.
func (s *Snapshot) commandsOff(ingestor string) bool {
	for _, in := range s.Instances {
		if in.Instance != ingestor || in.Older || in.Details == nil {
			continue
		}
		if d := in.Details.Analyzer; d != nil {
			return d.CommandsDisabled
		}
		return in.Details.Ingestor != nil && in.Details.Ingestor.CommandsDisabled
	}
	return false
}

func hasDestination(d *IngestorDetails, name string) bool {
	for _, x := range d.Destinations {
		if x.Name == name {
			return true
		}
	}
	return false
}
