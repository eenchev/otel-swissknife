// Package compare sends the same captured items to several destinations
// and compares their answers: which backend accepts, rejects or drops
// what, with which codes and how fast.
package compare

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strconv"
	"sync"
	"time"

	"google.golang.org/protobuf/proto"

	"github.com/eenchev/otel-swissknife/internal/capture"
	"github.com/eenchev/otel-swissknife/internal/config"
	"github.com/eenchev/otel-swissknife/internal/flow"
	"github.com/eenchev/otel-swissknife/internal/forwarder"
	"github.com/eenchev/otel-swissknife/internal/model"
)

// Limits of one comparison.
const (
	MaxDestinations  = 8
	DefaultLimit     = 1000
	MaxLimit         = 10000
	DefaultBatchSize = 100
	MaxBatchSize     = 1000
	maxErrors        = 10
	MaxDuration      = 2 * time.Minute
)

// MarkerHeader marks the requests of a comparison, so that a backend or
// a second proxy can tell them from live traffic.
const MarkerHeader = "x-otel-swissknife-compare"

// Spec asks for a comparison.
type Spec struct {
	// Capture is a capture id, or a live tail such as tail-traces.
	Capture string `json:"capture"`
	// Source is memory (the default) or store.
	Source string `json:"source,omitempty"`
	// From and To limit the items by capture time; zero is no limit.
	From time.Time `json:"from,omitzero"`
	To   time.Time `json:"to,omitzero"`
	// Destinations are 2 to 8 configured destinations, by name.
	Destinations []string `json:"destinations"`
	// Limit is the maximum number of items to send (the newest ones).
	Limit int `json:"limit,omitempty"`
	// BatchSize is the number of items in one request.
	BatchSize int `json:"batch_size,omitempty"`
}

// Latency sums up the request latencies of a destination, in ms.
type Latency struct {
	Avg float64 `json:"avg"`
	P50 float64 `json:"p50"`
	Max float64 `json:"max"`
}

// Count is a value with the number of times it occurred.
type Count struct {
	Value string `json:"value"`
	Count int    `json:"count"`
}

// Dest is the answer of one destination.
type Dest struct {
	Name     string `json:"name"`
	Protocol string `json:"protocol"`
	Endpoint string `json:"endpoint,omitempty"`
	// OK, Partial and Failed count the requests by answer.
	OK      int `json:"ok"`
	Partial int `json:"partial"`
	Failed  int `json:"failed"`
	// Accepted and Rejected count the items.
	Accepted int64   `json:"accepted"`
	Rejected int64   `json:"rejected"`
	Latency  Latency `json:"latency_ms"`
	// Codes count the answer codes (gRPC code or HTTP status).
	Codes []Count `json:"codes"`
	// Errors are the distinct error and partial success messages.
	Errors []Count `json:"errors"`

	lat []float64
}

// Result is the outcome of a comparison.
type Result struct {
	Signal model.Signal `json:"signal"`
	// Ingestor is the ingestor that ran it (Main only).
	Ingestor string `json:"ingestor,omitempty"`
	Items    int    `json:"items"`
	Requests int    `json:"requests"`
	// Skipped is the number of capture items over the limit.
	Skipped      int       `json:"skipped"`
	DurationMs   float64   `json:"duration_ms"`
	Destinations []Dest    `json:"destinations"`
	Differences  []string  `json:"differences"`
	At           time.Time `json:"at"`
}

// Items reads the items of a capture.
type Items func(id, source string, from, to time.Time) (model.Signal, []*capture.Record, error)

// Configs finds a configured destination by name.
type Configs func(name string) (config.Destination, bool)

// Run sends the items to each destination and compares the answers.
func Run(ctx context.Context, spec Spec, items Items, configs Configs) (Result, error) {
	dests, err := spec.normalize(configs)
	if err != nil {
		return Result{}, err
	}
	sig, recs, err := items(spec.Capture, spec.Source, spec.From, spec.To)
	if err != nil {
		return Result{}, err
	}
	if len(recs) == 0 {
		return Result{}, errors.New("the capture has no items in this range")
	}
	res := Result{Signal: sig, At: time.Now()}
	for _, d := range dests {
		if !slices.Contains(d.Signals, sig) {
			return Result{}, fmt.Errorf("destination %q does not take %s", d.Name, sig)
		}
	}
	if len(recs) > spec.Limit {
		res.Skipped = len(recs) - spec.Limit
		recs = recs[len(recs)-spec.Limit:]
	}
	reqs, err := build(sig, recs, spec.BatchSize)
	if err != nil {
		return Result{}, err
	}
	res.Items, res.Requests = len(recs), len(reqs)
	ctx, cancel := context.WithTimeout(ctx, MaxDuration)
	defer cancel()
	t0 := time.Now()
	res.Destinations = make([]Dest, len(dests))
	var wg sync.WaitGroup
	for i, d := range dests {
		wg.Go(func() { res.Destinations[i] = send(ctx, d, sig, reqs) })
	}
	wg.Wait()
	res.DurationMs = float64(time.Since(t0).Microseconds()) / 1000
	res.Differences = differences(res.Destinations)
	return res, nil
}

// Check tells what is wrong with the spec.
func (s Spec) Check(configs Configs) error {
	_, err := s.normalize(configs)
	return err
}

func (s *Spec) normalize(configs Configs) ([]config.Destination, error) {
	if s.Capture == "" {
		return nil, errors.New("capture is required")
	}
	if s.Limit == 0 {
		s.Limit = DefaultLimit
	}
	if s.BatchSize == 0 {
		s.BatchSize = DefaultBatchSize
	}
	if s.Limit < 0 || s.Limit > MaxLimit {
		return nil, fmt.Errorf("limit must be 1 to %d", MaxLimit)
	}
	if s.BatchSize < 0 || s.BatchSize > MaxBatchSize {
		return nil, fmt.Errorf("batch_size must be 1 to %d", MaxBatchSize)
	}
	if len(s.Destinations) < 2 || len(s.Destinations) > MaxDestinations {
		return nil, fmt.Errorf("give 2 to %d destinations", MaxDestinations)
	}
	out := make([]config.Destination, 0, len(s.Destinations))
	for _, name := range s.Destinations {
		if slices.ContainsFunc(out, func(d config.Destination) bool { return d.Name == name }) {
			return nil, fmt.Errorf("destination %q is in the list twice", name)
		}
		d, ok := configs(name)
		if !ok {
			return nil, fmt.Errorf("unknown destination %q", name)
		}
		out = append(out, d)
	}
	return out, nil
}

// request is one OTLP request of the comparison.
type request struct {
	msg   proto.Message
	raw   []byte
	items int
}

// build puts the records, oldest first, into requests of size items.
func build(sig model.Signal, recs []*capture.Record, size int) ([]request, error) {
	out := make([]request, 0, (len(recs)+size-1)/size)
	for start := 0; start < len(recs); start += size {
		part := recs[start:min(start+size, len(recs))]
		msg, err := capture.BuildRequest(sig, part)
		if err != nil {
			return nil, err
		}
		raw, err := proto.Marshal(msg)
		if err != nil {
			return nil, err
		}
		out = append(out, request{msg: msg, raw: raw, items: model.CountItems(msg)})
	}
	return out, nil
}

// send sends all requests to one destination, one after the other,
// without retries.
func send(ctx context.Context, cfg config.Destination, sig model.Signal, reqs []request) Dest {
	d := Dest{Name: cfg.Name, Protocol: cfg.Protocol, Endpoint: cfg.Endpoint}
	codes, errs := map[string]int{}, map[string]int{}
	c, err := forwarder.NewClient(ctx, cfg)
	if err != nil {
		d.Failed = len(reqs)
		d.Errors = []Count{{Value: err.Error(), Count: len(reqs)}}
		d.Codes = []Count{}
		return d
	}
	defer func() { _ = c.Close() }()
	marker := map[string][]string{MarkerHeader: {"1"}}
	for _, r := range reqs {
		if ctx.Err() != nil {
			d.Failed++
			errs["not sent: the comparison took too long"]++
			continue
		}
		o := c.Send(ctx, &forwarder.Payload{
			Signal: sig, Msg: r.msg, Raw: r.raw, Headers: marker, Items: r.items,
			Request: flow.NewRequest(sig, "compare", "", "", len(r.raw), r.items),
		})
		d.add(o, r.items, codes, errs)
	}
	d.Codes, d.Errors = counts(codes), counts(errs)
	d.Latency = latency(d.lat)
	return d
}

// add counts the answer to one request of items items.
func (d *Dest) add(o forwarder.Outcome, items int, codes, errs map[string]int) {
	d.lat = append(d.lat, o.LatencyMs)
	codes[code(o)]++
	if o.Error != "" {
		errs[o.Error]++
	}
	switch o.State {
	case flow.StateOK:
		d.OK++
		d.Accepted += int64(items)
	case flow.StatePartial:
		d.Partial++
		rej := min(o.Rejected, int64(items))
		d.Rejected += rej
		d.Accepted += int64(items) - rej
	default:
		d.Failed++
		d.Rejected += int64(items)
	}
}

// code is the answer code: the gRPC code name, the HTTP status, or the
// state when the request got no answer.
func code(o forwarder.Outcome) string {
	switch {
	case o.Code != "":
		return o.Code
	case o.HTTPStatus > 0:
		return strconv.Itoa(o.HTTPStatus)
	default:
		return o.State
	}
}

// counts sorts the values by count, then by value, and keeps the first
// maxErrors.
func counts(m map[string]int) []Count {
	out := make([]Count, 0, len(m))
	for v, n := range m {
		out = append(out, Count{Value: v, Count: n})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Count != out[j].Count {
			return out[i].Count > out[j].Count
		}
		return out[i].Value < out[j].Value
	})
	return out[:min(len(out), maxErrors)]
}

func latency(ms []float64) Latency {
	if len(ms) == 0 {
		return Latency{}
	}
	s := slices.Clone(ms)
	slices.Sort(s)
	sum := 0.0
	for _, v := range s {
		sum += v
	}
	return Latency{Avg: round(sum / float64(len(s))), P50: round(s[len(s)/2]), Max: round(s[len(s)-1])}
}

func round(v float64) float64 { return float64(int64(v*100+0.5)) / 100 }
