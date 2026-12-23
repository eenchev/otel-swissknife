package findings

import "strings"

// Counts counts strings. It copies each new string, so that it does not keep
// the request that the string is a part of. A map[string]uint64 cannot do
// this: m[k]++ also puts the new k in the map. The zero value is ready.
type Counts struct {
	at map[string]int // the index in n
	n  []uint64
}

// CountsOf returns the counts of m.
func CountsOf(m map[string]uint64) Counts {
	c := Counts{at: make(map[string]int, len(m)), n: make([]uint64, 0, len(m))}
	for k, n := range m {
		c.at[k] = len(c.n)
		c.n = append(c.n, n)
	}
	return c
}

// Add adds n to the count of k. It returns false, and does nothing, for a
// new k when there are limit strings already.
func (c *Counts) Add(k string, n uint64, limit int) bool {
	if i, ok := c.at[k]; ok {
		c.n[i] += n
		return true
	}
	if len(c.n) >= limit {
		return false
	}
	if c.at == nil {
		c.at = map[string]int{}
	}
	c.at[strings.Clone(k)] = len(c.n)
	c.n = append(c.n, n)
	return true
}

// Get returns the count of k.
func (c *Counts) Get(k string) uint64 {
	if i, ok := c.at[k]; ok {
		return c.n[i]
	}
	return 0
}

// Len is the number of strings.
func (c *Counts) Len() int { return len(c.n) }

// Map returns the counts as a new map.
func (c *Counts) Map() map[string]uint64 {
	out := make(map[string]uint64, len(c.n))
	for k, i := range c.at {
		out[k] = c.n[i]
	}
	return out
}

// Keep puts a copy of v in p, when it is not there.
func Keep(p *string, v string) {
	if *p != v {
		*p = strings.Clone(v)
	}
}
