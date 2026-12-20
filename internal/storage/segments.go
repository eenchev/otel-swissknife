package storage

import (
	"bufio"
	"bytes"
	"cmp"
	"compress/gzip"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"
)

// blob is one stored object: a file or an S3 object.
type blob struct {
	key  string
	size int64
}

// blobs is where the segments and the manifests go: files or a bucket.
// Keys use "/" between the parts.
type blobs interface {
	put(key string, data []byte) error
	// get reads at most maxBytes; errNoBlob for an unknown key.
	get(key string, maxBytes int64) ([]byte, error)
	// del removes the blob; an unknown key is no error.
	del(key string) error
	list() ([]blob, error)
}

var errNoBlob = errors.New("no such blob")

const (
	manifestName    = "manifest.json"
	manifestVersion = 1
	// DefaultSegmentSize is the size of the items of one segment,
	// before compression.
	DefaultSegmentSize = 8 << 20
)

// segment is one immutable file of items: gzip JSON lines, oldest first,
// optionally encrypted.
type segment struct {
	Name  string    `json:"name"`
	First uint64    `json:"first_seq"`
	Last  uint64    `json:"last_seq"`
	From  time.Time `json:"from"`
	To    time.Time `json:"to"`
	Items int       `json:"items"`
	// Bytes is the size of the items before compression.
	Bytes int64 `json:"bytes"`
}

// manifest lists the segments of a capture. It is the only blob that a
// save replaces; a save writes the new segments first.
type manifest struct {
	Version int             `json:"version"`
	Meta    json.RawMessage `json:"meta"`
	// MinSeq: items with a lower seq are expired. They can stay in the
	// oldest segment until the whole segment expires.
	MinSeq   uint64    `json:"min_seq"`
	Segments []segment `json:"segments"` // oldest first
}

func (m *manifest) lastSeq() uint64 {
	if n := len(m.Segments); n > 0 {
		return m.Segments[n-1].Last
	}
	return 0
}

// capState is what the store knows of one stored capture.
type capState struct {
	m      manifest
	found  bool // a manifest is stored
	legacy bool // a <id>.json of the format before the segments is stored
	// rewrite: a segment is not sealed with the current key (or the
	// capture is legacy), so the next save writes all segments again.
	rewrite bool
}

// Segments keeps each capture as a manifest and immutable segments, in
// files or in a bucket (docs/storage.md).
type Segments struct {
	b       blobs
	kind    string // file or s3
	seal    *sealer
	max     int64 // the read cap of one capture (the items, uncompressed)
	segSize int64
	mu      sync.Mutex
	known   map[string]*capState
}

func newSegments(b blobs, kind string) *Segments {
	return &Segments{b: b, kind: kind, max: DefaultMaxObject, segSize: DefaultSegmentSize, known: map[string]*capState{}}
}

// checkID refuses an id that is not one folder name: the id is a part of
// each key.
func checkID(id string) error {
	if id == "" || id == "." || id == ".." || strings.ContainsAny(id, `/\`) {
		return fmt.Errorf("capture id %q cannot be a store key", id)
	}
	return nil
}

func manifestKey(id string) string { return id + "/" + manifestName }
func legacyKey(id string) string   { return id + ".json" }

func segmentKey(id string, first, last uint64) string {
	return fmt.Sprintf("%s/seg-%020d-%020d.jsonl.gz", id, first, last)
}

// getOpen reads and decrypts a blob. current tells if it uses the write
// key.
func (s *Segments) getOpen(key string, maxBytes int64) (data []byte, current bool, err error) {
	raw, err := s.b.get(key, maxBytes)
	if err != nil {
		return nil, false, err
	}
	data, current, err = s.seal.open(raw)
	if err != nil {
		return nil, false, fmt.Errorf("%s: %w", key, err)
	}
	return data, current, nil
}

func (s *Segments) putSealed(key string, data []byte) error {
	b, err := s.seal.seal(data)
	if err != nil {
		return err
	}
	return s.b.put(key, b)
}

// state returns what is stored for the capture; the caller holds s.mu.
func (s *Segments) state(id string) (*capState, error) {
	if st, ok := s.known[id]; ok {
		return st, nil
	}
	if err := checkID(id); err != nil {
		return nil, err
	}
	st := &capState{}
	data, current, err := s.getOpen(manifestKey(id), ObjectSlack) // the metadata
	switch {
	case errors.Is(err, errNoBlob):
		if _, err := s.b.get(legacyKey(id), 0); !errors.Is(err, errNoBlob) {
			st.legacy, st.rewrite = true, true
		}
	case err != nil:
		return nil, err
	default:
		if err := json.Unmarshal(data, &st.m); err != nil {
			return nil, fmt.Errorf("%s: %w", manifestKey(id), err)
		}
		if st.m.Version != manifestVersion {
			return nil, fmt.Errorf("%s: unknown manifest version %d", manifestKey(id), st.m.Version)
		}
		// A segment name is a key that a save can delete: it must be a
		// segment of this capture.
		for _, g := range st.m.Segments {
			if g.Name != segmentKey(id, g.First, g.Last) {
				return nil, fmt.Errorf("%s: segment %q is not a segment of the capture", manifestKey(id), g.Name)
			}
		}
		st.found, st.rewrite = true, !current
	}
	s.known[id] = st
	return st, nil
}

// Save writes the new items as segments, drops the segments that only
// hold expired items, and replaces the manifest.
func (s *Segments) Save(c Capture) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	st, err := s.state(c.ID)
	if err != nil {
		return err
	}
	items := slices.Clone(c.Items)
	slices.SortFunc(items, func(a, b Item) int { return cmp.Compare(a.Seq, b.Seq) }) // oldest first
	minSeq := st.m.lastSeq() + 1
	if len(items) > 0 {
		minSeq = items[0].Seq
	}
	keep, drop := plan(st, minSeq)
	last := lastOf(keep)
	fresh := items[sort.Search(len(items), func(i int) bool { return items[i].Seq > last }):]
	if n := len(keep); n > 0 && len(fresh) > 0 && keep[n-1].Bytes+itemsSize(fresh) <= s.segSize {
		// Merge the small last segment with the new items into a new one.
		tail := keep[n-1]
		fresh = items[sort.Search(len(items), func(i int) bool { return items[i].Seq >= tail.First }):]
		keep, drop = keep[:n-1], append(drop, tail.Name)
	}
	written, err := s.writeSegments(c.ID, fresh)
	if err != nil {
		return err
	}
	m := manifest{Version: manifestVersion, Meta: c.Meta, MinSeq: minSeq, Segments: append(keep, written...)}
	data, err := json.Marshal(m)
	if err != nil {
		return err
	}
	if err := s.putSealed(manifestKey(c.ID), data); err != nil {
		return err
	}
	var errs []error
	for _, name := range drop {
		if !slices.ContainsFunc(written, func(g segment) bool { return g.Name == name }) {
			errs = append(errs, s.b.del(name))
		}
	}
	if st.legacy {
		errs = append(errs, s.b.del(legacyKey(c.ID)))
	}
	s.known[c.ID] = &capState{m: m, found: true}
	return errors.Join(errs...)
}

// lastOf is the last seq of the segments, or 0.
func lastOf(segs []segment) uint64 {
	if n := len(segs); n > 0 {
		return segs[n-1].Last
	}
	return 0
}

// plan splits the stored segments into those to keep and those to drop.
func plan(st *capState, minSeq uint64) (keep []segment, drop []string) {
	for _, g := range st.m.Segments {
		if st.rewrite || g.Last < minSeq {
			drop = append(drop, g.Name)
			continue
		}
		keep = append(keep, g)
	}
	return keep, drop
}

// itemsSize is the size of the items as JSON lines.
func itemsSize(items []Item) int64 {
	var n int64
	for _, it := range items {
		n += int64(len(it.Data)) + 1
	}
	return n
}

// writeSegments writes items (oldest first) in segments of up to segSize
// bytes before compression.
func (s *Segments) writeSegments(id string, items []Item) ([]segment, error) {
	var out []segment
	for len(items) > 0 {
		n, size := 0, int64(0)
		for n < len(items) && (n == 0 || size+int64(len(items[n].Data))+1 <= s.segSize) {
			size += int64(len(items[n].Data)) + 1
			n++
		}
		g, err := s.writeSegment(id, items[:n], size)
		if err != nil {
			return nil, err
		}
		out = append(out, g)
		items = items[n:]
	}
	return out, nil
}

func (s *Segments) writeSegment(id string, items []Item, size int64) (segment, error) {
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	for _, it := range items {
		if bytes.ContainsAny(it.Data, "\n\r") {
			return segment{}, fmt.Errorf("capture %s item %d: the data has a line break", id, it.Seq)
		}
		_, _ = zw.Write(it.Data)
		_, _ = zw.Write([]byte{'\n'})
	}
	if err := zw.Close(); err != nil {
		return segment{}, err
	}
	first, last := items[0], items[len(items)-1]
	g := segment{
		Name: segmentKey(id, first.Seq, last.Seq), First: first.Seq, Last: last.Seq,
		From: first.Time, To: last.Time, Items: len(items), Bytes: size,
	}
	return g, s.putSealed(g.Name, buf.Bytes())
}

// Load reads every stored capture. It also removes the segments that no
// manifest lists, which a stopped save can leave.
func (s *Segments) Load() ([]Capture, error) {
	list, err := s.b.list()
	if err != nil {
		return nil, err
	}
	ids, parts, hasManifest := groupBlobs(list)
	var out []Capture
	var errs []error
	for _, id := range ids {
		c, err := s.read(id, time.Time{}, time.Time{})
		if errors.Is(err, ErrNotFound) {
			continue // only segments, no manifest
		}
		if err != nil {
			errs = append(errs, fmt.Errorf("capture %s: %w", id, err))
			continue
		}
		out = append(out, c)
	}
	s.removeOrphans(parts, hasManifest)
	return out, errors.Join(errs...)
}

// groupBlobs returns the capture ids (sorted), per id the keys in its
// folder, and the ids with a manifest.
func groupBlobs(list []blob) (ids []string, parts map[string][]string, hasManifest map[string]bool) {
	parts, hasManifest = map[string][]string{}, map[string]bool{}
	seen := map[string]bool{}
	for _, b := range list {
		id, rest, inDir := strings.Cut(b.key, "/")
		switch {
		case !inDir && !strings.HasSuffix(id, ".json"):
			continue
		case !inDir:
			id = strings.TrimSuffix(id, ".json")
		case rest == manifestName:
			hasManifest[id] = true
		default:
			parts[id] = append(parts[id], b.key)
		}
		if (!inDir || rest == manifestName) && !seen[id] {
			seen[id] = true
			ids = append(ids, id)
		}
	}
	sort.Strings(ids)
	return ids, parts, hasManifest
}

// removeOrphans removes the segments that the manifest of their capture
// does not list, and the folders without a manifest. A capture whose
// manifest did not read (for example a wrong key) keeps all its data.
func (s *Segments) removeOrphans(parts map[string][]string, hasManifest map[string]bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for id, keys := range parts {
		st := s.known[id]
		if hasManifest[id] && (st == nil || !st.found) {
			continue
		}
		for _, k := range keys {
			if st == nil || !slices.ContainsFunc(st.m.Segments, func(g segment) bool { return g.Name == k }) {
				_ = s.b.del(k)
			}
		}
	}
}

// Get reads one capture.
func (s *Segments) Get(id string) (Capture, error) { return s.read(id, time.Time{}, time.Time{}) }

// GetRange reads the items of one capture captured in [from, to) (a zero
// time is no limit). It reads only the segments in the range.
func (s *Segments) GetRange(id string, from, to time.Time) (Capture, error) {
	return s.read(id, from, to)
}

func (s *Segments) read(id string, from, to time.Time) (Capture, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	st, err := s.state(id)
	if err != nil {
		return Capture{}, err
	}
	if st.legacy {
		data, _, err := s.getOpen(legacyKey(id), s.max)
		if err != nil {
			return Capture{}, err
		}
		c, err := Decode(id, data)
		if err != nil {
			return Capture{}, err
		}
		c.Items = inRange(c.Items, 0, from, to)
		return c, nil
	}
	if !st.found {
		return Capture{}, ErrNotFound
	}
	segs := overlapping(st.m.Segments, from, to)
	var total int64
	for _, g := range segs {
		total += g.Bytes
	}
	if total > s.max {
		return Capture{}, fmt.Errorf("%w: %d bytes, cap %d (capture.retention.max_size + 16 MiB)", ErrTooLarge, total, s.max)
	}
	c := Capture{ID: id, Meta: st.m.Meta, Items: []Item{}}
	for _, g := range segs {
		items, current, err := s.readSegment(g)
		if err != nil {
			return Capture{}, err
		}
		st.rewrite = st.rewrite || !current
		c.Items = append(c.Items, inRange(items, st.m.MinSeq, from, to)...)
	}
	slices.Reverse(c.Items) // newest first
	return c, nil
}

// overlapping returns the segments with items in [from, to).
func overlapping(segs []segment, from, to time.Time) []segment {
	var out []segment
	for _, g := range segs {
		if (!from.IsZero() && g.To.Before(from)) || (!to.IsZero() && !g.From.Before(to)) {
			continue
		}
		out = append(out, g)
	}
	return out
}

// inRange keeps the items with seq >= minSeq captured in [from, to).
func inRange(items []Item, minSeq uint64, from, to time.Time) []Item {
	out := items[:0]
	for _, it := range items {
		if it.Seq >= minSeq && (from.IsZero() || !it.Time.Before(from)) && (to.IsZero() || it.Time.Before(to)) {
			out = append(out, it)
		}
	}
	return out
}

// readSegment reads the items of a segment, up to its size in the
// manifest.
func (s *Segments) readSegment(g segment) (items []Item, current bool, err error) {
	// gzip and the encryption add a little to tiny segments.
	data, current, err := s.getOpen(g.Name, g.Bytes+g.Bytes/100+1024)
	if err != nil {
		return nil, false, err
	}
	zr, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		return nil, false, fmt.Errorf("%s: %w", g.Name, err)
	}
	sc := bufio.NewScanner(io.LimitReader(zr, g.Bytes))
	sc.Buffer(make([]byte, 0, 64<<10), int(min(g.Bytes, s.max))+1)
	items = make([]Item, 0, g.Items)
	for sc.Scan() {
		it, err := NewItem(json.RawMessage(slices.Clone(sc.Bytes())))
		if err != nil {
			return nil, false, fmt.Errorf("%s: %w", g.Name, err)
		}
		items = append(items, it)
	}
	if err := sc.Err(); err != nil {
		return nil, false, fmt.Errorf("%s: %w", g.Name, err)
	}
	if len(items) != g.Items {
		return nil, false, fmt.Errorf("%s: %d items, the manifest says %d", g.Name, len(items), g.Items)
	}
	return items, current, nil
}

// Delete removes the manifest first, then the segments.
func (s *Segments) Delete(id string) error {
	if err := checkID(id); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.known, id)
	if err := s.b.del(manifestKey(id)); err != nil {
		return err
	}
	list, err := s.b.list()
	if err != nil {
		return err
	}
	var errs []error
	for _, b := range list {
		if strings.HasPrefix(b.key, id+"/") || b.key == legacyKey(id) {
			errs = append(errs, s.b.del(b.key))
		}
	}
	return errors.Join(errs...)
}

// Close does nothing.
func (*Segments) Close() error { return nil }
