// Package compression encodes and decodes request bodies with gzip, zstd
// and snappy, for OTLP/HTTP and OTLP/gRPC. It registers the zstd and
// snappy gRPC compressors, so gRPC clients and servers in this binary
// can use them (gzip comes with gRPC).
//
// Snappy over HTTP uses the block format, like the Collector
// ("Content-Encoding: snappy"); "x-snappy-framed" is the framed format.
// Snappy over gRPC uses the framed format, like the Collector.
package compression

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"strconv"
	"sync"

	"github.com/klauspost/compress/gzip"
	"github.com/klauspost/compress/s2"
	"github.com/klauspost/compress/zstd"
	"google.golang.org/grpc/encoding"
	_ "google.golang.org/grpc/encoding/gzip" // registers the gzip gRPC compressor
)

// Names of the encodings.
const (
	None         = "none"
	Gzip         = "gzip"
	Zstd         = "zstd"
	Snappy       = "snappy"
	SnappyFramed = "x-snappy-framed"
)

// Names are the encodings a destination can use.
var Names = []string{None, Gzip, Zstd, Snappy}

// ErrUnsupported is returned for an unknown encoding.
var ErrUnsupported = errors.New("unsupported content encoding")

// zstdEnc is safe for concurrent EncodeAll calls.
var zstdEnc, _ = zstd.NewWriter(nil, zstd.WithEncoderConcurrency(1))

// The coders have large buffers and tables, thus the requests use them
// again. The garbage collector removes those that nobody uses.
var (
	gzipWriters = sync.Pool{New: func() any { return gzip.NewWriter(nil) }}
	gzipReaders = sync.Pool{New: func() any { return new(gzip.Reader) }}
	// Two pools of *zstdDecoder: the limits are different.
	httpPool, grpcPool sync.Pool
)

// zstdDecoder is a decoder with the memory limit mem (0: only the limit of
// the window) that goes back to its pool.
type zstdDecoder struct {
	*zstd.Decoder
	pool *sync.Pool
	mem  uint64
}

// zstdReader decodes r; the caller calls free after the last read.
func zstdReader(pool *sync.Pool, r io.Reader, mem uint64) (*zstdDecoder, error) {
	if d, ok := pool.Get().(*zstdDecoder); ok && d.mem == mem {
		err := d.Reset(r)
		return d, err
	}
	limit := zstd.WithDecoderMaxWindow(maxWindow)
	if mem > 0 {
		limit = zstd.WithDecoderMaxMemory(mem)
	}
	d, err := zstd.NewReader(r, zstd.WithDecoderConcurrency(1), limit)
	return &zstdDecoder{d, pool, mem}, err
}

func (d *zstdDecoder) free() {
	_ = d.Reset(nil) // forget the request
	d.pool.Put(d)
}

// Encode compresses b with enc. "" and "none" return b as it is.
func Encode(enc string, b []byte) ([]byte, error) {
	switch enc {
	case "", None:
		return b, nil
	case Gzip:
		var buf bytes.Buffer
		zw, _ := gzipWriters.Get().(*gzip.Writer)
		defer gzipWriters.Put(zw)
		zw.Reset(&buf)
		_, _ = zw.Write(b)
		if err := zw.Close(); err != nil {
			return nil, err
		}
		return buf.Bytes(), nil
	case Zstd:
		return zstdEnc.EncodeAll(b, nil), nil
	case Snappy:
		return s2.EncodeSnappy(nil, b), nil
	}
	return nil, fmt.Errorf("%w %q", ErrUnsupported, enc)
}

// Decode reads r, decoded with enc, and returns at most limit+1 bytes:
// more than limit bytes means the body is too large.
func Decode(enc string, r io.Reader, limit int64) ([]byte, error) {
	switch enc {
	case "", "identity", None:
		return io.ReadAll(io.LimitReader(r, limit+1))
	case Gzip:
		zr, _ := gzipReaders.Get().(*gzip.Reader)
		defer gzipReaders.Put(zr)
		if err := zr.Reset(r); err != nil {
			return nil, fmt.Errorf("bad gzip body: %w", err)
		}
		return io.ReadAll(io.LimitReader(zr, limit+1))
	case Zstd:
		// Clients that stream use a window of up to 8 MiB, also for a small
		// body: a lower limit must not refuse them.
		zr, err := zstdReader(&httpPool, r, uint64(max(limit+1, maxWindow)))
		if err != nil {
			return nil, err
		}
		defer zr.free()
		out, err := io.ReadAll(io.LimitReader(zr, limit+1))
		if errors.Is(err, zstd.ErrDecoderSizeExceeded) {
			return make([]byte, limit+1), nil // too large; the caller rejects it
		}
		return out, err
	case Snappy:
		return decodeSnappyBlock(r, limit)
	case SnappyFramed:
		return io.ReadAll(io.LimitReader(s2.NewReader(r), limit+1))
	}
	return nil, fmt.Errorf("%w %q", ErrUnsupported, enc)
}

func decodeSnappyBlock(r io.Reader, limit int64) ([]byte, error) {
	src, err := io.ReadAll(io.LimitReader(r, limit+1))
	if err != nil {
		return nil, err
	}
	n, err := s2.DecodedLen(src)
	if err != nil {
		return nil, fmt.Errorf("bad snappy body: %w", err)
	}
	if int64(n) > limit {
		return make([]byte, limit+1), nil // too large; the caller rejects it
	}
	out, err := s2.Decode(nil, src)
	if err != nil {
		return nil, fmt.Errorf("bad snappy body: %w", err)
	}
	return out, nil
}

// ArrowZstdPrefix starts the gRPC compressor names of the OTel Arrow
// exporter of the Collector: zstdarrow1 to zstdarrow10 are zstd at the
// levels 1 to 10. Without them, the exporter cannot open an Arrow stream to
// the proxy and falls back to OTLP.
const ArrowZstdPrefix = "zstdarrow"

func init() {
	encoding.RegisterCompressor(grpcZstd{})
	encoding.RegisterCompressor(grpcSnappy{})
	for level := 1; level <= 10; level++ {
		encoding.RegisterCompressor(namedZstd{name: ArrowZstdPrefix + strconv.Itoa(level)})
	}
}

// namedZstd is zstd under another gRPC name. It answers with the default
// level: the decoder of the peer reads every level.
type namedZstd struct {
	grpcZstd
	name string
}

func (n namedZstd) Name() string { return n.name }

// grpcZstd is the zstd gRPC compressor.
type grpcZstd struct{}

func (grpcZstd) Name() string { return Zstd }

func (grpcZstd) Compress(w io.Writer) (io.WriteCloser, error) {
	return &zstdWriter{w: w}, nil
}

// maxWindow limits the zstd window of a gRPC message. Without it, a
// small message can ask for a window of 512 MiB, and the decoder
// allocates it. 8 MiB is the largest window of the usual levels.
const maxWindow = 8 << 20

func (grpcZstd) Decompress(r io.Reader) (io.Reader, error) {
	zr, err := zstdReader(&grpcPool, r, 0)
	if err != nil {
		return nil, err
	}
	return &closingReader{r: zr, close: zr.free}, nil
}

// zstdWriter buffers one message and encodes it on Close.
type zstdWriter struct {
	w   io.Writer
	buf []byte
}

func (z *zstdWriter) Write(p []byte) (int, error) {
	z.buf = append(z.buf, p...)
	return len(p), nil
}

func (z *zstdWriter) Close() error {
	_, err := z.w.Write(zstdEnc.EncodeAll(z.buf, nil))
	return err
}

// closingReader frees the decoder at the end of the stream. Other requests
// use the decoder then: a later read gives only the error again.
type closingReader struct {
	r     io.Reader
	close func()
	err   error
}

func (c *closingReader) Read(p []byte) (int, error) {
	if c.err != nil {
		return 0, c.err
	}
	n, err := c.r.Read(p)
	if err != nil {
		c.err = err
		c.close()
	}
	return n, err
}

// grpcSnappy is the snappy (framed) gRPC compressor.
type grpcSnappy struct{}

func (grpcSnappy) Name() string { return Snappy }

func (grpcSnappy) Compress(w io.Writer) (io.WriteCloser, error) {
	return s2.NewWriter(w, s2.WriterSnappyCompat(), s2.WriterConcurrency(1)), nil
}

func (grpcSnappy) Decompress(r io.Reader) (io.Reader, error) {
	return s2.NewReader(r), nil
}
