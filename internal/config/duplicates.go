package config

import (
	"fmt"
	"time"
)

// Duplicates sets how long the duplicate detector remembers the items.
type Duplicates struct {
	// Window: an item that arrives again in this time is a duplicate.
	// Default 1m.
	Window Duration `yaml:"window,omitempty" json:"window"`
	// MaxItems is the most items the detector remembers. When it is full,
	// it forgets the oldest items before the window ends. Default 200000.
	MaxItems int `yaml:"max_items,omitempty" json:"max_items"`
}

// DefaultDuplicates returns the default settings.
func DefaultDuplicates() Duplicates {
	return Duplicates{Window: Duration(time.Minute), MaxItems: 200000}
}

// Validate applies the defaults and rejects negative values.
func (c *Duplicates) Validate() error {
	if c.Window < 0 || c.MaxItems < 0 {
		return fmt.Errorf("duplicates: window and max_items must not be negative, got %s and %d",
			c.Window.D(), c.MaxItems)
	}
	def := DefaultDuplicates()
	orDefault(&c.Window, def.Window)
	orDefault(&c.MaxItems, def.MaxItems)
	return nil
}
