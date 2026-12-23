package findings

import (
	"maps"
	"testing"
	"unsafe"
)

func TestCounts(t *testing.T) {
	var c Counts
	b := []byte("abcd")
	k := unsafe.String(&b[0], 2)
	for range 2 { // the second Add must not keep the bytes either
		if !c.Add(k, 2, 2) {
			t.Fatal("not added")
		}
	}
	Keep(&k, "ab") // equal: no change
	if &b[0] != unsafe.StringData(k) {
		t.Error("Keep copied an equal string")
	}
	var kept string
	Keep(&kept, k)
	c.Add("x", 1, 2)
	if c.Add("y", 1, 2) || !c.Add("x", 1, 2) {
		t.Error("the limit is for new strings only")
	}
	copy(b, "zzzz")
	want := map[string]uint64{"ab": 4, "x": 2}
	if got := c.Map(); !maps.Equal(got, want) || c.Len() != 2 || c.Get("ab") != 4 || c.Get("y") != 0 || kept != "ab" {
		t.Errorf("got %v, kept %q", got, kept)
	}
	if again := CountsOf(want); !maps.Equal(again.Map(), want) {
		t.Errorf("CountsOf: %v", again.Map())
	}
}
