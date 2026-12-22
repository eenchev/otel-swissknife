package storage

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"
)

// TypeShared is the capture store of the distributed roles: a part of
// the shared storage (docs/roles.md).
const TypeShared = "shared"

// Blobs is an object store from outside this package: the shared storage
// of the distributed roles. Get returns ErrNoBlob for an unknown key.
type Blobs interface {
	Put(ctx context.Context, key string, data []byte) error
	Get(ctx context.Context, key string, maxBytes int64) ([]byte, error)
	Delete(ctx context.Context, key string) error
	List(ctx context.Context, prefix string) ([]Blob, error)
}

// Blob is one object of Blobs.
type Blob struct {
	Key      string
	Size     int64
	Modified time.Time
	ETag     string
}

// ErrNoBlob means Blobs has no object at the key.
var ErrNoBlob = errNoBlob

// sharedTimeout limits one call to the shared storage.
const sharedTimeout = time.Minute

// onBlobs adapts Blobs to the blobs of the store.
type onBlobs struct{ b Blobs }

func (o onBlobs) put(key string, data []byte) error {
	ctx, cancel := context.WithTimeout(context.Background(), sharedTimeout)
	defer cancel()
	return o.b.Put(ctx, key, data)
}

func (o onBlobs) get(key string, maxBytes int64) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), sharedTimeout)
	defer cancel()
	return o.b.Get(ctx, key, maxBytes)
}

func (o onBlobs) del(key string) error {
	ctx, cancel := context.WithTimeout(context.Background(), sharedTimeout)
	defer cancel()
	return o.b.Delete(ctx, key)
}

func (o onBlobs) list(prefix string) ([]blob, error) {
	ctx, cancel := context.WithTimeout(context.Background(), sharedTimeout)
	defer cancel()
	bs, err := o.b.List(ctx, prefix)
	out := make([]blob, 0, len(bs))
	for _, b := range bs {
		out = append(out, blob{key: b.Key, size: b.Size, mod: b.Modified, etag: b.ETag})
	}
	return out, err
}

// OpenShared opens the capture store of a distributed role on b, which
// writes the partition of w. maxObject caps one read (0: the default).
// The shared storage encrypts the objects: the store adds no encryption.
func OpenShared(b Blobs, w Identity, maxObject int64) *Segments {
	s := newSegments(onBlobs{b}, TypeShared, w)
	if maxObject > 0 {
		s.max = maxObject
	}
	return s
}

// SharedHistory is the stats history of one instance on b.
func SharedHistory(b Blobs) History { return newBlobHistory(onBlobs{b}, nil) }

// HistorySegmentStarts returns the starts (Unix seconds) of the history
// segments of a step that can hold rows in [from, to), oldest first. A
// reader of the history of another process gets the segment keys from
// them: it lists no keys.
func HistorySegmentStarts(step time.Duration, from, to time.Time) []int64 {
	span := int64(step/time.Second) * segmentRows
	var out []int64
	for s := segStart(step, from); s < to.Unix(); s += span {
		out = append(out, s)
	}
	return out
}

// HistorySegmentEnd is the end (Unix seconds) of the segment that starts
// at start.
func HistorySegmentEnd(step time.Duration, start int64) int64 {
	return start + int64(step/time.Second)*segmentRows
}

// ReadHistorySegment reads one segment of the stats history on b (see
// SharedHistory), oldest row first; no rows when it does not exist.
func ReadHistorySegment(b Blobs, step time.Duration, start int64) ([]HistoryRow, error) {
	return newBlobHistory(onBlobs{b}, nil).readSeg(step, start)
}

// InRows returns the rows (oldest first) that start in [from, to).
func InRows(rows []HistoryRow, from, to time.Time) []HistoryRow { return inRows(rows, from, to) }

// HistoryUsageOf tells what each step holds, from the keys of one
// history (see SharedHistory). Rows is -1.
func HistoryUsageOf(list []Blob) []HistoryUsage {
	h := &blobHistory{segs: map[time.Duration][]int64{}, size: map[string]int64{}}
	for _, b := range list {
		h.addKey(b.Key, b.Size)
	}
	for _, s := range h.segs {
		slices.Sort(s)
	}
	us, _ := h.Usage()
	return us
}

// PartialError is a read of a history of many processes that missed the
// rows of some of them. The rows of the others are in the answer.
type PartialError struct {
	// Missing are the processes whose rows are not in the answer.
	Missing []string
	Err     error
}

func (e *PartialError) Error() string {
	return fmt.Sprintf("no history rows of %s: %v", strings.Join(e.Missing, ", "), e.Err)
}

func (e *PartialError) Unwrap() error { return e.Err }
