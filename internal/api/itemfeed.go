package api

import (
	"fmt"
	"net/http"
	"strconv"
	"time"

	"github.com/eenchev/otel-swissknife/internal/capture"
	"github.com/eenchev/otel-swissknife/internal/config"
)

// filterParams are the item filters of the item lists, the groups and the stream.
var filterParams = []string{"q", "trace_id", "service", keyName, "status", "errors"}

var (
	// itemParams are the query parameters of the item lists.
	itemParams = append([]string{paramLimit, "before", "after", "from", "to"}, filterParams...)
	// groupParams are the query parameters of the item groups.
	groupParams = append([]string{paramLimit}, filterParams...)
	// streamParams are the query parameters of the item stream.
	streamParams = append([]string{paramLimit, "from"}, filterParams...)
)

const paramLimit = "limit"

// maxLimit is the largest page of an item list.
const maxLimit = 1000

// itemQuery reads the item filters and the paging of a request.
func itemQuery(r *http.Request) (capture.Query, error) {
	q := r.URL.Query()
	from, err := timeParam(q.Get("from"))
	if err != nil {
		return capture.Query{}, badRequest(fmt.Errorf("from: %w", err))
	}
	to, err := timeParam(q.Get("to"))
	if err != nil {
		return capture.Query{}, badRequest(fmt.Errorf("to: %w", err))
	}
	before, _ := strconv.ParseUint(q.Get("before"), 10, 64)
	after, _ := strconv.ParseUint(q.Get("after"), 10, 64)
	return capture.Query{
		Before:  before,
		After:   after,
		Limit:   intParam(r, "limit", 100),
		Text:    q.Get("q"),
		TraceID: q.Get("trace_id"),
		Service: q.Get("service"),
		Name:    q.Get("name"),
		Status:  q.Get("status"),
		Errors:  q.Get("errors") == "1" || q.Get("errors") == "true",
		From:    from,
		To:      to,
	}, nil
}

// rateLimit is ui.list_rate_limit.
func (s *Server) rateLimit() float64 {
	if s.Config == nil {
		return config.DefaultListRateLimit
	}
	return s.Config.UI.ListRateLimit
}

// find runs the item query of a request and adds the feed notes.
func (s *Server) find(r *http.Request) (capture.Page, error) {
	sess, err := s.session(r)
	if err != nil {
		return capture.Page{}, err
	}
	q, err := itemQuery(r)
	if err != nil {
		return capture.Page{}, err
	}
	page := sess.Find(q)
	page.Feed = s.feed(sess.Rate(q), q, sess.Info())
	return page, nil
}

func (s *Server) items(r *http.Request) (capture.Page, error) { return s.find(r) }

func (s *Server) rows(r *http.Request) (capture.RowPage, error) {
	page, err := s.find(r)
	if err != nil {
		return capture.RowPage{}, err
	}
	return page.Rows(), nil
}

func (s *Server) groups(r *http.Request) (capture.Groups, error) {
	sess, err := s.session(r)
	if err != nil {
		return capture.Groups{}, err
	}
	q, err := itemQuery(r)
	if err != nil {
		return capture.Groups{}, err
	}
	g := sess.Groups(q, min(max(intParam(r, "limit", 20), 1), 100))
	g.Feed = s.feed(g.Rate, capture.Query{Limit: 1}, sess.Info())
	return g, nil
}

// fast reports whether a feed of this rate is too fast to list live.
func (s *Server) fast(rate float64) bool {
	l := s.rateLimit()
	return l > 0 && rate > l
}

// feed is the rate of a query with its limit and the notes about it.
func (s *Server) feed(rate float64, q capture.Query, info capture.Info) capture.Feed {
	f := capture.Feed{Rate: rate, RateLimit: s.rateLimit()}
	if h := s.P.Captures.RawHorizon(time.Now()); !h.IsZero() && info.Imported == nil {
		f.RawHorizon = &h
	}
	if q.Limit > maxLimit {
		f.Notes = append(f.Notes, fmt.Sprintf("limit is at most %d: page with before and after.", maxLimit))
	}
	if s.fast(rate) {
		f.Notes = append(f.Notes, fmt.Sprintf(
			"%.0f items/s match this query, above the list limit of %g items/s (ui.list_rate_limit). "+
				"Add a filter (q, service, name, trace_id, status, errors), or page with before and after.",
			rate, f.RateLimit))
	}
	if rate > 0 && info.Buffered == info.Capacity {
		if keep := time.Duration(float64(info.Capacity) / rate * float64(time.Second)); keep < time.Minute {
			f.Notes = append(f.Notes, fmt.Sprintf(
				"At this rate the capture keeps only about the last %s of items (limits.max_items %d).",
				keep.Round(time.Second), info.Capacity))
		}
	}
	return f
}
