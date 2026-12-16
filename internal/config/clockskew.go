package config

import (
	"fmt"
	"time"
)

// ClockSkew sets when the clock-skew detector flags an item.
type ClockSkew struct {
	// FutureTolerance: an item with a time later than the receive time
	// plus this value comes from a clock that is ahead. Default 2s.
	FutureTolerance Duration `yaml:"future_tolerance,omitempty" json:"future_tolerance"`
	// MaxDelay: an item with a time earlier than the receive time minus
	// this value is late, or comes from a clock that is behind. Default 5m.
	MaxDelay Duration `yaml:"max_delay,omitempty" json:"max_delay"`
}

// DefaultClockSkew returns the default thresholds.
func DefaultClockSkew() ClockSkew {
	return ClockSkew{FutureTolerance: Duration(2 * time.Second), MaxDelay: Duration(5 * time.Minute)}
}

// Validate applies the defaults and rejects negative values.
func (c *ClockSkew) Validate() error {
	if c.FutureTolerance < 0 || c.MaxDelay < 0 {
		return fmt.Errorf("clock_skew: the durations must not be negative, got %s and %s",
			c.FutureTolerance.D(), c.MaxDelay.D())
	}
	def := DefaultClockSkew()
	orDefault(&c.FutureTolerance, def.FutureTolerance)
	orDefault(&c.MaxDelay, def.MaxDelay)
	return nil
}
