package cluster

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"hash/fnv"
	"slices"
	"sort"
	"strconv"
	"sync"
	"time"

	"github.com/eenchev/otel-swissknife/internal/arrow"
	"github.com/eenchev/otel-swissknife/internal/cached"
	"github.com/eenchev/otel-swissknife/internal/capture"
	"github.com/eenchev/otel-swissknife/internal/cardinality"
	"github.com/eenchev/otel-swissknife/internal/findstore"

	"github.com/eenchev/otel-swissknife/internal/flow"
	"github.com/eenchev/otel-swissknife/internal/history"
	"github.com/eenchev/otel-swissknife/internal/model"
	"github.com/eenchev/otel-swissknife/internal/objstore"
	"github.com/eenchev/otel-swissknife/internal/par"
	"github.com/eenchev/otel-swissknife/internal/pipeline"
	"github.com/eenchev/otel-swissknife/internal/stats"
)

// LiveVersion is the schema version of the live records.
const LiveVersion = 1

// maxLive is the largest live record.
const maxLive = 16 << 20

// LiveRequests is the most recent requests per signal in a live record.
const LiveRequests = 50

// liveParallel is the most live records that Main reads at the same time.
const liveParallel = 16

// Live is what a process shows of its traffic. An ingestor writes the
// stats and the newest requests of each signal (the headers redacted, no
// payloads) and its pipeline map; an analyzer writes the findings of its
// live analysers. Each process writes only its own record:
// live/v1/<tenant>/<instance>.json.
type Live struct {
	Version  int    `json:"version"`
	Instance string `json:"instance_id"`
	Boot     string `json:"boot_id"`
	// Started is the start of the boot: Main tells from it whether the
	// counters of a boot are all after a reset.
	Started time.Time                   `json:"started,omitzero"`
	Updated time.Time                   `json:"updated"`
	Signals map[model.Signal]LiveSignal `json:"signals,omitempty"`
	// History has the steps in progress of the stats history of an
	// ingestor: Main adds them to the stored steps.
	History []history.Progress `json:"history,omitempty"`
	// Map and Pipeline are set by an ingestor, Findings by an analyzer.
	// Pipeline holds the API answers of the pipeline parts (receivers,
	// processors, sampling, destinations), redacted as the API is.
	Map      *LiveMap                   `json:"map,omitempty"`
	Pipeline map[string]json.RawMessage `json:"pipeline,omitempty"`
	Findings *Findings                  `json:"findings,omitempty"`
	// Captures and Totals are the counts of the captures and of the findings
	// of an analyzer, for the self-metrics of Main.
	Captures []capture.Traffic `json:"captures,omitempty"`
	Totals   pipeline.Totals   `json:"totals,omitempty"`
	// Config is the config that the process runs now, as YAML with the
	// secrets redacted.
	Config string `json:"config,omitempty"`
	// Arrow is the OTel Arrow sizes of an ingestor that uses Arrow.
	Arrow *arrow.Report `json:"arrow,omitempty"`
}

// LiveSignal is the live part of one signal.
type LiveSignal struct {
	Detail     stats.Detail       `json:"detail"`
	Attributes stats.Attributes   `json:"attributes"`
	Requests   []flow.RequestView `json:"requests"`
}

// LiveStore reads and writes the live records of one tenant.
type LiveStore struct {
	st     objstore.Store
	tenant string

	mu sync.Mutex
	// seen are the records of the last Load, by key: Load reads a record
	// again only when it changed.
	seen map[string]seenLive
}

type seenLive struct {
	version string
	live    *Live
}

// NewLiveStore returns the live store of tenant.
func NewLiveStore(st objstore.Store, tenant string) (*LiveStore, error) {
	if err := objstore.CheckPart("tenant", tenant); err != nil {
		return nil, err
	}
	return &LiveStore{st: st, tenant: tenant}, nil
}

func (s *LiveStore) prefix() string { return "live/v1/" + s.tenant + "/" }

func (s *LiveStore) key(instance string) string { return s.prefix() + instance + ".json" }

// Publish writes the record of l.Instance (the ingestor only).
func (s *LiveStore) Publish(ctx context.Context, l *Live) error {
	if err := objstore.CheckPart("instance", l.Instance); err != nil {
		return err
	}
	l.Version = LiveVersion
	data, err := json.Marshal(l)
	if err != nil {
		return err
	}
	if len(data) > maxLive {
		return fmt.Errorf("live: %d bytes, the limit is %d", len(data), maxLive)
	}
	_, err = s.st.Put(ctx, s.key(l.Instance), data)
	return err
}

// Remove removes the record of instance, when the ingestor stops.
func (s *LiveStore) Remove(ctx context.Context, instance string) error {
	return s.st.Delete(ctx, s.key(instance))
}

// Prune removes the records that were written before cutoff (Main only)
// and returns their count.
func (s *LiveStore) Prune(ctx context.Context, cutoff time.Time) (int, error) {
	objs, err := objstore.ListAll(ctx, s.st, s.prefix())
	if err != nil {
		return 0, err
	}
	n := 0
	for _, o := range objs {
		if o.Modified.Before(cutoff) {
			if err := s.st.Delete(ctx, o.Key); err != nil {
				return n, err
			}
			n++
		}
	}
	return n, nil
}

// Load returns the records that are newer than now - maxAge. It reads the
// ones that changed since the last call, in parallel. The callers must not
// change what the records point to.
func (s *LiveStore) Load(ctx context.Context, now time.Time, maxAge time.Duration) ([]Live, []error, error) {
	objs, err := objstore.ListAll(ctx, s.st, s.prefix())
	if err != nil {
		return nil, nil, err
	}
	objs = slices.DeleteFunc(objs, func(o objstore.Object) bool { return now.Sub(o.Modified) > maxAge })
	s.mu.Lock()
	old := s.seen
	s.mu.Unlock()
	out, errs := make([]*Live, len(objs)), make([]error, len(objs))
	par.Each(len(objs), liveParallel, func(i int) {
		if l, ok := old[objs[i].Key]; ok && l.version == objs[i].Version() {
			out[i] = l.live
			return
		}
		out[i], errs[i] = s.read(ctx, objs[i].Key)
	})
	next := make(map[string]seenLive, len(objs))
	for i, l := range out {
		if l != nil {
			next[objs[i].Key] = seenLive{objs[i].Version(), l}
		}
	}
	s.mu.Lock()
	s.seen = next
	s.mu.Unlock()
	var lives []Live
	var bad []error
	for i, l := range out {
		switch {
		case errs[i] != nil && !errors.Is(errs[i], objstore.ErrNotFound):
			bad = append(bad, errs[i])
		case l != nil && now.Sub(l.Updated) <= maxAge:
			lives = append(lives, *l)
		}
	}
	sort.Slice(lives, func(i, j int) bool { return lives[i].Instance < lives[j].Instance })
	return lives, bad, nil
}

func (s *LiveStore) read(ctx context.Context, k string) (*Live, error) {
	data, _, err := s.st.Get(ctx, k, maxLive)
	if err != nil {
		return nil, err
	}
	var l Live
	if err := json.Unmarshal(data, &l); err != nil {
		return nil, fmt.Errorf("live: %s: %w", k, err)
	}
	if l.Version != LiveVersion || k != s.key(l.Instance) {
		// A record must name the key that it is in: an ingestor cannot
		// speak for another one.
		return nil, fmt.Errorf("live: %s: not a live record of version %d", k, LiveVersion)
	}
	return &l, nil
}

// LiveView is Main's view of the traffic of the ingestors. It reads the
// shared storage at most once per TTL.
type LiveView struct {
	s      *LiveStore
	maxAge time.Duration
	// ForgetAfter removes the records that are older, at most once per
	// hour (0: keep). A process that stops without a clean shutdown, or
	// that gets a new id at each start, leaves its record.
	ForgetAfter time.Duration
	// Resets keeps the logical resets of Main; nil: no resets.
	Resets *ResetStore
	// History is the stats history of the ingestors; nil when it is off.
	History *History
	// Durable reads the committed findings of the partitions
	// (docs/analyzer.md#durable-findings); nil: the findings come from the
	// live records of the analyzers.
	Durable *findstore.Reader

	last       cached.Value[[]Live]
	lastResets cached.Value[Resets]
	pruned     time.Time // only the reads of last use it, one at a time

	// merged is the series of the partitions mergedOf: a snapshot does not
	// change, so the same partitions have the same series.
	seriesMu sync.Mutex
	merged   *cardinality.Tracker
	mergedOf []*cardinality.Tracker
}

// NewLiveView makes the view. A record older than maxAge is from an
// ingestor that stopped: the view leaves it out.
func NewLiveView(s *LiveStore, ttl, maxAge time.Duration) *LiveView {
	return &LiveView{
		s: s, maxAge: maxAge, ForgetAfter: 24 * time.Hour,
		last: cached.Value[[]Live]{TTL: ttl}, lastResets: cached.Value[Resets]{TTL: ttl},
	}
}

// Get returns the live records, read again when they are older than the
// TTL. A failed read keeps the old records.
func (v *LiveView) Get(ctx context.Context, now time.Time) ([]Live, error) {
	lives, ok, err := v.last.Get(ctx, now, func(ctx context.Context) ([]Live, error) { return v.load(ctx, now) })
	if !ok {
		return nil, err
	}
	return lives, nil
}

func (v *LiveView) load(ctx context.Context, now time.Time) ([]Live, error) {
	lives, _, err := v.s.Load(ctx, now, v.maxAge)
	if err != nil {
		return nil, err
	}
	if v.ForgetAfter > 0 && now.Sub(v.pruned) >= time.Hour {
		v.pruned = now
		_, _ = v.s.Prune(ctx, now.Add(-v.ForgetAfter))
	}
	return lives, nil
}

// Detail is the merged detail of sig over the ingestors.
func (v *LiveView) Detail(ctx context.Context, sig model.Signal, top int) (stats.Detail, error) {
	lives, err := v.Get(ctx, time.Now())
	if err != nil {
		return stats.Detail{}, err
	}
	all, err := v.resets(ctx, time.Now())
	if err != nil {
		return stats.Detail{}, err
	}
	rs, reset := all.Stats[sig]
	exact := true
	ds := make([]stats.Detail, 0, len(lives))
	for i := range lives {
		if s, ok := lives[i].Signals[sig]; ok {
			if reset {
				exact = rs.adjust(&lives[i], &s.Detail) && exact
			}
			ds = append(ds, s.Detail)
		}
	}
	d := stats.MergeDetails(ds, top)
	if len(ds) == 0 {
		d.Summary = stats.Summary{Signal: sig, ItemNoun: sig.ItemNoun()}
	}
	if reset {
		d.Reset = &stats.ResetInfo{Time: rs.Time, Actor: rs.Actor, Approximate: !exact, NotReset: stats.NotReset}
	}
	return d, nil
}

// Attributes is the merged attribute catalog of sig.
func (v *LiveView) Attributes(ctx context.Context, sig model.Signal) (stats.Attributes, error) {
	lives, err := v.Get(ctx, time.Now())
	if err != nil {
		return stats.Attributes{}, err
	}
	as := make([]stats.Attributes, 0, len(lives))
	for i := range lives {
		as = append(as, lives[i].Signals[sig].Attributes)
	}
	return stats.MergeAttributes(as), nil
}

// Requests is the newest requests of sig over the ingestors, newest
// first. status keeps only the requests with that status; limit <= 0 keeps
// all. Each request gets an id that is unique over the ingestors, and the
// ingestor in its source.
func (v *LiveView) Requests(
	ctx context.Context, sig model.Signal, status string, limit int,
) ([]flow.RequestView, error) {
	lives, err := v.Get(ctx, time.Now())
	if err != nil {
		return nil, err
	}
	res, err := v.resets(ctx, time.Now())
	if err != nil {
		return nil, err
	}
	out := []flow.RequestView{}
	for i := range lives {
		l := &lives[i]
		for _, r := range l.Signals[sig].Requests {
			if status != "" && r.Status != status {
				continue
			}
			r.ID = requestID(l.Instance, l.Boot, r.ID)
			if r.Source == nil {
				r.Source = &flow.Source{Ingestor: l.Instance, Boot: l.Boot}
			}
			out = append(out, r)
		}
	}
	out = since(out, res, resetRequests, func(r *flow.RequestView) (model.Signal, time.Time) { return sig, r.Received })
	sort.SliceStable(out, func(i, j int) bool { return out[i].Received.After(out[j].Received) })
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

// requestID is a stable id of a request of one ingestor boot, below 2^53:
// JavaScript reads it without a loss.
func requestID(instance, boot string, id uint64) uint64 {
	h := fnv.New64a()
	_, _ = h.Write([]byte(instance + "/" + boot + "/" + strconv.FormatUint(id, 10)))
	return h.Sum64() & (1<<53 - 1)
}

// Pipelines is one part of the pipeline of each running ingestor.
func (v *LiveView) Pipelines(ctx context.Context, part string) ([]json.RawMessage, error) {
	lives, err := v.Get(ctx, time.Now())
	if err != nil {
		return nil, err
	}
	var out []json.RawMessage
	for i := range lives {
		if raw, ok := lives[i].Pipeline[part]; ok {
			out = append(out, raw)
		}
	}
	return out, nil
}

// Config is the redacted config that an ingestor or an analyzer runs now
// ("" is the first ingestor).
func (v *LiveView) Config(ctx context.Context, instance string) (string, error) {
	lives, err := v.Get(ctx, time.Now())
	if err != nil {
		return "", err
	}
	for i := range lives {
		l := &lives[i]
		if l.Config != "" && (l.Instance == instance || (instance == "" && l.Pipeline != nil)) {
			return l.Config, nil
		}
	}
	return "", noInstance(instance)
}

// noInstance is the error for an instance without a live record.
func noInstance(instance string) error {
	if instance == "" {
		return errors.New("no running ingestor shows its pipeline")
	}
	return fmt.Errorf("%q is not running", instance)
}

// Pipeline is part of the pipeline of the ingestor instance ("" is the
// first ingestor).
func (v *LiveView) Pipeline(ctx context.Context, instance, part string) (json.RawMessage, error) {
	lives, err := v.Get(ctx, time.Now())
	if err != nil {
		return nil, err
	}
	for i := range lives {
		l := &lives[i]
		if l.Pipeline == nil || (instance != "" && l.Instance != instance) {
			continue
		}
		if raw, ok := l.Pipeline[part]; ok {
			return raw, nil
		}
	}
	return nil, noInstance(instance)
}
