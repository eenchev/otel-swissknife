package capture

import (
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/eenchev/otel-swissknife/internal/storage"
)

// sweep applies the retention to the older partitions that this instance
// owns: its older boots, and the partition without writer (the layout
// before partitions, from a single writer). The partitions of other
// instances never change: their writers apply their own retention. A
// sweep removes only whole partitions:
//
//   - an owned partition whose items are all older than maxAge;
//   - owned partitions, the oldest first, while the partitions of this
//     instance hold more than maxBytes.
//
// Imported captures keep all partitions: their items keep the capture
// times of the bundle.
func (*persister) sweep(
	store storage.Store, list []*Session, self storage.Identity, maxAge time.Duration, maxBytes int64,
) error {
	if maxAge <= 0 && maxBytes <= 0 {
		return nil
	}
	sw := sweeper{store: store, self: self}
	if maxAge > 0 {
		sw.horizon = time.Now().Add(-maxAge)
	}
	for _, s := range list {
		if s.Info().Imported == nil {
			sw.capture(s.def().ID)
		}
	}
	sw.capSize(maxBytes)
	return errors.Join(sw.errs...)
}

// sweeper is the state of one sweep.
type sweeper struct {
	store   storage.Store
	self    storage.Identity
	horizon time.Time // zero: no age cap
	// lineage are the older owned partitions that the age cap kept.
	lineage []ownedPart
	total   int64 // the bytes of the partitions of this instance
	errs    []error
}

type ownedPart struct {
	id string
	ps storage.PartStats
}

// capture removes the expired owned partitions of one capture.
func (w *sweeper) capture(id string) {
	parts, err := w.store.Partitions(id)
	if err != nil {
		w.errs = append(w.errs, err)
		return
	}
	for _, ps := range parts {
		switch {
		case ps.Ingestor != w.self.Ingestor && !ps.IsZero():
			// another instance owns it
		case ps.Part == w.self.Part:
			w.total += ps.Bytes
		case expired(ps, w.horizon):
			w.drop(id, ps)
		default:
			w.total += ps.Bytes
			w.lineage = append(w.lineage, ownedPart{id, ps})
		}
	}
}

// capSize removes older owned partitions, the oldest first, while this
// instance holds more than maxBytes (0: no cap).
func (w *sweeper) capSize(maxBytes int64) {
	slices.SortFunc(w.lineage, func(a, b ownedPart) int { return a.ps.To.Compare(b.ps.To) })
	for _, o := range w.lineage {
		if maxBytes <= 0 || w.total <= maxBytes {
			return
		}
		w.drop(o.id, o.ps)
		w.total -= o.ps.Bytes
	}
}

func (w *sweeper) drop(id string, ps storage.PartStats) {
	if err := w.store.DeletePartition(id, ps.Part); err != nil {
		w.errs = append(w.errs, fmt.Errorf("capture %s: removing partition %s: %w", id, ps.String(), err))
	}
}

// expired reports whether an older owned partition can go. Its writer
// (an older boot of this instance) no longer runs.
func expired(ps storage.PartStats, horizon time.Time) bool {
	switch {
	case ps.NoManifest:
		return true // a first save of an older boot that did not finish
	case horizon.IsZero(), ps.Error != "":
		return false // a partition that did not read keeps its data
	case ps.Items == 0:
		return ps.Modified.Before(horizon)
	default:
		return ps.To.Before(horizon)
	}
}
