package e2e

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	coltracepb "go.opentelemetry.io/proto/otlp/collector/trace/v1"
	"google.golang.org/protobuf/proto"

	"github.com/eenchev/otel-swissknife/internal/capture"
	"github.com/eenchev/otel-swissknife/internal/compose"
	"github.com/eenchev/otel-swissknife/internal/flow"
	"github.com/eenchev/otel-swissknife/internal/ingest"
	"github.com/eenchev/otel-swissknife/internal/loadgen"
	"github.com/eenchev/otel-swissknife/internal/model"
	"github.com/eenchev/otel-swissknife/internal/replay"
	"github.com/eenchev/otel-swissknife/internal/testutil"
)

const seqSpan = `{"resourceSpans":[{"scopeSpans":[{"spans":[{"traceId":"{{trace_id}}","spanId":"{{span_id}}",` +
	`"name":"span {{seq}}","startTimeUnixNano":"1","endTimeUnixNano":"2"}]}]}]}`

// nameBackend is an OTLP/HTTP backend that keeps the span names, in order.
type nameBackend struct {
	mu    sync.Mutex
	names []string
}

func (b *nameBackend) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	data, _ := io.ReadAll(r.Body)
	var req coltracepb.ExportTraceServiceRequest
	if err := proto.Unmarshal(data, &req); err != nil {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	model.WalkTraces(&req, func(v *model.View) { b.names = append(b.names, v.Name) })
	w.Header().Set("Content-Type", "application/x-protobuf")
}

func (b *nameBackend) got() []string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return slices.Clone(b.names)
}

// The requests that an ingestor makes itself go through the archive, as
// the requests of the clients: the analyzers can then capture them.
func TestInternalTrafficCrossesTheBoundary(t *testing.T) {
	backend := &nameBackend{}
	hs := httptest.NewServer(backend)
	t.Cleanup(hs.Close)
	sh := newShared(t)
	dest := httpDest("backend", hs.URL)
	dest.Primary = true // the next request of the replay waits for its answer
	in := startIngestorAs(t, sh, "ing-a", nil, dest)
	rd := startReader(t, sh)
	send := compose.SendRequest{Signal: model.Traces, OTLP: strings.Replace(seqSpan, "span {{seq}}", "composed", 1), Route: "proxy"}

	res, err := (&compose.Sender{P: in.p}).Send(t.Context(), send)
	if err != nil || res.Attempts[0].State != flow.StateOK {
		t.Fatalf("send: %+v %v", res, err)
	}
	ev := rd.event(t, ingest.ProtocolInternal, ingest.EncodingProtobuf)
	if ev.Receiver != "composer" || ev.NoCapture {
		t.Errorf("event %+v", ev)
	}
	rd.checkCaptured(t, ev)

	// One worker: without the shared commits, the load would send one
	// request for each commit.
	loads := &loadgen.Manager{P: in.p}
	send.OTLP = seqSpan
	const n = 200
	started := time.Now()
	if _, err := loads.Start(loadgen.Spec{SendRequest: send, Rate: 2000, Requests: n, Workers: 1, Capture: true}); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the load to end", func() bool { return loads.List()[0].State == loadgen.StateDone })
	st := loads.List()[0]
	if st.Sent != n || st.Errors != 0 {
		t.Errorf("load %+v", st)
	}
	t.Logf("%d requests in %v", n, time.Since(started))
	captured := func() int {
		rd.poll(t)
		return int(tailOf(t, rd.p.Captures, model.Traces).Info().Stored)
	}
	eventually(t, "the load in the capture", func() bool { return captured() == n+1 })
	loads.Close()

	// A replay keeps the order, and stays out of the captures.
	src := capture.NewManager(100, "")
	info, err := src.Create(capture.Definition{Signal: model.Traces})
	if err != nil {
		t.Fatal(err)
	}
	want := make([]string, 0, 40)
	for i := range 40 {
		name := fmt.Sprintf("replayed %d", i)
		want = append(want, name)
		model.WalkTraces(testutil.Traces("svc", testutil.Span(1, byte(i+1), 0, name, 0, 1, false)), func(v *model.View) {
			src.Offer(v, flow.NewRequest(model.Traces, "grpc", "", "", 0, 1))
		})
	}
	before := len(backend.got())
	rps := &replay.Manager{P: in.p, Caps: src}
	if _, err := rps.Start(replay.Spec{Capture: info.ID, Loops: 1}); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the replay to end", func() bool { return rps.List()[0].State == replay.StateDone })
	eventually(t, "the backend to get the replay", func() bool { return len(backend.got()) == before+40 })
	if got := backend.got()[before:]; !slices.Equal(got, want) {
		t.Errorf("order of the replay: %v", got)
	}
	rd.find(t, "of the replay", func(ev *ingest.Event) bool { return ev.Receiver == "replay" && ev.NoCapture })
	if got := captured(); got != n+1 {
		t.Errorf("the replay is in the capture: %d items", got)
	}

	// Without the archive, nothing goes to the backends.
	sh.down(true)
	defer sh.down(false)
	had := len(backend.got())
	res, err = (&compose.Sender{P: in.p}).Send(t.Context(), send)
	if err != nil || res.Attempts[0].State != flow.StateError || !strings.Contains(res.Attempts[0].Error, "not sent") {
		t.Errorf("send without the archive: %+v %v", res, err)
	}
	if len(backend.got()) != had {
		t.Error("the backend got a request that the archive refused")
	}
}
