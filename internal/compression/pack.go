package compression

import (
	"errors"
	"fmt"

	"github.com/klauspost/compress/zstd"
)

// The segments of the stores are zstd frames. The telemetry of one segment
// repeats its attribute keys and values, thus the fastest level makes it
// about ten times smaller; the higher levels gain only a few percent more.
// Both coders are safe for concurrent use.
var (
	packer, _ = zstd.NewWriter(nil, zstd.WithEncoderLevel(zstd.SpeedFastest), zstd.WithWindowSize(1<<20))
	// The capacity limit: a frame never gives more than its header tells.
	unpacker, _ = zstd.NewReader(nil, zstd.WithDecodeAllCapLimit(true), zstd.WithDecoderMaxMemory(maxUnpacked))
)

// maxUnpacked is the largest segment before compression.
const maxUnpacked = 4 << 30

// smallFrame is the size below which a frame does not tell its size.
const smallFrame = 256

// ErrPacked is returned by Unpack for data that is broken or too large.
var ErrPacked = errors.New("broken compressed data")

// Pack compresses a segment.
func Pack(data []byte) []byte { return packer.EncodeAll(data, nil) }

// Unpack decompresses the result of Pack, at most limit bytes.
func Unpack(data []byte, limit int64) ([]byte, error) {
	var h zstd.Header
	if err := h.Decode(data); err != nil {
		return nil, fmt.Errorf("%w: %w", ErrPacked, err)
	}
	size := uint64(smallFrame)
	if h.HasFCS {
		size = h.FrameContentSize
	}
	if h.HasFCS && size > uint64(max(limit, 0)) {
		return nil, fmt.Errorf("%w: %d bytes after decompression, the limit is %d", ErrPacked, size, limit)
	}
	out, err := unpacker.DecodeAll(data, make([]byte, 0, size))
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrPacked, err)
	}
	return out, nil
}

// UnpackAll decompresses data of one or more results of Pack, one after the
// other. size is the size before compression.
func UnpackAll(data []byte, size int64) ([]byte, error) {
	if size < 0 || size > maxUnpacked {
		return nil, fmt.Errorf("%w: %d bytes after decompression", ErrPacked, size)
	}
	out, err := unpacker.DecodeAll(data, make([]byte, 0, size))
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrPacked, err)
	}
	if int64(len(out)) != size {
		return nil, fmt.Errorf("%w: %d bytes after decompression, want %d", ErrPacked, len(out), size)
	}
	return out, nil
}
