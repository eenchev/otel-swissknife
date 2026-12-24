package cluster

import (
	"strings"
	"testing"
	"time"

	"github.com/eenchev/otel-swissknife/internal/archive"
	"github.com/eenchev/otel-swissknife/internal/ingest"
	"github.com/eenchev/otel-swissknife/internal/kafkalog"
	"github.com/eenchev/otel-swissknife/internal/kafkalog/kafkalogtest"
	"github.com/eenchev/otel-swissknife/internal/model"
	"github.com/eenchev/otel-swissknife/internal/objstore"
	"github.com/eenchev/otel-swissknife/internal/registry"
)

// Main shows what waits in the Kafka log beside the segments that the storage
// still has. When the brokers are away, it still shows the rest.
func TestKafkaBacklog(t *testing.T) {
	st, err := objstore.NewFile(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	ar, err := archive.Open(t.Context(), st, "default", 2)
	if err != nil {
		t.Fatal(err)
	}
	reg, err := registry.NewRegistry(st, "default")
	if err != nil {
		t.Fatal(err)
	}
	brokers := kafkalogtest.Brokers(t, 2)
	l := kafkalogtest.Open(t, brokers, 2, nil)
	id := archive.Instance{ID: "ing-a", Boot: "b"}
	kw, err := l.NewWriter(ar, id, kafkalog.WriterConfig{MaxPendingBytes: 1 << 20, MaxEventBytes: 1 << 20})
	if err != nil {
		t.Fatal(err)
	}
	defer kw.Close(t.Context())
	sw, err := ar.NewWriter(id, archive.WriterConfig{MaxSegmentAge: time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	p := 0
	for _, w := range []ingest.Appender{kw, kw, kw, sw} {
		ev := &ingest.Event{Signal: model.Logs, Protocol: ingest.ProtocolOTLP, Received: time.Now(), Canonical: []byte("x")}
		if err := w.Append(t.Context(), ev); err != nil {
			t.Fatal(err)
		}
		if w != sw {
			p = ev.Partition
		}
	}
	sw.Close(t.Context())
	now := time.Now()
	lease, err := ar.Acquire(t.Context(), p, archive.Instance{ID: "an", Boot: "b"}, time.Minute, now)
	if err != nil {
		t.Fatal(err)
	}
	if err := ar.Advance(t.Context(), lease, l.Stream(), 1, 1, now, now); err != nil {
		t.Fatal(err)
	}

	v := NewView(reg, ar, l, time.Second)
	pending := func(at time.Time) (kafka, segments int, errs string) {
		s, err := v.Get(t.Context(), at)
		if err != nil {
			t.Fatal(err)
		}
		for _, part := range s.Partitions {
			for _, b := range part.Streams {
				if b.Ingestor == archive.KafkaStream {
					kafka += b.Events
				} else {
					segments += b.Events
				}
			}
		}
		return kafka, segments, strings.Join(s.Errors, "; ")
	}
	if k, s, errs := pending(now); k != 2 || s != 1 || errs != "" {
		t.Errorf("pending: %d in Kafka, %d in segments, errors %q", k, s, errs)
	}
	brokers.Close()
	if _, _, errs := pending(now.Add(time.Minute)); errs == "" {
		t.Error("no error without the brokers")
	}
}
