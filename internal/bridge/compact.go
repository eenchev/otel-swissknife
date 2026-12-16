package bridge

import (
	"encoding/binary"
	"errors"
	"math"

	coltracepb "go.opentelemetry.io/proto/otlp/collector/trace/v1"
)

// compactReader reads the Thrift compact protocol (Jaeger agent, UDP
// port 6831). It reports binary-protocol type ids to callers.
type compactReader struct {
	thriftReader
	pendingBool *bool // a bool field's value, carried in its type nibble
}

// compact type ids to binary type ids.
var compactTypes = [...]byte{
	0: tStop, 1: tBool, 2: tBool, 3: tByte, 4: tI16, 5: tI32, 6: tI64,
	7: tDouble, 8: tString, 9: tList, 10: tSet, 11: tMap, 12: tStruct,
}

func compactType(c byte) (byte, error) {
	if int(c) >= len(compactTypes) || (c != 0 && compactTypes[c] == tStop) {
		return 0, errors.New("thrift compact: unknown type")
	}
	return compactTypes[c], nil
}

func (r *compactReader) uvarint() (uint64, error) {
	v, n := binary.Uvarint(r.b)
	if n <= 0 {
		return 0, errShort
	}
	r.b = r.b[n:]
	return v, nil
}

func (r *compactReader) varint() (int64, error) {
	u, err := r.uvarint()
	return int64(u>>1) ^ -int64(u&1), err
}

func (r *compactReader) i32() (int32, error) {
	v, err := r.varint()
	return int32(v), err //nolint:gosec // wire format
}

func (r *compactReader) i64() (int64, error) { return r.varint() }

func (r *compactReader) double() (float64, error) {
	b, err := r.take(8)
	if err != nil {
		return 0, err
	}
	return math.Float64frombits(binary.LittleEndian.Uint64(b)), nil
}

func (r *compactReader) str() (string, error) {
	n, err := r.uvarint()
	if err != nil || n > uint64(len(r.b)) {
		return "", errShort
	}
	b, err := r.take(len(r.b[:n]))
	return string(b), err
}

func (r *compactReader) boolean() (bool, error) {
	if r.pendingBool != nil {
		v := *r.pendingBool
		r.pendingBool = nil
		return v, nil
	}
	b, err := r.byte()
	return b == 1, err
}

func (r *compactReader) structFields(fn func(id int16, typ byte) (bool, error)) error {
	r.depth++
	defer func() { r.depth-- }()
	if r.depth > maxDepth {
		return errors.New("thrift: nested too deep")
	}
	var last int16
	for {
		h, err := r.byte()
		if err != nil || h == 0 {
			return err
		}
		id := last + int16(h>>4)
		if h>>4 == 0 {
			v, err := r.varint()
			if err != nil {
				return err
			}
			id = int16(v) //nolint:gosec // field ids are i16
		}
		last = id
		typ, err := compactType(h & 0x0f)
		if err != nil {
			return err
		}
		if typ == tBool {
			v := h&0x0f == 1
			r.pendingBool = &v
		}
		read, err := fn(id, typ)
		if err != nil {
			return err
		}
		if !read {
			if err := r.skip(typ); err != nil {
				return err
			}
		}
		r.pendingBool = nil
	}
}

func (r *compactReader) list(fn func(elem byte) error) error {
	h, err := r.byte()
	if err != nil {
		return err
	}
	n := uint64(h >> 4)
	if n == 15 {
		if n, err = r.uvarint(); err != nil {
			return err
		}
	}
	elem, err := compactType(h & 0x0f)
	if err != nil {
		return err
	}
	if n > uint64(len(r.b)) {
		return errShort
	}
	for range n {
		if err := fn(elem); err != nil {
			return err
		}
	}
	return nil
}

func (r *compactReader) skip(typ byte) error {
	var err error
	switch typ {
	case tBool:
		_, err = r.boolean()
	case tByte:
		_, err = r.take(1)
	case tI16, tI32, tI64:
		_, err = r.varint()
	case tDouble:
		_, err = r.take(8)
	case tString:
		_, err = r.str()
	case tStruct:
		err = r.structFields(func(int16, byte) (bool, error) { return false, nil })
	case tList, tSet:
		err = r.list(r.skip)
	case tMap:
		err = r.skipMap()
	}
	return err
}

func (r *compactReader) skipMap() error {
	n, err := r.uvarint()
	if err != nil || n == 0 {
		return err
	}
	kv, err := r.byte()
	if err != nil {
		return err
	}
	kt, err := compactType(kv >> 4)
	if err != nil {
		return err
	}
	vt, err := compactType(kv & 0x0f)
	if err != nil {
		return err
	}
	if n > uint64(len(r.b)) {
		return errShort
	}
	for range n {
		if err := r.skip(kt); err != nil {
			return err
		}
		if err := r.skip(vt); err != nil {
			return err
		}
	}
	return nil
}

// JaegerAgent converts one UDP datagram of the Jaeger agent protocol: a
// Thrift emitBatch call, compact (port 6831) or binary (port 6832).
// Other calls (emitZipkinBatch) are not supported.
func JaegerAgent(datagram []byte, compactProto bool) (*coltracepb.ExportTraceServiceRequest, error) {
	var r tproto
	if compactProto {
		cr := &compactReader{thriftReader: thriftReader{b: datagram}}
		if err := cr.messageHeader(); err != nil {
			return nil, err
		}
		r = cr
	} else {
		br := &thriftReader{b: datagram}
		if err := br.messageHeader(); err != nil {
			return nil, err
		}
		r = br
	}
	var out *coltracepb.ExportTraceServiceRequest
	err := r.structFields(func(id int16, typ byte) (bool, error) {
		if id != 1 || typ != tStruct {
			return false, nil
		}
		var err error
		out, err = jaegerBatch(r)
		return true, err
	})
	if err == nil && out == nil {
		err = errors.New("jaeger agent: no batch")
	}
	return out, err
}

func (r *compactReader) messageHeader() error {
	h, err := r.take(2)
	if err != nil {
		return err
	}
	if h[0] != 0x82 || h[1]&0x1f != 1 {
		return errors.New("jaeger agent: not a Thrift compact message")
	}
	if _, err := r.uvarint(); err != nil { // seq id
		return err
	}
	return checkEmitBatch(r.str())
}

func (r *thriftReader) messageHeader() error {
	v, err := r.i32()
	if err != nil {
		return err
	}
	if uint32(v)&0xffff0000 != 0x80010000 { //nolint:gosec // version bits
		return errors.New("jaeger agent: not a strict Thrift binary message")
	}
	name, err := r.str()
	if err := checkEmitBatch(name, err); err != nil {
		return err
	}
	_, err = r.i32() // seq id
	return err
}

func checkEmitBatch(name string, err error) error {
	if err != nil {
		return err
	}
	if name != "emitBatch" {
		return errors.New("jaeger agent: unsupported call " + name)
	}
	return nil
}
