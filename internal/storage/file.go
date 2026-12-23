package storage

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// fileBlobs keeps the blobs as files under dir.
type fileBlobs struct{ dir string }

// NewFile returns a store in dir that writes the partition of w: a
// folder for each capture, with a folder for each partition.
func NewFile(dir string, w Identity) *Segments { return newSegments(&fileBlobs{dir: dir}, TypeFile, w) }

func (f *fileBlobs) path(key string) string { return filepath.Join(f.dir, filepath.FromSlash(key)) }

// tmpSuffix ends the name of a file that a put writes. staleTmp is the age
// after which such a file is from a process that stopped during the write.
const (
	tmpSuffix = ".tmp"
	staleTmp  = time.Hour
)

// put writes the file; it replaces the file in one step.
func (f *fileBlobs) put(key string, data []byte) error {
	p := f.path(key)
	if err := os.MkdirAll(filepath.Dir(p), 0o750); err != nil {
		return err
	}
	tmp := p + tmpSuffix
	err := writeSynced(tmp, data)
	if err == nil {
		err = os.Rename(tmp, p)
	}
	if err != nil {
		_ = os.Remove(tmp)
	}
	return err
}

// writeSynced writes a file and waits for the disk: after a power loss, a
// manifest must not list a segment that is empty.
func writeSynced(name string, data []byte) error {
	fh, err := os.OpenFile(name, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	_, err = fh.Write(data)
	if err == nil {
		err = fh.Sync()
	}
	return errors.Join(err, fh.Close())
}

func (f *fileBlobs) get(key string, maxBytes int64) ([]byte, error) {
	fh, err := os.Open(f.path(key))
	if errors.Is(err, os.ErrNotExist) {
		return nil, errNoBlob
	}
	if err != nil {
		return nil, err
	}
	defer fh.Close()
	st, err := fh.Stat()
	if err != nil {
		return nil, err
	}
	return readCapped(fh, st.Size(), maxBytes)
}

func (f *fileBlobs) del(key string) error {
	err := os.Remove(f.path(key))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	f.removeEmpty(filepath.Dir(f.path(key)))
	return nil
}

// removeEmpty removes dir and its parents up to f.dir while they are
// empty (os.Remove refuses a folder with files).
func (f *fileBlobs) removeEmpty(dir string) {
	for ; dir != f.dir && strings.HasPrefix(dir, f.dir); dir = filepath.Dir(dir) {
		if os.Remove(dir) != nil {
			return
		}
	}
}

// list walks the folder of the prefix: a prefix ends with "/" or is "".
// Another process can remove a file or a folder during the walk: the list
// is then without it. The list removes the stale files of unfinished puts.
func (f *fileBlobs) list(prefix string) ([]blob, error) {
	var out []blob
	var stale []string
	root := f.path(prefix)
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if errors.Is(err, os.ErrNotExist) {
			return filepath.SkipDir
		}
		if err != nil || d.IsDir() {
			return err
		}
		info, err := d.Info()
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		if strings.HasSuffix(p, tmpSuffix) {
			if time.Since(info.ModTime()) > staleTmp {
				stale = append(stale, p)
			}
			return nil
		}
		rel, err := filepath.Rel(f.dir, p)
		if err != nil {
			return err
		}
		out = append(out, blob{key: filepath.ToSlash(rel), size: info.Size(), mod: info.ModTime()})
		return nil
	})
	for _, p := range stale {
		_ = os.Remove(p)
	}
	return out, err
}
