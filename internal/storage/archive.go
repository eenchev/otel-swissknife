package storage

import (
	"errors"
	"time"
)

// Archive keeps the objects of the ingress archive (docs/ingest.md): files
// in a folder, or objects under <prefix>ingress/ in a bucket. Objects are
// written once; a write of the same key again replaces the object.
type Archive struct {
	b blobs
}

// ArchiveObject is one object of an archive.
type ArchiveObject struct {
	Key  string    `json:"key"`
	Size int64     `json:"size"`
	Mod  time.Time `json:"modified"`
}

// OpenArchive opens the archive: typ file (in dir) or s3.
func OpenArchive(typ, dir string, s3 *S3Config) (*Archive, error) {
	switch typ {
	case "file":
		if dir == "" {
			return nil, errors.New("archive: no folder")
		}
		return &Archive{b: &fileBlobs{dir: dir}}, nil
	case TypeS3:
		if s3 == nil {
			return nil, errors.New("archive: no bucket")
		}
		b, err := newS3Blobs(*s3, "ingress/")
		if err != nil {
			return nil, err
		}
		return &Archive{b: b}, nil
	}
	return nil, errors.New("archive: type must be file or s3")
}

// Put writes an object.
func (a *Archive) Put(key string, data []byte) error { return a.b.put(key, data) }

// Get reads an object of at most maxBytes.
func (a *Archive) Get(key string, maxBytes int64) ([]byte, error) { return a.b.get(key, maxBytes) }

// List returns the objects whose key starts with prefix ("" or ending
// with "/").
func (a *Archive) List(prefix string) ([]ArchiveObject, error) {
	bs, err := a.b.list(prefix)
	out := make([]ArchiveObject, 0, len(bs))
	for _, b := range bs {
		out = append(out, ArchiveObject{Key: b.key, Size: b.size, Mod: b.mod})
	}
	return out, err
}

// Expire removes the objects written before now - maxAge; it returns how
// many it removed.
func (a *Archive) Expire(maxAge time.Duration, now time.Time) (int, error) {
	objs, err := a.List("")
	if err != nil {
		return 0, err
	}
	n := 0
	for _, o := range objs {
		if o.Mod.Before(now.Add(-maxAge)) {
			if err := a.b.del(o.Key); err != nil {
				return n, err
			}
			n++
		}
	}
	return n, nil
}
