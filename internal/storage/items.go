package storage

import (
	"encoding/binary"
	"errors"
	"time"
)

// itemHead is the size of the head of an item in a segment: the seq, the
// time in Unix nanoseconds and the size of the data, little endian.
const itemHead = 8 + 8 + 4

// errItems is returned for data that EncodeItems did not make.
var errItems = errors.New("broken items")

// EncodeItems encodes items with data, one after the other.
func EncodeItems(items []Item) []byte {
	size := 0
	for _, it := range items {
		size += itemHead + len(it.Data)
	}
	b := make([]byte, 0, size)
	for _, it := range items {
		b = binary.LittleEndian.AppendUint64(b, it.Seq)
		b = binary.LittleEndian.AppendUint64(b, uint64(it.Time.UnixNano()))
		b = binary.LittleEndian.AppendUint32(b, uint32(len(it.Data))) //nolint:gosec // an item is much smaller
		b = append(b, it.Data...)
	}
	return b
}

// DecodeItems is the reverse of EncodeItems. The data of the items shares
// the memory of b.
func DecodeItems(b []byte) ([]Item, error) {
	var out []Item
	for len(b) > 0 {
		if len(b) < itemHead {
			return nil, errItems
		}
		it := Item{
			Seq:  binary.LittleEndian.Uint64(b),
			Time: time.Unix(0, int64(binary.LittleEndian.Uint64(b[8:]))), //nolint:gosec // bit copy
		}
		n := int64(binary.LittleEndian.Uint32(b[16:]))
		b = b[itemHead:]
		if int64(len(b)) < n {
			return nil, errItems
		}
		it.Data, b = b[:n:n], b[n:]
		out = append(out, it)
	}
	return out, nil
}
