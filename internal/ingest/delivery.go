package ingest

import (
	"context"
	"log/slog"
	"math"
	"slices"
	"strings"
	"sync"
	"time"

	"google.golang.org/protobuf/encoding/protowire"

	"github.com/eenchev/otel-swissknife/internal/flow"
	"github.com/eenchev/otel-swissknife/internal/model"
	"github.com/eenchev/otel-swissknife/internal/wire"
)

// marshalDelivery encodes a Delivery of api/ingress/v1/event.proto.
func marshalDelivery(d *flow.Delivery) []byte {
	b := wire.PutString(nil, 1, d.EventID)
	b = wire.PutString(b, 2, string(d.Signal))
	if d.Forwarded != nil {
		b = wire.PutVarint(b, 3, uint64(max(*d.Forwarded, 0))+1)
	}
	for _, r := range d.Results {
		m := wire.PutString(nil, 1, r.Destination)
		m = wire.PutString(m, 2, r.State)
		m = wire.PutString(m, 3, r.Code)
		m = wire.PutString(m, 4, r.Error)
		m = wire.PutVarint(m, 5, uint64(max(r.Rejected, 0)))
		m = wire.PutVarint(m, 6, uint64(max(r.Attempts, 0)))
		if r.LatencyMs != 0 {
			m = protowire.AppendFixed64(protowire.AppendTag(m, 7, protowire.Fixed64Type), math.Float64bits(r.LatencyMs))
		}
		if !r.At.IsZero() {
			m = protowire.AppendFixed64(protowire.AppendTag(m, 8, protowire.Fixed64Type), uint64(r.At.UnixNano()))
		}
		if ba := r.Batch; ba != nil {
			n := wire.PutVarint(nil, 1, ba.ID)
			n = wire.PutVarint(n, 2, uint64(max(ba.Requests, 0)))
			n = wire.PutVarint(n, 3, uint64(max(ba.Items, 0)))
			m = wire.PutMessage(m, 9, wire.PutVarint(n, 4, uint64(max(ba.Bytes, 0))))
		}
		b = wire.PutMessage(b, 4, m)
	}
	return wire.PutBool(b, 5, d.More)
}

func readDelivery(b []byte) (d flow.Delivery, err error) {
	d.Results = []flow.DestResult{}
	err = wire.Fields(b, func(f wire.Field) error {
		switch f.Num {
		case 1:
			d.EventID = string(f.B)
		case 2:
			d.Signal = model.Signal(f.B)
		case 3:
			n := int(f.V) - 1 //nolint:gosec // a count
			d.Forwarded = &n
		case 4:
			r, err := readResult(f.B)
			d.Results = append(d.Results, r)
			return err
		case 5:
			d.More = f.V != 0
		default:
		}
		return nil
	})
	return d, err
}

func readResult(b []byte) (r flow.DestResult, err error) {
	err = wire.Fields(b, func(f wire.Field) error {
		switch f.Num {
		case 1:
			r.Destination = string(f.B)
		case 2:
			r.State = string(f.B)
		case 3:
			r.Code = string(f.B)
		case 4:
			r.Error = string(f.B)
		case 5:
			r.Rejected = int64(f.V) //nolint:gosec // a count
		case 6:
			r.Attempts = int(f.V) //nolint:gosec // a count
		case 7:
			r.LatencyMs = math.Float64frombits(f.V)
		case 8:
			r.At = time.Unix(0, int64(f.V)) //nolint:gosec // bit copy
		case 9:
			r.Batch = &flow.Batch{}
			return readBatch(f.B, r.Batch)
		default:
		}
		return nil
	})
	return r, err
}

func readBatch(b []byte, ba *flow.Batch) error {
	return wire.Fields(b, func(f wire.Field) error {
		switch f.Num {
		case 1:
			ba.ID = f.V
		case 2:
			ba.Requests = int(f.V) //nolint:gosec // a count
		case 3:
			ba.Items = int(f.V) //nolint:gosec // a count
		case 4:
			ba.Bytes = int(f.V) //nolint:gosec // a size
		default:
		}
		return nil
	})
}

// RefusedBy is the name in place of a destination in the result of a
// request that the ingestor refused.
const RefusedBy = "ingestor"

const (
	// maxDeliveries is the most deliveries that wait for their write; more
	// are dropped and counted.
	maxDeliveries = 50000
	// deliveriesPerEvent is the most deliveries in one event.
	deliveriesPerEvent = 2000
	// maxDeliveryError is the longest error text of a delivery.
	maxDeliveryError = 1000
	// deliveryTimeout limits the wait for one commit of deliveries.
	deliveryTimeout = 30 * time.Second
)

// DeliveryAppender writes deliveries to one partition of the archive
// (archive.Writer). It returns nil after the commit.
type DeliveryAppender interface {
	AppendDeliveries(ctx context.Context, partition int, ds []flow.Delivery) error
}

// Deliveries sends the results of the forwarded requests to the analyzers:
// it collects them and writes them to the archive at each interval, in the
// partition of their events, thus after them. It never delays a request:
// when too many results wait, it drops the new ones and counts them.
type Deliveries struct {
	app  DeliveryAppender
	stop chan struct{}
	done chan struct{}
	// ctx ends the writes when Close must not wait longer.
	ctx    context.Context //nolint:containedctx // the life of the writer
	cancel context.CancelFunc

	mu      sync.Mutex
	waiting map[int][]flow.Delivery // by partition
	n       int
}

// NewDeliveries starts the writer. Close it before the archive writer.
func NewDeliveries(app DeliveryAppender, every time.Duration) *Deliveries {
	d := &Deliveries{
		app: app, stop: make(chan struct{}), done: make(chan struct{}), waiting: map[int][]flow.Delivery{},
	}
	d.ctx, d.cancel = context.WithCancel(context.Background())
	go d.run(every)
	return d
}

// Watch adds the results of the request when all its destinations
// answered. Call it after the request went to them.
func (d *Deliveries) Watch(req *flow.Request) {
	req.OnSettled(func() { d.add(req) })
}

func (d *Deliveries) add(req *flow.Request) {
	r := req.Delivery()
	for i := range r.Results {
		if e := r.Results[i].Error; len(e) > maxDeliveryError {
			r.Results[i].Error = strings.ToValidUTF8(e[:maxDeliveryError], "") + "…"
		}
	}
	d.put(req.Source.Partition, r)
}

// refused adds the result of a request that no destination got, because
// the commit of its event took too long. If the commit comes later, the
// captured items tell why they have no answer of a destination.
func (d *Deliveries) refused(ev *Event) {
	none := 0
	d.put(ev.Partition, flow.Delivery{
		EventID: ev.ID, Signal: ev.Signal, Forwarded: &none,
		Results: []flow.DestResult{{Destination: RefusedBy, Result: flow.Result{
			State: flow.StateError, Code: "Unavailable", At: time.Now(),
			Error: "refused: the commit in the shared storage took too long, or the client went away. " +
				"No destination got the request",
		}}},
	})
}

func (d *Deliveries) put(partition int, r flow.Delivery) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.n >= maxDeliveries {
		Stats.DeliveriesDropped.Add(1)
		return
	}
	d.waiting[partition] = append(d.waiting[partition], r)
	d.n++
}

func (d *Deliveries) run(every time.Duration) {
	defer close(d.done)
	t := time.NewTicker(max(every, 10*time.Millisecond))
	defer t.Stop()
	for {
		select {
		case <-d.stop:
			d.flush()
			return
		case <-t.C:
			d.flush()
		}
	}
}

// flush writes all waiting deliveries and waits for their commits. During
// the wait, new ones collect: a slow storage gets larger writes, not more.
func (d *Deliveries) flush() {
	d.mu.Lock()
	all := d.waiting
	d.waiting = map[int][]flow.Delivery{}
	d.mu.Unlock()
	ctx, cancel := context.WithTimeout(d.ctx, deliveryTimeout)
	defer cancel()
	var wg sync.WaitGroup
	for p, ds := range all {
		wg.Go(func() {
			for part := range slices.Chunk(ds, deliveriesPerEvent) {
				if err := d.write(ctx, p, part); err != nil {
					slog.WarnContext(ctx, "ingest: delivery results not written", "partition", p, "err", err)
				}
			}
		})
	}
	wg.Wait()
}

func (d *Deliveries) write(ctx context.Context, p int, ds []flow.Delivery) error {
	err := ctx.Err()
	if err == nil {
		err = d.app.AppendDeliveries(ctx, p, ds)
	}
	d.mu.Lock()
	d.n -= len(ds)
	d.mu.Unlock()
	if err != nil {
		Stats.DeliveriesDropped.Add(uint64(len(ds)))
		return err
	}
	Stats.DeliveriesWritten.Add(uint64(len(ds)))
	return nil
}

// Close writes what waits, until ctx ends. Call it after the destinations
// closed.
func (d *Deliveries) Close(ctx context.Context) {
	close(d.stop)
	defer d.cancel()
	select {
	case <-d.done:
	case <-ctx.Done():
		d.cancel()
		<-d.done
	}
}
