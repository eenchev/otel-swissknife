package archive

import (
	"fmt"

	"github.com/klauspost/compress/zstd"
)

// The segments and the payloads are zstd frames. The telemetry of one
// segment repeats its attribute keys and values, thus the fastest level
// makes it about ten times smaller; the higher levels gain only a few
// percent more. Both coders are safe for concurrent use.
var (
	packer, _ = zstd.NewWriter(nil, zstd.WithEncoderLevel(zstd.SpeedFastest), zstd.WithWindowSize(1<<20))
	// The capacity limit: a frame never gives more than its header tells.
	unpacker, _ = zstd.NewReader(nil, zstd.WithDecodeAllCapLimit(true), zstd.WithDecoderMaxMemory(maxUnpacked))
)

// maxUnpacked is the largest segment or payload before compression.
const maxUnpacked = 4 << 30

// smallFrame is the size below which a frame does not tell its size.
const smallFrame = 256

func pack(data []byte) []byte { return packer.EncodeAll(data, nil) }

// unpack decompresses data, at most limit bytes.
func unpack(data []byte, limit int64) ([]byte, error) {
	var h zstd.Header
	if err := h.Decode(data); err != nil {
		return nil, fmt.Errorf("%w: %w", ErrCorrupt, err)
	}
	size := uint64(smallFrame)
	if h.HasFCS {
		size = h.FrameContentSize
	}
	if h.HasFCS && size > uint64(max(limit, 0)) {
		return nil, fmt.Errorf("%w: %d bytes after decompression, the limit is %d", ErrCorrupt, size, limit)
	}
	out, err := unpacker.DecodeAll(data, make([]byte, 0, size))
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrCorrupt, err)
	}
	return out, nil
}
