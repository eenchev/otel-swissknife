package storage

import (
	"encoding/json"
	"errors"
	"fmt"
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

// Encode writes a capture as one JSON object: Meta with the items in
// "records". It is the format before the segments (legacy <id>.json),
// which the stores still read.
func Encode(c Capture) ([]byte, error) {
	var meta map[string]json.RawMessage
	if err := json.Unmarshal(c.Meta, &meta); err != nil {
		return nil, fmt.Errorf("capture metadata: %w", err)
	}
	recs := make([]json.RawMessage, len(c.Items))
	for i, it := range c.Items {
		recs[i] = it.Data
	}
	b, err := json.Marshal(recs)
	if err != nil {
		return nil, err
	}
	meta["records"] = b
	return json.Marshal(meta)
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

// Decode reads what Encode wrote for the capture id.
func Decode(id string, data []byte) (Capture, error) {
	var meta map[string]json.RawMessage
	if err := json.Unmarshal(data, &meta); err != nil {
		return Capture{}, err
	}
	var recs []json.RawMessage
	if r, ok := meta["records"]; ok {
		if err := json.Unmarshal(r, &recs); err != nil {
			return Capture{}, err
		}
	}
	delete(meta, "records")
	m, err := json.Marshal(meta)
	if err != nil {
		return Capture{}, err
	}
	c := Capture{ID: id, Meta: m, Items: make([]Item, 0, len(recs))}
	for _, r := range recs {
		it, err := NewItem(r)
		if err != nil {
			return Capture{}, err
		}
		c.Items = append(c.Items, it)
	}
	return c, nil
}
