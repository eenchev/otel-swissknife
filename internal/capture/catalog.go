package capture

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"slices"
	"sync"
	"time"
)

// Catalog keeps capture definitions, in the order they were made. It
// knows nothing about buffers or counters: a Manager runs its definitions.
// It is safe for concurrent use. It returns copies, so a caller cannot
// change a stored definition.
type Catalog struct {
	mu    sync.RWMutex
	defs  map[string]Definition
	order []string
}

// NewCatalog returns an empty catalog.
func NewCatalog() *Catalog { return &Catalog{defs: map[string]Definition{}} }

func newID() string {
	b := make([]byte, 6)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// Create adds a definition at version 1. An empty id gets a random one.
func (c *Catalog) Create(d Definition) (Definition, error) {
	if d.ID == "" {
		d.ID = newID()
	}
	if isTailID(d.ID) {
		return Definition{}, fmt.Errorf("capture %q already exists", d.ID)
	}
	cd, err := compile(d)
	if err != nil {
		return Definition{}, err
	}
	d = cd.def
	d.Version = 1
	c.mu.Lock()
	defer c.mu.Unlock()
	if _, ok := c.defs[d.ID]; ok {
		return Definition{}, fmt.Errorf("capture %q already exists", d.ID)
	}
	c.defs[d.ID] = d
	c.order = append(c.order, d.ID)
	return d.Clone(), nil
}

// Update replaces a definition and raises its version by one.
func (c *Catalog) Update(id string, d Definition) (Definition, error) {
	d.ID = id
	cd, err := compile(d)
	if err != nil {
		return Definition{}, err
	}
	d = cd.def
	c.mu.Lock()
	defer c.mu.Unlock()
	old, ok := c.defs[id]
	if !ok {
		return Definition{}, ErrNotFound
	}
	d.Version, d.Cleared = old.Version+1, old.Cleared
	c.defs[id] = d
	return d.Clone(), nil
}

// Clear records in the definition that the items captured before now are
// gone: a new version of the definition.
func (c *Catalog) Clear(id string, now time.Time) (Definition, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	d, ok := c.defs[id]
	if !ok {
		return Definition{}, ErrNotFound
	}
	d.Version++
	d.Cleared = now.UTC().Round(0) // equal to its JSON copy
	c.defs[id] = d
	return d.Clone(), nil
}

// Get returns a definition.
func (c *Catalog) Get(id string) (Definition, error) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	d, ok := c.defs[id]
	if !ok {
		return Definition{}, ErrNotFound
	}
	return d.Clone(), nil
}

// Delete removes a definition.
func (c *Catalog) Delete(id string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if _, ok := c.defs[id]; !ok {
		return ErrNotFound
	}
	delete(c.defs, id)
	c.order = slices.DeleteFunc(c.order, func(x string) bool { return x == id })
	return nil
}

// List returns all definitions, oldest first.
func (c *Catalog) List() []Definition {
	c.mu.RLock()
	defer c.mu.RUnlock()
	out := make([]Definition, 0, len(c.order))
	for _, id := range c.order {
		out = append(out, c.defs[id].Clone())
	}
	return out
}
