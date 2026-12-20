package capture

import (
	"encoding/json"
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
		c, err := st.GetRange(id, from, to) // reads only the segments in the range
		if errors.Is(err, storage.ErrNotFound) {
			return "", nil, ErrNotFound
		}
		if err != nil {
			return "", nil, err
		}
		if sig, recs, err = decodeStored(c); err != nil {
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

// decodeStored returns the signal and the records (oldest first) of a
// stored capture.
func decodeStored(c storage.Capture) (model.Signal, []*Record, error) {
	var meta savedSession
	if err := json.Unmarshal(c.Meta, &meta); err != nil {
		return "", nil, err
	}
	items := storage.Range(c.Items, time.Time{}, time.Time{})
	recs := make([]*Record, 0, len(items))
	for _, it := range items {
		r := &Record{}
		if err := json.Unmarshal(it.Data, r); err != nil {
			return "", nil, err
		}
		recs = append(recs, r)
	}
	return meta.Spec.Signal, recs, nil
}
