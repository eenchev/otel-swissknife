package forwarder

import (
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/eenchev/otel-swissknife/internal/config"
	"github.com/eenchev/otel-swissknife/internal/flow"
	"github.com/eenchev/otel-swissknife/internal/model"
)

// batchLogSize is how many recent batches each destination keeps.
const batchLogSize = 100

var nextBatchID atomic.Uint64

// batcher collects the jobs of one destination into batches. Jobs with a
// different signal or different forwarded headers go in different
// batches, so each batch is sent with the headers of all its requests.
type batcher struct {
	cfg     config.Batch
	keys    []string // inbound headers the destination forwards
	mu      sync.Mutex
	open    map[string]*openBatch
	out     chan []*job // batches whose timeout expired
	stopped <-chan struct{}
	drop    func(*job, string)
}

type openBatch struct {
	jobs         []*job
	items, bytes int
	timer        *time.Timer
}

func newBatcher(cfg config.Destination, stopped <-chan struct{}, drop func(*job, string)) *batcher {
	keys := make([]string, 0, len(cfg.ForwardHeaders)+1)
	for _, k := range cfg.ForwardHeaders {
		keys = append(keys, strings.ToLower(k))
	}
	keys = append(keys, MarkerHeader)
	sort.Strings(keys)
	return &batcher{
		cfg: *cfg.Batch, keys: keys, open: map[string]*openBatch{},
		out: make(chan []*job), stopped: stopped, drop: drop,
	}
}

func (b *batcher) key(p *Payload) string {
	var sb strings.Builder
	sb.WriteString(string(p.Signal))
	for _, k := range b.keys {
		sb.WriteByte(0)
		sb.WriteString(k)
		sb.WriteByte('=')
		sb.WriteString(strings.Join(p.Headers[k], ","))
	}
	return sb.String()
}

// add puts j in its open batch. It returns the batches that are ready
// to send now: the open batch when j would make it go over max_items or
// max_bytes, and the batch of j when it is full. A batch thus never goes
// over a limit, except a single request that is over it alone: that
// request goes alone in its batch, not split and not dropped.
func (b *batcher) add(j *job) [][]*job {
	k := b.key(j.p)
	size := j.p.size()
	b.mu.Lock()
	defer b.mu.Unlock()
	var ready [][]*job
	ob := b.open[k]
	if ob != nil && (ob.bytes+size > int(b.cfg.MaxBytes) || ob.items+j.p.Items > b.cfg.MaxItems) {
		ready = append(ready, b.takeLocked(k, ob))
		ob = nil
	}
	if ob == nil {
		ob = &openBatch{}
		b.open[k] = ob
		ob.timer = time.AfterFunc(b.cfg.Timeout.D(), func() { b.expire(k, ob) })
	}
	ob.jobs = append(ob.jobs, j)
	ob.items += j.p.Items
	ob.bytes += size
	if ob.items >= b.cfg.MaxItems || ob.bytes >= int(b.cfg.MaxBytes) {
		ready = append(ready, b.takeLocked(k, ob))
	}
	return ready
}

func (b *batcher) takeLocked(k string, ob *openBatch) []*job {
	ob.timer.Stop()
	if b.open[k] == ob {
		delete(b.open, k)
	}
	return ob.jobs
}

// expire hands a batch whose timeout expired to the workers.
func (b *batcher) expire(k string, ob *openBatch) {
	b.mu.Lock()
	if b.open[k] != ob {
		b.mu.Unlock()
		return // already sent
	}
	delete(b.open, k)
	b.mu.Unlock()
	select {
	case b.out <- ob.jobs:
	case <-b.stopped:
		for _, j := range ob.jobs {
			b.drop(j, "destination stopped")
		}
	}
}

// drain removes and returns the jobs of every open batch.
func (b *batcher) drain() []*job {
	b.mu.Lock()
	defer b.mu.Unlock()
	var jobs []*job
	for k, ob := range b.open {
		ob.timer.Stop()
		jobs = append(jobs, ob.jobs...)
		delete(b.open, k)
	}
	return jobs
}

// merge makes one payload of the jobs' payloads. The protobuf bytes are
// joined when every payload has them (Raw or the shared encoding):
// repeated fields of concatenated messages are appended, so the result is
// one valid request. Profiles are not joined: each request has its own
// dictionary, and model.Merge must shift the indices.
func merge(jobs []*job) *Payload {
	first := jobs[0].p
	if len(jobs) == 1 {
		cp := *first
		cp.members = []*Payload{first}
		return &cp
	}
	p := &Payload{Signal: first.Signal, Msg: model.NewRequest(first.Signal), Headers: first.Headers}
	join := first.Signal != model.Profiles
	n := 0
	for _, j := range jobs {
		p.members = append(p.members, j.p)
		model.Merge(p.Msg, j.p.message())
		p.Items += j.p.Items
		join = join && (j.p.Raw != nil || j.p.enc != nil)
		n += j.p.size()
	}
	if join {
		p.Raw = make([]byte, 0, n)
		for _, j := range jobs {
			b, err := j.p.protobuf()
			if err != nil {
				p.Raw = nil
				break
			}
			p.Raw = append(p.Raw, b...)
		}
	}
	return p
}

// BatchRecord is one sent batch, as the API shows it.
type BatchRecord struct {
	flow.Batch
	Signal     model.Signal `json:"signal"`
	RequestIDs []uint64     `json:"request_ids"`
	Result     flow.Result  `json:"result"`
}

// batchLog keeps the recent batches of one destination, newest last.
type batchLog struct {
	mu   sync.Mutex
	recs []BatchRecord
}

func (l *batchLog) add(r BatchRecord) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if len(l.recs) >= batchLogSize {
		l.recs = append(l.recs[:0], l.recs[1:]...)
	}
	l.recs = append(l.recs, r)
}

// recent returns the batches newest first.
func (l *batchLog) recent() []BatchRecord {
	l.mu.Lock()
	defer l.mu.Unlock()
	out := make([]BatchRecord, len(l.recs))
	for i, r := range l.recs {
		out[len(l.recs)-1-i] = r
	}
	return out
}

// processBatch sends a batch as one request and gives each request in it
// the backend's answer.
func (d *Destination) processBatch(jobs []*job) {
	d.st.inFlight.Add(1)
	defer d.st.inFlight.Add(-1)
	p := merge(jobs)
	info := &flow.Batch{ID: nextBatchID.Add(1), Requests: len(jobs), Items: p.Items, Bytes: p.size()}
	out := d.sendWithRetry(p)
	out.Batch = info
	d.record(p, out)
	d.st.batches.Add(1)
	rec := BatchRecord{Batch: *info, Signal: p.Signal, Result: out.Result, RequestIDs: make([]uint64, 0, len(jobs))}
	for _, j := range jobs {
		if j.p.Request != nil {
			rec.RequestIDs = append(rec.RequestIDs, j.p.Request.ID)
		}
	}
	// Log the batch before the answers, so that a client that has its
	// answer also finds the batch in the log.
	d.batchLog.add(rec)
	for _, j := range jobs {
		j.p.Request.Set(d.cfg.Name, out.Result)
		if j.reply != nil {
			j.reply <- out
		}
	}
}
