package storage

import (
	"bufio"
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/klauspost/compress/gzip"

	"github.com/eenchev/otel-swissknife/internal/par"
)

// blob is one stored object: a file or an S3 object.
type blob struct {
	key  string
	size int64
	mod  time.Time // the last change
	etag string    // "" for a file
}

// blobs is where the segments and the manifests go: files or a bucket.
// Keys use "/" between the parts.
type blobs interface {
	put(key string, data []byte) error
	// get reads at most maxBytes; errNoBlob for an unknown key.
	get(key string, maxBytes int64) ([]byte, error)
	// del removes the blob; an unknown key is no error.
	del(key string) error
	// list returns the blobs whose key starts with prefix.
	list(prefix string) ([]blob, error)
}

// ErrUnchanged is the result of LoadNew when the store did not change.
var ErrUnchanged = errors.New("the stored captures did not change")

var errNoBlob = errors.New("no such blob")

const (
	manifestName = "manifest.json"
	// legacyManifest is the manifest version of the layout without
	// partitions; partManifest of a partition.
	legacyManifest = 1
	partManifest   = 2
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

// manifest lists the segments of a partition. It is the only blob that a
// save replaces; a save writes the new segments first.
type manifest struct {
	Version int `json:"version"`
	// Tenant, Ingestor and Boot name the writer (version 2).
	Tenant   string          `json:"tenant_id,omitempty"`
	Ingestor string          `json:"ingestor_id,omitempty"`
	Boot     string          `json:"boot_id,omitempty"`
	Meta     json.RawMessage `json:"meta"`
	// MinSeq: items with a lower seq are expired. They can stay in the
	// oldest segment until the whole segment expires.
	MinSeq   uint64    `json:"min_seq"`
	Segments []segment `json:"segments"` // oldest first
}

func (m *manifest) lastSeq() uint64 { return lastOf(m.Segments) }

// capState is what the store knows of one stored partition.
type capState struct {
	m     manifest
	found bool // a manifest is stored
	// pending are segments of a save that did not finish: the next save
	// removes those that its manifest does not list.
	pending []string
}

// pkey is a partition of a capture.
type pkey struct {
	id string
	p  Part
}

// Segments keeps each partition of a capture as a manifest and immutable
// segments, in files or in a bucket (docs/storage.md):
//
//	<capture>/<ingestor>/<boot>/manifest.json and seg-<first>-<last>.jsonl.gz
//	<capture>/manifest.json and seg-*: the layout before partitions (read only)
type Segments struct {
	b       blobs
	kind    string // file or s3
	w       Identity
	seal    *sealer
	max     int64 // the read cap of one read (the items, uncompressed)
	segSize int64
	mu      sync.Mutex
	// knownMu guards known in LoadNew, which reads partitions at the same time.
	knownMu sync.Mutex
	known   map[pkey]*capState
	// given is what LoadNew gave to its caller of each partition.
	given map[pkey]*given
	// loaded are the blobs of the last LoadNew without an error.
	loaded []blob
}

// given is a partition that LoadNew gave to its caller.
type given struct {
	blobs []blob // its blobs in the list
	c     Capture
	// segs are the items of each segment, by name. They and the items of c
	// have no data.
	segs map[string][]Item
}

func newSegments(b blobs, kind string, w Identity) *Segments {
	return &Segments{
		b: b, kind: kind, w: w, max: DefaultMaxObject, segSize: DefaultSegmentSize, known: map[pkey]*capState{},
		given: map[pkey]*given{},
	}
}

// Writer is the identity whose partition Save writes.
func (s *Segments) Writer() Identity { return s.w }

// Owns is true for the partitions of all boots of the writer's instance,
// and for the layout before partitions, from a single writer.
func (s *Segments) Owns(p Part) bool { return p.IsZero() || p.Ingestor == s.w.Ingestor }

// checkID refuses an id that is not one folder name: the id is a part of
// each key.
func checkID(id string) error {
	if id == "" || id == "." || id == ".." || strings.ContainsAny(id, `/\`) {
		return fmt.Errorf("capture id %q cannot be a store key", id)
	}
	return nil
}

// prefix is the folder of a partition, with a "/" at the end.
func prefix(id string, p Part) string {
	if p.IsZero() {
		return id + "/"
	}
	return id + "/" + p.Ingestor + "/" + p.Boot + "/"
}

func manifestKey(id string, p Part) string { return prefix(id, p) + manifestName }

func segmentKey(id string, p Part, first, last uint64) string {
	return fmt.Sprintf("%sseg-%020d-%020d.jsonl.gz", prefix(id, p), first, last)
}

// splitKey splits a key into its capture, partition and file name. ok is
// false for a key that is not in a capture or partition folder.
func splitKey(key string) (k pkey, name string, ok bool) {
	parts := strings.Split(key, "/")
	switch len(parts) {
	case 2:
		return pkey{id: parts[0]}, parts[1], true
	case 4:
		p := Part{Ingestor: parts[1], Boot: parts[2]}
		return pkey{id: parts[0], p: p}, parts[3], p.check() == nil
	}
	return pkey{}, "", false
}

// getOpen reads and decrypts a blob.
func (s *Segments) getOpen(key string, maxBytes int64) ([]byte, error) {
	raw, err := s.b.get(key, maxBytes)
	if err != nil {
		return nil, err
	}
	data, _, err := s.seal.open(raw)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", key, err)
	}
	return data, nil
}

func (s *Segments) putSealed(key string, data []byte) error {
	b, err := s.seal.seal(data)
	if err != nil {
		return err
	}
	return s.b.put(key, b)
}

// state returns what is stored for the partition; the caller holds s.mu.
func (s *Segments) state(k pkey) (*capState, error) {
	s.knownMu.Lock()
	st, ok := s.known[k]
	s.knownMu.Unlock()
	if ok {
		return st, nil
	}
	if err := checkID(k.id); err != nil {
		return nil, err
	}
	if !k.p.IsZero() {
		if err := k.p.check(); err != nil {
			return nil, err
		}
	}
	st = &capState{}
	key := manifestKey(k.id, k.p)
	data, err := s.getOpen(key, ObjectSlack) // the metadata
	switch {
	case errors.Is(err, errNoBlob): // not stored yet
	case err != nil:
		return nil, err
	default:
		if err := json.Unmarshal(data, &st.m); err != nil {
			return nil, fmt.Errorf("%s: %w", key, err)
		}
		if err := checkManifest(k, &st.m); err != nil {
			return nil, fmt.Errorf("%s: %w", key, err)
		}
		st.found = true
	}
	s.knownMu.Lock()
	s.known[k] = st
	s.knownMu.Unlock()
	return st, nil
}

// checkManifest refuses a manifest that is not of its partition: a
// segment name is a key that a save can delete.
func checkManifest(k pkey, m *manifest) error {
	switch {
	case k.p.IsZero() && m.Version != legacyManifest,
		!k.p.IsZero() && m.Version != partManifest:
		return fmt.Errorf("unknown manifest version %d", m.Version)
	case !k.p.IsZero() && (m.Ingestor != k.p.Ingestor || m.Boot != k.p.Boot):
		return fmt.Errorf("the manifest is of partition %s/%s", m.Ingestor, m.Boot)
	}
	for _, g := range m.Segments {
		if g.Name != segmentKey(k.id, k.p, g.First, g.Last) {
			return fmt.Errorf("segment %q is not a segment of the partition", g.Name)
		}
	}
	return nil
}

// Save writes the new items as segments of the writer's partition, drops
// the segments that only hold expired items, and replaces the manifest.
func (s *Segments) Save(c Capture) error {
	if err := s.w.check(); err != nil {
		return fmt.Errorf("the store has no writer: %w", err)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	k := pkey{id: c.ID, p: s.w.Part}
	st, err := s.state(k)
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
	fresh = slices.Clone(fresh)
	for i := range fresh {
		if fresh[i].Data, err = fresh[i].data(); err != nil {
			return fmt.Errorf("capture %s item %d: %w", c.ID, fresh[i].Seq, err)
		}
	}
	written, err := s.writeSegments(k, fresh)
	if err == nil {
		err = s.putManifest(k, c.Meta, minSeq, append(keep, written...))
	}
	if err != nil {
		for _, g := range written {
			st.pending = append(st.pending, g.Name)
		}
		return err
	}
	m := s.known[k].m
	drop = append(drop, st.pending...)
	var errs []error
	for _, name := range drop {
		if !slices.ContainsFunc(m.Segments, func(g segment) bool { return g.Name == name }) {
			errs = append(errs, s.b.del(name))
		}
	}
	return errors.Join(errs...)
}

// putManifest writes the manifest of the writer's partition.
func (s *Segments) putManifest(k pkey, meta json.RawMessage, minSeq uint64, segs []segment) error {
	m := manifest{
		Version: partManifest, Tenant: s.w.Tenant, Ingestor: k.p.Ingestor, Boot: k.p.Boot,
		Meta: meta, MinSeq: minSeq, Segments: segs,
	}
	data, err := json.Marshal(m)
	if err != nil {
		return err
	}
	if err := s.putSealed(manifestKey(k.id, k.p), data); err != nil {
		return err
	}
	s.known[k] = &capState{m: m, found: true}
	return nil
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
		if g.Last < minSeq {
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
		n += it.Bytes() + 1
	}
	return n
}

// writeSegments writes items (oldest first) in segments of up to segSize
// bytes before compression. On an error, it returns the segments that it
// wrote before the error.
func (s *Segments) writeSegments(k pkey, items []Item) ([]segment, error) {
	var out []segment
	for len(items) > 0 {
		n, size := 0, int64(0)
		for n < len(items) && (n == 0 || size+int64(len(items[n].Data))+1 <= s.segSize) {
			size += int64(len(items[n].Data)) + 1
			n++
		}
		g, err := s.writeSegment(k, items[:n], size)
		if err != nil {
			return out, err
		}
		out = append(out, g)
		items = items[n:]
	}
	return out, nil
}

func (s *Segments) writeSegment(k pkey, items []Item, size int64) (segment, error) {
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	for _, it := range items {
		if bytes.ContainsAny(it.Data, "\n\r") {
			return segment{}, fmt.Errorf("capture %s item %d: the data has a line break", k.id, it.Seq)
		}
		_, _ = zw.Write(it.Data)
		_, _ = zw.Write([]byte{'\n'})
	}
	if err := zw.Close(); err != nil {
		return segment{}, err
	}
	first, last := items[0], items[len(items)-1]
	g := segment{
		Name: segmentKey(k.id, k.p, first.Seq, last.Seq), First: first.Seq, Last: last.Seq,
		From: first.Time, To: last.Time, Items: len(items), Bytes: size,
	}
	return g, s.putSealed(g.Name, buf.Bytes())
}

// partFolder is what a list shows of one partition.
type partFolder struct {
	k           pkey
	blobs       []blob
	hasManifest bool
	bytes       int64
	segments    int
	mod         time.Time
}

// folders groups the blobs into partitions, sorted by capture, then by
// partition (the layout before partitions first).
func folders(list []blob) []*partFolder {
	byKey := map[pkey]*partFolder{}
	var out []*partFolder
	for _, b := range list {
		k, name, ok := splitKey(b.key)
		if !ok || checkID(k.id) != nil {
			continue
		}
		f := byKey[k]
		if f == nil {
			f = &partFolder{k: k}
			byKey[k] = f
			out = append(out, f)
		}
		f.blobs = append(f.blobs, b)
		f.bytes += b.size
		f.mod = maxTime(f.mod, b.mod)
		if name == manifestName {
			f.hasManifest = true
		} else {
			f.segments++
		}
	}
	slices.SortFunc(out, func(a, b *partFolder) int {
		return cmp.Or(cmp.Compare(a.k.id, b.k.id), cmp.Compare(a.k.p.Ingestor, b.k.p.Ingestor),
			cmp.Compare(a.k.p.Boot, b.k.p.Boot))
	})
	return out
}

func maxTime(a, b time.Time) time.Time {
	if b.After(a) {
		return b
	}
	return a
}

// Load reads every partition of every stored capture. A partition with
// segments but no manifest (a first save that did not finish) is not
// read. After a change of the encryption, Load also writes the owned
// partitions again with the current key.
func (s *Segments) Load() ([]Capture, error) {
	list, err := s.b.list("")
	if err != nil {
		return nil, err
	}
	var out []Capture
	var errs []error
	for _, f := range folders(list) {
		if !f.hasManifest {
			continue
		}
		c, err := s.read(f.k, time.Time{}, time.Time{})
		if err != nil {
			errs = append(errs, fmt.Errorf("capture %s partition %s: %w", f.k.id, f.k.p, err))
			continue
		}
		out = append(out, c)
	}
	s.reseal(list)
	return out, errors.Join(errs...)
}

func (s *Segments) reseal(list []blob) {
	s.mu.Lock()
	defer s.mu.Unlock()
	reseal(s.b, s.seal, slices.DeleteFunc(list, func(b blob) bool {
		k, _, ok := splitKey(b.key)
		return !ok || !s.Owns(k.p)
	}))
}

// LoadNew is Load for a caller that keeps the items: the items of a segment
// that an earlier LoadNew returned come without their data. A segment does
// not change, thus Main reads each one only once. After an error in a
// partition, the next LoadNew gives all its items with data again. When no
// blob changed since the last LoadNew, the result is ErrUnchanged.
func (s *Segments) LoadNew() ([]Capture, error) {
	list, err := s.b.list("")
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.loaded != nil && slices.Equal(list, s.loaded) {
		return nil, ErrUnchanged
	}
	old := s.given
	s.given = map[pkey]*given{}
	var todo []*partFolder
	for _, f := range folders(list) {
		if f.hasManifest {
			todo = append(todo, f)
		}
	}
	// Each analyzer that runs or ran has a partition of each capture. Only the
	// changed ones are read, at the same time.
	caps, errs := make([]Capture, len(todo)), make([]error, len(todo))
	news := make([]*given, len(todo))
	par.Each(len(todo), loadParallel, func(i int) {
		f, had := todo[i], old[todo[i].k]
		if had != nil && slices.Equal(had.blobs, f.blobs) {
			caps[i], news[i] = had.c, had
			caps[i].Items = slices.Clone(had.c.Items)
			return
		}
		caps[i], news[i], errs[i] = s.loadChanged(f, had)
	})
	var out []Capture
	for i, f := range todo {
		if errs[i] != nil {
			errs[i] = fmt.Errorf("capture %s partition %s: %w", f.k.id, f.k.p, errs[i])
			continue
		}
		s.given[f.k] = news[i]
		out = append(out, caps[i])
	}
	err = errors.Join(errs...)
	// The list is older than the reads: a later change shows in the next
	// list.
	if s.loaded = nil; err == nil {
		s.loaded = list
	}
	return out, err
}

// loadParallel is the most partitions that LoadNew reads at the same time.
const loadParallel = 32

// loadChanged reads the manifest of a partition, and the segments that had
// does not have.
func (s *Segments) loadChanged(f *partFolder, had *given) (Capture, *given, error) {
	g := &given{blobs: f.blobs, segs: map[string][]Item{}}
	c, err := s.readTry(f.k, time.Time{}, time.Time{}, func(sg segment) ([]Item, error) {
		if had != nil {
			if items, ok := had.segs[sg.Name]; ok {
				g.segs[sg.Name] = items
				return slices.Clone(items), nil
			}
		}
		items, err := s.readSegment(sg)
		if err == nil {
			g.segs[sg.Name] = withoutData(items)
		}
		return items, err
	})
	g.c = c
	g.c.Items = withoutData(c.Items)
	return c, g, err
}

// Forget makes the next LoadNew give all items of a capture with data.
func (s *Segments) Forget(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.loaded = nil
	maps.DeleteFunc(s.given, func(k pkey, _ *given) bool { return k.id == id })
}

func withoutData(items []Item) []Item {
	out := make([]Item, len(items))
	for i, it := range items {
		if out[i] = (Item{Seq: it.Seq, Time: it.Time, Size: it.Size}); it.Data != nil {
			out[i].Size = len(it.Data)
		}
	}
	return out
}

// GetRange reads the items of every partition of one capture captured
// in [from, to) (a zero time is no limit). It reads only the segments in
// the range.
func (s *Segments) GetRange(id string, from, to time.Time) ([]Capture, error) {
	parts, err := s.capFolders(id)
	if err != nil {
		return nil, err
	}
	var out []Capture
	for _, f := range parts {
		if !f.hasManifest {
			continue
		}
		c, err := s.read(f.k, from, to)
		if err != nil {
			return nil, fmt.Errorf("partition %s: %w", f.k.p, err)
		}
		out = append(out, c)
	}
	if len(out) == 0 {
		return nil, ErrNotFound
	}
	return out, nil
}

// capFolders lists the partitions of one capture.
func (s *Segments) capFolders(id string) ([]*partFolder, error) {
	if err := checkID(id); err != nil {
		return nil, err
	}
	list, err := s.b.list(id + "/")
	if err != nil {
		return nil, err
	}
	return folders(list), nil
}

// ReadPartition reads the items of one partition captured in [from, to).
func (s *Segments) ReadPartition(id string, p Part, from, to time.Time) (Capture, error) {
	return s.read(pkey{id: id, p: p}, from, to)
}

// readTries is how often a read of the partition of another writer starts
// again when a segment is gone: the writer replaced its manifest and
// deleted the segment after this process read the old manifest.
const readTries = 3

func (s *Segments) read(k pkey, from, to time.Time) (Capture, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.readTry(k, from, to, s.readSegment)
}

// readTry reads a partition, its segments with get; the caller holds s.mu.
func (s *Segments) readTry(k pkey, from, to time.Time, get readSeg) (Capture, error) {
	for try := 1; ; try++ {
		c, err := s.readOnce(k, from, to, get)
		if k.p == s.w.Part || try == readTries || !errors.Is(err, errNoBlob) {
			return c, err
		}
	}
}

// readSeg reads the items of a segment.
type readSeg func(g segment) ([]Item, error)

// readOnce reads a partition; the caller holds s.mu.
func (s *Segments) readOnce(k pkey, from, to time.Time, get readSeg) (Capture, error) {
	if k.p != s.w.Part {
		// Another writer changes its manifest: read it again.
		s.knownMu.Lock()
		delete(s.known, k)
		s.knownMu.Unlock()
	}
	st, err := s.state(k)
	if err != nil {
		return Capture{}, err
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
		return Capture{}, fmt.Errorf("%w: %d bytes, cap %d (storage.raw.max_size + 16 MiB)", ErrTooLarge, total, s.max)
	}
	c := Capture{ID: k.id, Origin: originOf(k.p, st.m.Tenant), Meta: st.m.Meta, Items: []Item{}}
	for _, g := range segs {
		items, err := get(g)
		if err != nil {
			return Capture{}, err
		}
		c.Items = append(c.Items, inRange(items, st.m.MinSeq, from, to)...)
	}
	slices.Reverse(c.Items) // newest first
	return c, nil
}

// originOf is the identity of a partition's writer.
func originOf(p Part, tenant string) Identity {
	if tenant == "" {
		tenant = DefaultTenant
	}
	return Identity{Tenant: tenant, Part: p}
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
func (s *Segments) readSegment(g segment) ([]Item, error) {
	// gzip and the encryption add a little to tiny segments.
	data, err := s.getOpen(g.Name, g.Bytes+g.Bytes/100+1024)
	if err != nil {
		return nil, err
	}
	zr, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("%s: %w", g.Name, err)
	}
	sc := bufio.NewScanner(io.LimitReader(zr, g.Bytes))
	sc.Buffer(make([]byte, 0, 64<<10), int(min(g.Bytes, s.max))+1)
	items := make([]Item, 0, g.Items)
	for sc.Scan() {
		it, err := NewItem(json.RawMessage(slices.Clone(sc.Bytes())))
		if err != nil {
			return nil, fmt.Errorf("%s: %w", g.Name, err)
		}
		items = append(items, it)
	}
	if err := sc.Err(); err != nil {
		return nil, fmt.Errorf("%s: %w", g.Name, err)
	}
	if len(items) != g.Items {
		return nil, fmt.Errorf("%s: %d items, the manifest says %d", g.Name, len(items), g.Items)
	}
	return items, nil
}

// DeletePartition removes the manifest of one partition first, then all
// its blobs, also the segments that no manifest lists.
func (s *Segments) DeletePartition(id string, p Part) error {
	if err := checkID(id); err != nil {
		return err
	}
	if !p.IsZero() {
		if err := p.check(); err != nil {
			return err
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.deleteFolder(pkey{id: id, p: p})
}

// deleteFolder removes a partition; the caller holds s.mu.
func (s *Segments) deleteFolder(k pkey) error {
	delete(s.known, k)
	if err := s.b.del(manifestKey(k.id, k.p)); err != nil {
		return err
	}
	list, err := s.b.list(prefix(k.id, k.p))
	if err != nil {
		return err
	}
	var errs []error
	for _, b := range list {
		if bk, _, ok := splitKey(b.key); ok && bk == k {
			errs = append(errs, s.b.del(b.key))
		}
	}
	return errors.Join(errs...)
}

// Delete removes every partition of a capture: first all manifests, then
// all segments.
func (s *Segments) Delete(id string) error {
	if err := checkID(id); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	list, err := s.b.list(id + "/")
	if err != nil {
		return err
	}
	fs := folders(list)
	var errs []error
	for _, f := range fs {
		delete(s.known, f.k)
		errs = append(errs, s.b.del(manifestKey(f.k.id, f.k.p)))
	}
	for _, b := range list {
		errs = append(errs, s.b.del(b.key))
	}
	return errors.Join(errs...)
}

// Close does nothing.
func (*Segments) Close() error { return nil }
