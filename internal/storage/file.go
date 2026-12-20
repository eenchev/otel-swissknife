package storage

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// fileBlobs keeps the blobs as files under dir.
type fileBlobs struct{ dir string }

// NewFile returns a store in dir: a folder for each capture with its
// manifest and segments.
func NewFile(dir string) *Segments { return newSegments(&fileBlobs{dir: dir}, TypeFile) }

func (f *fileBlobs) path(key string) string { return filepath.Join(f.dir, filepath.FromSlash(key)) }

// put writes the file; it replaces the file in one step.
func (f *fileBlobs) put(key string, data []byte) error {
	p := f.path(key)
	if err := os.MkdirAll(filepath.Dir(p), 0o750); err != nil {
		return err
	}
	tmp := p + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, p)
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
	if dir := filepath.Dir(f.path(key)); dir != f.dir {
		_ = os.Remove(dir) // only when empty
	}
	return nil
}

func (f *fileBlobs) list() ([]blob, error) {
	var out []blob
	err := filepath.WalkDir(f.dir, func(p string, d fs.DirEntry, err error) error {
		if errors.Is(err, os.ErrNotExist) && p == f.dir {
			return filepath.SkipDir
		}
		if err != nil || d.IsDir() || strings.HasSuffix(p, ".tmp") {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(f.dir, p)
		if err != nil {
			return err
		}
		out = append(out, blob{key: filepath.ToSlash(rel), size: info.Size()})
		return nil
	})
	return out, err
}

// itemHead is the part of an encoded item a store reads.
type itemHead struct {
	Seq      uint64    `json:"seq"`
	Captured time.Time `json:"captured"`
}

// NewItem makes an item from its encoded data.
func NewItem(data json.RawMessage) (Item, error) {
	var h itemHead
	if err := json.Unmarshal(data, &h); err != nil {
		return Item{}, err
	}
	return Item{Seq: h.Seq, Time: h.Captured, Data: data}, nil
}

