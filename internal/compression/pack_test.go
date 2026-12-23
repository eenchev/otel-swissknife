package compression

import (
	"bytes"
	"errors"
	"math/rand/v2"
	"testing"
)

func TestPack(t *testing.T) {
	noise := make([]byte, 5000)
	for i := range noise {
		noise[i] = byte(rand.IntN(256))
	}
	for _, data := range [][]byte{nil, []byte("x"), bytes.Repeat([]byte("ab"), 100), bytes.Repeat([]byte("abc"), 1<<20), noise} {
		p := Pack(data)
		got, err := Unpack(p, int64(len(data)))
		if err != nil || !bytes.Equal(got, data) {
			t.Errorf("%d bytes: got %d, %v", len(data), len(got), err)
		}
		if len(data) == 0 {
			continue
		}
		if _, err := Unpack(p[:len(p)-1], int64(len(data))); !errors.Is(err, ErrPacked) {
			t.Errorf("%d bytes, cut: %v", len(data), err)
		}
		if len(data) > smallFrame {
			if _, err := Unpack(p, int64(len(data))-1); !errors.Is(err, ErrPacked) {
				t.Errorf("%d bytes over the limit: %v", len(data), err)
			}
		}
	}
	if _, err := Unpack([]byte("not zstd"), 100); !errors.Is(err, ErrPacked) {
		t.Errorf("no frame: %v", err)
	}
}
