package arrow

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math"

	arrowpb "github.com/open-telemetry/otel-arrow/go/api/experimental/arrow/v1"
)

// The Arrow library reads the lengths of the vectors in the IPC metadata
// (a flatbuffer) and gives them to make() before it checks them. A small
// crafted batch can thus ask for many GiB. checkBatch reads the metadata
// of each IPC message before the library does: every vector and string
// must fit in its message, and the field tree has a depth and size limit.
// Then each make() of the library is at most a few times the batch size.

const (
	maxFieldDepth = 64
	maxTables     = 1 << 16 // tables in one metadata flatbuffer
)

// Arrow IPC message header types (Message.fbs).
const (
	headerSchema          = 1
	headerDictionaryBatch = 2
	headerRecordBatch     = 3
)

// Arrow type id of Union (Schema.fbs): the only type table with a vector.
const typeUnion = 14

var errBadIPC = errors.New("bad Arrow IPC metadata")

// checkBatch checks the IPC metadata of all payloads of a batch.
func checkBatch(bar *arrowpb.BatchArrowRecords) error {
	for _, p := range bar.GetArrowPayloads() {
		if err := checkIPC(p.GetRecord()); err != nil {
			return fmt.Errorf("payload %s: %w", p.GetType(), err)
		}
	}
	return nil
}

// checkIPC walks an Arrow IPC stream: a list of messages, each with a
// flatbuffer header and a body.
func checkIPC(b []byte) error {
	for len(b) > 0 {
		if len(b) < 4 {
			return errBadIPC
		}
		n := binary.LittleEndian.Uint32(b)
		b = b[4:]
		if n == math.MaxUint32 { // continuation marker
			if len(b) < 4 {
				return errBadIPC
			}
			n = binary.LittleEndian.Uint32(b)
			b = b[4:]
		}
		if n == 0 { // end of stream
			return nil
		}
		if uint64(n) > uint64(len(b)) {
			return errBadIPC
		}
		body, err := checkMessage(b[:n])
		if err != nil {
			return err
		}
		b = b[n:]
		if body < 0 || body > int64(len(b)) {
			return errBadIPC
		}
		b = b[body:]
	}
	return nil
}

// fb reads a flatbuffer with bounds checks. Every read that goes out of
// the buffer sets bad.
type fb struct {
	buf    []byte
	tables int
	bad    bool
}

func (f *fb) u32(at int) int {
	if at < 0 || at+4 > len(f.buf) {
		f.bad = true
		return 0
	}
	return int(binary.LittleEndian.Uint32(f.buf[at:]))
}

func (f *fb) u16(at int) int {
	if at < 0 || at+2 > len(f.buf) {
		f.bad = true
		return 0
	}
	return int(binary.LittleEndian.Uint16(f.buf[at:]))
}

// table checks the table at pos and returns pos, or -1.
func (f *fb) table(pos int) int {
	f.tables++
	if f.tables > maxTables {
		f.bad = true
	}
	vt := pos - int(int32(f.u32(pos))) //nolint:gosec // signed offset by design
	size := f.u16(vt)
	if f.bad || size < 4 || size%2 != 0 || vt+size > len(f.buf) {
		f.bad = true
		return -1
	}
	return pos
}

// field returns the place of the slot in the table, or -1 when it is not set.
func (f *fb) field(t, slot int) int {
	if t < 0 || f.bad {
		return -1
	}
	vt := t - int(int32(f.u32(t))) //nolint:gosec // signed offset by design
	at := 4 + 2*slot
	if at >= f.u16(vt) {
		return -1
	}
	off := f.u16(vt + at)
	if off == 0 {
		return -1
	}
	if t+off >= len(f.buf) {
		f.bad = true
		return -1
	}
	return t + off
}

// ref follows the offset in a slot to a table, vector or string.
func (f *fb) ref(t, slot int) int {
	p := f.field(t, slot)
	if p < 0 {
		return -1
	}
	return p + f.u32(p)
}

// vector checks a vector of elem-byte elements and returns its start and
// its length.
func (f *fb) vector(t, slot, elem int) (start, n int) {
	p := f.ref(t, slot)
	if p < 0 || f.bad {
		return 0, 0
	}
	n = f.u32(p)
	start = p + 4
	if f.bad || n > (len(f.buf)-start)/elem {
		f.bad = true
		return 0, 0
	}
	return start, n
}

// tables checks a vector of tables with check.
func (f *fb) tablesIn(t, slot int, check func(int)) {
	start, n := f.vector(t, slot, 4)
	for i := 0; i < n && !f.bad; i++ {
		p := start + 4*i
		check(f.table(p + f.u32(p)))
	}
}

func (f *fb) keyValues(t, slot int) {
	f.tablesIn(t, slot, func(kv int) {
		f.vector(kv, 0, 1)
		f.vector(kv, 1, 1)
	})
}

// checkMessage checks one metadata flatbuffer and returns the body length.
func checkMessage(b []byte) (int64, error) {
	f := &fb{buf: b}
	m := f.table(f.u32(0))
	f.keyValues(m, 4)
	kind := -1
	if p := f.field(m, 1); p >= 0 {
		kind = int(b[p])
	}
	var body int64
	if p := f.field(m, 3); p >= 0 && p+8 <= len(b) {
		body = int64(binary.LittleEndian.Uint64(b[p:])) //nolint:gosec // checked by the caller
	}
	if h := f.ref(m, 2); h >= 0 {
		h = f.table(h)
		switch kind {
		case headerSchema:
			f.schema(h)
		case headerDictionaryBatch:
			if d := f.ref(h, 1); d >= 0 {
				f.recordBatch(f.table(d))
			}
		case headerRecordBatch:
			f.recordBatch(h)
		default:
			f.bad = true
		}
	}
	if f.bad {
		return 0, errBadIPC
	}
	return body, nil
}

func (f *fb) schema(s int) {
	f.tablesIn(s, 1, func(fd int) { f.arrowField(fd, 0) })
	f.keyValues(s, 2)
	f.vector(s, 3, 8)
}

func (f *fb) arrowField(fd, depth int) {
	if depth > maxFieldDepth {
		f.bad = true
		return
	}
	f.vector(fd, 0, 1) // name
	if p := f.field(fd, 2); p >= 0 && f.buf[p] == typeUnion {
		if u := f.ref(fd, 3); u >= 0 {
			f.vector(f.table(u), 1, 4) // typeIds
		}
	}
	if d := f.ref(fd, 4); d >= 0 {
		if it := f.ref(f.table(d), 1); it >= 0 { // indexType
			f.table(it)
		}
	}
	f.tablesIn(fd, 5, func(c int) { f.arrowField(c, depth+1) })
	f.keyValues(fd, 6)
}

func (f *fb) recordBatch(r int) {
	f.vector(r, 1, 16) // nodes
	f.vector(r, 2, 16) // buffers
	if c := f.ref(r, 3); c >= 0 {
		f.table(c)
	}
	f.vector(r, 4, 8) // variadicBufferCounts
}
