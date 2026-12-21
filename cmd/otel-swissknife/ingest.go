package main

import (
	"log/slog"
	"sync/atomic"
	"time"

	"github.com/eenchev/otel-swissknife/internal/config"
	"github.com/eenchev/otel-swissknife/internal/ingest"
	"github.com/eenchev/otel-swissknife/internal/storage"
)

// distributed is the part of the app that the ingest role adds: the
// boundary of an ingestor, or the worker and its archive.
type distributed struct {
	boundary *ingest.Boundary
	worker   *ingest.Worker
	// stores are the archive (worker) or the payload store (ingestor)
	// with a max_age.
	stores  []expiring
	expired time.Time
	// expiring is true while a retention run is in progress.
	expiring atomic.Bool
}

type expiring struct {
	name   string
	store  *storage.Archive
	maxAge time.Duration
}

// startIngest sets up the ingest role. The ingestor's boundary goes on
// the receivers before they start; the worker starts at once.
func (a *app) startIngest(cfg config.Ingest) error {
	ingest.Stats.SetRole(cfg.Role)
	switch cfg.Role {
	case config.RoleIngestor:
		payloads, err := a.dist.openPayloads(cfg.PayloadStore)
		if err != nil {
			return err
		}
		pub, err := ingest.NewKafkaPublisher(cfg, payloads)
		if err != nil {
			return err
		}
		a.dist.boundary = ingest.NewBoundary(a.caps.Identity(), pub, cfg.RawOn())
		a.recv.SetBoundary(a.dist.boundary)
		slog.Info("ingest role: ingestor", "brokers", cfg.Kafka.Brokers, "topic_prefix", cfg.TopicPrefix, "acks", cfg.Acks)
	case config.RoleWorker:
		ac := cfg.Archive
		ar, err := storage.OpenArchive(ac.Type, ac.Dir, ac.S3)
		if err != nil {
			return err
		}
		a.dist.stores = append(a.dist.stores, expiring{"archive", ar, ac.MaxAge.D()})
		payloads, err := openPayloadReader(cfg.PayloadStore)
		if err != nil {
			return err
		}
		a.recv.SetWorker()
		w, err := ingest.NewWorker(cfg, a.pipe.HandleEvent, ar, payloads)
		if err != nil {
			return err
		}
		a.dist.worker = w
		slog.Info("ingest role: worker (receivers stay off)", "brokers", cfg.Kafka.Brokers,
			"topic_prefix", cfg.TopicPrefix, "group", cfg.GroupID)
	}
	return nil
}

// openPayloads opens the payload store of the ingestor, which also runs
// its max_age; nil (no interface value) when it is not configured.
func (d *distributed) openPayloads(c *config.IngestStore) (ingest.Payloads, error) {
	if c == nil {
		return nil, nil //nolint:nilnil // no payload store
	}
	ar, err := storage.OpenArchive(c.Type, c.Dir, c.S3)
	if err != nil {
		return nil, err
	}
	d.stores = append(d.stores, expiring{"payload store", ar, c.MaxAge.D()})
	return ar, nil
}

// openPayloadReader opens the payload store of a worker.
func openPayloadReader(c *config.IngestStore) (ingest.Payloads, error) {
	if c == nil {
		return nil, nil //nolint:nilnil // no payload store
	}
	ar, err := storage.OpenArchive(c.Type, c.Dir, c.S3)
	if err != nil {
		return nil, err
	}
	return ar, nil
}

// expireArchive removes old objects of the archive and the payload
// store, at most once an hour. It runs in the background: a listing of a
// large bucket must not hold up the tick. One run at a time.
func (d *distributed) expireArchive(now time.Time) {
	if len(d.stores) == 0 || now.Sub(d.expired) < time.Hour || !d.expiring.CompareAndSwap(false, true) {
		return
	}
	d.expired = now
	go func() {
		defer d.expiring.Store(false)
		for _, st := range d.stores {
			expireStore(st, now)
		}
	}()
}

func expireStore(st expiring, now time.Time) {
	if st.maxAge <= 0 {
		return
	}
	n, err := st.store.Expire(st.maxAge, now)
	if err != nil {
		slog.Warn("ingest retention", "store", st.name, "err", err)
	}
	if n > 0 {
		slog.Info("ingest retention", "store", st.name, "removed", n)
	}
}

// stopWorker stops the worker before the pipeline closes.
func (d *distributed) stopWorker() {
	if d.worker != nil {
		d.worker.Close()
	}
}
