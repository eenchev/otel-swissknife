package app

import (
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	coltracepb "go.opentelemetry.io/proto/otlp/collector/trace/v1"

	"github.com/eenchev/otel-swissknife/internal/config"
	"github.com/eenchev/otel-swissknife/internal/model"
	"github.com/eenchev/otel-swissknife/internal/pipeline"
)

// New transforms from Main restart no destination and no listener: an
// export in progress gets the answer of the backend.
func TestApplyDesiredKeepsTheRest(t *testing.T) {
	arrived, release := make(chan struct{}), make(chan struct{})
	backend := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		close(arrived)
		<-release
	}))
	defer backend.Close()
	free := sync.OnceFunc(func() { close(release) })
	defer free()

	c := newCore(t)
	c.Config.Receivers.HTTP.Listen = "127.0.0.1:0"
	c.Config.Destinations = []config.Destination{{
		Name: "sink", Endpoint: backend.URL, Protocol: "http/protobuf", Primary: true,
	}}
	if err := c.applyRuntime(c.Config); err != nil {
		t.Fatal(err)
	}
	defer c.Receivers.Close(t.Context())
	since := listening(t, c)

	_, reply := c.P.Handle(model.Traces, &coltracepb.ExportTraceServiceRequest{}, nil, pipeline.Meta{})
	<-arrived
	chain := []config.Processor{{
		Name: "mark", Type: "transform", Signal: string(model.Traces), Statements: []string{`set(attributes["mark"], "yes")`},
	}}
	if err := c.ApplyDesired(config.DesiredSettings{Processors: &chain}, config.DesiredSettings{}); err != nil {
		t.Fatal(err)
	}
	select {
	case o := <-reply:
		t.Fatalf("the change stopped the export: %+v", o)
	case <-time.After(100 * time.Millisecond):
	}
	free()
	if o := <-reply; o.HTTPStatus != http.StatusOK {
		t.Errorf("answer: %+v", o)
	}
	if got := listening(t, c); !got.Equal(since) {
		t.Errorf("the listener restarted: since %v, before %v", got, since)
	}
	if n := len(c.LiveConfig().Processors); n != 1 {
		t.Errorf("%d processors, want 1", n)
	}
}

// listening is the time since which the HTTP listener runs.
func listening(t *testing.T, c *Core) time.Time {
	t.Helper()
	for _, s := range c.Receivers.Status() {
		if s.Kind == "http" && s.Since != nil {
			return *s.Since
		}
	}
	t.Fatal("no HTTP listener")
	return time.Time{}
}
