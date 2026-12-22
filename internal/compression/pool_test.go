package compression

import (
	"bytes"
	"fmt"
	"io"
	"strings"
	"sync"
	"testing"

	"google.golang.org/grpc/encoding"
)

// The requests share the coders: a request never gets the data of another
// one, also after a body that is damaged or too large.
func TestCodersAreNotSharedAtTheSameTime(t *testing.T) {
	var wg sync.WaitGroup
	for g := range 8 {
		wg.Go(func() {
			for i := range 50 {
				want := []byte(strings.Repeat(fmt.Sprintf("request %d of %d;", i, g), 200))
				for _, enc := range []string{Gzip, Zstd} {
					data, err := Encode(enc, want)
					if err != nil {
						t.Error(err)
						return
					}
					_, _ = Decode(enc, bytes.NewReader(data[:len(data)/2]), 1<<20)
					if b, err := Decode(enc, bytes.NewReader(data), 10); err != nil || len(b) != 11 {
						t.Errorf("%s: %d bytes over the limit, %v", enc, len(b), err)
					}
					if got, err := Decode(enc, bytes.NewReader(data), 1<<20); err != nil || !bytes.Equal(got, want) {
						t.Errorf("%s: %d bytes, %v", enc, len(got), err)
					}
				}
			}
		})
	}
	wg.Wait()
}

// After its end, a gRPC reader does not touch the decoder: another message
// can use it.
func TestGRPCReaderAfterItsEnd(t *testing.T) {
	c := encoding.GetCompressor(Zstd)
	data, err := Encode(Zstd, []byte("first"))
	if err != nil {
		t.Fatal(err)
	}
	first, err := c.Decompress(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	if b, err := io.ReadAll(first); err != nil || string(b) != "first" {
		t.Fatalf("%q, %v", b, err)
	}
	if data, err = Encode(Zstd, []byte("second")); err != nil {
		t.Fatal(err)
	}
	second, err := c.Decompress(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	if n, err := first.Read(make([]byte, 10)); n != 0 || err != io.EOF {
		t.Errorf("a read after the end: %d bytes, %v", n, err)
	}
	if b, err := io.ReadAll(second); err != nil || string(b) != "second" {
		t.Errorf("%q, %v", b, err)
	}
}
