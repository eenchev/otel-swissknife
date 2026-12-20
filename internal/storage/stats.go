package storage

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
)

// Stats tells what a store holds.
type Stats struct {
	// Type is file, sqlite or s3.
	Type string `json:"type"`
	// Encrypted: the store writes with an encryption key.
	Encrypted bool           `json:"encrypted"`
	Captures  []CaptureStats `json:"captures"`
}

// CaptureStats tells what a store holds for one capture.
type CaptureStats struct {
	ID string `json:"id"`
	// Items in the store. For segments, it can include expired items
	// until their segment expires.
	Items int `json:"items"`
	// Segments of the file and S3 stores; 0 for SQLite.
	Segments int `json:"segments,omitempty"`
	// Bytes is the stored size: compressed (and encrypted) segments and
	// the manifest, or the item data in SQLite.
	Bytes int64 `json:"bytes"`
	// From and To are the capture times of the oldest and newest item.
	From time.Time `json:"from,omitzero"`
	To   time.Time `json:"to,omitzero"`
	// Legacy: stored in the format before segments; the next save
	// migrates it. Items and times are not known without a full read.
	Legacy bool `json:"legacy,omitempty"`
	// Error tells why the capture did not read, for example a wrong key.
	Error string `json:"error,omitempty"`
}

// Stats reads the manifests only, not the segments.
func (s *Segments) Stats() (Stats, error) {
	out := Stats{Type: s.kind, Encrypted: s.seal != nil && s.seal.write != nil, Captures: []CaptureStats{}}
	list, err := s.b.list()
	if err != nil {
		return out, err
	}
	ids, _, _ := groupBlobs(list)
	size := map[string]int64{}
	for _, b := range list {
		id, _, inDir := strings.Cut(b.key, "/")
		if !inDir {
			id = strings.TrimSuffix(id, ".json")
		}
		size[id] += b.size
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, id := range ids {
		cs := CaptureStats{ID: id, Bytes: size[id]}
		st, err := s.state(id)
		switch {
		case err != nil:
			cs.Error = err.Error()
		case st.legacy:
			cs.Legacy = true
		case !st.found:
			continue
		default:
			cs.Segments = len(st.m.Segments)
			for i, g := range st.m.Segments {
				cs.Items += g.Items
				if i == 0 {
					cs.From = g.From
				}
				cs.To = g.To
			}
		}
		out.Captures = append(out.Captures, cs)
	}
	return out, nil
}

// Stats counts the items of each capture.
func (s *SQLite) Stats() (Stats, error) {
	out := Stats{Type: TypeSQLite, Captures: []CaptureStats{}}
	rows, err := s.db.QueryContext(context.Background(), `
SELECT c.id, COUNT(i.seq), COALESCE(SUM(LENGTH(i.data)), 0), MIN(i.time), MAX(i.time)
FROM captures c LEFT JOIN items i ON i.capture = c.id
GROUP BY c.id ORDER BY c.id`)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		var cs CaptureStats
		var lo, hi *int64
		if err := rows.Scan(&cs.ID, &cs.Items, &cs.Bytes, &lo, &hi); err != nil {
			return out, err
		}
		if lo != nil && hi != nil {
			cs.From, cs.To = time.Unix(0, *lo).UTC(), time.Unix(0, *hi).UTC()
		}
		out.Captures = append(out.Captures, cs)
	}
	if err := rows.Err(); err != nil {
		return out, fmt.Errorf("storage stats: %w", err)
	}
	return out, nil
}

// ErrNoStore is returned when the proxy keeps captures in memory only.
var ErrNoStore = errors.New("no capture store: set capture.data_dir or capture.storage")
