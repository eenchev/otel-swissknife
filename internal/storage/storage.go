// Package storage keeps captures across restarts: in files, in SQLite or
// in an S3-compatible bucket. A store keeps each capture in partitions:
// one for each writer (an ingestor and its boot, see Identity). A writer
// writes only its own partition; a read can combine the partitions of
// one logical capture. Each partition has its metadata and its items, in
// the order of their sequence numbers. The file and S3 stores write
// immutable segments and a manifest per partition (segments.go),
// optionally encrypted (crypt.go).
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
	// Data is the encoded item. The store keeps its bytes as they are.
	Data []byte
	// Source makes Data when Data is nil, and Size is then the size of an
	// earlier encoding: a save encodes only the items that it writes.
	Source Encoder
	Size   int
}

// Encoder encodes the data of an item.
type Encoder interface {
	Encode() ([]byte, error)
}

// Bytes is the size of the item in a store, before compression.
func (it Item) Bytes() int64 {
	if it.Data == nil {
		return int64(it.Size) + itemHead
	}
	return int64(len(it.Data)) + itemHead
}

// data is the encoded item.
func (it Item) data() ([]byte, error) {
	if it.Data != nil || it.Source == nil {
		return it.Data, nil
	}
	return it.Source.Encode()
}

// Capture is the stored state of one partition of a capture.
type Capture struct {
	// ID is the id of the logical capture.
	ID string
	// Origin is the writer of the partition. Save ignores it: a store
	// writes only its own partition.
	Origin Identity
	// Meta is a JSON object: the capture's definition and counters.
	Meta json.RawMessage
	// Items are newest first.
	Items []Item
	// More is set by LoadNew when the partition has older items that are not
	// in Items.
	More bool
}

// Store keeps captures, in one partition for each writer.
type Store interface {
	// Writer is the identity that Save writes.
	Writer() Identity
	// Owns reports whether the writer may remove the partition: only its
	// owner applies the retention to it.
	Owns(p Part) bool
	// Save replaces the state of the capture in the writer's own
	// partition. It never changes another partition.
	Save(c Capture) error
	// Load returns every partition of every stored capture.
	Load() ([]Capture, error)
	// GetRange returns every partition of one capture with only its items
	// captured in [from, to) (a zero time is no limit), or ErrNotFound.
	// It reads only what is in the range.
	GetRange(id string, from, to time.Time) ([]Capture, error)
	// Partitions returns the metadata and the size of each partition of
	// one capture, without reading the items. No partition is no error.
	Partitions(id string) ([]PartStats, error)
	// ReadPartition returns one partition with its items in [from, to),
	// or ErrNotFound.
	ReadPartition(id string, p Part, from, to time.Time) (Capture, error)
	// DeletePartition removes one partition of a capture.
	DeletePartition(id string, p Part) error
	// Delete removes a capture: all its partitions.
	Delete(id string) error
	// Stats tells what the store holds, without reading the items.
	Stats() (Stats, error)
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
	// Encryption encrypts the segments and the manifests of the file and
	// S3 stores with AES-256-GCM.
	Encryption Encryption `yaml:"encryption,omitempty" json:"encryption,omitzero"`
	// InstanceID identifies this process (the ingestor) in the store; it
	// is instance_id of the config file.
	InstanceID string `yaml:"-" json:"-"`
	// MaxObject caps the size of one stored capture that a read accepts
	// (file or S3 object), so that a large or wrong object cannot fill the
	// memory. The proxy sets it from storage.raw.max_size. Zero:
	// DefaultMaxObject.
	MaxObject int64 `yaml:"-" json:"-"`
	// InstanceStats puts the stats history (S3 or file) under
	// stats/<instance>/:
	// the processes of a distributed setup share one capture store
	// (docs/cluster.md), each has its own stats.
	InstanceStats bool `yaml:"-" json:"-"`
}

// Encryption is the client-side encryption of a storage.
type Encryption struct {
	// Key (base64, 32 bytes) encrypts all new data.
	Key string `yaml:"key,omitempty" json:"key,omitempty"`
	// PreviousKeys only decrypt: the keys before a rotation.
	PreviousKeys []string `yaml:"previous_keys,omitempty" json:"previous_keys,omitempty"`
	// AllowPlaintext reads data without encryption while a key is set, to
	// migrate it. The next save encrypts it.
	AllowPlaintext bool `yaml:"allow_plaintext,omitempty" json:"allow_plaintext,omitempty"`
}

// IsSet tells whether a setting of the encryption is set.
func (e Encryption) IsSet() bool { return e.Key != "" || len(e.PreviousKeys) > 0 || e.AllowPlaintext }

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
		return nil, fmt.Errorf("%w: %d bytes, cap %d (storage.raw.max_size + 16 MiB)", ErrTooLarge, size, maxBytes)
	}
	data, err := io.ReadAll(io.LimitReader(r, maxBytes+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > maxBytes {
		return nil, fmt.Errorf("%w: more than %d bytes (storage.raw.max_size + 16 MiB)", ErrTooLarge, maxBytes)
	}
	return data, nil
}

// Validate applies the defaults. dataDir is storage.data_dir.
func (c *Config) Validate(dataDir string) error {
	switch c.Type {
	case "", TypeFile:
		c.Type = TypeFile
	case TypeSQLite:
		if c.SQLitePath == "" && dataDir == "" {
			return errors.New("storage: sqlite needs sqlite_path or storage.data_dir")
		}
	case TypeS3:
		if c.S3 == nil || c.S3.Bucket == "" {
			return errors.New("storage: s3 needs s3.bucket")
		}
		if _, err := c.S3.ServerSide(); err != nil {
			return fmt.Errorf("storage: %w", err)
		}
	default:
		return fmt.Errorf("storage.type must be file, sqlite or s3, got %q", c.Type)
	}
	if c.InstanceID != "" {
		if err := CheckInstanceID(c.InstanceID); err != nil {
			return err
		}
	}
	if c.Type == TypeSQLite && (c.Encryption.Key != "" || len(c.Encryption.PreviousKeys) > 0) {
		return errors.New("storage: sqlite has no encryption; use an encrypted disk, or the file or s3 type")
	}
	_, err := newSealer(*c)
	return err
}

// Open opens the configured store, which writes the partition of w; nil
// (no persistence) for a file store without a data directory.
func Open(c Config, dataDir string, w Identity) (Store, error) {
	maxObject := c.MaxObject
	if maxObject <= 0 {
		maxObject = DefaultMaxObject
	}
	if c.Type == TypeSQLite {
		path := c.SQLitePath
		if path == "" {
			path = filepath.Join(dataDir, "captures.db")
		}
		s, err := OpenSQLite(path, w)
		if err != nil {
			return nil, err
		}
		return s, nil
	}
	seal, err := newSealer(c)
	if err != nil {
		return nil, err
	}
	var s *Segments
	switch {
	case c.Type == TypeS3:
		if s, err = OpenS3(*c.S3, w); err != nil {
			return nil, err
		}
	case dataDir == "":
		return nil, nil //nolint:nilnil // no persistence
	default:
		s = NewFile(filepath.Join(dataDir, "captures"), w)
	}
	s.max, s.seal = maxObject, seal
	return s, nil
}
