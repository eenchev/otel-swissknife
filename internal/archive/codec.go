package archive

import (
	"fmt"

	"github.com/eenchev/otel-swissknife/internal/compression"
)

func pack(data []byte) []byte { return compression.Pack(data) }

// unpack decompresses data, at most limit bytes.
func unpack(data []byte, limit int64) ([]byte, error) {
	out, err := compression.Unpack(data, limit)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrCorrupt, err)
	}
	return out, nil
}
