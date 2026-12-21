package ingest

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/twmb/franz-go/pkg/kgo"

	"github.com/eenchev/otel-swissknife/internal/config"
	"github.com/eenchev/otel-swissknife/internal/kafkaotlp"
	"github.com/eenchev/otel-swissknife/internal/model"
)

// Handler takes one consumed event (the worker's pipeline). An error is
// counted and logged; the event is not given again.
type Handler func(ev *Event) error

// Archive keeps objects (storage.Archive).
type Archive interface {
	Put(key string, data []byte) error
}

// Worker consumes the internal topics. For each fetch it archives all
// records, gives the new events to the handler, and then commits the
// offsets: an offset is never committed before the archive has the event.
// A crash before the commit gives the same records again: the handler
// sees an event at least once. The dedup window drops the duplicates that
// this process saw before.
type Worker struct {
	c        *kgo.Client
	h        Handler
	archive  Archive
	payloads Payloads
	seen     *window
	quit     chan struct{}
	done     chan struct{}
	// ctx is the context of the poll; cancel ends it at Close.
	ctx    context.Context
	cancel context.CancelFunc
}

// retryWait is the wait between two attempts of an archive write.
const retryWait = time.Second

// NewWorker starts a worker of cfg (validated). payloads (the payload
// store) may be nil.
func NewWorker(cfg config.Ingest, h Handler, archive Archive, payloads Payloads) (*Worker, error) {
	if archive == nil {
		return nil, errors.New("ingest worker: no archive")
	}
	opts, err := kafkaotlp.Options(cfg.Kafka)
	if err != nil {
		return nil, err
	}
	topics := make([]string, 0, len(model.AllSignals))
	for _, s := range model.AllSignals {
		topics = append(topics, cfg.Topic(s))
	}
	reset := kgo.NewOffset().AtStart()
	if cfg.InitialOffset == "latest" {
		reset = kgo.NewOffset().AtEnd()
	}
	fetchMax := int32(min(int(cfg.MaxEventSize)+batchSlack, 1<<30)) //nolint:gosec // capped
	opts = append(opts,
		kgo.ConsumerGroup(cfg.GroupID), kgo.ConsumeTopics(topics...), kgo.ConsumeResetOffset(reset),
		kgo.DisableAutoCommit(), kgo.BlockRebalanceOnPoll(),
		kgo.FetchMaxPartitionBytes(fetchMax), kgo.FetchMaxBytes(max(fetchMax, 50<<20)),
	)
	c, err := kgo.NewClient(opts...)
	if err != nil {
		return nil, err
	}
	w := &Worker{
		c: c, h: h, archive: archive, payloads: payloads, seen: newWindow(cfg.Dedup), quit: make(chan struct{}),
		done: make(chan struct{}),
	}
	w.ctx, w.cancel = context.WithCancel(context.Background())
	go w.run()
	return w, nil
}

func (w *Worker) run() {
	defer close(w.done)
	// A poll blocks rebalances until AllowRebalance; Close leaves the
	// group, which needs a rebalance.
	defer w.c.AllowRebalance()
	for {
		fetches := w.c.PollRecords(w.ctx, 1000)
		if fetches.IsClientClosed() || w.ctx.Err() != nil {
			return
		}
		fetches.EachError(func(topic string, p int32, err error) {
			slog.Warn("ingest worker: fetch", "topic", topic, "partition", p, "err", err)
			Stats.fail(err)
		})
		recs := fetches.Records()
		if len(recs) > 0 && !w.batch(recs) {
			return
		}
		w.c.AllowRebalance()
	}
}

// batch handles, archives and commits one fetch; false when the worker
// stops before the commit.
func (w *Worker) batch(recs []*kgo.Record) bool {
	if !w.store(recs) {
		return false
	}
	for _, r := range recs {
		w.handle(r)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := w.c.CommitRecords(ctx, recs...); err != nil {
		// The records come again after a restart: at least once.
		Stats.CommitFailed.Add(1)
		Stats.fail(fmt.Errorf("commit: %w", err))
		return true
	}
	Stats.Commits.Add(1)
	return true
}

func (w *Worker) handle(r *kgo.Record) {
	ev, err := Unmarshal(r.Value)
	if err != nil {
		Stats.Invalid.Add(1)
		Stats.fail(err)
		slog.Warn("ingest worker: bad event", "topic", r.Topic, "partition", r.Partition, "offset", r.Offset,
			"err", err)
		return
	}
	if w.seen.add(ev.ID) {
		Stats.Duplicates.Add(1)
		return
	}
	Stats.Consumed.Add(1)
	err = Resolve(ev, w.payloads)
	if err == nil {
		err = w.h(ev)
	}
	if err != nil {
		Stats.HandleFailed.Add(1)
		Stats.fail(err)
	}
}

// store archives the records, with retries until it works or the worker
// stops: the offsets are committed only after the archive has them.
func (w *Worker) store(recs []*kgo.Record) bool {
	for _, obj := range ArchiveObjects(recs) {
		for {
			err := w.archive.Put(obj.Key, obj.Data)
			if err == nil {
				Stats.Archived.Add(1)
				Stats.ArchivedBytes.Add(uint64(len(obj.Data)))
				break
			}
			Stats.ArchiveFailed.Add(1)
			Stats.fail(fmt.Errorf("archive: %w", err))
			select {
			case <-w.quit:
				return false
			case <-time.After(retryWait):
			}
		}
	}
	return true
}

// Close stops the worker. A fetch that is archived already is handled
// and committed first; the worker never commits what it did not archive.
func (w *Worker) Close() {
	close(w.quit)
	w.cancel()
	<-w.done
	w.c.Close()
}

// window remembers the last n event ids.
type window struct {
	n    int
	ids  map[string]struct{}
	ring []string
	next int
}

func newWindow(n int) *window {
	return &window{n: max(n, 1), ids: make(map[string]struct{}, n)}
}

// add records id; true when the window has it already.
func (w *window) add(id string) bool {
	if _, ok := w.ids[id]; ok {
		return true
	}
	if len(w.ring) < w.n {
		w.ring = append(w.ring, id)
	} else {
		delete(w.ids, w.ring[w.next])
		w.ring[w.next] = id
		w.next = (w.next + 1) % w.n
	}
	w.ids[id] = struct{}{}
	return false
}
