package storage

import (
	"bytes"
	"testing"
	"time"
)

func TestItems(t *testing.T) {
	at := time.Unix(1_700_000_000, 123)
	want := []Item{{Seq: 1, Time: at, Data: []byte("a\nb")}, {Seq: 1 << 60, Time: at.Add(1), Data: []byte{}}}
	b := EncodeItems(want)
	got, err := DecodeItems(b)
	if err != nil || len(got) != len(want) {
		t.Fatalf("%+v %v", got, err)
	}
	var size int64
	for i, it := range got {
		if it.Seq != want[i].Seq || !it.Time.Equal(want[i].Time) || it.Data == nil || !bytes.Equal(it.Data, want[i].Data) {
			t.Errorf("item %d: %+v, want %+v", i, it, want[i])
		}
		size += it.Bytes()
	}
	if size != int64(len(b)) {
		t.Errorf("Bytes is %d in total, encoded %d", size, len(b))
	}
	for _, n := range []int{1, itemHead, itemHead + 1, len(b) - 1} {
		if _, err := DecodeItems(b[:n]); err == nil {
			t.Errorf("%d bytes decode", n)
		}
	}
}
