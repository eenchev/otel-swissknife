package storage

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// File keeps each capture in <dir>/<id>.json: the metadata object with
// the items in "records", newest first.
type File struct {
	dir string
	max int64 // the read cap of one file
}

// NewFile returns a file store in dir.
func NewFile(dir string) *File { return &File{dir: dir, max: DefaultMaxObject} }

// read reads one capture file, up to the read cap.
func (f *File) read(p string) ([]byte, error) {
	fh, err := os.Open(p)
	if err != nil {
		return nil, err
	}
	defer fh.Close()
	st, err := fh.Stat()
	if err != nil {
		return nil, err
	}
	return readCapped(fh, st.Size(), f.max)
}

func (f *File) path(id string) string { return filepath.Join(f.dir, id+".json") }

// Save writes the capture file; it replaces the file in one step.
func (f *File) Save(c Capture) error {
	if err := os.MkdirAll(f.dir, 0o750); err != nil {
		return err
	}
	data, err := Encode(c)
	if err != nil {
		return err
	}
	tmp := f.path(c.ID) + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, f.path(c.ID))
}

// Load reads every capture file.
func (f *File) Load() ([]Capture, error) {
	files, _ := filepath.Glob(filepath.Join(f.dir, "*.json"))
	sort.Strings(files)
	var out []Capture
	var errs []error
	for _, p := range files {
		data, err := f.read(p)
		if errors.Is(err, ErrTooLarge) {
			errs = append(errs, fmt.Errorf("%s: %w", p, err))
			continue
		}
		if err != nil {
			return nil, err
		}
		c, err := Decode(strings.TrimSuffix(filepath.Base(p), ".json"), data)
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", p, err))
			continue
		}
		out = append(out, c)
	}
	return out, errors.Join(errs...)
}

// Get reads one capture file.
func (f *File) Get(id string) (Capture, error) {
	data, err := f.read(f.path(id))
	if errors.Is(err, os.ErrNotExist) {
		return Capture{}, ErrNotFound
	}
	if err != nil {
		return Capture{}, err
	}
	return Decode(id, data)
}

// Delete removes the capture file.
func (f *File) Delete(id string) error {
	if err := os.Remove(f.path(id)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

// Close does nothing.
func (*File) Close() error { return nil }

// Encode writes a capture as one JSON object: Meta with the items in
// "records". The file and S3 stores use it.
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
