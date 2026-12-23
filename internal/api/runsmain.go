package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/eenchev/otel-swissknife/internal/capture"
	"github.com/eenchev/otel-swissknife/internal/cluster"
	"github.com/eenchev/otel-swissknife/internal/compose"
	"github.com/eenchev/otel-swissknife/internal/forwarder"
)

// On Main, replay, the load generator and the backend compare run on one
// ingestor as a command (docs/cluster.md#commands-from-main): Main has
// the captures, the ingestor has the destinations. Main reads the runs
// from the live records of the ingestors.

// errNoCommands is the answer of Main without the command store.
var errNoCommands = badRequest(errors.New("main has no destinations, and it cannot send commands to the ingestors"))

// maxItemBytes caps the items that Main sends with one command.
const maxItemBytes = 24 << 20

// mainRuns are the runs of one kind on the ingestors.
type mainRuns struct {
	s    *Server
	run  string // cluster.RunLoads or cluster.RunReplays
	kind string // the start kind
	// unknown is the error of the standalone role for an unknown run.
	unknown error
}

// runSpec are the fields of a run or compare spec that Main reads.
type runSpec struct {
	Capture      string    `json:"capture"`
	Source       string    `json:"source"`
	From         time.Time `json:"from"`
	To           time.Time `json:"to"`
	Destination  string    `json:"destination"`
	Destinations []string  `json:"destinations"`
	Limit        int       `json:"limit"`
	// Target is the target of a load (compose.SendRequest).
	Target struct {
		Destination string `json:"destination"`
	} `json:"target"`
}

func (rs runSpec) dest() string {
	switch {
	case rs.Destination != "":
		return rs.Destination
	case len(rs.Destinations) > 0:
		return rs.Destinations[0]
	}
	return rs.Target.Destination
}

// specOf reads the fields of a spec that Main needs.
func specOf(spec any) (json.RawMessage, runSpec, error) {
	raw, err := json.Marshal(spec)
	if err != nil {
		return nil, runSpec{}, err
	}
	var rs runSpec
	err = json.Unmarshal(raw, &rs)
	return raw, rs, err
}

// start runs the start command on the ingestor of ?instance=, or on a
// running ingestor that has the destination.
func (m mainRuns) start(r *http.Request, typed any) (liveRun, error) {
	if m.s.Remote == nil {
		return liveRun{}, errNoCommands
	}
	spec, rs, err := specOf(typed)
	if err != nil {
		return liveRun{}, err
	}
	cmd := cluster.Command{Kind: m.kind, Spec: spec}
	if m.kind == cluster.KindReplayStart {
		if cmd.Items, _, err = m.s.itemSet(rs, 0); err != nil {
			return liveRun{}, err
		}
	}
	out, err := m.s.remoteRun(r, cmd, rs.dest())
	if err != nil {
		return liveRun{}, err
	}
	return m.remember(out), nil
}

// remember keeps the answer of an ingestor about a run until its live
// record shows it.
func (m mainRuns) remember(out cluster.CommandResult) liveRun {
	x := liveRun{out.Ingestor, out.Report}
	m.s.newRuns.add(m.run, x, out.Done)
	return x
}

// sendTo is the error of a send to dest on Main, with the text of the
// standalone role when no ingestor has dest.
func sendTo(dest string, err error) error {
	switch {
	case !errors.Is(err, forwarder.ErrNotFound):
		return err
	case dest == "":
		return compose.ErrNoTarget
	}
	return compose.ErrUnknownTarget(dest)
}

// remoteRun writes cmd for the target ingestor and returns its result.
func (s *Server) remoteRun(r *http.Request, cmd cluster.Command, dest string) (cluster.CommandResult, error) {
	ing, err := s.Remote.Target(r.Context(), r.URL.Query().Get("instance"), dest)
	if err != nil {
		return cluster.CommandResult{}, badRequest(sendTo(dest, err))
	}
	out, err := s.Remote.Do(r.Context(), ing, cmd)
	if err != nil {
		return out, remoteFailed(err)
	}
	return out, nil
}

// itemSet reads the items of a spec from the captures of Main, oldest
// first, the newest limit when limit > 0. skipped is the number of the items
// over the limit.
func (s *Server) itemSet(rs runSpec, limit int) (set *cluster.ItemSet, skipped int, err error) {
	sig, recs, err := s.P.Captures.Items(rs.Capture, rs.Source, rs.From, rs.To)
	if errors.Is(err, capture.ErrNotFound) {
		return nil, 0, httpError{http.StatusNotFound, err.Error()}
	}
	if err != nil {
		return nil, 0, badRequest(err)
	}
	if len(recs) == 0 {
		return nil, 0, badRequest(errors.New("the capture has no items in this range"))
	}
	if limit > 0 && len(recs) > limit {
		skipped = len(recs) - limit
		recs = recs[skipped:]
	}
	set = &cluster.ItemSet{Signal: string(sig), Records: make([]json.RawMessage, 0, len(recs))}
	size := 0
	for _, rec := range recs {
		b, err := rec.Saved()
		if err != nil {
			return nil, 0, err
		}
		if size += len(b); size > maxItemBytes {
			return nil, 0, badRequest(fmt.Errorf("the items are more than %d MiB: use a shorter range or a limit",
				maxItemBytes>>20))
		}
		set.Records = append(set.Records, b)
	}
	return set, skipped, nil
}

// liveRun is one run in the live record of an ingestor.
type liveRun struct {
	ingestor string
	raw      json.RawMessage
}

// list reads the runs from the live records of the ingestors, newest first.
func (m mainRuns) list(r *http.Request) ([]liveRun, error) {
	lives, err := m.s.Live.Get(r.Context(), time.Now())
	if err != nil {
		return nil, err
	}
	var out []liveRun
	for _, l := range lives {
		var runs []json.RawMessage
		if raw := l.Pipeline[m.run]; len(raw) == 0 || json.Unmarshal(raw, &runs) != nil {
			continue
		}
		for _, x := range runs {
			out = append(out, liveRun{l.Instance, x})
		}
	}
	return m.s.newRuns.merge(m.run, out, lives), nil
}

// find is the run with the id (on ?instance= when it is set). Each
// ingestor numbers its own runs: an id alone can name two runs.
func (m mainRuns) find(r *http.Request, id string) (liveRun, error) {
	runs, err := m.list(r)
	if err != nil {
		return liveRun{}, err
	}
	only := r.URL.Query().Get("instance")
	var found []liveRun
	for _, x := range runs {
		if x.fields().ID == id && (only == "" || only == x.ingestor) {
			found = append(found, x)
		}
	}
	switch len(found) {
	case 0:
		return liveRun{}, httpError{http.StatusNotFound, m.unknown.Error()}
	case 1:
		return found[0], nil
	}
	return liveRun{}, httpError{http.StatusConflict, fmt.Sprintf("%d ingestors have a run %s: set instance (%s has one)",
		len(found), id, found[0].ingestor)}
}

// stop runs the stop command on the ingestor of the run. With ?instance=
// it also stops a run that another Main started just now.
func (m mainRuns) stop(r *http.Request, id string) (liveRun, error) {
	if m.s.Remote == nil {
		return liveRun{}, errNoCommands
	}
	ing := r.URL.Query().Get("instance")
	if ing == "" {
		x, err := m.find(r, id)
		if err != nil {
			return x, err
		}
		ing = x.ingestor
	}
	ing, err := m.s.Remote.Target(r.Context(), ing, "")
	if err != nil {
		return liveRun{}, badRequest(err)
	}
	out, err := m.s.Remote.Do(r.Context(), ing, cluster.Command{Kind: cluster.KindRunStop, Run: m.run, RunID: id})
	if err != nil {
		return liveRun{ingestor: ing}, remoteFailed(err)
	}
	return m.remember(out), nil
}

// withIngestor decodes a run of an ingestor, with the ingestor set.
func withIngestor[T any](raw json.RawMessage, ing string) (T, error) {
	var out T
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		return out, err
	}
	m["ingestor"] = ing
	b, err := json.Marshal(m)
	if err != nil {
		return out, err
	}
	err = json.Unmarshal(b, &out)
	return out, err
}
