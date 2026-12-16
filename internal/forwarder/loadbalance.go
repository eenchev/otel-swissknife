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
type lbSender struct {
	cfg config.Destination

	mu       sync.RWMutex
	backends map[string]sender
	order    []string
	rr       atomic.Uint64
	stop     chan struct{}
	wg       sync.WaitGroup
}

func newLBSender(ctx context.Context, cfg config.Destination) (*lbSender, error) {
	l := &lbSender{cfg: cfg, backends: map[string]sender{}, stop: make(chan struct{})}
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

// setEndpoints replaces the backend set, keeping senders that stay.
func (l *lbSender) setEndpoints(eps []string) error {
	eps = append([]string(nil), eps...)
	sort.Strings(eps)
	next := map[string]sender{}
	l.mu.RLock()
	for _, e := range eps {
		if s, ok := l.backends[e]; ok {
			next[e] = s
		}
	}
	l.mu.RUnlock()
	for _, e := range eps {
		if _, ok := next[e]; ok {
			continue
		}
		s, err := l.child(e)
		if err != nil {
			return fmt.Errorf("backend %s: %w", e, err)
		}
		next[e] = s
	}
	l.mu.Lock()
	old := l.backends
	l.backends, l.order = next, eps
	l.mu.Unlock()
	for e, s := range old {
		if _, ok := next[e]; !ok {
			_ = s.close()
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

// pick chooses the backend of a key (rendezvous hashing).
func pick(order []string, key string) string {
	var best string
	var bestScore uint64
	for _, e := range order {
		h := fnv.New64a()
		_, _ = h.Write([]byte(e))
		_, _ = h.Write([]byte{0})
		_, _ = h.Write([]byte(key))
		if s := h.Sum64(); best == "" || s > bestScore {
			best, bestScore = e, s
		}
	}
	return best
}

func (l *lbSender) routingKey(v *model.View) string {
	if l.cfg.LoadBalance.Routing == "trace_id" && v.Signal != model.Metrics {
		if id := v.TraceID(); id != "" {
			return id
		}
	}
	return v.Service()
}

func (l *lbSender) send(ctx context.Context, p *Payload) Outcome {
	l.mu.RLock()
	order, backends := l.order, l.backends
	l.mu.RUnlock()
	if len(order) == 0 {
		return Outcome{
			GRPCCode: -1, Retryable: true,
			Result: flow.Result{State: flow.StateError, Error: "no backends (load balancer)"},
		}
	}
	if l.cfg.LoadBalance.Routing == "round_robin" || len(order) == 1 {
		e := order[(l.rr.Add(1)-1)%numutil.U64(int64(len(order)))]
		return tag(backends[e].send(ctx, p), e)
	}
	groups := map[string][]*model.View{}
	walk(p, func(v *model.View) {
		e := pick(order, l.routingKey(v))
		groups[e] = append(groups[e], v)
	})
	if len(groups) == 1 {
		for e := range groups {
			return tag(backends[e].send(ctx, p), e) // unchanged, original bytes
		}
	}
	results := make(chan backendOutcome, len(groups))
	for e, views := range groups {
		sub := &Payload{
			Signal: p.Signal, Msg: model.BuildRequest(p.Signal, views), Headers: p.Headers,
			Items: len(views), Request: p.Request,
		}
		go func(e string) { results <- backendOutcome{e, backends[e].send(ctx, sub)} }(e)
	}
	outs := make([]backendOutcome, 0, len(groups))
	for range groups {
		outs = append(outs, <-results)
	}
	return combine(outs)
}

type backendOutcome struct {
	e   string
	out Outcome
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

func walk(p *Payload, fn func(*model.View)) { model.Walk(p.Msg, fn) }

func (l *lbSender) close() error {
	close(l.stop)
	l.wg.Wait()
	l.mu.Lock()
	defer l.mu.Unlock()
	errs := make([]error, 0, len(l.backends))
	for _, s := range l.backends {
		errs = append(errs, s.close())
	}
	return errors.Join(errs...)
}
