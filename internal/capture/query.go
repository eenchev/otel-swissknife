package capture

import (
	"encoding/json"
	"math"
	"strings"
	"time"
)

// Query selects records from a session.
type Query struct {
	// Before and After are seq bounds for paging (0 = no bound): only
	// records with After < seq < Before.
	Before, After uint64
	Limit         int
	Text          string // case-insensitive substring of the item text
	TraceID       string
	Service       string // exact service name, any case
	Name          string // exact item name (span, metric, sample type), any case
	Status        string // request status: ok, error, pending, partial, none
	Errors        bool   // only items flagged as error
	// From and To limit the records by capture time (inclusive); zero is
	// no limit.
	From, To time.Time
}

// Page is a page of query results.
type Page struct {
	Items []*Record `json:"items"`
	// NextBefore is set when more items match below the page: ask again
	// with before=NextBefore (and the same after) for the next page.
	NextBefore uint64 `json:"next_before,omitempty"`
	Total      int    `json:"total"` // buffered records in the session
	Feed
}

// Feed tells how fast items that match a query come in. The API sets
// RateLimit and Notes.
type Feed struct {
	// Rate is the items per second that matched the query (without its
	// time and seq bounds) in the last RateWindow.
	Rate float64 `json:"rate"`
	// RateLimit is the rate above which the UI asks for a filter before
	// it lists items live (0 = no limit).
	RateLimit float64 `json:"rate_limit"`
	// Notes explain limits of the answer, for example a feed that is too
	// fast to list.
	Notes []string `json:"notes,omitempty"`
	// RawHorizon is the oldest capture time that the raw retention keeps:
	// older items expired. Absent for an imported capture, or without an
	// age cap.
	RawHorizon *time.Time `json:"raw_horizon,omitempty"`
}

const (
	// maxPage is the most items that one Find returns.
	maxPage = 1000
	// RateWindow is the time over which Rate counts the items.
	RateWindow = 10 * time.Second
	// scanChunk is how many records a scan copies under the lock at a time.
	scanChunk = 256
)

// Find runs a query, newest first.
func (s *Session) Find(q Query) Page {
	if q.Limit <= 0 {
		q.Limit = 100
	}
	q.Limit = min(q.Limit, maxPage) // a larger limit gets the largest page, not the default
	text := strings.ToLower(strings.TrimSpace(q.Text))
	page := Page{Items: []*Record{}}
	s.scan(q.Before, func(r *Record) bool {
		if r.Seq <= q.After {
			return false
		}
		if !q.matches(r, text) {
			return true
		}
		if len(page.Items) == q.Limit {
			page.NextBefore = page.Items[len(page.Items)-1].Seq
			return false
		}
		page.Items = append(page.Items, r)
		return true
	})
	page.Total = s.Info().Buffered
	return page
}

// Rate is the items per second that match q (its content filters, not
// its time or seq bounds) over the last RateWindow. When the buffer holds
// less than RateWindow, it counts over the time that the buffer holds.
func (s *Session) Rate(q Query) float64 {
	n, window := s.recent(q, RateWindow, nil)
	if window <= 0 {
		return 0
	}
	return math.Round(float64(n)/window.Seconds()*10) / 10
}

// recent counts the records of the last window that match q, and calls fn
// (when not nil) for each of them. It returns the count and the time that
// it looked at: window, or less when the buffer or the capture is younger.
func (s *Session) recent(q Query, window time.Duration, fn func(*Record)) (int, time.Duration) {
	q.Before, q.After, q.From, q.To = 0, 0, time.Time{}, time.Time{}
	text := strings.ToLower(strings.TrimSpace(q.Text))
	now := time.Now()
	since := now.Add(-window)
	n, oldest, end := 0, time.Time{}, true
	s.scan(0, func(r *Record) bool {
		if r.Captured.Before(since) {
			end = false
			return false
		}
		oldest = r.Captured
		if q.matches(r, text) {
			n++
			if fn != nil {
				fn(r)
			}
		}
		return true
	})
	info := s.Info()
	start := since
	if info.Created.After(start) {
		start = info.Created
	}
	// The buffer ended before the window: it holds only the time from its
	// oldest record, when it is full.
	if end && info.Buffered == info.Capacity && !oldest.IsZero() && oldest.After(start) {
		start = oldest
	}
	return n, max(now.Sub(start), time.Second)
}

// Get returns one record by seq.
func (s *Session) Get(seq uint64) *Record {
	s.mu.Lock()
	defer s.mu.Unlock()
	i := s.find(seq + 1)
	if i < s.size {
		if r := s.at(i); r.Seq == seq {
			return r
		}
	}
	return nil
}

// at is the i-th newest record (0 = newest). The caller holds the lock.
func (s *Session) at(i int) *Record {
	return s.ring[(s.next-1-i+2*len(s.ring))%len(s.ring)]
}

// find is the index (0 = newest) of the newest record with seq < before,
// or s.size when there is none. The ring is in seq order, so it is a
// binary search. The caller holds the lock.
func (s *Session) find(before uint64) int {
	if before == 0 {
		return 0
	}
	lo, hi := 0, s.size
	for lo < hi {
		mid := int(uint(lo+hi) >> 1)
		if s.at(mid).Seq >= before {
			lo = mid + 1
		} else {
			hi = mid
		}
	}
	return lo
}

// scan calls fn for the records with seq < before (0 = all), newest first,
// until fn returns false. It copies a few records at a time under the
// lock and calls fn without the lock, so fn can be slow and new items are
// not held up.
func (s *Session) scan(before uint64, fn func(*Record) bool) {
	buf := make([]*Record, 0, scanChunk)
	for {
		buf = buf[:0]
		s.mu.Lock()
		for i := s.find(before); i < s.size && len(buf) < scanChunk; i++ {
			buf = append(buf, s.at(i))
		}
		s.mu.Unlock()
		for _, r := range buf {
			if !fn(r) {
				return
			}
		}
		if len(buf) < scanChunk {
			return
		}
		before = buf[len(buf)-1].Seq
	}
}

// records returns the buffered records, newest first.
func (s *Session) records() []*Record {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.recordsLocked()
}

// recordsLocked is records with s.mu held.
func (s *Session) recordsLocked() []*Record {
	out := make([]*Record, 0, s.size)
	for i := range s.size {
		out = append(out, s.at(i))
	}
	return out
}

// matches reports whether r passes the query's filters; text is the
// lower-cased search text.
func (q Query) matches(r *Record, text string) bool {
	switch {
	case q.Before != 0 && r.Seq >= q.Before,
		r.Seq <= q.After,
		q.TraceID != "" && !r.InTrace(q.TraceID),
		q.Service != "" && !strings.EqualFold(r.Service, q.Service),
		q.Name != "" && !strings.EqualFold(r.Name, q.Name),
		q.Errors && !r.Error,
		!q.From.IsZero() && r.Captured.Before(q.From),
		!q.To.IsZero() && r.Captured.After(q.To),
		q.Status != "" && r.Status() != q.Status:
		return false
	case text == "":
		return true
	}
	return strings.Contains(r.searchText(), text)
}

// searchText is the lower-cased JSON text of the item (its fields,
// resource, scope and attributes, not the request) that a text search
// looks in. It is made once, at the first search.
func (r *Record) searchText() string {
	m := r.lazy()
	if m == noMaps {
		return textOf(r, m)
	}
	m.textOnce.Do(func() { m.text = textOf(r, m) })
	return m.text
}

func textOf(r *Record, m *recordMaps) string {
	b, err := json.Marshal(struct {
		Service  string         `json:"service"`
		Name     string         `json:"name"`
		Type     string         `json:"type"`
		TraceID  string         `json:"trace_id,omitempty"`
		Resource map[string]any `json:"resource"`
		Scope    map[string]any `json:"scope"`
		Item     map[string]any `json:"item"`
	}{r.Service, r.Name, r.Type, r.TraceID, m.resource, m.scope, m.item})
	if err != nil {
		return ""
	}
	return strings.ToLower(string(b))
}
