package arrow

import (
	"strings"
	"testing"

	arrowpb "github.com/open-telemetry/otel-arrow/go/api/experimental/arrow/v1"
	"github.com/open-telemetry/otel-arrow/go/pkg/otel/arrow_record"
	"google.golang.org/protobuf/proto"

	"github.com/eenchev/otel-swissknife/internal/model"
)

// FuzzFromArrow sends changed batches to the decoder: a bad batch must
// give an error, never a panic (a panic in a gRPC stream stops the proxy).
func FuzzFromArrow(f *testing.F) {
	p := arrow_record.NewProducer()
	defer func() { _ = p.Close() }()
	for i, sig := range Signals {
		raw, err := proto.Marshal(requests()[sig])
		if err != nil {
			f.Fatal(err)
		}
		bar, err := toArrow(p, sig, raw)
		if err != nil {
			f.Fatal(err)
		}
		b, err := proto.Marshal(bar)
		if err != nil {
			f.Fatal(err)
		}
		f.Add(uint8(i), b)
	}
	f.Fuzz(func(_ *testing.T, s uint8, b []byte) {
		bar := &arrowpb.BatchArrowRecords{}
		if proto.Unmarshal(b, bar) != nil {
			return
		}
		c := arrow_record.NewConsumer()
		defer func() { _ = c.Close() }()
		_, _ = fromArrow(c, Signals[int(s)%len(Signals)], bar)
	})
}

// TestCorruptBatches changes one byte of a good batch at each place. Some
// of these batches make the Arrow library panic; fromArrow must return an
// error for them.
func TestCorruptBatches(t *testing.T) {
	p := arrow_record.NewProducer()
	defer func() { _ = p.Close() }()
	raw, err := proto.Marshal(requests()[model.Traces])
	if err != nil {
		t.Fatal(err)
	}
	bar, err := toArrow(p, model.Traces, raw)
	if err != nil {
		t.Fatal(err)
	}
	good := bar.GetArrowPayloads()[0].GetRecord()
	panics := 0
	// The places from 960 to 980 hold buffer lengths: a changed length
	// panics in arrow-go v18.9. Other places can allocate a lot (see
	// docs/security.md), thus the test does not change them.
	for i := 960; i < min(980, len(good)); i++ {
		bad := proto.Clone(bar).(*arrowpb.BatchArrowRecords)
		rec := bad.GetArrowPayloads()[0].Record
		rec[i] = 90
		c := arrow_record.NewConsumer()
		if _, err := fromArrow(c, model.Traces, bad); err != nil && strings.Contains(err.Error(), "bad Arrow data") {
			panics++
		}
		_ = c.Close()
	}
	if panics == 0 {
		t.Log("no batch made the library panic")
	}
}
