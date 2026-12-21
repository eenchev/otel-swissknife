package capture

import (
	"errors"
	"fmt"
	"reflect"
)

// put sets d as it is, with its version: the definition comes from the
// catalog of Main. Call it with the definitions compiled.
func (c *Catalog) put(d Definition) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if _, ok := c.defs[d.ID]; !ok {
		c.order = append(c.order, d.ID)
	}
	c.defs[d.ID] = d
}

// Sync makes the captures of m the same as defs, the catalog of Main
// (docs/cluster.md): it creates the new captures, applies the changed
// ones and deletes the captures that defs does not
// have. It checks all definitions first: a bad definition changes
// nothing. The items and counters of a changed capture stay when its
// signal stays. It returns the count of captures that changed.
func (m *Manager) Sync(defs []Definition) (int, error) {
	want := make(map[string]Definition, len(defs))
	for _, d := range defs {
		c, err := compile(d)
		if err != nil {
			return 0, fmt.Errorf("capture %s: %w", d.ID, err)
		}
		if d.ID == "" || isTailID(d.ID) {
			return 0, fmt.Errorf("capture %q: not a catalog id", d.ID)
		}
		c.def.Version = d.Version
		want[d.ID] = c.def
	}
	m.mu.Lock()
	changed, gone, err := m.syncLocked(defs, want)
	m.mu.Unlock()
	for _, id := range gone {
		m.persist.forget(id)
	}
	return changed, err
}

func (m *Manager) syncLocked(defs []Definition, want map[string]Definition) (changed int, gone []string, err error) {
	for _, old := range m.defs.List() {
		if _, ok := want[old.ID]; !ok {
			_ = m.defs.Delete(old.ID)
			delete(m.sessions, old.ID)
			gone = append(gone, old.ID)
		}
	}
	var errs []error
	for _, src := range defs {
		d := want[src.ID]
		old, err := m.defs.Get(d.ID)
		if err == nil && reflect.DeepEqual(old, d) {
			continue
		}
		if err := m.place(d, errors.Is(err, ErrNotFound)); err != nil {
			errs = append(errs, err)
			continue
		}
		changed++
	}
	m.index()
	return changed + len(gone), gone, errors.Join(errs...)
}

// place puts d in the catalog and runs it: a new session for a new
// capture or a new signal, else the session takes d.
func (m *Manager) place(d Definition, isNew bool) error {
	m.defs.put(d)
	if s := m.sessions[d.ID]; !isNew && s != nil && s.def().Signal == d.Signal {
		return s.apply(d)
	}
	s, err := newSession(d)
	if err != nil {
		return err
	}
	m.sessions[d.ID] = s
	return nil
}
