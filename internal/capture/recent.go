package capture

import (
	"encoding/json"
	"log/slog"
	"time"

	"github.com/eenchev/otel-swissknife/internal/storage"
)

// In the distributed roles, the live tails of the analyzers have a sample of
// the traffic. Each analyzer writes its newest items to the shared storage
// (RecentTails), and Main puts them in its own live tails (RefreshTails,
// docs/cluster.md#live-tails-on-main).

// SampleTails makes the live tails keep at most maxItems items each, and
// take in about half of them in each interval: an item then stays for two
// intervals, long enough to get the answers of the destinations. With 0,
// there are no live tails. Call it before the first Offer.
func (m *Manager) SampleTails(maxItems int, interval time.Duration) error {
	if maxItems <= 0 {
		clear(m.tails)
		m.index()
		return nil
	}
	half := max(maxItems/2, 1)
	for _, t := range m.tails {
		d := t.Definition()
		d.Limits.MaxItems = maxItems
		d.Sampling = &Sampling{PerSecond: float64(half) / max(interval.Seconds(), 1), Burst: half}
		if err := t.apply(d); err != nil {
			return err
		}
	}
	return nil
}

// RecentTails encodes the newest items of the live tails that have items, at
// most maxBytes for each tail.
func (m *Manager) RecentTails(maxBytes int64) ([]storage.Capture, error) {
	var out []storage.Capture
	for _, s := range m.all() {
		recs := s.records()
		if !s.tail || len(recs) == 0 {
			continue
		}
		c := s.Counts()
		meta, err := json.Marshal(savedSession{
			Spec: s.Definition(), Created: c.Created, Matched: c.Matched, Stored: c.Stored, Skipped: c.Skipped,
		})
		if err != nil {
			return nil, err
		}
		sc := storage.Capture{ID: s.def().ID, Origin: *m.origin, Meta: meta}
		size := int64(0)
		for _, r := range recs {
			b, err := r.Encode()
			if err != nil {
				slog.Warn("skipping a live tail item that does not encode", "err", err)
				continue
			}
			if size += int64(len(b)); size > maxBytes {
				break
			}
			sc.Items = append(sc.Items, storage.Item{Seq: r.Seq, Time: r.Captured, Data: b})
		}
		out = append(out, sc)
	}
	return out, nil
}

// RefreshTails puts the items of parts (see RecentTails), from all
// analyzers, in the live tails of Main. The items that Main has stay until
// newer ones need their place. A paused tail does not change.
func (m *Manager) RefreshTails(parts []storage.Capture) {
	m.refreshing.Lock()
	defer m.refreshing.Unlock()
	for _, ps := range byCapture(parts) {
		s, err := m.Session(ps[0].ID)
		if err != nil || !s.tail || s.def().Paused {
			continue
		}
		if mg, ok := merge(ps); ok {
			m.refresh(s, mg)
		}
	}
}

// keepSeen makes a live tail of Main from its new records (newest first) and
// the records that it has: the new copy of a record wins, for it can have
// the answers of the destinations, and keeps its seq.
func keepSeen(recs []*Record, have map[storedKey]*Record, now time.Time) []*Record {
	for _, r := range recs {
		if old := have[r.key()]; old != nil {
			delete(have, r.key())
			r.stored, r.Seq = old.stored, old.Seq
		}
	}
	old := make([]*Record, 0, len(have))
	for _, r := range have {
		old = append(old, r)
	}
	applyUpdates(old, nil, now)
	return onePartitionPerEvent(append(recs, old...), "live tail")
}
