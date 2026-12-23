package capture

import (
	"errors"
	"slices"
	"time"

	"github.com/eenchev/otel-swissknife/internal/model"
	"github.com/eenchev/otel-swissknife/internal/storage"
)

// Sources of items for a replay.
const (
	SourceMemory = "memory"
	SourceStore  = "store"
)

// Items returns the items of a capture captured in [from, to) (a zero
// time is no limit), oldest first. The source is "memory" (the capture's
// buffer, the default) or "store" (the configured store).
func (m *Manager) Items(id, source string, from, to time.Time) (model.Signal, []*Record, error) {
	var recs []*Record
	var sig model.Signal
	switch source {
	case "", SourceMemory:
		s, err := m.Session(id)
		if err != nil {
			return "", nil, err
		}
		sig, recs = s.def().Signal, s.records()
		slices.Reverse(recs)
	case SourceStore:
		st := m.Store()
		if st == nil {
			return "", nil, errors.New("no capture store is configured")
		}
		parts, err := st.GetRange(id, from, to) // reads only the segments in the range
		if errors.Is(err, storage.ErrNotFound) {
			return "", nil, ErrNotFound
		}
		if err != nil {
			return "", nil, err
		}
		if sig, recs, err = decodeStored(parts); err != nil {
			return "", nil, err
		}
	default:
		return "", nil, errors.New("source must be memory or store")
	}
	out := recs[:0]
	for _, r := range recs {
		if (from.IsZero() || !r.Captured.Before(from)) && (to.IsZero() || r.Captured.Before(to)) {
			out = append(out, r)
		}
	}
	return sig, out, nil
}

// decodeStored returns the signal and the records (oldest first) of all
// partitions of a stored capture. Each record has the origin of its
// partition.
func decodeStored(parts []storage.Capture) (model.Signal, []*Record, error) {
	mg, ok := merge(parts)
	if !ok {
		return "", nil, errors.New("no partition of the stored capture decodes")
	}
	var recs []*Record
	cleared := mg.cleared(time.Time{})
	for _, p := range mg.parts {
		origin := p.c.Origin
		for _, it := range p.c.Items {
			if it.Time.Before(cleared) || isUpdate(it.Data) {
				continue
			}
			r, err := decodeRecord(it.Data)
			if err != nil {
				return "", nil, err
			}
			r.Seq, r.Captured, r.origin = it.Seq, it.Time, &origin
			recs = append(recs, r)
		}
	}
	recs = settle(recs, mg.saved.Spec.Signal, mg.saved.Spec.ID)
	slices.Reverse(recs)
	return mg.saved.Spec.Signal, recs, nil
}
