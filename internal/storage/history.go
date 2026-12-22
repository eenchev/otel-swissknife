package storage

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/klauspost/compress/gzip"
)

// HistoryRow is one row of the stats history: the statistics of one step
// that starts at Time.
type HistoryRow struct {
	Time time.Time
	// Data is one JSON object without line breaks.
	Data json.RawMessage
}

// HistoryUsage tells what the history holds at one step.
type HistoryUsage struct {
	// Step is the length of one row.
	Step time.Duration `json:"-"`
	// Rows is the number of rows; -1 when the store does not count them.
	Rows int `json:"rows"`
	// Bytes is the stored size.
	Bytes int64 `json:"bytes"`
	// From is the start of the oldest stored part (a row or a segment).
	From time.Time `json:"from,omitzero"`
}

// History keeps the stats history: rows at one or more steps. A step
// that is written again replaces the row.
type History interface {
	// Append writes rows of one step.
	Append(step time.Duration, rows []HistoryRow) error
	// Read returns the rows of a step that start in [from, to), oldest
	// first. A zero time is no limit.
	Read(step time.Duration, from, to time.Time) ([]HistoryRow, error)
	// Prune removes the rows of a step that start before the time.
	Prune(step time.Duration, before time.Time) error
	// Clear removes all rows of all steps.
	Clear() error
	// Usage tells what each step holds, the smallest step first.
	Usage() ([]HistoryUsage, error)
}

// OpenHistory opens the stats history of the store type: the SQLite
// database of the captures, a stats/ folder or prefix next to captures/,
// or the memory when there is no data directory.
func OpenHistory(c Config, dataDir string, st Store) (History, error) {
	if s, ok := st.(*SQLite); ok {
		return s, nil
	}
	seal, err := newSealer(c)
	if err != nil {
		return nil, err
	}
	own := ""
	if c.InstanceStats && st != nil {
		own = st.Writer().Ingestor
	}
	switch {
	case c.Type == TypeS3:
		b, err := newS3Blobs(*c.S3, path.Join("stats", own)+"/")
		if err != nil {
			return nil, err
		}
		return newBlobHistory(b, seal), nil
	case dataDir != "":
		return newBlobHistory(&fileBlobs{dir: filepath.Join(dataDir, "stats", own)}, seal), nil
	default:
		return NewMemHistory(), nil
	}
}

// inRows returns the rows (oldest first) that start in [from, to).
func inRows(rows []HistoryRow, from, to time.Time) []HistoryRow {
	lo := sort.Search(len(rows), func(i int) bool { return from.IsZero() || !rows[i].Time.Before(from) })
	hi := sort.Search(len(rows), func(i int) bool { return !to.IsZero() && !rows[i].Time.Before(to) })
	if hi < lo {
		hi = lo
	}
	return slices.Clone(rows[lo:hi])
}

// merge puts the new rows into rows (oldest first); a new row replaces a
// row with the same time.
func merge(rows, add []HistoryRow) []HistoryRow {
	for _, r := range add {
		i, found := slices.BinarySearchFunc(rows, r.Time, func(a HistoryRow, t time.Time) int { return a.Time.Compare(t) })
		if found {
			rows[i] = r
		} else {
			rows = slices.Insert(rows, i, r)
		}
	}
	return rows
}

// MemHistory keeps the history in memory: it is lost at a restart.
type MemHistory struct {
	mu   sync.Mutex
	rows map[time.Duration][]HistoryRow
}

// NewMemHistory returns an empty history in memory.
func NewMemHistory() *MemHistory { return &MemHistory{rows: map[time.Duration][]HistoryRow{}} }

// Append implements History.
func (m *MemHistory) Append(step time.Duration, rows []HistoryRow) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.rows[step] = merge(m.rows[step], rows)
	return nil
}

// Read implements History.
func (m *MemHistory) Read(step time.Duration, from, to time.Time) ([]HistoryRow, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return inRows(m.rows[step], from, to), nil
}

// Prune implements History.
func (m *MemHistory) Prune(step time.Duration, before time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.rows[step] = inRows(m.rows[step], before, time.Time{})
	return nil
}

// Clear implements History.
func (m *MemHistory) Clear() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.rows = map[time.Duration][]HistoryRow{}
	return nil
}

// Usage implements History.
func (m *MemHistory) Usage() ([]HistoryUsage, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]HistoryUsage, 0, len(m.rows))
	for step, rows := range m.rows {
		u := HistoryUsage{Step: step, Rows: len(rows)}
		for _, r := range rows {
			u.Bytes += int64(len(r.Data))
		}
		if len(rows) > 0 {
			u.From = rows[0].Time
		}
		out = append(out, u)
	}
	slices.SortFunc(out, func(a, b HistoryUsage) int { return int(a.Step - b.Step) })
	return out, nil
}

// segmentRows is the number of steps in one history segment: a 1m step
// has 1h segments, a 1h step 60h segments.
const segmentRows = 60

// maxHistorySegment caps the read of one history segment.
const maxHistorySegment = 64 << 20

// blobHistory keeps the history as segments of gzip JSON lines, one blob
// for segmentRows steps: stats/<step seconds>/<segment start>.jsonl.gz.
// The open segment is written again at each append.
type blobHistory struct {
	b    blobs
	seal *sealer
	mu   sync.Mutex
	// segs are the stored segment starts of each step (Unix seconds),
	// sorted; nil until the first list.
	segs map[time.Duration][]int64
	size map[string]int64 // blob sizes, by key
	// open is the last segment written of each step, with its rows.
	open map[time.Duration]*openSegment
}

type openSegment struct {
	start int64
	rows  []HistoryRow
}

func newBlobHistory(b blobs, seal *sealer) *blobHistory {
	return &blobHistory{b: b, seal: seal, open: map[time.Duration]*openSegment{}}
}

// line is one stored row.
type line struct {
	T int64           `json:"t"`
	D json.RawMessage `json:"d"`
}

func histKey(step time.Duration, start int64) string {
	return fmt.Sprintf("%d/%d.jsonl.gz", int64(step/time.Second), start)
}

// segStart is the start (Unix seconds) of the segment of time t.
func segStart(step time.Duration, t time.Time) int64 {
	span := int64(step/time.Second) * segmentRows
	u := t.Unix()
	return u - ((u%span)+span)%span
}

// listLocked reads the keys once.
func (h *blobHistory) listLocked() error {
	if h.segs != nil {
		return nil
	}
	list, err := h.b.list("")
	if err != nil {
		return err
	}
	reseal(h.b, h.seal, list)
	h.segs, h.size = map[time.Duration][]int64{}, map[string]int64{}
	for _, b := range list {
		h.addKey(b.key, b.size)
	}
	for _, s := range h.segs {
		slices.Sort(s)
	}
	return nil
}

// addKey adds a stored segment to the list (not sorted); other keys are
// ignored.
func (h *blobHistory) addKey(key string, size int64) {
	dir, name, ok := strings.Cut(key, "/")
	sec, err1 := strconv.ParseInt(dir, 10, 64)
	start, err2 := strconv.ParseInt(strings.TrimSuffix(name, ".jsonl.gz"), 10, 64)
	if !ok || err1 != nil || err2 != nil || sec <= 0 || !strings.HasSuffix(name, ".jsonl.gz") {
		return
	}
	step := time.Duration(sec) * time.Second
	h.segs[step] = append(h.segs[step], start)
	h.size[key] = size
}

func (h *blobHistory) readSeg(step time.Duration, start int64) ([]HistoryRow, error) {
	key := histKey(step, start)
	raw, err := h.b.get(key, maxHistorySegment)
	if errors.Is(err, errNoBlob) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	data, _, err := h.seal.open(raw)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", key, err)
	}
	zr, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("%s: %w", key, err)
	}
	sc := bufio.NewScanner(io.LimitReader(zr, maxHistorySegment))
	sc.Buffer(make([]byte, 0, 64<<10), maxHistorySegment)
	var rows []HistoryRow
	for sc.Scan() {
		var l line
		if err := json.Unmarshal(sc.Bytes(), &l); err != nil {
			return nil, fmt.Errorf("%s: %w", key, err)
		}
		rows = append(rows, HistoryRow{Time: time.Unix(l.T, 0).UTC(), Data: l.D})
	}
	if err := sc.Err(); err != nil {
		return nil, fmt.Errorf("%s: %w", key, err)
	}
	return rows, nil
}

func (h *blobHistory) writeSeg(step time.Duration, seg *openSegment) error {
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	for _, r := range seg.rows {
		b, err := json.Marshal(line{T: r.Time.Unix(), D: r.Data})
		if err != nil {
			return err
		}
		_, _ = zw.Write(b)
		_, _ = zw.Write([]byte{'\n'})
	}
	if err := zw.Close(); err != nil {
		return err
	}
	data, err := h.seal.seal(buf.Bytes())
	if err != nil {
		return err
	}
	key := histKey(step, seg.start)
	if err := h.b.put(key, data); err != nil {
		return err
	}
	if !slices.Contains(h.segs[step], seg.start) {
		h.segs[step] = append(h.segs[step], seg.start)
		slices.Sort(h.segs[step])
	}
	h.size[key] = int64(len(data))
	return nil
}

// Append implements History.
func (h *blobHistory) Append(step time.Duration, rows []HistoryRow) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	if err := h.listLocked(); err != nil {
		return err
	}
	for len(rows) > 0 {
		start := segStart(step, rows[0].Time)
		n := 1
		for n < len(rows) && segStart(step, rows[n].Time) == start {
			n++
		}
		seg := h.open[step]
		if seg == nil || seg.start != start {
			old, err := h.readSeg(step, start)
			if err != nil {
				return err
			}
			seg = &openSegment{start: start, rows: old}
			h.open[step] = seg
		}
		seg.rows = merge(seg.rows, rows[:n])
		if err := h.writeSeg(step, seg); err != nil {
			return err
		}
		rows = rows[n:]
	}
	return nil
}

// Read implements History. It reads only the segments in the range.
func (h *blobHistory) Read(step time.Duration, from, to time.Time) ([]HistoryRow, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if err := h.listLocked(); err != nil {
		return nil, err
	}
	span := int64(step/time.Second) * segmentRows
	var out []HistoryRow
	for _, start := range h.segs[step] {
		if (!from.IsZero() && start+span <= from.Unix()) || (!to.IsZero() && start >= to.Unix()) {
			continue
		}
		var rows []HistoryRow
		if seg := h.open[step]; seg != nil && seg.start == start {
			rows = seg.rows
		} else {
			var err error
			if rows, err = h.readSeg(step, start); err != nil {
				return nil, err
			}
		}
		out = append(out, inRows(rows, from, to)...)
	}
	return out, nil
}

// Prune implements History: it removes the segments whose rows all start
// before the time. Read hides the older rows of the other segments.
func (h *blobHistory) Prune(step time.Duration, before time.Time) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	if err := h.listLocked(); err != nil {
		return err
	}
	span := int64(step/time.Second) * segmentRows
	keep := h.segs[step][:0]
	var errs []error
	for _, start := range h.segs[step] {
		if start+span > before.Unix() {
			keep = append(keep, start)
			continue
		}
		key := histKey(step, start)
		if err := h.b.del(key); err != nil {
			errs = append(errs, err)
			keep = append(keep, start)
			continue
		}
		delete(h.size, key)
		if seg := h.open[step]; seg != nil && seg.start == start {
			delete(h.open, step)
		}
	}
	h.segs[step] = keep
	return errors.Join(errs...)
}

// Clear implements History.
func (h *blobHistory) Clear() error {
	h.mu.Lock()
	defer h.mu.Unlock()
	if err := h.listLocked(); err != nil {
		return err
	}
	var errs []error
	for step, starts := range h.segs {
		for _, start := range starts {
			errs = append(errs, h.b.del(histKey(step, start)))
		}
	}
	h.segs, h.size, h.open = nil, nil, map[time.Duration]*openSegment{}
	return errors.Join(errs...)
}

// Usage implements History. Rows is -1: the segments are not read.
func (h *blobHistory) Usage() ([]HistoryUsage, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if err := h.listLocked(); err != nil {
		return nil, err
	}
	out := make([]HistoryUsage, 0, len(h.segs))
	for step, starts := range h.segs {
		if len(starts) == 0 {
			continue
		}
		u := HistoryUsage{Step: step, Rows: -1, From: time.Unix(starts[0], 0).UTC()}
		for _, start := range starts {
			u.Bytes += h.size[histKey(step, start)]
		}
		out = append(out, u)
	}
	slices.SortFunc(out, func(a, b HistoryUsage) int { return int(a.Step - b.Step) })
	return out, nil
}
