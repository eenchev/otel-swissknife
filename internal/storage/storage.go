// Package storage keeps captures across restarts: in files, in SQLite or
// in an S3-compatible bucket. A store keeps, for each capture, its
// metadata and its items, in the order of their sequence numbers.
package storage

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"sort"
	"time"
)

// Item is one stored capture item.
type Item struct {
	Seq  uint64
	Time time.Time
	// Data is the encoded item, with its seq and its capture time.
	Data json.RawMessage
}

// Capture is the stored state of one capture.
type Capture struct {
	ID string
	// Meta is a JSON object: the capture's definition and counters.
	Meta json.RawMessage
	// Items are newest first.
	Items []Item
}

// Store keeps captures.
type Store interface {
	// Save replaces the stored state of the capture.
	Save(c Capture) error
	// Load returns every stored capture.
	Load() ([]Capture, error)
	// Get returns one capture, or ErrNotFound.
	Get(id string) (Capture, error)
	// Delete removes a capture.
	Delete(id string) error
	Close() error
}

// ErrNotFound is returned by Get for an unknown capture.
var ErrNotFound = errors.New("capture not in the store")

// Range returns the items captured in [from, to), oldest first. A zero
// time is no limit. Record and replay reads items in this order.
func Range(items []Item, from, to time.Time) []Item {
	out := make([]Item, 0, len(items))
	for _, it := range items {
		if (from.IsZero() || !it.Time.Before(from)) && (to.IsZero() || it.Time.Before(to)) {
			out = append(out, it)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Seq < out[j].Seq })
	return out
}

// Types of store.
const (
	TypeFile   = "file"
	TypeSQLite = "sqlite"
	TypeS3     = "s3"
)

// Config selects and sets up the store.
type Config struct {
	// Type is file (the default), sqlite or s3.
	Type string `yaml:"type,omitempty" json:"type,omitempty"`
	// SQLitePath is the database file; the default is
	// <data_dir>/captures.db.
	SQLitePath string    `yaml:"sqlite_path,omitempty" json:"sqlite_path,omitempty"`
	S3         *S3Config `yaml:"s3,omitempty" json:"s3,omitempty"`
	// MaxObject caps the size of one stored capture that a read accepts
	// (file or S3 object), so that a large or wrong object cannot fill the
	// memory. The proxy sets it from capture.retention.max_size. Zero:
	// DefaultMaxObject.
	MaxObject int64 `yaml:"-" json:"-"`
}

// DefaultMaxObject is the read cap without MaxObject: the default
// retention size (1 GiB) and room for the metadata.
const DefaultMaxObject = 1<<30 + ObjectSlack

// ObjectSlack is the room over the retention size for the metadata of
// the captures.
const ObjectSlack = 16 << 20

// ErrTooLarge is returned for a stored capture over the read cap.
var ErrTooLarge = errors.New("stored capture is larger than the read cap")

// readCapped reads r, which has size bytes (-1: not known), up to max.
func readCapped(r io.Reader, size, maxBytes int64) ([]byte, error) {
	if size > maxBytes {
		return nil, fmt.Errorf("%w: %d bytes, cap %d (capture.retention.max_size + 16 MiB)", ErrTooLarge, size, maxBytes)
	}
	data, err := io.ReadAll(io.LimitReader(r, maxBytes+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > maxBytes {
		return nil, fmt.Errorf("%w: more than %d bytes (capture.retention.max_size + 16 MiB)", ErrTooLarge, maxBytes)
	}
	return data, nil
}

// Validate applies the defaults. dataDir is capture.data_dir.
func (c *Config) Validate(dataDir string) error {
	switch c.Type {
	case "", TypeFile:
		c.Type = TypeFile
	case TypeSQLite:
		if c.SQLitePath == "" && dataDir == "" {
			return errors.New("capture.storage: sqlite needs sqlite_path or capture.data_dir")
		}
	case TypeS3:
		if c.S3 == nil || c.S3.Bucket == "" {
			return errors.New("capture.storage: s3 needs s3.bucket")
		}
	default:
		return fmt.Errorf("capture.storage.type must be file, sqlite or s3, got %q", c.Type)
	}
	return nil
}

// Open opens the configured store; nil (no persistence) for a file store
// without a data directory.
func Open(c Config, dataDir string) (Store, error) {
	maxObject := c.MaxObject
	if maxObject <= 0 {
		maxObject = DefaultMaxObject
	}
	switch c.Type {
	case TypeSQLite:
		path := c.SQLitePath
		if path == "" {
			path = filepath.Join(dataDir, "captures.db")
		}
		s, err := OpenSQLite(path)
		if err != nil {
			return nil, err
		}
		return s, nil
	case TypeS3:
		s, err := OpenS3(*c.S3)
		if err != nil {
			return nil, err
		}
		s.max = maxObject
		return s, nil
	}
	if dataDir == "" {
		return nil, nil //nolint:nilnil // no persistence
	}
	f := NewFile(filepath.Join(dataDir, "captures"))
	f.max = maxObject
	return f, nil
}
