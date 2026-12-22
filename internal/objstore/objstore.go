// Package objstore is the object store of the shared storage: a folder
// (development and tests) or an S3-compatible bucket (more than one host).
// It adds the two conditional writes that the shared archive and the
// instance registry need: create only when the key is free, and replace
// only when the object did not change (compare and swap on the ETag).
package objstore

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"
)

var (
	// ErrNotFound means the key has no object.
	ErrNotFound = errors.New("objstore: no such object")
	// ErrExists means Create found an object at the key.
	ErrExists = errors.New("objstore: the object exists")
	// ErrConflict means Replace found another version of the object, or
	// no object.
	ErrConflict = errors.New("objstore: the object changed")
	// ErrTooLarge means the object is larger than the read limit.
	ErrTooLarge = errors.New("objstore: the object is too large")
)

// Object is the metadata of one object.
type Object struct {
	Key  string
	Size int64
	// ETag changes with each write of the key. Give it to Replace.
	ETag     string
	Modified time.Time
}

// Version tells the versions of an object apart, also when a list has no
// ETags.
func (o Object) Version() string {
	return fmt.Sprintf("%s/%d/%d", o.ETag, o.Size, o.Modified.UnixNano())
}

// Store is a flat key space. Keys use "/" between their parts. All
// methods are safe for concurrent use, also from more than one process.
type Store interface {
	// Get reads the object, at most maxBytes.
	Get(ctx context.Context, key string, maxBytes int64) ([]byte, Object, error)
	// Head reads the metadata of the object.
	Head(ctx context.Context, key string) (Object, error)
	// Put writes the object; it replaces an object at the key. Use it
	// only for a key that one writer owns.
	Put(ctx context.Context, key string, data []byte) (Object, error)
	// Create writes the object only if the key is free (ErrExists). It
	// returns after the store checked the data that it received (S3:
	// Content-MD5) and made it durable (folder: fsync).
	Create(ctx context.Context, key string, data []byte) (Object, error)
	// Replace writes the object only if the stored object has the ETag
	// etag (ErrConflict).
	Replace(ctx context.Context, key string, data []byte, etag string) (Object, error)
	// Delete removes the object; a free key is no error.
	Delete(ctx context.Context, key string) error
	// List returns at most limit objects under prefix whose key sorts
	// after startAfter, in key order. The ETags can be empty: use Head.
	List(ctx context.Context, prefix, startAfter string, limit int) ([]Object, error)
	// Dirs returns the names of the next key parts under prefix (which
	// ends with "/"), in order: the "folders".
	Dirs(ctx context.Context, prefix string) ([]string, error)
}

// partPattern is the form of one key part that comes from an id: a
// tenant, an instance or a boot.
var partPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)

// CheckPart refuses an id that cannot be one part of a key: it must not
// contain "/", "..", spaces or other characters.
func CheckPart(kind, id string) error {
	if !partPattern.MatchString(id) {
		return errors.New("objstore: " + kind + " " + quote(id) + ": use 1 to 64 letters, digits, - or _")
	}
	return nil
}

func quote(s string) string {
	if len(s) > 80 {
		s = s[:80] + "…"
	}
	return `"` + strings.ReplaceAll(s, `"`, `\"`) + `"`
}

// checkKey refuses keys that could leave the store: empty parts, "." and
// "..", a leading "/" or a backslash.
func checkKey(key string) error {
	if key == "" || strings.HasPrefix(key, "/") || strings.Contains(key, `\`) {
		return errors.New("objstore: bad key " + quote(key))
	}
	for p := range strings.SplitSeq(key, "/") {
		if p == "" || p == "." || p == ".." || strings.HasPrefix(p, tempMark) {
			return errors.New("objstore: bad key " + quote(key))
		}
	}
	return nil
}

// listAllPage is the page size of ListAll.
const listAllPage = 1000

// ListAll returns all objects under prefix, in key order, one page of
// List at a time.
func ListAll(ctx context.Context, st Store, prefix string) ([]Object, error) {
	var out []Object
	after := ""
	for {
		objs, err := st.List(ctx, prefix, after, listAllPage)
		if err != nil {
			return out, err
		}
		out = append(out, objs...)
		if len(objs) < listAllPage {
			return out, nil
		}
		after = objs[len(objs)-1].Key
	}
}
