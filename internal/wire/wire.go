// Package wire writes and reads protobuf messages by hand, field by field,
// for the hot paths: without generated types and reflection.
package wire

import "google.golang.org/protobuf/encoding/protowire"

// PutVarint appends a varint field; a zero value takes no bytes, as in
// proto3.
func PutVarint(b []byte, f protowire.Number, v uint64) []byte {
	if v == 0 {
		return b
	}
	return protowire.AppendVarint(protowire.AppendTag(b, f, protowire.VarintType), v)
}

// PutBool appends a bool field.
func PutBool(b []byte, f protowire.Number, v bool) []byte {
	if !v {
		return b
	}
	return PutVarint(b, f, 1)
}

// PutString appends a string field.
func PutString(b []byte, f protowire.Number, s string) []byte {
	if s == "" {
		return b
	}
	return protowire.AppendString(protowire.AppendTag(b, f, protowire.BytesType), s)
}

// PutBytes appends a bytes field.
func PutBytes(b []byte, f protowire.Number, v []byte) []byte {
	if len(v) == 0 {
		return b
	}
	return protowire.AppendBytes(protowire.AppendTag(b, f, protowire.BytesType), v)
}

// PutFixed64 appends a fixed64 field.
func PutFixed64(b []byte, f protowire.Number, v uint64) []byte {
	if v == 0 {
		return b
	}
	return protowire.AppendFixed64(protowire.AppendTag(b, f, protowire.Fixed64Type), v)
}

// PutMessage appends the message m, also when it is empty.
func PutMessage(b []byte, f protowire.Number, m []byte) []byte {
	return protowire.AppendBytes(protowire.AppendTag(b, f, protowire.BytesType), m)
}

// Field is one decoded field: a varint, fixed64 or bytes value.
type Field struct {
	Num protowire.Number
	V   uint64
	B   []byte
}

// Fields reads the fields of a message; it skips groups and fixed32.
func Fields(b []byte, fn func(Field) error) error {
	for len(b) > 0 {
		num, typ, n := protowire.ConsumeTag(b)
		if n < 0 {
			return protowire.ParseError(n)
		}
		b = b[n:]
		f := Field{Num: num}
		switch typ {
		case protowire.VarintType:
			f.V, n = protowire.ConsumeVarint(b)
		case protowire.Fixed64Type:
			f.V, n = protowire.ConsumeFixed64(b)
		case protowire.BytesType:
			f.B, n = protowire.ConsumeBytes(b)
		default:
			n = protowire.ConsumeFieldValue(num, typ, b)
		}
		if n < 0 {
			return protowire.ParseError(n)
		}
		b = b[n:]
		if typ == protowire.VarintType || typ == protowire.Fixed64Type || typ == protowire.BytesType {
			if err := fn(f); err != nil {
				return err
			}
		}
	}
	return nil
}
