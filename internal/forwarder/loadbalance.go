package forwarder

import (
	"context"
	"errors"
	"fmt"
	"hash/fnv"
	"log/slog"
	"net"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/eenchev/otel-swissknife/internal/config"
	"github.com/eenchev/otel-swissknife/internal/flow"
	"github.com/eenchev/otel-swissknife/internal/model"
	"github.com/eenchev/otel-swissknife/internal/numutil"
)

// lbSender spreads payloads over several backends of the same protocol.
// Keyed routing uses rendezvous hashing, so when a backend is added or
// removed only the keys of that backend move.
//
// Lifecycle: a send holds the read lock of each backend that it uses. A
// backend that DNS removes leaves the map first and is closed only after
// its sends end, so no send uses a closed backend.
type lbSender struct {
	cfg config.Destination

	update   sync.Mutex // one change of the backend set at a time
	mu       sync.RWMutex
	backends map[string]*lbBackend
	order    []string
	closed   bool
	rr       atomic.Uint64
	stop     chan struct{}
	wg       sync.WaitGroup
}

// lbBackend is one backend. Each send holds mu for reading; closing
// takes it for writing, thus it waits for the sends.
type lbBackend struct {
	s  sender
	mu sync.RWMutex
}

func (b *lbBackend) close() error {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.s.close()
}

func newLBSender(ctx context.Context, cfg config.Destination) (*lbSender, error) {
	l := &lbSender{cfg: cfg, backends: map[string]*lbBackend{}, stop: make(chan struct{})}
	lb := cfg.LoadBalance
	if lb.DNS != "" {
		if err := l.resolve(ctx); err != nil {
			// Start anyway; the backends may appear later.
			slog.WarnContext(ctx, "load balancer DNS lookup failed", "destination", cfg.Name, "dns", lb.DNS, "err", err)
		}
		l.wg.Add(1)
		go l.refresh(ctx)
	} else if err := l.setEndpoints(lb.Endpoints); err != nil {
		return nil, err
	}
	return l, nil
}

func (l *lbSender) child(endpoint string) (sender, error) {
	c := l.cfg
	c.LoadBalance = nil
	c.Endpoint = endpoint
	if c.Protocol == "grpc" {
		return newGRPCSender(c)
	}
	return newHTTPSender(c)
}

// setEndpoints replaces the backend set, keeping senders that stay. The
// removed backends close after their sends end.
func (l *lbSender) setEndpoints(eps []string) error {
	l.update.Lock()
	defer l.update.Unlock()
	eps = append([]string(nil), eps...)
	sort.Strings(eps)
	next := map[string]*lbBackend{}
	l.mu.RLock()
	for _, e := range eps {
		if b, ok := l.backends[e]; ok {
			next[e] = b
		}
	}
	l.mu.RUnlock()
	var made []*lbBackend
	for _, e := range eps {
		if _, ok := next[e]; ok {
			continue
		}
		s, err := l.child(e)
		if err != nil {
			for _, b := range made {
				_ = b.s.close()
			}
			return fmt.Errorf("backend %s: %w", e, err)
		}
		next[e] = &lbBackend{s: s}
		made = append(made, next[e])
	}
	l.mu.Lock()
	if l.closed {
		l.mu.Unlock()
		for _, b := range made {
			_ = b.s.close()
		}
		return nil
	}
	old := l.backends
	l.backends, l.order = next, eps
	l.mu.Unlock()
	for e, b := range old {
		if _, ok := next[e]; !ok {
			_ = b.close() // waits for the sends that use it
		}
	}
	return nil
}

func (l *lbSender) resolve(ctx context.Context) error {
	dns := l.cfg.LoadBalance.DNS
	scheme := ""
	if i := strings.Index(dns, "://"); i >= 0 {
		scheme, dns = dns[:i+3], dns[i+3:]
	}
	host, port, err := net.SplitHostPort(dns)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	ips, err := net.DefaultResolver.LookupHost(ctx, host)
	if err != nil {
		return err
	}
	eps := make([]string, 0, len(ips))
	for _, ip := range ips {
		eps = append(eps, scheme+net.JoinHostPort(ip, port))
	}
	return l.setEndpoints(eps)
}

func (l *lbSender) refresh(ctx context.Context) {
	defer l.wg.Done()
	t := time.NewTicker(l.cfg.LoadBalance.DNSInterval.D())
	defer t.Stop()
	for {
		select {
		case <-l.stop:
			return
		case <-ctx.Done():
			return
		case <-t.C:
			if err := l.resolve(ctx); err != nil {
				slog.WarnContext(ctx, "load balancer DNS lookup failed", "destination", l.cfg.Name, "err", err)
			}
		}
	}
}

// Backends returns the current backend endpoints.
func (l *lbSender) Backends() []string {
	l.mu.RLock()
	defer l.mu.RUnlock()
	return append([]string(nil), l.order...)
}

// PickBackend chooses the backend of a key among the sorted backends,
// as a load-balanced destination does.
func PickBackend(sorted []string, key string) string { return pick(sorted, key) }

// pick chooses the backend of a key (rendezvous hashing).
func pick(order []string, key string) string {
	var best string
	var bestScore uint64
	for _, e := range order {
		h := fnv.New64a()
		_, _ = h.Write([]byte(e))
		_, _ = h.Write([]byte{0})
		_, _ = h.Write([]byte(key))
		if s := mix(h.Sum64()); best == "" || s > bestScore {
			best, bestScore = e, s
		}
	}
	return best
}

// mix spreads each input bit over the whole hash (the murmur3 finalizer).
// FNV alone barely moves its high bits for the last bytes of a key: keys
// like service-1 and service-2 would all go to the same backend.
func mix(x uint64) uint64 {
	x ^= x >> 33
	x *= 0xff51afd7ed558ccd
	x ^= x >> 33
	x *= 0xc4ceb9fe1a85ec53
	return x ^ x>>33
}

func (l *lbSender) routingKey(v *model.View) string { return RoutingKey(l.cfg.LoadBalance.Routing, v) }

// RoutingKey is the key that a load-balanced destination routes an item
// by: the trace ID (routing trace_id, not for metrics) or the service.
func RoutingKey(routing string, v *model.View) string {
	if routing == "trace_id" && v.Signal != model.Metrics {
		if id := v.TraceID(); id != "" {
			return id
		}
	}
	return v.Service()
}

// acquire gives the backend order and holds the read lock of the
// backends that fn chooses, so they stay open until release.
func (l *lbSender) acquire(fn func(order []string) []string) (held map[string]*lbBackend, used []string) {
	l.mu.RLock()
	defer l.mu.RUnlock()
	if len(l.order) == 0 {
		return nil, nil
	}
	used = fn(l.order)
	held = make(map[string]*lbBackend, len(used))
	for _, e := range used {
		b := l.backends[e]
		b.mu.RLock()
		held[e] = b
	}
	return held, used
}

func release(held map[string]*lbBackend) {
	for _, b := range held {
		b.mu.RUnlock()
	}
}

var noBackends = Outcome{
	GRPCCode: -1, Retryable: true,
	Result: flow.Result{State: flow.StateError, Error: "no backends (load balancer)"},
}

func (l *lbSender) send(ctx context.Context, p *Payload) Outcome {
	groups := map[string][]*model.View{}
	held, used := l.acquire(func(order []string) []string {
		if l.cfg.LoadBalance.Routing == "round_robin" || len(order) == 1 {
			return []string{order[(l.rr.Add(1)-1)%numutil.U64(int64(len(order)))]}
		}
		walk(p, func(v *model.View) {
			e := pick(order, l.routingKey(v))
			groups[e] = append(groups[e], v)
		})
		keys := make([]string, 0, len(groups))
		for e := range groups {
			keys = append(keys, e)
		}
		return keys
	})
	if held == nil {
		return noBackends
	}
	defer release(held)
	if len(used) == 1 {
		return tag(held[used[0]].s.send(ctx, p), used[0]) // unchanged, original bytes
	}
	results := make(chan backendOutcome, len(groups))
	for e, views := range groups {
		sub := &Payload{
			Signal: p.Signal, Msg: model.BuildRequest(p.Signal, views), Headers: p.Headers,
			Items: len(views), Request: p.Request,
		}
		go func(e string) { results <- backendOutcome{e, held[e].s.send(ctx, sub)} }(e)
	}
	outs := make([]backendOutcome, 0, len(groups))
	for range groups {
		outs = append(outs, <-results)
	}
	out := combine(outs)
	out.rest = rest(p, outs, groups)
	return out
}

type backendOutcome struct {
	e   string
	out Outcome
}

// rest is the part of a split request that a retry must send again: the
// items of the backends that failed. The backends that took their part
// do not get it again. It is nil when no part went through or the
// failure is not retryable: then a retry is the full request, or none.
func rest(p *Payload, outs []backendOutcome, groups map[string][]*model.View) *Payload {
	var failed []*model.View
	through := 0
	for _, r := range outs {
		switch r.out.State {
		case flow.StateOK, flow.StatePartial:
			through++
		default:
			if !r.out.Retryable {
				return nil
			}
			failed = append(failed, groups[r.e]...)
		}
	}
	if through == 0 || len(failed) == 0 {
		return nil
	}
	return &Payload{
		Signal: p.Signal, Msg: model.BuildRequest(p.Signal, failed), Headers: p.Headers,
		Items: len(failed), Request: p.Request,
	}
}

// combine merges the outcomes of the parts of one split request: any
// failure fails the whole, rejections make it partial.
func combine(outs []backendOutcome) Outcome {
	combined := Outcome{GRPCCode: -1, Result: flow.Result{State: flow.StateOK}}
	var errs, partial []string
	retryable := true
	for _, r := range outs {
		o := r.out
		combined.Rejected += o.Rejected
		switch o.State {
		case flow.StateOK:
		case flow.StatePartial:
			partial = append(partial, r.e+": "+o.ErrorMessage)
		default:
			errs = append(errs, r.e+": "+o.Error)
			retryable = retryable && o.Retryable
			combined.RetryAfter = max(combined.RetryAfter, o.RetryAfter)
			if combined.GRPCCode <= 0 && combined.HTTPStatus == 0 {
				combined.GRPCCode, combined.HTTPStatus, combined.Code = o.GRPCCode, o.HTTPStatus, o.Code
			}
		}
	}
	sort.Strings(errs)
	sort.Strings(partial)
	switch {
	case len(errs) > 0:
		combined.State = flow.StateError
		combined.Error = fmt.Sprintf("%d of %d backends failed: %s", len(errs), len(outs), strings.Join(errs, "; "))
		combined.ErrorMessage = combined.Error
		combined.Retryable = retryable
	case len(partial) > 0 || combined.Rejected > 0:
		combined.State = flow.StatePartial
		combined.ErrorMessage = strings.Join(partial, "; ")
		combined.Error = combined.ErrorMessage
	}
	return combined
}

func tag(o Outcome, backend string) Outcome {
	if o.Error != "" {
		o.Error = backend + ": " + o.Error
	}
	return o
}

func walk(p *Payload, fn func(*model.View)) { model.Walk(p.message(), fn) }

// close stops the DNS refresh and closes the backends after their sends.
// A send after close gets "no backends".
func (l *lbSender) close() error {
	close(l.stop)
	l.wg.Wait()
	l.update.Lock()
	defer l.update.Unlock()
	l.mu.Lock()
	old := l.backends
	l.backends, l.order, l.closed = map[string]*lbBackend{}, nil, true
	l.mu.Unlock()
	errs := make([]error, 0, len(old))
	for _, b := range old {
		errs = append(errs, b.close())
	}
	return errors.Join(errs...)
}
