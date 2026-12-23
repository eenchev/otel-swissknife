package model

import (
	"errors"

	"google.golang.org/protobuf/encoding/protowire"
	"google.golang.org/protobuf/proto"
)

// Raw is the encoding of a request. It gives the encoding of each of its
// items without encoding it again: View.Marshal copies it from the bytes
// of the request. Raw is not safe for concurrent use.
type Raw struct {
	msg   proto.Message
	b     []byte
	split bool
	// borrowed: msg is from Borrow.
	borrowed bool
	items    []rawItem // nil: the items must be encoded again
}

// rawItem is the encoding of an item, as field num of its innermost group.
type rawItem struct {
	in  *rawGroup
	num protowire.Number
	b   []byte
}

// rawGroup is a message around items, for example the ScopeSpans: field num
// of the group up (nil: of the request). rest are its other fields.
type rawGroup struct {
	up   *rawGroup
	num  protowire.Number
	rest []byte
}

// metricData stands for the data field of a metric in rawPath: its number
// is the type of the metric.
const metricData = 0

// rawPath has the field number of each message from the request to the item.
var rawPath = map[Signal][]protowire.Number{
	Traces:  {1, 2, 2},
	Logs:    {1, 2, 2},
	Metrics: {1, 2, 2, metricData, 1},
}

// maxRawDepth is the most groups around an item.
const maxRawDepth = 4

var errRaw = errors.New("the encoding does not split into items")

// NewRaw returns the encoding b of msg, or nil when there is none.
func NewRaw(msg proto.Message, b []byte) *Raw {
	if len(b) == 0 {
		return nil
	}
	return &Raw{msg: msg, b: b}
}

// NewBorrowedRaw is NewRaw for a request from Borrow.
func NewBorrowedRaw(msg proto.Message, b []byte) *Raw { return &Raw{msg: msg, b: b, borrowed: true} }

// item returns the encoded item i, or false when it must be encoded again.
func (r *Raw) item(sig Signal, i int) (rawItem, bool) {
	if !r.split {
		r.split = true
		if path := rawPath[sig]; path != nil {
			n := CountItems(r.msg)
			r.items = make([]rawItem, 0, n)
			// The count is a check: an unusual encoding, such as a message in
			// two parts, must not give an item the bytes of another one.
			if err := r.walk(r.b, nil, path); err != nil || len(r.items) != n {
				r.items = nil
			}
		}
	}
	if i >= len(r.items) {
		return rawItem{}, false
	}
	return r.items[i], true
}

// walk splits b, the content of the group in, into the items (or the
// groups) of path[0] and the other fields.
func (r *Raw) walk(b []byte, in *rawGroup, path []protowire.Number) error {
	groups := 0
	for len(b) > 0 {
		num, typ, n := protowire.ConsumeField(b)
		if n < 0 {
			return protowire.ParseError(n)
		}
		field := b[:n]
		b = b[n:]
		if typ != protowire.BytesType || !onPath(num, path[0]) {
			if in != nil {
				in.rest = append(in.rest, field...)
			}
			continue
		}
		_, _, tag := protowire.ConsumeTag(field)
		v, _ := protowire.ConsumeBytes(field[tag:])
		if len(path) == 1 {
			r.items = append(r.items, rawItem{in: in, num: num, b: v})
			continue
		}
		groups++
		if path[0] == metricData && groups > 1 {
			return errRaw // the parts merge, or the last one counts
		}
		if err := r.walk(v, &rawGroup{up: in, num: num}, path[1:]); err != nil {
			return err
		}
	}
	return nil
}

func onPath(num, want protowire.Number) bool {
	if want != metricData {
		return num == want
	}
	// gauge, sum, histogram, exponential histogram, summary
	return num == 5 || num == 7 || num == 9 || num == 10 || num == 11
}

// marshal returns an encoded request with only this item.
func (it rawItem) marshal() []byte {
	var groups [maxRawDepth]*rawGroup // innermost first
	var sizes [maxRawDepth]int
	n := protowire.SizeTag(it.num) + protowire.SizeBytes(len(it.b))
	depth := 0
	for g := it.in; g != nil; g = g.up {
		groups[depth], sizes[depth] = g, len(g.rest)+n
		n = protowire.SizeTag(g.num) + protowire.SizeBytes(sizes[depth])
		depth++
	}
	b := make([]byte, 0, n)
	for i := depth - 1; i >= 0; i-- {
		b = protowire.AppendTag(b, groups[i].num, protowire.BytesType)
		b = protowire.AppendVarint(b, uint64(sizes[i])) //nolint:gosec // a length
		b = append(b, groups[i].rest...)
	}
	b = protowire.AppendTag(b, it.num, protowire.BytesType)
	return protowire.AppendBytes(b, it.b)
}

// Marshal returns an encoded export request with only this item, its
// resource and its scope.
func (v *View) Marshal() ([]byte, error) {
	if v.raw != nil {
		if it, ok := v.raw.item(v.Signal, v.index); ok {
			return it.marshal(), nil
		}
	}
	return proto.Marshal(BuildRequest(v.Signal, []*View{v}))
}

// Borrowed tells that the objects of the view are used again after the
// request (see Borrow): they cannot be kept.
func (v *View) Borrowed() bool { return v.raw != nil && v.raw.borrowed }

// Copy returns a copy of the view that does not keep the encoding of the
// whole request in memory.
func (v *View) Copy() *View {
	c := *v
	c.raw = nil
	return &c
}
