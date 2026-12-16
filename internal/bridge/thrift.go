package bridge

import (
	"encoding/binary"
	"errors"
	"math"
)

// A minimal reader for the Thrift binary protocol, enough to decode
// Jaeger batches; unknown fields are skipped.

const (
	tStop   = 0
	tBool   = 2
	tByte   = 3
	tDouble = 4
	tI16    = 6
	tI32    = 8
	tI64    = 10
	tString = 11
	tStruct = 12
	tMap    = 13
	tSet    = 14
	tList   = 15

	maxDepth = 32
)

var errShort = errors.New("thrift: truncated data")

// tproto is what the Jaeger decoder needs from a Thrift protocol. Types
// passed to callbacks are binary-protocol type ids in both protocols.
type tproto interface {
	structFields(fn func(id int16, typ byte) (bool, error)) error
	list(fn func(elem byte) error) error
	i32() (int32, error)
	i64() (int64, error)
	str() (string, error)
	double() (float64, error)
	boolean() (bool, error)
}

type thriftReader struct {
	b     []byte
	depth int
}

func (r *thriftReader) take(n int) ([]byte, error) {
	if n < 0 || n > len(r.b) {
		return nil, errShort
	}
	out := r.b[:n]
	r.b = r.b[n:]
	return out, nil
}

func (r *thriftReader) byte() (byte, error) {
	b, err := r.take(1)
	if err != nil {
		return 0, err
	}
	return b[0], nil
}

func (r *thriftReader) boolean() (bool, error) {
	b, err := r.byte()
	return b != 0, err
}

func (r *thriftReader) i16() (int16, error) {
	b, err := r.take(2)
	if err != nil {
		return 0, err
	}
	return int16(binary.BigEndian.Uint16(b)), nil //nolint:gosec // wire format
}

func (r *thriftReader) i32() (int32, error) {
	b, err := r.take(4)
	if err != nil {
		return 0, err
	}
	return int32(binary.BigEndian.Uint32(b)), nil //nolint:gosec // wire format
}

func (r *thriftReader) i64() (int64, error) {
	b, err := r.take(8)
	if err != nil {
		return 0, err
	}
	return int64(binary.BigEndian.Uint64(b)), nil //nolint:gosec // wire format
}

func (r *thriftReader) double() (float64, error) {
	v, err := r.i64()
	return math.Float64frombits(uint64(v)), err //nolint:gosec // wire format
}

func (r *thriftReader) str() (string, error) {
	n, err := r.i32()
	if err != nil {
		return "", err
	}
	b, err := r.take(int(n))
	return string(b), err
}

// structFields calls fn for every field of a struct; fn reads the value
// or returns skip to have it skipped.
func (r *thriftReader) structFields(fn func(id int16, typ byte) (bool, error)) error {
	r.depth++
	defer func() { r.depth-- }()
	if r.depth > maxDepth {
		return errors.New("thrift: nested too deep")
	}
	for {
		typ, err := r.byte()
		if err != nil || typ == tStop {
			return err
		}
		id, err := r.i16()
		if err != nil {
			return err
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
	}
}

// list reads a list header and calls fn for each element.
func (r *thriftReader) list(fn func(elem byte) error) error {
	elem, err := r.byte()
	if err != nil {
		return err
	}
	n, err := r.i32()
	if err != nil {
		return err
	}
	if n < 0 || int(n) > len(r.b) {
		return errShort
	}
	for range n {
		if err := fn(elem); err != nil {
			return err
		}
	}
	return nil
}

func (r *thriftReader) skip(typ byte) error {
	var err error
	switch typ {
	case tBool, tByte:
		_, err = r.take(1)
	case tI16:
		_, err = r.take(2)
	case tI32:
		_, err = r.take(4)
	case tI64, tDouble:
		_, err = r.take(8)
	case tString:
		_, err = r.str()
	case tStruct:
		err = r.structFields(func(int16, byte) (bool, error) { return false, nil })
	case tList, tSet:
		err = r.list(r.skip)
	case tMap:
		err = r.skipMap()
	default:
		err = errors.New("thrift: unknown type")
	}
	return err
}

func (r *thriftReader) skipMap() error {
	kt, err := r.byte()
	if err != nil {
		return err
	}
	vt, err := r.byte()
	if err != nil {
		return err
	}
	n, err := r.i32()
	if err != nil || n < 0 || int(n) > len(r.b) {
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
