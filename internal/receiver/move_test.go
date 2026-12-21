package receiver

import (
	"net"
	"testing"

	"github.com/eenchev/otel-swissknife/internal/capture"
	"github.com/eenchev/otel-swissknife/internal/config"
	"github.com/eenchev/otel-swissknife/internal/forwarder"
	"github.com/eenchev/otel-swissknife/internal/pipeline"
	"github.com/eenchev/otel-swissknife/internal/stats"
)

func newReceivers(t *testing.T) *Receivers {
	t.Helper()
	fwd, err := forwarder.NewManager("async", nil)
	if err != nil {
		t.Fatal(err)
	}
	p := pipeline.New(stats.NewRegistry(), capture.NewManager(10, ""), fwd, 10, 1)
	r := New(p)
	t.Cleanup(func() { r.Close(t.Context()); p.Close(); fwd.Close() })
	return r
}

func addr(r *Receivers, kind string) string {
	for _, s := range r.Status() {
		if s.Kind == kind {
			return s.Address
		}
	}
	return ""
}

// Moving binds the new address before closing the old one; a failed move
// keeps the old listener; the same address again is rebound.
func TestMoveReceiver(t *testing.T) {
	r := newReceivers(t)
	if err := r.Apply(HTTP, config.Listener{Listen: "127.0.0.1:0"}); err != nil {
		t.Fatal(err)
	}
	first := addr(r, HTTP)
	blocker, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer blocker.Close()
	if err := r.Apply(HTTP, config.Listener{Listen: blocker.Addr().String()}); err == nil {
		t.Fatal("bound a taken port")
	}
	if addr(r, HTTP) != first || r.Config(HTTP).Listen != "127.0.0.1:0" {
		t.Errorf("failed move lost the old listener: %v", r.Status())
	}
	if err := r.Apply(HTTP, config.Listener{Listen: first}); err != nil {
		t.Fatalf("rebind the same address: %v", err)
	}
	if addr(r, HTTP) != first {
		t.Errorf("address %s, want %s", addr(r, HTTP), first)
	}
	if err := r.Apply(JaegerCompact, config.Listener{Listen: "127.0.0.1:0"}); err != nil {
		t.Fatal(err)
	}
	if err := r.Apply(JaegerCompact, config.Listener{Disabled: true}); err != nil || addr(r, JaegerCompact) != "" {
		t.Errorf("disable: %v %s", err, addr(r, JaegerCompact))
	}
}

// SetOff refuses every receiver that is on; off receivers are fine.
func TestReceiversOff(t *testing.T) {
	r := newReceivers(t)
	r.SetOff("the main role does not receive telemetry")
	if err := r.Apply(HTTP, config.Listener{Listen: "127.0.0.1:0"}); err == nil {
		t.Error("a receiver started")
	}
	if err := r.Apply(HTTP, config.Listener{}); err != nil {
		t.Errorf("off receiver: %v", err)
	}
	if err := r.ApplyKafka(&config.KafkaReceiver{Kafka: config.Kafka{Brokers: []string{"b:9092"}}}); err == nil {
		t.Error("the Kafka receiver started")
	}
	if err := r.ApplyKafka(nil); err != nil {
		t.Errorf("no kafka: %v", err)
	}
}
