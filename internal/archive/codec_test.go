package archive

import (
	"bytes"
	"errors"
	"fmt"
	"math/rand/v2"
	"strings"
	"testing"
	"time"

	"github.com/eenchev/otel-swissknife/internal/ingest"
	"github.com/eenchev/otel-swissknife/internal/objstore"
	"github.com/eenchev/otel-swissknife/internal/objstore/objstoretest"
)

func TestPack(t *testing.T) {
	noise := make([]byte, 5000)
	for i := range noise {
		noise[i] = byte(rand.IntN(256))
	}
	for _, data := range [][]byte{nil, []byte("x"), bytes.Repeat([]byte("ab"), 100), bytes.Repeat([]byte("abc"), 1<<20), noise} {
		p := pack(data)
		got, err := unpack(p, int64(len(data)))
		if err != nil || !bytes.Equal(got, data) {
			t.Errorf("%d bytes: got %d, %v", len(data), len(got), err)
		}
		if len(data) == 0 {
			continue
		}
		if _, err := unpack(p[:len(p)-1], int64(len(data))); !errors.Is(err, ErrCorrupt) {
			t.Errorf("%d bytes, cut: %v", len(data), err)
		}
		if len(data) > smallFrame {
			if _, err := unpack(p, int64(len(data))-1); !errors.Is(err, ErrCorrupt) {
				t.Errorf("%d bytes over the limit: %v", len(data), err)
			}
		}
	}
	if _, err := unpack([]byte("not zstd"), 100); !errors.Is(err, ErrCorrupt) {
		t.Errorf("no frame: %v", err)
	}
}

// The segments and the compacted segments are compressed; the manifests
// tell both sizes.
func TestSegmentsAreCompressed(t *testing.T) {
	forEach(t, func(t *testing.T, st *objstoretest.Faulty) {
		t.Helper()
		a := open(t, st, 1)
		w, _ := a.NewWriter(ingA, fastCfg)
		const n = 20
		for i := range n {
			ev := event(i)
			ev.Canonical = []byte(strings.Repeat(fmt.Sprintf("service.name=checkout-%d ", i), 200))
			if err := w.Append(ctx, ev); err != nil {
				t.Fatal(err)
			}
		}
		w.Close(ctx)
		s, now := Stream{"ing-a", "boot-1"}, time.Now()
		check := func(ms []Manifest) (raw int64) {
			t.Helper()
			for _, m := range ms {
				if m.Bytes*5 > m.RawBytes {
					t.Errorf("segment %d-%d: %d bytes stored for %d", m.First, m.Last, m.Bytes, m.RawBytes)
				}
				raw += m.RawBytes
			}
			return raw
		}
		ms, _ := a.Committed(ctx, 0, s, 0, 100)
		raw := check(ms)
		if got := w.Stats.RawBytes.Load(); got != uint64(raw) || w.Stats.Bytes.Load() >= got {
			t.Errorf("the writer counts %d of %d bytes, stored %d", got, raw, w.Stats.Bytes.Load())
		}
		l, _ := a.Acquire(ctx, 0, anaX, time.Hour, now)
		if err := a.Advance(ctx, l, s, ms[len(ms)-1].Last, 0, now); err != nil {
			t.Fatal(err)
		}
		if got, _, err := a.Compact(ctx, l, s, CompactLimits{MaxBytes: 1 << 20, MaxSegments: 100}, now); err != nil || got != len(ms) {
			t.Fatalf("compacted %d of %d: %v", got, len(ms), err)
		}
		hist, _ := a.History(ctx, 0, s, 0, 100)
		check(hist)
		if got := readAll(t, a); len(hist) != 1 || len(got) != n {
			t.Errorf("%d segments with %d events", len(hist), len(got))
		}
	})
}

func payloadKeys(t *testing.T, st objstore.Store) int {
	t.Helper()
	objs, err := objstore.ListAll(ctx, st, "ingress/v1/default/payloads/")
	if err != nil {
		t.Fatal(err)
	}
	return len(objs)
}

func largeEvent(i int) *ingest.Event {
	ev := event(i)
	ev.Canonical = bytes.Repeat([]byte("x"), 4096)
	ev.Raw = &ingest.Raw{Data: bytes.Repeat([]byte("r"), 4096)}
	return ev
}

// The compaction keeps the payloads of the events; the retention removes
// them with the segment.
func TestRetentionRemovesPayloads(t *testing.T) {
	forEach(t, func(t *testing.T, st *objstoretest.Faulty) {
		t.Helper()
		a := open(t, st, 1)
		cfg := fastCfg
		cfg.MaxEventBytes = 512
		w, _ := a.NewWriter(ingA, cfg)
		for i := range 3 {
			if err := w.Append(ctx, largeEvent(i)); err != nil {
				t.Fatal(err)
			}
		}
		w.Close(ctx)
		s, now := Stream{"ing-a", "boot-1"}, time.Now()
		l, _ := a.Acquire(ctx, 0, anaX, time.Hour, now)
		ms, _ := a.Committed(ctx, 0, s, 0, 100)
		if err := a.Advance(ctx, l, s, ms[len(ms)-1].Last, 0, now); err != nil {
			t.Fatal(err)
		}
		if _, _, err := a.Compact(ctx, l, s, CompactLimits{MaxBytes: 1 << 20, MaxSegments: 100}, now); err != nil {
			t.Fatal(err)
		}
		if n := payloadKeys(t, st); n != 6 {
			t.Fatalf("%d payloads after the compaction, want 6", n)
		}
		// A failed delete keeps the segment: the next run tries again.
		later := now.Add(10 * time.Minute)
		st.SetFail(func(op, key string) error {
			if op == "delete" && strings.Contains(key, "/payloads/") {
				return objstoretest.ErrInjected
			}
			return nil
		})
		if _, err := a.Expire(ctx, l, time.Minute, later); !errors.Is(err, objstoretest.ErrInjected) {
			t.Fatalf("expire with a failed delete: %v", err)
		}
		st.SetFail(nil)
		res, err := a.Expire(ctx, l, time.Minute, later)
		if err != nil || res.Deleted == 0 {
			t.Fatalf("expire: %+v, %v", res, err)
		}
		if n := payloadKeys(t, st); n != 0 {
			t.Errorf("%d payloads after the retention", n)
		}
	})
}

// An event that the writer refuses leaves no payloads, and the caller can
// send the same event again.
func TestRefusedEventLeavesNoPayloads(t *testing.T) {
	forEach(t, func(t *testing.T, st *objstoretest.Faulty) {
		t.Helper()
		a := open(t, st, 1)
		cfg := fastCfg
		cfg.MaxEventBytes, cfg.MaxPendingBytes = 512, 1
		w, _ := a.NewWriter(ingA, cfg)
		defer w.Close(ctx)
		ev := largeEvent(1)
		if err := w.Append(ctx, ev); !errors.Is(err, ErrBackpressure) {
			t.Fatalf("append: %v", err)
		}
		if n := payloadKeys(t, st); n != 0 {
			t.Errorf("%d payloads", n)
		}
		if len(ev.Canonical) != 4096 || len(ev.Raw.Data) != 4096 || ev.CanonicalRef != nil || ev.RawRef != nil {
			t.Error("the refused event is not whole")
		}
	})
}
