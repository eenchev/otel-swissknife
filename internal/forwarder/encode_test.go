package forwarder

import (
	"bytes"
	"sync"
	"testing"

	"google.golang.org/protobuf/proto"

	"github.com/eenchev/otel-swissknife/internal/model"
	"github.com/eenchev/otel-swissknife/internal/testutil"
)

func TestPayloadEncodesOnce(t *testing.T) {
	msg := testutil.Gauge("svc", "cpu", 2)
	want, _ := proto.Marshal(msg)
	p := &Payload{Signal: model.Metrics, Msg: msg, enc: &encoding{}}
	var wg sync.WaitGroup
	out := make([][]byte, 4)
	for i := range out {
		wg.Go(func() { out[i], _ = p.protobuf() })
	}
	wg.Wait()
	for _, b := range out {
		if &b[0] != &out[0][0] || !bytes.Equal(b, want) {
			t.Fatal("encoded more than once")
		}
	}
	raw := &Payload{Msg: msg, Raw: []byte("as received")}
	if b, _ := raw.protobuf(); string(b) != "as received" {
		t.Errorf("raw %q", b)
	}
	if b, _ := (&Payload{Msg: msg}).protobuf(); !bytes.Equal(b, want) {
		t.Error("no encoding cache")
	}
	m, err := NewManager("", nil)
	if err != nil {
		t.Fatal(err)
	}
	d := &Payload{Signal: model.Metrics, Msg: msg}
	m.Dispatch(d)
	if d.enc == nil {
		t.Error("Dispatch did not set the shared encoding")
	}
}

func TestPayloadDecodesOnce(t *testing.T) {
	msg := testutil.Gauge("svc", "cpu", 2)
	raw, _ := proto.Marshal(msg)
	p := &Payload{Signal: model.Metrics, Raw: raw, enc: &encoding{}}
	a, b := p.message(), p.message()
	if a != b || !proto.Equal(a, msg) {
		t.Errorf("decoded %v", a)
	}
	if m := (&Payload{Signal: model.Metrics, Raw: raw}).message(); !proto.Equal(m, msg) {
		t.Error("no shared decode")
	}
	bad := &Payload{Signal: model.Metrics, Raw: []byte{0xff}}
	if model.CountItems(bad.message()) != 0 {
		t.Error("bad bytes")
	}
	if p.size() != len(raw) {
		t.Error("size")
	}
}
