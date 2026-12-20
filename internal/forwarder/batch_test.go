package forwarder

import (
	"testing"
	"time"

	coltracepb "go.opentelemetry.io/proto/otlp/collector/trace/v1"
	tracepb "go.opentelemetry.io/proto/otlp/trace/v1"
	"google.golang.org/protobuf/proto"

	"github.com/eenchev/otel-swissknife/internal/config"
	"github.com/eenchev/otel-swissknife/internal/flow"
	"github.com/eenchev/otel-swissknife/internal/model"
	"github.com/eenchev/otel-swissknife/internal/testutil"
)

func traceReq(spans int) *coltracepb.ExportTraceServiceRequest {
	ss := &tracepb.ScopeSpans{}
	for range spans {
		ss.Spans = append(ss.Spans, &tracepb.Span{Name: "s", TraceId: make([]byte, 16), SpanId: make([]byte, 8)})
	}
	return &coltracepb.ExportTraceServiceRequest{ResourceSpans: []*tracepb.ResourceSpans{{ScopeSpans: []*tracepb.ScopeSpans{ss}}}}
}

func payload(t *testing.T, spans int, raw bool, hdr map[string][]string) *Payload {
	t.Helper()
	m := traceReq(spans)
	p := &Payload{
		Signal: model.Traces, Msg: m, Items: spans, Headers: hdr,
		Request: flow.NewRequest(model.Traces, "grpc", "", "", 0, spans),
	}
	if raw {
		b, err := proto.Marshal(m)
		if err != nil {
			t.Fatal(err)
		}
		p.Raw = b
	}
	return p
}

func batchDest(t *testing.T, b config.Batch, fwd ...string) *Destination {
	t.Helper()
	cfg := config.Destination{Name: "hole", Type: config.TypeBlackhole, Batch: &b, ForwardHeaders: fwd}
	if err := cfg.Normalize(); err != nil {
		t.Fatal(err)
	}
	d, err := newDestination(cfg)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

// The original bytes of the requests are joined into one valid request.
func TestMergeJoinsRawBytes(t *testing.T) {
	jobs := []*job{{p: payload(t, 1, true, nil)}, {p: payload(t, 2, true, nil)}}
	p := merge(jobs)
	var got coltracepb.ExportTraceServiceRequest
	if err := proto.Unmarshal(p.Raw, &got); err != nil {
		t.Fatal(err)
	}
	if p.Items != 3 || len(got.ResourceSpans) != 2 || len(p.members) != 2 {
		t.Fatalf("merged %d items, %d resources", p.Items, len(got.ResourceSpans))
	}
	if n := len(p.Msg.(*coltracepb.ExportTraceServiceRequest).ResourceSpans); n != 2 {
		t.Errorf("merged message has %d resources", n)
	}
	// One request without its bytes: the merged message is sent.
	jobs[1].p.Raw = nil
	if merge(jobs).Raw != nil {
		t.Error("raw bytes joined without all parts")
	}
	// The shared encoding of a request without raw bytes is joined too.
	jobs[1].p.enc = &encoding{}
	if p := merge(jobs); proto.Unmarshal(p.Raw, &got) != nil || len(got.ResourceSpans) != 2 {
		t.Error("shared encoding not joined")
	}
	if one := merge(jobs[:1]); one.Raw == nil || len(one.members) != 1 {
		t.Error("single job")
	}
}

func TestBatcherLimits(t *testing.T) {
	d := batchDest(t, config.Batch{Enabled: true, MaxItems: 3, MaxBytes: 1024, Timeout: config.Duration(time.Minute)}, "Tenant")
	defer d.stop()
	b := d.batcher
	if r := b.add(&job{p: payload(t, 1, true, nil)}); len(r) != 0 {
		t.Fatal("sent too early")
	}
	// Another tenant goes in its own batch.
	if r := b.add(&job{p: payload(t, 1, true, map[string][]string{"tenant": {"b"}})}); len(r) != 0 {
		t.Fatal("tenants mixed")
	}
	if r := b.add(&job{p: payload(t, 2, true, nil)}); len(r) != 1 || len(r[0]) != 2 {
		t.Fatalf("full batch: %v", r)
	}
	// Too many bytes: the open batch goes first, then the big request alone.
	big := payload(t, 1, false, map[string][]string{"tenant": {"b"}})
	big.Raw = make([]byte, 2000)
	if r := b.add(&job{p: big}); len(r) != 2 || len(r[0]) != 1 || len(r[1]) != 1 {
		t.Fatalf("byte limit: %v", r)
	}
	if len(b.drain()) != 0 {
		t.Error("open batches left")
	}
}

// Stopping drops the open batches, so nobody waits.
func TestBatchDroppedOnStop(t *testing.T) {
	d := batchDest(t, config.Batch{Enabled: true, Timeout: config.Duration(time.Minute)})
	p := payload(t, 1, true, nil)
	reply := make(chan Outcome, 1)
	d.enqueue(&job{p: p, reply: reply})
	time.Sleep(20 * time.Millisecond)
	d.stop()
	if out := <-reply; out.State != flow.StateDropped {
		t.Errorf("outcome %+v", out)
	}
	if r := p.Request.Results(); len(r) != 1 || r[0].State != flow.StateDropped {
		t.Errorf("results %+v", r)
	}
}

// A batch whose timeout ends after the stop is dropped too.
func TestExpireAfterStop(t *testing.T) {
	stopped := make(chan struct{})
	close(stopped)
	var dropped int
	b := newBatcher(config.Destination{Batch: &config.Batch{MaxItems: 10, MaxBytes: 1 << 20, Timeout: config.Duration(time.Hour)}},
		stopped, func(*job, string) { dropped++ })
	b.add(&job{p: payload(t, 1, true, nil)})
	for k, ob := range b.open {
		b.expire(k, ob)
		b.expire(k, ob) // already gone: nothing
	}
	if dropped != 1 {
		t.Errorf("dropped %d", dropped)
	}
}

func TestBatchAnswerAndLog(t *testing.T) {
	m, err := NewManager("primary", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	b := &config.Batch{Enabled: true, MaxItems: 2, Timeout: config.Duration(time.Minute)}
	if _, err := m.Add(config.Destination{Name: "hole", Type: config.TypeBlackhole, Primary: true, Batch: b}); err != nil {
		t.Fatal(err)
	}
	r1 := m.Dispatch(payload(t, 1, true, nil))
	r2 := m.Dispatch(payload(t, 1, true, nil))
	for _, r := range []<-chan Outcome{r1, r2} {
		if out := <-r; out.State != flow.StateOK || out.Batch == nil || out.Batch.Requests != 2 {
			t.Fatalf("outcome %+v", out)
		}
	}
	recs, err := m.Batches("hole")
	if err != nil || len(recs) != 1 || recs[0].Items != 2 || len(recs[0].RequestIDs) != 2 {
		t.Fatalf("batches %+v %v", recs, err)
	}
	if st := m.List()[0]; st.Batches != 1 || st.SentRequests != 1 || st.SentItems != 2 {
		t.Errorf("status %+v", st)
	}
	if _, err := m.Batches("nope"); err == nil {
		t.Error("unknown destination")
	}
}

func TestBatchLogKeepsNewest(t *testing.T) {
	var l batchLog
	for i := range batchLogSize + 5 {
		l.add(BatchRecord{Batch: flow.Batch{ID: uint64(i)}})
	}
	r := l.recent()
	if len(r) != batchLogSize || r[0].ID != batchLogSize+4 || r[len(r)-1].ID != 5 {
		t.Errorf("log %d, newest %d, oldest %d", len(r), r[0].ID, r[len(r)-1].ID)
	}
}

// Oversized requests: a batch never goes over max_items or max_bytes. A
// request that is over a limit alone goes alone, whole, at once.
func TestBatcherOversized(t *testing.T) {
	d := batchDest(t, config.Batch{Enabled: true, MaxItems: 10, MaxBytes: 1024, Timeout: config.Duration(time.Minute)})
	defer d.stop()
	b := d.batcher
	if r := b.add(&job{p: payload(t, 4, true, nil)}); len(r) != 0 {
		t.Fatal("sent too early")
	}
	// 4 + 8 items is over 10: the open batch goes first, then 8 stay open.
	r := b.add(&job{p: payload(t, 8, true, nil)})
	if len(r) != 1 || len(r[0]) != 1 || r[0][0].p.Items != 4 {
		t.Fatalf("item limit: %v", r)
	}
	// 25 items alone: the open batch, then the big request alone and whole.
	r = b.add(&job{p: payload(t, 25, true, nil)})
	if len(r) != 2 || r[0][0].p.Items != 8 || len(r[1]) != 1 || r[1][0].p.Items != 25 {
		t.Fatalf("oversized request: %v", r)
	}
	if p := merge(r[1]); p.Items != 25 {
		t.Errorf("the oversized request was changed: %d items", p.Items)
	}
	// Over max_bytes alone, with no open batch: sent at once.
	big := payload(t, 1, false, nil)
	big.Raw = make([]byte, 4096)
	if r := b.add(&job{p: big}); len(r) != 1 || len(r[0]) != 1 {
		t.Fatalf("oversized bytes: %v", r)
	}
	if len(b.drain()) != 0 {
		t.Error("open batches left")
	}
}

// Profiles are merged with shifted dictionary indices, not joined as bytes.
func TestMergeProfilesNotJoined(t *testing.T) {
	jobs := make([]*job, 0, 2)
	for i, fn := range []string{"main", "work"} {
		msg := testutil.Profiles("svc", "cpu", byte(i+1), testutil.Stack{Frames: []string{fn}, Value: 1})
		raw, err := proto.Marshal(msg)
		if err != nil {
			t.Fatal(err)
		}
		jobs = append(jobs, &job{p: &Payload{Signal: model.Profiles, Msg: msg, Raw: raw, Items: 1}})
	}
	if p := merge(jobs); p.Raw != nil || p.Items != 2 {
		t.Errorf("profiles joined as bytes: %d items", p.Items)
	}
}
