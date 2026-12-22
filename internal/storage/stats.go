package storage

import (
	"errors"
	"time"
)

// Stats tells what a store holds.
type Stats struct {
	// Type is file, sqlite or s3.
	Type string `json:"type"`
	// Encrypted: the store writes with an encryption key.
	Encrypted bool `json:"encrypted"`
	// Writer is the identity of this process: the partition it writes.
	Writer   Identity       `json:"writer"`
	Captures []CaptureStats `json:"captures"`
}

// CaptureStats tells what a store holds for one capture: the sums of its
// partitions.
type CaptureStats struct {
	ID string `json:"id"`
	// Items in the store. For segments, it can include expired items
	// until their segment expires, and late answers of the destinations.
	Items int `json:"items"`
	// Segments of the file and S3 stores; 0 for SQLite.
	Segments int `json:"segments,omitempty"`
	// Bytes is the stored size: compressed (and encrypted) segments and
	// the manifests, or the item data in SQLite.
	Bytes int64 `json:"bytes"`
	// From and To are the capture times of the oldest and newest item.
	From time.Time `json:"from,omitzero"`
	To   time.Time `json:"to,omitzero"`
	// Error tells why a partition did not read, for example a wrong key.
	Error      string      `json:"error,omitempty"`
	Partitions []PartStats `json:"partitions"`
}

// PartStats tells what a store holds for one partition of a capture.
type PartStats struct {
	Identity
	Items    int       `json:"items"`
	Segments int       `json:"segments,omitempty"`
	Bytes    int64     `json:"bytes"`
	From     time.Time `json:"from,omitzero"`
	To       time.Time `json:"to,omitzero"`
	// Modified is the time of the newest write to the partition.
	Modified time.Time `json:"modified,omitzero"`
	// NoManifest: the partition has segments but no manifest, from a
	// first save that did not finish. Nothing in it reads.
	NoManifest bool   `json:"no_manifest,omitempty"`
	Error      string `json:"error,omitempty"`
	// Meta is the metadata of the partition (not in the API answer).
	Meta []byte `json:"-"`
}

// sum adds the partitions into one CaptureStats.
func sum(id string, parts []PartStats) CaptureStats {
	cs := CaptureStats{ID: id, Partitions: parts}
	for _, p := range parts {
		cs.Items += p.Items
		cs.Segments += p.Segments
		cs.Bytes += p.Bytes
		if !p.From.IsZero() && (cs.From.IsZero() || p.From.Before(cs.From)) {
			cs.From = p.From
		}
		cs.To = maxTime(cs.To, p.To)
		if p.Error != "" && cs.Error == "" {
			cs.Error = p.Error
		}
	}
	return cs
}

// Stats reads the manifests only, not the segments.
func (s *Segments) Stats() (Stats, error) {
	out := Stats{Type: s.kind, Encrypted: s.seal != nil && s.seal.write != nil, Writer: s.w, Captures: []CaptureStats{}}
	list, err := s.b.list("")
	if err != nil {
		return out, err
	}
	fs := folders(list)
	for len(fs) > 0 {
		n := 1
		for n < len(fs) && fs[n].k.id == fs[0].k.id {
			n++
		}
		out.Captures = append(out.Captures, sum(fs[0].k.id, s.partStats(fs[:n])))
		fs = fs[n:]
	}
	return out, nil
}

// Partitions reads the manifests of one capture, not the segments.
func (s *Segments) Partitions(id string) ([]PartStats, error) {
	fs, err := s.capFolders(id)
	if err != nil {
		return nil, err
	}
	return s.partStats(fs), nil
}

func (s *Segments) partStats(fs []*partFolder) []PartStats {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]PartStats, 0, len(fs))
	for _, f := range fs {
		ps := PartStats{
			Identity: originOf(f.k.p, ""), Segments: f.segments, Bytes: f.bytes, Modified: f.mod,
			NoManifest: !f.hasManifest,
		}
		if f.hasManifest {
			st, err := s.state(f.k)
			switch {
			case err != nil:
				ps.Error = err.Error()
			case st.found:
				ps.Identity, ps.Meta, ps.Segments = originOf(f.k.p, st.m.Tenant), st.m.Meta, len(st.m.Segments)
				for i, g := range st.m.Segments {
					ps.Items += g.Items
					if i == 0 {
						ps.From = g.From
					}
					ps.To = g.To
				}
			}
		}
		out = append(out, ps)
	}
	return out
}

// ErrNoStore is returned when the proxy keeps captures in memory only.
var ErrNoStore = errors.New("no capture store: set storage.data_dir or storage.type")
