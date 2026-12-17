package arrow

import (
	"encoding/binary"
	"errors"
	"runtime"
	"testing"

	arrowpb "github.com/open-telemetry/otel-arrow/go/api/experimental/arrow/v1"
	"github.com/open-telemetry/otel-arrow/go/pkg/otel/arrow_record"
	"google.golang.org/protobuf/proto"

	"github.com/eenchev/otel-swissknife/internal/model"
)

func goodBatch(t *testing.T, sig model.Signal) *arrowpb.BatchArrowRecords {
	t.Helper()
	p := arrow_record.NewProducer()
	t.Cleanup(func() { _ = p.Close() })
	raw, err := proto.Marshal(requests()[sig])
	if err != nil {
		t.Fatal(err)
	}
	bar, err := toArrow(p, sig, raw)
	if err != nil {
		t.Fatal(err)
	}
	return bar
}

func TestCheckGoodBatches(t *testing.T) {
	for _, sig := range Signals {
		if err := checkBatch(goodBatch(t, sig)); err != nil {
			t.Errorf("%s: %v", sig, err)
		}
	}
}

func TestCheckIPCRefuses(t *testing.T) {
	for name, b := range map[string][]byte{
		"short":         {1, 2},
		"no length":     {0xff, 0xff, 0xff, 0xff, 1},
		"long metadata": {0xff, 0xff, 0xff, 0xff, 0x00, 0x10, 0, 0, 1, 2, 3, 4},
		"bad root":      {0xff, 0xff, 0xff, 0xff, 8, 0, 0, 0, 0xff, 0xff, 0, 0, 0, 0, 0, 0},
	} {
		if err := checkIPC(b); !errors.Is(err, errBadIPC) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if checkIPC([]byte{0xff, 0xff, 0xff, 0xff, 0, 0, 0, 0}) != nil {
		t.Error("end of stream refused")
	}
}

// TestCraftedBatchMemory puts a large value at each 4-byte place of each
// payload of a good batch, as a crafted batch does. Without checkBatch, one
// such batch of about 2 KB made the Arrow library allocate 22 GiB. With it,
// each decode must allocate less than 64 MiB.
func TestCraftedBatchMemory(t *testing.T) {
	for _, sig := range Signals {
		good := goodBatch(t, sig)
		for i, p := range good.GetArrowPayloads() {
			for at := 0; at+4 <= len(p.GetRecord()); at += 4 {
				for _, v := range []uint32{0x0fffffff, 0x00ffffff} {
					checkCrafted(t, sig, good, i, at, v)
				}
			}
		}
	}
}

func checkCrafted(t *testing.T, sig model.Signal, good *arrowpb.BatchArrowRecords, i, at int, v uint32) {
	t.Helper()
	bad := proto.Clone(good).(*arrowpb.BatchArrowRecords)
	binary.LittleEndian.PutUint32(bad.GetArrowPayloads()[i].Record[at:], v)
	c := arrow_record.NewConsumer()
	defer func() { _ = c.Close() }()
	used := allocated(func() { _, _ = fromArrow(c, sig, bad) })
	if used > 64<<20 {
		t.Fatalf("%s payload %d place %d: the decode allocated %d MiB", sig, i, at, used>>20)
	}
}

func allocated(f func()) uint64 {
	var a, b runtime.MemStats
	runtime.ReadMemStats(&a)
	f()
	runtime.ReadMemStats(&b)
	return b.TotalAlloc - a.TotalAlloc
}
