package analyzer

import "time"

// Settled is a count that changes only after a new value stays for a
// time: a member that flaps up and down does not change it. The zero
// Settled has no value; the first observed value counts at once.
type Settled struct {
	cur, next int
	since     time.Time
}

// Value is the settled count; 0 before the first observation.
func (s *Settled) Value() int { return s.cur }

// Observe adds an observation at now and returns the settled count. A
// value different from the settled one counts when the observations
// show it, without another value between, for at least settle.
func (s *Settled) Observe(n int, now time.Time, settle time.Duration) int {
	switch {
	case s.cur == 0 || n == s.cur:
		s.cur, s.next = n, n
	case n != s.next:
		s.next, s.since = n, now
	}
	if s.next != s.cur && now.Sub(s.since) >= settle {
		s.cur = s.next
	}
	return s.cur
}
