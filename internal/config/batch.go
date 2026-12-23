package config

import (
	"fmt"
	"time"
)

// Batch groups the requests to one destination into fewer, bigger
// requests. A destination without this section does not batch. A batch is sent when it has MaxItems
// items or MaxSize bytes, or Timeout after its first request. The proxy
// does not split a request: a request bigger than the limits goes alone.
type Batch struct {
	Disabled Disabled `yaml:"enabled" json:"enabled"`
	MaxItems int      `yaml:"max_items,omitempty" json:"max_items,omitempty"`
	MaxSize  ByteSize `yaml:"max_size,omitempty" json:"max_size,omitempty"`
	Timeout  Duration `yaml:"timeout,omitempty" json:"timeout,omitempty"`
}

// Batch limits and defaults.
const (
	BatchDefaultItems = 8192
	BatchMaxItems     = 1_000_000
	BatchDefaultBytes = ByteSize(4 << 20)
	BatchMinBytes     = ByteSize(1 << 10)
	BatchMaxBytes     = ByteSize(64 << 20)
	BatchDefaultWait  = Duration(500 * time.Millisecond)
	BatchMinWait      = Duration(time.Millisecond)
	BatchMaxWait      = Duration(time.Minute)
)

// Active reports whether batching is on.
func (b *Batch) Active() bool { return b != nil && !bool(b.Disabled) }

func (b *Batch) normalize(dest string) error {
	if b == nil {
		return nil
	}
	orDefault(&b.MaxItems, BatchDefaultItems)
	orDefault(&b.MaxSize, BatchDefaultBytes)
	orDefault(&b.Timeout, BatchDefaultWait)
	switch {
	case b.MaxItems > BatchMaxItems:
		return fmt.Errorf("destination %q: batch.max_items must be at most %d", dest, BatchMaxItems)
	case b.MaxSize < BatchMinBytes || b.MaxSize > BatchMaxBytes:
		return fmt.Errorf("destination %q: batch.max_size must be between %s and %s", dest, BatchMinBytes, BatchMaxBytes)
	case b.Timeout < BatchMinWait || b.Timeout > BatchMaxWait:
		return fmt.Errorf("destination %q: batch.timeout must be between %s and %s", dest, BatchMinWait, BatchMaxWait)
	}
	return nil
}
