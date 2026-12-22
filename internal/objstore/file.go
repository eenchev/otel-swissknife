package objstore

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// File keeps the objects as files under a folder. More than one process
// on one host can use the same folder: Create uses a hard link (atomic),
// and Replace holds a lock file. Do not use it on a network file system
// that does not keep these guarantees.
type File struct{ dir string }

// tempMark starts the names of the temporary and lock files; no key part
// can start with it.
const tempMark = ".osk-"

// staleLock is the age after which a lock file of a stopped process is
// removed.
const staleLock = 30 * time.Second

// NewFile returns the store in dir; it makes dir.
func NewFile(dir string) (*File, error) {
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return nil, err
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	return &File{dir: abs}, nil
}

func (f *File) path(key string) string { return filepath.Join(f.dir, filepath.FromSlash(key)) }

func etagOf(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:16])
}

func object(key string, data []byte, mod time.Time) Object {
	return Object{Key: key, Size: int64(len(data)), ETag: etagOf(data), Modified: mod}
}

// Get reads the file.
func (f *File) Get(_ context.Context, key string, maxBytes int64) ([]byte, Object, error) {
	if err := checkKey(key); err != nil {
		return nil, Object{}, err
	}
	fh, err := os.Open(f.path(key))
	if errors.Is(err, os.ErrNotExist) {
		return nil, Object{}, ErrNotFound
	}
	if err != nil {
		return nil, Object{}, err
	}
	defer fh.Close()
	st, err := fh.Stat()
	if err != nil {
		return nil, Object{}, err
	}
	if st.Size() > maxBytes {
		return nil, Object{}, ErrTooLarge
	}
	data, err := io.ReadAll(io.LimitReader(fh, maxBytes+1))
	if err != nil {
		return nil, Object{}, err
	}
	if int64(len(data)) > maxBytes {
		return nil, Object{}, ErrTooLarge
	}
	return data, object(key, data, st.ModTime()), nil
}

// Head reads the file to know its ETag.
func (f *File) Head(ctx context.Context, key string) (Object, error) {
	_, o, err := f.Get(ctx, key, 1<<62)
	return o, err
}

// newFile makes a new file next to the key, and its folder. A Delete can
// remove the folder while it is empty: newFile then makes it again.
func (f *File) newFile(key, name string) (*os.File, error) {
	dir := filepath.Dir(f.path(key))
	for try := 1; ; try++ {
		// MkdirAll gives ErrExist when the folder goes away while it looks.
		err := os.MkdirAll(dir, 0o750)
		gone := errors.Is(err, os.ErrNotExist) || errors.Is(err, os.ErrExist)
		if err == nil {
			var fh *os.File
			fh, err = os.OpenFile(filepath.Join(dir, name), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
			if err == nil {
				return fh, nil
			}
			gone = errors.Is(err, os.ErrNotExist)
		}
		if !gone || try == 100 {
			return nil, err
		}
	}
}

// temp writes data to a new temporary file next to the key.
func (f *File) temp(key string, data []byte) (string, error) {
	var b [8]byte
	_, _ = rand.Read(b[:])
	name := tempMark + hex.EncodeToString(b[:]) + ".tmp"
	tmp := filepath.Join(filepath.Dir(f.path(key)), name)
	fh, err := f.newFile(key, name)
	if err != nil {
		return "", err
	}
	_, err = fh.Write(data)
	if err == nil {
		err = fh.Sync()
	}
	if cerr := fh.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		_ = os.Remove(tmp)
		return "", err
	}
	return tmp, nil
}

// Put replaces the file in one step.
func (f *File) Put(_ context.Context, key string, data []byte) (Object, error) {
	if err := checkKey(key); err != nil {
		return Object{}, err
	}
	tmp, err := f.temp(key, data)
	if err != nil {
		return Object{}, err
	}
	if err := os.Rename(tmp, f.path(key)); err != nil {
		_ = os.Remove(tmp)
		return Object{}, err
	}
	return object(key, data, time.Now()), nil
}

// Create links the temporary file to the key: the link fails when the
// key has a file, also when another process creates it at the same time.
func (f *File) Create(_ context.Context, key string, data []byte) (Object, error) {
	if err := checkKey(key); err != nil {
		return Object{}, err
	}
	tmp, err := f.temp(key, data)
	if err != nil {
		return Object{}, err
	}
	defer os.Remove(tmp)
	if err := os.Link(tmp, f.path(key)); err != nil {
		if errors.Is(err, os.ErrExist) {
			return Object{}, ErrExists
		}
		return Object{}, err
	}
	return object(key, data, time.Now()), nil
}

// Replace holds the lock file of the key while it compares the ETag and
// writes.
func (f *File) Replace(ctx context.Context, key string, data []byte, etag string) (Object, error) {
	if err := checkKey(key); err != nil {
		return Object{}, err
	}
	unlock, err := f.lock(ctx, key)
	if err != nil {
		return Object{}, err
	}
	defer unlock()
	cur, err := f.Head(ctx, key)
	if errors.Is(err, ErrNotFound) || (err == nil && cur.ETag != etag) {
		return Object{}, ErrConflict
	}
	if err != nil {
		return Object{}, err
	}
	return f.Put(ctx, key, data)
}

// lock makes the lock file of key, and waits while another process has
// it. A lock file older than staleLock is from a stopped process.
func (f *File) lock(ctx context.Context, key string) (func(), error) {
	name := tempMark + filepath.Base(f.path(key)) + ".lock"
	lock := filepath.Join(filepath.Dir(f.path(key)), name)
	for {
		fh, err := f.newFile(key, name)
		if err == nil {
			_ = fh.Close()
			return func() { _ = os.Remove(lock) }, nil
		}
		if !errors.Is(err, os.ErrExist) {
			return nil, err
		}
		if st, err := os.Stat(lock); err == nil && time.Since(st.ModTime()) > staleLock {
			_ = os.Remove(lock)
			continue
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(2 * time.Millisecond):
		}
	}
}

// Delete removes the file and the folders that become empty.
func (f *File) Delete(_ context.Context, key string) error {
	if err := checkKey(key); err != nil {
		return err
	}
	if err := os.Remove(f.path(key)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	f.removeEmpty(filepath.Dir(f.path(key)))
	return nil
}

// removeEmpty removes dir and its parents up to the root while they are
// empty (os.Remove refuses a folder with files).
func (f *File) removeEmpty(dir string) {
	for ; dir != f.dir && strings.HasPrefix(dir, f.dir); dir = filepath.Dir(dir) {
		if os.Remove(dir) != nil {
			return
		}
	}
}

// List walks the folder of the prefix. Its objects have no ETag.
func (f *File) List(_ context.Context, prefix, startAfter string, limit int) ([]Object, error) {
	root := f.dir
	if i := strings.LastIndex(prefix, "/"); i >= 0 {
		root = f.path(prefix[:i])
	}
	var keys []string
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if errors.Is(err, os.ErrNotExist) {
			return filepath.SkipDir
		}
		if err != nil {
			return err
		}
		if d.IsDir() || strings.HasPrefix(d.Name(), tempMark) {
			return nil
		}
		rel, err := filepath.Rel(f.dir, p)
		if err != nil {
			return err
		}
		if k := filepath.ToSlash(rel); strings.HasPrefix(k, prefix) && k > startAfter {
			keys = append(keys, k)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	slices.Sort(keys)
	out := make([]Object, 0, min(len(keys), limit))
	for _, k := range keys {
		if len(out) == limit { // not before: a shorter page is the last one
			break
		}
		st, err := os.Stat(f.path(k))
		if errors.Is(err, os.ErrNotExist) {
			continue // removed after the walk
		}
		if err != nil {
			return nil, err
		}
		out = append(out, Object{Key: k, Size: st.Size(), Modified: st.ModTime()})
	}
	return out, nil
}

// Dirs reads the folder of the prefix.
func (f *File) Dirs(_ context.Context, prefix string) ([]string, error) {
	ents, err := os.ReadDir(f.path(strings.TrimSuffix(prefix, "/")))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []string
	for _, e := range ents {
		if e.IsDir() && !strings.HasPrefix(e.Name(), tempMark) {
			out = append(out, e.Name())
		}
	}
	return out, nil
}
