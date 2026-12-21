package pipeline

import (
	"fmt"
	"sync"

	"google.golang.org/protobuf/proto"

	"github.com/eenchev/otel-swissknife/internal/ingest"
	"github.com/eenchev/otel-swissknife/internal/model"
)

// EventOptions are the options of HandleEvent.
type EventOptions struct {
	// Detectors get the event (nil: the detectors of the pipeline).
	Detectors *Detectors
	// NoDetect keeps the event from all detectors.
	NoDetect bool
	// NoCapture keeps the event out of the captures: this process has its
	// items already.
	NoCapture bool
	// Done, when not nil, gets Done() when the inspection and the capture
	// of the event are complete.
	Done *sync.WaitGroup
}

// HandleEvent is the handler of an analyzer: it inspects and captures the
// canonical data of an event. It does not forward: the ingestor did. The
// requests keep the source of the event. o says which detectors get the
// event.
func (p *Pipeline) HandleEvent(ev *ingest.Event, o EventOptions) error {
	if _, err := model.ParseSignal(string(ev.Signal)); err != nil {
		return fmt.Errorf("event %s: %w", ev.ID, err)
	}
	msg := model.NewRequest(ev.Signal)
	if err := proto.Unmarshal(ev.Canonical, msg); err != nil {
		return fmt.Errorf("event %s: %w", ev.ID, err)
	}
	headers := make(map[string][]string, len(ev.Headers))
	for k, v := range ev.Headers {
		headers[k] = []string{v}
	}
	size := len(ev.Canonical)
	if ev.Raw != nil {
		size = len(ev.Raw.Data)
	}
	p.Handle(ev.Signal, msg, ev.Canonical, Meta{
		Transport: ev.Receiver, Peer: ev.Peer, UserAgent: ev.UserAgent, Headers: headers, Size: size,
		NoCapture: o.NoCapture || ev.NoCapture || ev.SelfTelemetry, NoForward: true, Source: ev.Source(),
		Received: ev.Received, Wait: true,
		Done: o.Done, Detectors: o.Detectors, NoDetect: o.NoDetect,
	})
	return nil
}
