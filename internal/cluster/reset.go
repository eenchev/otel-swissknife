package cluster

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"time"

	"github.com/eenchev/otel-swissknife/internal/arrow"
	"github.com/eenchev/otel-swissknife/internal/model"
	"github.com/eenchev/otel-swissknife/internal/objstore"
	"github.com/eenchev/otel-swissknife/internal/stats"
)

// The logical resets of Main (docs/cluster.md#reset-on-main). Main
// receives nothing and keeps no counters: a reset is a record in the
// shared storage that changes only what Main shows. The ingestors and the
// analyzers keep their counters, their history and their self-metrics.

const (
	// detCardinality is the detector without a signal.
	detCardinality = "cardinality"
	// The pipeline map and the request list reset as the findings do: Main
	// hides the rows from before the reset.
	resetMap      = "map"
	resetRequests = "requests"
)

// ResetDetectors are the detectors and lists that ResetFindings can name.
var ResetDetectors = []string{"checks", "pii", "duplicates", "clockskew", detCardinality, resetMap, resetRequests}

// resetsMaxBytes is the largest reset record.
const resetsMaxBytes = 4 << 20

// resetTries is how often a reset writes again after a conflict.
const resetTries = 3

// Resets is the reset record of a tenant: resets/v1/<tenant>/resets.json.
type Resets struct {
	Version uint64 `json:"version"`
	// Stats are the counter resets by signal.
	Stats map[model.Signal]StatsReset `json:"stats,omitempty"`
	// Findings are the reset epochs by detector and signal
	// ("<detector>/<signal>"; cardinality has no signal).
	Findings map[string]Epoch `json:"findings,omitempty"`
	Arrow    *ArrowReset      `json:"arrow,omitempty"`
}

// Epoch is one reset: when and who.
type Epoch struct {
	Time  time.Time `json:"time"`
	Actor string    `json:"actor"`
}

// StatsReset is a counter reset of one signal, with the counters of each
// ingestor boot at the reset ("<instance>/<boot>").
type StatsReset struct {
	Epoch
	Baselines map[string]stats.Baseline `json:"baselines"`
}

// ArrowReset is a reset of the OTel Arrow sizes, with the counts of each
// ingestor boot at the reset.
type ArrowReset struct {
	Epoch
	Baselines map[string]arrow.Report `json:"baselines"`
}

// ResetStore keeps the reset record. Only Main writes it.
type ResetStore struct {
	st     objstore.Store
	tenant string
}

// NewResetStore opens the reset record of tenant.
func NewResetStore(st objstore.Store, tenant string) (*ResetStore, error) {
	if err := objstore.CheckPart("tenant", tenant); err != nil {
		return nil, err
	}
	return &ResetStore{st: st, tenant: tenant}, nil
}

func (s *ResetStore) key() string { return "resets/v1/" + s.tenant + "/resets.json" }

// Read returns the record and its ETag; no record is version 0.
func (s *ResetStore) Read(ctx context.Context) (Resets, string, error) {
	b, obj, err := s.st.Get(ctx, s.key(), resetsMaxBytes)
	if errors.Is(err, objstore.ErrNotFound) {
		return Resets{}, "", nil
	}
	if err != nil {
		return Resets{}, "", err
	}
	var r Resets
	if err := json.Unmarshal(b, &r); err != nil {
		return Resets{}, "", fmt.Errorf("resets: %w", err)
	}
	return r, obj.ETag, nil
}

// update changes the record with change and writes it, again after a
// conflict with another writer.
func (s *ResetStore) update(ctx context.Context, change func(*Resets)) error {
	for range resetTries {
		r, etag, err := s.Read(ctx)
		if err != nil {
			return err
		}
		change(&r)
		r.Version++
		b, err := json.Marshal(r)
		if err != nil {
			return err
		}
		if etag == "" {
			_, err = s.st.Create(ctx, s.key(), b)
		} else {
			_, err = s.st.Replace(ctx, s.key(), b, etag)
		}
		if errors.Is(err, objstore.ErrExists) || errors.Is(err, objstore.ErrConflict) {
			continue
		}
		return err
	}
	return errors.New("resets: another writer changed the record: try again")
}

// ResetStats resets the counters of sig on Main: the baselines are the
// counters of each live ingestor boot now.
func (v *LiveView) ResetStats(ctx context.Context, sig model.Signal, actor string, now time.Time) error {
	if v.Resets == nil {
		return errors.New("no reset store")
	}
	lives, _, err := v.s.Load(ctx, now, v.maxAge)
	if err != nil {
		return err
	}
	base := map[string]stats.Baseline{}
	for i := range lives {
		l := &lives[i]
		if s, ok := l.Signals[sig]; ok {
			base[l.Instance+"/"+l.Boot] = stats.BaselineOf(s.Detail.Summary)
		}
	}
	err = v.Resets.update(ctx, func(r *Resets) {
		if r.Stats == nil {
			r.Stats = map[model.Signal]StatsReset{}
		}
		r.Stats[sig] = StatsReset{Epoch: Epoch{Time: now.UTC(), Actor: actor}, Baselines: base}
	})
	if err == nil {
		slog.InfoContext(ctx, "stats reset on Main", "signal", sig, "actor", actor, "ingestors", len(base))
		v.forgetResets()
	}
	return err
}

// ResetArrow resets the OTel Arrow sizes on Main, as ResetStats does.
func (v *LiveView) ResetArrow(ctx context.Context, actor string, now time.Time) error {
	if v.Resets == nil {
		return errors.New("no reset store")
	}
	lives, _, err := v.s.Load(ctx, now, v.maxAge)
	if err != nil {
		return err
	}
	base := map[string]arrow.Report{}
	for i := range lives {
		if l := &lives[i]; l.Arrow != nil {
			base[l.Instance+"/"+l.Boot] = *l.Arrow
		}
	}
	err = v.Resets.update(ctx, func(r *Resets) {
		r.Arrow = &ArrowReset{Epoch: Epoch{Time: now.UTC(), Actor: actor}, Baselines: base}
	})
	if err == nil {
		slog.InfoContext(ctx, "arrow sizes reset on Main", "actor", actor, "ingestors", len(base))
		v.forgetResets()
	}
	return err
}

// Arrow is the OTel Arrow sizes of all ingestors for sig ("" is all
// signals), since the last reset.
func (v *LiveView) Arrow(ctx context.Context, sig model.Signal) (arrow.Report, error) {
	lives, err := v.Get(ctx, time.Now())
	if err != nil {
		return arrow.Report{}, err
	}
	res, err := v.resets(ctx, time.Now())
	if err != nil {
		return arrow.Report{}, err
	}
	var rs []arrow.Report
	for i := range lives {
		l := &lives[i]
		if l.Arrow == nil {
			continue
		}
		r := *l.Arrow
		if res.Arrow != nil {
			r = r.Minus(res.Arrow.Baselines[l.Instance+"/"+l.Boot])
		}
		rs = append(rs, r)
	}
	return arrow.Merge(sig, rs...), nil
}

// ResetFindings starts a new findings epoch of a detector for sig ("" is
// all signals): Main hides the findings last seen before it.
func (v *LiveView) ResetFindings(ctx context.Context, detector string, sig model.Signal, actor string,
	now time.Time,
) error {
	if v.Resets == nil {
		return errors.New("no reset store")
	}
	if !slices.Contains(ResetDetectors, detector) {
		return fmt.Errorf("no detector %q", detector)
	}
	keys := []string{detector + "/"}
	if detector != detCardinality {
		keys = keys[:0]
		for _, s := range model.AllSignals {
			if sig == "" || s == sig {
				keys = append(keys, detector+"/"+string(s))
			}
		}
	}
	err := v.Resets.update(ctx, func(r *Resets) {
		if r.Findings == nil {
			r.Findings = map[string]Epoch{}
		}
		for _, k := range keys {
			r.Findings[k] = Epoch{Time: now.UTC(), Actor: actor}
		}
	})
	if err == nil {
		slog.InfoContext(ctx, "findings reset on Main", "detector", detector, "signal", sig, "actor", actor)
		v.forgetResets()
	}
	return err
}

// resets is the reset record, read at most once per TTL. A failed read
// keeps the last record; with no record read yet it is an error: a
// storage error must not show the counters as if no reset happened.
func (v *LiveView) resets(ctx context.Context, now time.Time) (Resets, error) {
	if v.Resets == nil {
		return Resets{}, nil
	}
	r, ok, err := v.lastResets.Get(ctx, now, func(ctx context.Context) (Resets, error) {
		r, _, err := v.Resets.Read(ctx)
		if err != nil {
			slog.WarnContext(ctx, "resets: read", "err", err)
		}
		return r, err
	})
	if !ok {
		return Resets{}, fmt.Errorf("resets: %w", err)
	}
	return r, nil
}

// findingResets is resets for the findings views, which have no error:
// they hide nothing when the record cannot be read.
func (v *LiveView) findingResets(ctx context.Context) Resets {
	r, _ := v.resets(ctx, time.Now())
	return r
}

func (v *LiveView) forgetResets() { v.lastResets.Forget() }

// adjust takes the baseline of the stats reset off the detail of one
// ingestor boot. ok is false when the boot has counts from before the
// reset that Main cannot take off.
func (r StatsReset) adjust(l *Live, d *stats.Detail) bool {
	if b, found := r.Baselines[l.Instance+"/"+l.Boot]; found {
		d.Summary = d.Minus(b)
		return true
	}
	// A boot that started after the reset counted only after it.
	return !l.Started.IsZero() && !l.Started.Before(r.Time)
}

// findingsEpoch is the findings reset of detector for sig, and false
// when there is none. For all signals ("") it is the newest reset of a
// signal.
func (r Resets) findingsEpoch(detector string, sig model.Signal) (Epoch, bool) {
	if detector == detCardinality || sig != "" {
		k := detector + "/"
		if detector != detCardinality {
			k += string(sig)
		}
		e, ok := r.Findings[k]
		return e, ok
	}
	var out Epoch
	found := false
	for _, s := range model.AllSignals {
		if e, ok := r.Findings[detector+"/"+string(s)]; ok && (!found || e.Time.After(out.Time)) {
			out, found = e, true
		}
	}
	return out, found
}

// resetAt is the time of the findings reset, or nil.
func (r Resets) resetAt(detector string, sig model.Signal) *time.Time {
	if e, ok := r.findingsEpoch(detector, sig); ok {
		return &e.Time
	}
	return nil
}

// shown keeps the rows of sig ("" is all signals) that the findings reset
// of detector does not hide, with the time of the reset.
func shown[R any](list []R, sig model.Signal, res Resets, detector string,
	of func(*R) (model.Signal, time.Time),
) ([]R, *time.Time) {
	list = keep(list, sig, func(r *R) model.Signal { s, _ := of(r); return s })
	return since(list, res, detector, of), res.resetAt(detector, sig)
}

// since keeps the rows last seen at or after the epoch of their signal.
func since[R any](list []R, r Resets, detector string, of func(*R) (model.Signal, time.Time)) []R {
	out := list[:0:0]
	for i := range list {
		sig, seen := of(&list[i])
		if e, ok := r.findingsEpoch(detector, sig); ok && seen.Before(e.Time) {
			continue
		}
		out = append(out, list[i])
	}
	if out == nil {
		out = []R{}
	}
	return out
}
