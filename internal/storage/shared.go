package storage

import (
	"context"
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
		out = append(out, blob{key: b.Key, size: b.Size, mod: b.Modified})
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
