// Package archive is the shared raw ingress archive (docs/shared-storage.md).
// Ingestors write events in bounded, immutable segments. A segment is
// committed only when its completion manifest exists; the manifest is
// the durable commit marker. Analyzers read only committed segments, hold
// a lease on each partition that they process, and keep a durable
// checkpoint for each writer stream of a partition.
//
// Each ingestor boot writes only its own keys. The only keys that more
// than one process writes are the leases and checkpoints of a partition,
// and those use compare-and-swap writes.
package archive

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/eenchev/otel-swissknife/internal/ingest"
	"github.com/eenchev/otel-swissknife/internal/objstore"
	"github.com/eenchev/otel-swissknife/internal/par"
)

// Version is the version of the archive layout, segments and records.
const Version = 1

// DefaultPartitions is the partition count of a new archive.
const DefaultPartitions = 8

// maxPartitions limits the partition count: each partition has a lease.
const maxPartitions = 1024

var (
	// ErrCorrupt means a segment does not match its manifest (size or
	// sha256), or cannot be decoded.
	ErrCorrupt = errors.New("archive: corrupt segment")
	// ErrLayout means the archive has another version or partition count.
	ErrLayout = errors.New("archive: layout mismatch")
)

// Instance names one process: its instance id and its boot id.
type Instance struct {
	ID   string `json:"id"`
	Boot string `json:"boot_id"`
}

func (i Instance) check(kind string) error {
	if err := objstore.CheckPart(kind+" id", i.ID); err != nil {
		return err
	}
	return objstore.CheckPart(kind+" boot id", i.Boot)
}

// Stream is the writer stream of one ingestor boot in one partition.
type Stream struct {
	Ingestor string `json:"ingestor_id"`
	Boot     string `json:"boot_id"`
}

func (s Stream) String() string { return s.Ingestor + "." + s.Boot }

func parseStream(name string) (Stream, bool) {
	ing, boot, ok := strings.Cut(name, ".")
	s := Stream{Ingestor: ing, Boot: boot}
	return s, ok && objstore.CheckPart("", ing) == nil && objstore.CheckPart("", boot) == nil
}

// Layout is the fixed shape of an archive. The first process writes it;
// all others must agree.
type Layout struct {
	Version    int       `json:"version"`
	Partitions int       `json:"partitions"`
	Created    time.Time `json:"created"`
}

// Archive is the archive of one tenant in a store.
type Archive struct {
	st     objstore.Store
	tenant string
	layout Layout
}

// Open opens the archive of tenant. The first call in an empty store
// writes the layout with partitions (0: DefaultPartitions); later calls
// must give the same count, or 0 to take the stored one.
func Open(ctx context.Context, st objstore.Store, tenant string, partitions int) (*Archive, error) {
	if err := objstore.CheckPart("tenant", tenant); err != nil {
		return nil, err
	}
	if partitions < 0 || partitions > maxPartitions {
		return nil, fmt.Errorf("archive: partitions must be 1 to %d", maxPartitions)
	}
	a := &Archive{st: st, tenant: tenant}
	want := Layout{Version: Version, Partitions: partitions, Created: time.Now().UTC()}
	if want.Partitions == 0 {
		want.Partitions = DefaultPartitions
	}
	data, err := json.Marshal(want)
	if err != nil {
		return nil, err
	}
	_, err = st.Create(ctx, a.key("layout.json"), data)
	if err == nil {
		a.layout = want
		return a, nil
	}
	if !errors.Is(err, objstore.ErrExists) {
		return nil, err
	}
	var got Layout
	if err := a.getJSON(ctx, a.key("layout.json"), &got); err != nil {
		return nil, err
	}
	if got.Version != Version || (partitions != 0 && got.Partitions != partitions) {
		return nil, fmt.Errorf("%w: stored version %d with %d partitions, want version %d with %d",
			ErrLayout, got.Version, got.Partitions, Version, partitions)
	}
	a.layout = got
	return a, nil
}

// Partitions is the partition count.
func (a *Archive) Partitions() int { return a.layout.Partitions }

// Tenant is the tenant of the archive.
func (a *Archive) Tenant() string { return a.tenant }

func (a *Archive) key(parts ...string) string {
	return "ingress/v" + strconv.Itoa(Version) + "/" + a.tenant + "/" + strings.Join(parts, "/")
}

func part(p int) string { return fmt.Sprintf("%04d", p) }

func seqName(seq uint64) string { return fmt.Sprintf("%016x", seq) }

func (a *Archive) segKey(p int, s Stream, seq uint64) string {
	return a.key("seg", part(p), s.String(), seqName(seq)+".seg")
}

func (a *Archive) manKey(p int, s Stream, seq uint64) string {
	return a.key("man", part(p), s.String(), seqName(seq)+".json")
}

// maxRecord limits the small JSON records (manifests, leases, checkpoints).
const maxRecord = 1 << 20

func (a *Archive) getJSON(ctx context.Context, key string, v any) error {
	_, err := a.getJSONTag(ctx, key, v)
	return err
}

func (a *Archive) getJSONTag(ctx context.Context, key string, v any) (string, error) {
	data, o, err := a.st.Get(ctx, key, maxRecord)
	if err != nil {
		return "", err
	}
	if err := json.Unmarshal(data, v); err != nil {
		return "", fmt.Errorf("archive: %s: %w", key, err)
	}
	return o.ETag, nil
}

// Manifest is the completion manifest of a segment: the commit marker.
// A compacted segment covers the sequence numbers First to Last.
type Manifest struct {
	Version   int    `json:"version"`
	Tenant    string `json:"tenant_id"`
	Partition int    `json:"partition"`
	Stream
	First   uint64 `json:"first_seq"`
	Last    uint64 `json:"last_seq"`
	Segment string `json:"segment"`
	Events  int    `json:"events"`
	// Bytes is the stored size, RawBytes the size before compression.
	Bytes    int64 `json:"bytes"`
	RawBytes int64 `json:"raw_bytes"`
	// Offloaded counts the events with payloads in the payload store: the
	// retention removes the payloads with the segment.
	Offloaded int    `json:"offloaded,omitempty"`
	SHA256    string `json:"sha256"`
	// Signals counts the events of each signal.
	Signals       map[string]int `json:"signals"`
	FirstReceived time.Time      `json:"first_received"`
	LastReceived  time.Time      `json:"last_received"`
	Created       time.Time      `json:"created"`
	Compacted     bool           `json:"compacted,omitempty"`
}

// telemetry counts the events with telemetry: not the delivery results.
func telemetry(signals map[string]int) int {
	n := 0
	for _, v := range signals {
		n += v
	}
	return n
}

// segMagic starts each segment.
const segMagic = "OSKSEG1\n"

// encodeSegment is the segment (before compression) of the encoded events: the magic, then
// each event with its length.
func encodeSegment(events [][]byte) []byte {
	n := len(segMagic)
	for _, e := range events {
		n += binary.MaxVarintLen64 + len(e)
	}
	b := make([]byte, 0, n)
	b = append(b, segMagic...)
	for _, e := range events {
		b = binary.AppendUvarint(b, uint64(len(e)))
		b = append(b, e...)
	}
	return b
}

// decodeSegment splits a decompressed segment into its encoded events.
func decodeSegment(data []byte) ([][]byte, error) {
	rest, ok := bytes.CutPrefix(data, []byte(segMagic))
	if !ok {
		return nil, fmt.Errorf("%w: no segment header", ErrCorrupt)
	}
	var out [][]byte
	for len(rest) > 0 {
		n, k := binary.Uvarint(rest)
		if k <= 0 || n > uint64(len(rest)-k) { //nolint:gosec // k > 0 and k <= len(rest)
			return nil, fmt.Errorf("%w: bad record length", ErrCorrupt)
		}
		end := k + int(n) //nolint:gosec // n <= len(rest)
		out = append(out, rest[k:end])
		rest = rest[end:]
	}
	return out, nil
}

func sha(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// Streams returns the writer streams of partition p that have committed
// or compacted segments, in name order.
func (a *Archive) Streams(ctx context.Context, p int) ([]Stream, error) {
	return a.streams(ctx, p, "man", "cmp")
}

// StreamCache keeps the result of Streams for TTL: new streams are rare,
// they come with the start of an ingestor. The zero value lists each time.
type StreamCache struct {
	TTL time.Duration
	mu  sync.Mutex
	m   map[int]cachedStreams
}

type cachedStreams struct {
	at time.Time
	ss []Stream
}

// Get returns the streams of partition p of a. The caller must not change
// them.
func (c *StreamCache) Get(ctx context.Context, a *Archive, p int) ([]Stream, error) {
	c.mu.Lock()
	got, ok := c.m[p]
	c.mu.Unlock()
	now := time.Now()
	if ok && now.Sub(got.at) < c.TTL {
		return got.ss, nil
	}
	ss, err := a.Streams(ctx, p)
	if err != nil {
		return nil, err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.m == nil {
		c.m = map[int]cachedStreams{}
	}
	c.m[p] = cachedStreams{now, ss}
	return ss, nil
}

// Written returns the streams of partition p with original (not compacted)
// segments. Only these can have segments after the checkpoint: the
// compaction takes processed segments only. It is one listing less than
// Streams, for the analyzers that ask at each step.
func (a *Archive) Written(ctx context.Context, p int) ([]Stream, error) {
	return a.streams(ctx, p, "man")
}

func (a *Archive) streams(ctx context.Context, p int, dirs ...string) ([]Stream, error) {
	seen := map[string]bool{}
	var out []Stream
	for _, dir := range dirs {
		names, err := a.st.Dirs(ctx, a.key(dir, part(p))+"/")
		if err != nil {
			return nil, err
		}
		for _, n := range names {
			if s, ok := parseStream(n); ok && !seen[n] {
				seen[n] = true
				out = append(out, s)
			}
		}
	}
	slices.SortFunc(out, func(x, y Stream) int { return strings.Compare(x.String(), y.String()) })
	return out, nil
}

// Committed returns at most limit committed (not compacted) manifests of
// stream s in partition p with a sequence number after after, in order.
// It lists only from after: it does not read the older history.
func (a *Archive) Committed(ctx context.Context, p int, s Stream, after uint64, limit int) ([]Manifest, error) {
	prefix := a.key("man", part(p), s.String()) + "/"
	start := ""
	if after > 0 {
		start = a.manKey(p, s, after)
	}
	objs, err := a.st.List(ctx, prefix, start, limit)
	if err != nil {
		return nil, err
	}
	return a.manifests(ctx, objs)
}

// Next is Committed for a caller that knows the last segment that it read.
// The sequence numbers of a stream have no gaps, thus it reads the next
// manifests by their keys, without a listing: a listing costs more than ten
// times a read on S3, and an idle stream needs only one read. It reads one
// manifest first, then more and more at the same time while it finds them.
// after must be a processed segment (a checkpoint or a later position): with
// 0, the retention can have removed the first segments, and Next lists.
//
// On a slow storage, Next returns the manifests that it has when they took
// half of the time of ctx: the caller needs time to read the segments. It
// also does so after an error, which the next call then meets first.
func (a *Archive) Next(ctx context.Context, p int, s Stream, after uint64, limit int) ([]Manifest, error) {
	start := time.Now()
	n := 1
	var out []Manifest
	if after == 0 {
		var err error
		n = ioParallel
		if out, err = a.Committed(ctx, p, s, 0, min(n, limit)); err != nil || len(out) < n {
			return out, err
		}
		after = out[len(out)-1].Last
	}
	end, limited := ctx.Deadline()
	for ; len(out) < limit; n = min(2*n, ioParallel) {
		if limited && len(out) > 0 && time.Until(end) < time.Since(start) {
			return out, nil
		}
		ms, err := a.following(ctx, p, s, after, min(n, limit-len(out)))
		out = append(out, ms...)
		if errors.Is(err, objstore.ErrNotFound) || len(out) > 0 && err != nil {
			return out, nil //nolint:nilerr // the next call meets the error first
		}
		if err != nil {
			return nil, err
		}
		after += uint64(len(ms))
	}
	return out, nil
}

// following reads the n manifests after the segment after at the same time.
// It returns those before the first error.
func (a *Archive) following(ctx context.Context, p int, s Stream, after uint64, n int) ([]Manifest, error) {
	ms, errs := make([]Manifest, n), make([]error, n)
	par.Each(n, ioParallel, func(i int) {
		errs[i] = a.getJSON(ctx, a.manKey(p, s, after+1+uint64(i)), &ms[i]) //nolint:gosec // i >= 0
	})
	for i, err := range errs {
		if err != nil {
			return ms[:i], err
		}
	}
	return ms, nil
}

// ioParallel is how many objects one call reads or deletes at the same
// time: the latency of the store adds up only once for each group.
const ioParallel = 16

// manifests reads the manifests of objs, in parallel, and keeps their
// order. A manifest that is gone (the retention removed it after the
// listing) is left out.
func (a *Archive) manifests(ctx context.Context, objs []objstore.Object) ([]Manifest, error) {
	ms := make([]Manifest, len(objs))
	errs := make([]error, len(objs))
	par.Each(len(objs), ioParallel, func(i int) { errs[i] = a.getJSON(ctx, objs[i].Key, &ms[i]) })
	out := ms[:0]
	for i := range ms {
		if errors.Is(errs[i], objstore.ErrNotFound) {
			continue
		}
		if errs[i] != nil {
			return nil, errs[i]
		}
		out = append(out, ms[i])
	}
	return out, nil
}

// Read reads the segment of m and checks its size and sha256 against the
// manifest. The events of a payload reference still need Resolve.
func (a *Archive) Read(ctx context.Context, m Manifest) ([]*ingest.Event, error) {
	data, _, err := a.st.Get(ctx, m.Segment, m.Bytes)
	if errors.Is(err, objstore.ErrTooLarge) {
		return nil, fmt.Errorf("%w: %s is larger than its manifest", ErrCorrupt, m.Segment)
	}
	if err != nil {
		return nil, err
	}
	recs, err := m.open(data)
	if err != nil {
		return nil, err
	}
	if len(recs) != m.Events {
		return nil, fmt.Errorf("%w: %s has %d events, its manifest %d", ErrCorrupt, m.Segment, len(recs), m.Events)
	}
	out := make([]*ingest.Event, 0, len(recs))
	for _, r := range recs {
		ev, err := ingest.Unmarshal(r)
		if err != nil {
			return nil, fmt.Errorf("%w: %s: %w", ErrCorrupt, m.Segment, err)
		}
		out = append(out, ev)
	}
	return out, nil
}

// open checks the stored data of the segment and splits it into its encoded
// events.
func (m Manifest) open(data []byte) ([][]byte, error) {
	if int64(len(data)) != m.Bytes || sha(data) != m.SHA256 {
		return nil, fmt.Errorf("%w: %s does not match its manifest", ErrCorrupt, m.Segment)
	}
	raw, err := unpack(data, m.RawBytes)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", m.Segment, err)
	}
	return decodeSegment(raw)
}

// payloads keeps the large payloads of one ingestor boot, under its own
// keys.
type payloads struct {
	a      *Archive
	stream Stream
}

func (p payloads) full(key string) string {
	return p.a.key("payloads", p.stream.String(), key)
}

// Put writes a payload once; a second write of the same key (a retry of
// the same event) keeps the first.
func (p payloads) Put(key string, data []byte) error {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	_, err := p.a.st.Create(ctx, p.full(key), pack(data))
	if errors.Is(err, objstore.ErrExists) {
		return nil
	}
	return err
}

func (p payloads) Get(key string, maxBytes int64) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	// zstd adds a little to data that it cannot make smaller.
	data, _, err := p.a.st.Get(ctx, p.full(key), maxBytes+maxBytes/100+1024)
	if err != nil {
		return nil, err
	}
	raw, err := unpack(data, maxBytes)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ingest.ErrPayload, err)
	}
	return raw, nil
}

// dropPayloads removes the payloads of an event from the payload store.
func (a *Archive) dropPayloads(ctx context.Context, ev *ingest.Event) error {
	p := payloads{a: a, stream: Stream{Ingestor: ev.Ingestor, Boot: ev.Boot}}
	var errs []error
	for _, ref := range []*ingest.Ref{ev.RawRef, ev.CanonicalRef} {
		if ref != nil {
			errs = append(errs, a.st.Delete(ctx, p.full(ref.Key)))
		}
	}
	return errors.Join(errs...)
}

// Resolve reads the canonical payload of an event that has only a
// reference, from the payloads of the ingestor that wrote it, and checks
// its sha256.
func (a *Archive) Resolve(ev *ingest.Event) error {
	return ingest.Resolve(ev, payloads{a: a, stream: Stream{Ingestor: ev.Ingestor, Boot: ev.Boot}})
}
