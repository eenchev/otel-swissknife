package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/eenchev/otel-swissknife/internal/capture"
	"github.com/eenchev/otel-swissknife/internal/cluster"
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
func (m mainRuns) start(r *http.Request, typed any) (report json.RawMessage, ingestor string, err error) {
	if m.s.Remote == nil {
		return nil, "", errNoCommands
	}
	spec, rs, err := specOf(typed)
	if err != nil {
		return nil, "", err
	}
	cmd := cluster.Command{Kind: m.kind, Spec: spec}
	if m.kind == cluster.KindReplayStart {
		if cmd.Items, err = m.s.itemSet(rs, 0); err != nil {
			return nil, "", err
		}
	}
	return m.s.remoteRun(r, cmd, rs.dest())
}

// remoteRun writes cmd for the target ingestor and returns its report.
func (s *Server) remoteRun(r *http.Request, cmd cluster.Command, dest string) (
	rep json.RawMessage, id string, err error,
) {
	if s.Remote == nil {
		return nil, "", errNoCommands
	}
	ing, err := s.Remote.Target(r.Context(), r.URL.Query().Get("instance"), dest)
	if err != nil {
		return nil, "", badRequest(err)
	}
	out, err := s.Remote.Do(r.Context(), ing, cmd)
	if err != nil {
		return nil, ing, badRequest(err)
	}
	return out.Report, ing, nil
}

// itemSet reads the items of a spec from the captures of Main, oldest
// first, the newest limit when limit > 0.
func (s *Server) itemSet(rs runSpec, limit int) (*cluster.ItemSet, error) {
	sig, recs, err := s.P.Captures.Items(rs.Capture, rs.Source, rs.From, rs.To)
	if errors.Is(err, capture.ErrNotFound) {
		return nil, httpError{http.StatusNotFound, err.Error()}
	}
	if err != nil {
		return nil, badRequest(err)
	}
	if len(recs) == 0 {
		return nil, badRequest(errors.New("the capture has no items in this range"))
	}
	if limit > 0 && len(recs) > limit {
		recs = recs[len(recs)-limit:]
	}
	set := &cluster.ItemSet{Signal: string(sig), Records: make([]json.RawMessage, 0, len(recs))}
	size := 0
	for _, rec := range recs {
		b, err := rec.Saved()
		if err != nil {
			return nil, err
		}
		if size += len(b); size > maxItemBytes {
			return nil, badRequest(fmt.Errorf("the items are more than %d MiB: use a shorter range or a limit",
				maxItemBytes>>20))
		}
		set.Records = append(set.Records, b)
	}
	return set, nil
}

// liveRun is one run in the live record of an ingestor.
type liveRun struct {
	ingestor string
	raw      json.RawMessage
}

// list reads the runs from the live records of the ingestors.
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
	return out, nil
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
		var v struct {
			ID string `json:"id"`
		}
		if json.Unmarshal(x.raw, &v) == nil && v.ID == id && (only == "" || only == x.ingestor) {
			found = append(found, x)
		}
	}
	switch len(found) {
	case 0:
		return liveRun{}, httpError{http.StatusNotFound, "no ingestor shows the run " + id + " (yet)"}
	case 1:
		return found[0], nil
	}
	return liveRun{}, httpError{http.StatusConflict, fmt.Sprintf("%d ingestors have a run %s: set instance (%s has one)",
		len(found), id, found[0].ingestor)}
}

// stop runs the stop command on the ingestor of the run. With ?instance=
// it also stops a run that is too new for the live records.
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
		return liveRun{ingestor: ing}, badRequest(err)
	}
	return liveRun{ing, out.Report}, nil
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
