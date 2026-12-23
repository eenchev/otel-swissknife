package wire

import (
	"math"
	"testing"
)

func TestFields(t *testing.T) {
	b := PutVarint(nil, 1, 300)
	b = PutBool(b, 2, true)
	b = PutString(b, 3, "s")
	b = PutBytes(b, 4, []byte{0, 1})
	b = PutFixed64(b, 5, math.MaxUint64)
	b = PutString(b, 6, "")
	got := map[int]Field{}
	if err := Fields(b, func(f Field) error { got[int(f.Num)] = f; return nil }); err != nil {
		t.Fatal(err)
	}
	if len(got) != 5 || got[1].V != 300 || got[2].V != 1 || string(got[3].B) != "s" || len(got[4].B) != 2 || got[5].V != math.MaxUint64 {
		t.Errorf("fields %+v", got)
	}
	for _, n := range []int{1, len(b) - 1} {
		if err := Fields(b[:n], func(Field) error { return nil }); err == nil {
			t.Errorf("%d bytes decode", n)
		}
	}
}

// An empty message is a field: the reader sees that it is there.
func TestPutMessage(t *testing.T) {
	n := 0
	if err := Fields(PutMessage(PutMessage(nil, 7, nil), 7, []byte("x")), func(Field) error { n++; return nil }); err != nil || n != 2 {
		t.Errorf("%d fields, %v", n, err)
	}
}
