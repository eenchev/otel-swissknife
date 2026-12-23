package api

import (
	"errors"
	"net/http"
	"time"

	"github.com/eenchev/otel-swissknife/internal/history"
	"github.com/eenchev/otel-swissknife/internal/storage"
)

func (s *Server) historyRoutes(h route) {
	h("GET /api/v1/stats/{signal}/history",
		do("Get the stats history of one signal: points of one step, totals and top lists", s.statsHistory).
			withQuery("range", "from", "to", "step", "top", "instance"))
	h("DELETE /api/v1/stats/history", do("Remove the stats history of all signals", s.clearHistory))
}

// historyAnswer is the stats history of a signal, with the time before
// which the raw items expired.
type historyAnswer struct {
	history.Result
	// RawHorizon is the oldest capture time that the raw retention keeps;
	// absent when raw items do not expire by age.
	RawHorizon *time.Time `json:"raw_horizon,omitempty"`
}

var errNoHistory = httpError{http.StatusNotFound, "the stats history is off (storage.stats.enabled: false)"}

// queryTime reads an RFC 3339 time; zero when the parameter is empty.
func queryTime(r *http.Request, name string) (time.Time, error) {
	t, err := timeParam(r.URL.Query().Get(name))
	if err != nil {
		return time.Time{}, badRequest(errors.New(name + ": want an RFC 3339 time, for example 2026-12-20T10:00:00Z"))
	}
	return t, nil
}

// durationParam reads a duration such as 30m, 24h or 7d; zero when empty.
func durationParam(r *http.Request, name string) (time.Duration, error) {
	v := r.URL.Query().Get(name)
	if v == "" {
		return 0, nil
	}
	d, err := parseDays(v)
	if err != nil || d <= 0 {
		return 0, badRequest(errors.New(name + ": want a duration, for example 1h or 7d"))
	}
	return d, nil
}

// parseDays reads a Go duration that can also use d (days).
func parseDays(v string) (time.Duration, error) {
	if n := len(v); n > 1 && v[n-1] == 'd' {
		days, err := time.ParseDuration(v[:n-1] + "h")
		return days * 24, err
	}
	return time.ParseDuration(v)
}

func (*Server) historyQuery(r *http.Request) (history.Query, error) {
	sig, err := signalOf(r)
	if err != nil {
		return history.Query{}, err
	}
	q := history.Query{Signal: sig, Top: intParam(r, "top", 20), Instance: r.URL.Query().Get("instance")}
	if q.From, err = queryTime(r, "from"); err != nil {
		return q, err
	}
	if q.To, err = queryTime(r, "to"); err != nil {
		return q, err
	}
	if q.Step, err = durationParam(r, "step"); err != nil {
		return q, err
	}
	rng, err := durationParam(r, "range")
	if err != nil {
		return q, err
	}
	if q.From.IsZero() {
		if rng == 0 {
			rng = time.Hour
		}
		to := q.To
		if to.IsZero() {
			to = time.Now()
		}
		q.From = to.Add(-rng)
	}
	return q, nil
}

func (s *Server) statsHistory(r *http.Request) (historyAnswer, error) {
	if s.History == nil {
		return historyAnswer{}, errNoHistory
	}
	q, err := s.historyQuery(r)
	if err != nil {
		return historyAnswer{}, err
	}
	now := time.Now()
	res, err := s.History.Query(q, now)
	if err != nil {
		if errors.Is(err, history.ErrStep) || errors.Is(err, history.ErrInstance) || res.StepSeconds == 0 {
			return historyAnswer{}, badRequest(err)
		}
		return historyAnswer{}, err
	}
	a := historyAnswer{Result: res}
	if h := s.P.Captures.RawHorizon(now); !h.IsZero() {
		a.RawHorizon = &h
	}
	return a, nil
}

// clearHistory removes the history. On Main, each ingestor and analyzer
// removes its own (docs/cluster.md#remove-the-stats-history).
func (s *Server) clearHistory(r *http.Request) (okAnswer, error) {
	if s.History == nil {
		return okAnswer{}, errNoHistory
	}
	if s.isMain() {
		return s.mainReset(r, func(actor string) error {
			return s.Live.History.ClearAll(r.Context(), actor, time.Now())
		})
	}
	if err := s.History.Clear(time.Now()); err != nil {
		return okAnswer{}, err
	}
	return okAnswer{OK: true}, nil
}

// storageAnswer tells what the store holds: the raw items of the stored
// captures, the raw retention and the stats history.
type storageAnswer struct {
	storage.Stats
	Raw     rawInfo      `json:"raw"`
	History *historyInfo `json:"history,omitempty"`
}

// rawInfo is the retention of the raw items.
type rawInfo struct {
	MaxAge  string `json:"max_age"`
	MaxSize int64  `json:"max_size"`
	// Horizon is the oldest capture time that the age cap keeps.
	Horizon *time.Time `json:"horizon,omitempty"`
}

// historyInfo is what the stats history holds at each step.
type historyInfo struct {
	Levels []history.LevelUsage `json:"levels"`
	// Writes and Failed count the row writes since the start.
	Writes uint64 `json:"writes"`
	Failed uint64 `json:"failed"`
	Error  string `json:"error,omitempty"`
}

// storageStats reads the manifests (or counts the rows), not the items.
// Type memory: no store, the captures stay in memory only.
func (s *Server) storageStats(*http.Request) (storageAnswer, error) {
	out := storageAnswer{Stats: storage.Stats{Type: "memory", Captures: []storage.CaptureStats{}}}
	if st := s.P.Captures.Store(); st != nil {
		var err error
		if out.Stats, err = st.Stats(); err != nil {
			return out, err
		}
	}
	if s.Config != nil {
		raw := s.Config.Storage.Raw
		out.Raw = rawInfo{MaxAge: raw.MaxAge.String(), MaxSize: int64(raw.MaxSize)}
	}
	if h := s.P.Captures.RawHorizon(time.Now()); !h.IsZero() {
		out.Raw.Horizon = &h
	}
	if s.History != nil {
		hi := &historyInfo{}
		var err error
		if hi.Levels, err = s.History.Usage(); err != nil {
			hi.Error = err.Error()
		}
		hi.Writes, hi.Failed = s.History.Writes()
		out.History = hi
	}
	return out, nil
}
