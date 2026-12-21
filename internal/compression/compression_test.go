package compression

import (
	"bytes"
	"errors"
	"io"
	"strings"
	"testing"

	"github.com/klauspost/compress/s2"
	"github.com/klauspost/compress/zstd"
	"google.golang.org/grpc/encoding"
)

var text = []byte(strings.Repeat("otlp payload ", 200))

func TestEncodeDecode(t *testing.T) {
	for _, enc := range []string{"", None, Gzip, Zstd, Snappy} {
		b, err := Encode(enc, text)
		if err != nil {
			t.Fatal(enc, err)
		}
		got, err := Decode(enc, bytes.NewReader(b), int64(len(text)))
		if err != nil || !bytes.Equal(got, text) {
			t.Errorf("%q: %v", enc, err)
		}
		// One byte less than the decoded size: more than limit is returned.
		got, err = Decode(enc, bytes.NewReader(b), int64(len(text)-1))
		if err == nil && len(got) <= len(text)-1 {
			t.Errorf("%q: limit not seen (%d bytes)", enc, len(got))
		}
	}
	var buf bytes.Buffer
	w := s2.NewWriter(&buf, s2.WriterSnappyCompat())
	_, _ = w.Write(text)
	_ = w.Close()
	if got, err := Decode(SnappyFramed, &buf, 1<<20); err != nil || !bytes.Equal(got, text) {
		t.Errorf("framed: %v", err)
	}
}

func TestBadInput(t *testing.T) {
	if _, err := Encode("br", text); !errors.Is(err, ErrUnsupported) {
		t.Error("encode br")
	}
	if _, err := Decode("br", bytes.NewReader(text), 10); !errors.Is(err, ErrUnsupported) {
		t.Error("decode br")
	}
	for _, enc := range []string{Gzip, Snappy, Zstd} {
		if _, err := Decode(enc, strings.NewReader("not compressed"), 1<<20); err == nil {
			t.Errorf("%s: bad body accepted", enc)
		}
	}
}

func TestGRPCCompressors(t *testing.T) {
	for _, name := range []string{Gzip, Zstd, Snappy, ArrowZstdPrefix + "1", ArrowZstdPrefix + "10"} {
		c := encoding.GetCompressor(name)
		if c == nil {
			t.Fatalf("%s not registered", name)
		}
		var buf bytes.Buffer
		w, err := c.Compress(&buf)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = w.Write(text)
		if err := w.Close(); err != nil {
			t.Fatal(err)
		}
		r, err := c.Decompress(&buf)
		if err != nil {
			t.Fatal(err)
		}
		got, err := io.ReadAll(r)
		if err != nil || !bytes.Equal(got, text) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// TestGRPCZstdWindow refuses a small gRPC message that asks for a big
// window: the decoder would allocate the window.
func TestGRPCZstdWindow(t *testing.T) {
	enc, err := zstd.NewWriter(nil, zstd.WithWindowSize(512<<20), zstd.WithSingleSegment(false))
	if err != nil {
		t.Fatal(err)
	}
	bomb := enc.EncodeAll(make([]byte, 16<<20), nil)
	r, err := encoding.GetCompressor(Zstd).Decompress(bytes.NewReader(bomb))
	if err == nil {
		_, err = io.ReadAll(r)
	}
	if err == nil {
		t.Errorf("a %d-byte message with a 512 MiB window was decoded", len(bomb))
	}
}

// A client that streams zstd uses a big window, also for a small body: a
// low limit must not refuse it. A body over the limit is too large, not bad.
func TestZstdStreamUnderLowLimit(t *testing.T) {
	var buf bytes.Buffer
	w, err := zstd.NewWriter(&buf)
	if err != nil {
		t.Fatal(err)
	}
	for range 2 {
		_, _ = w.Write(text)
		_ = w.Flush()
	}
	_ = w.Close()
	if out, err := Decode(Zstd, &buf, 1<<20); err != nil || len(out) != 2*len(text) {
		t.Errorf("stream: %d bytes, %v", len(out), err)
	}
	for _, size := range []int{3 << 20, 20 << 20} {
		big, _ := Encode(Zstd, make([]byte, size))
		if out, err := Decode(Zstd, bytes.NewReader(big), 1<<20); err != nil || len(out) != 1<<20+1 {
			t.Errorf("%d bytes: %d, %v", size, len(out), err)
		}
	}
}
