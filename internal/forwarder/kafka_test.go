package forwarder

import (
	"context"
	"errors"
	"io"
	"testing"
	"time"

	"github.com/twmb/franz-go/pkg/kerr"
	"github.com/twmb/franz-go/pkg/kgo"
	"google.golang.org/grpc/codes"

	"github.com/eenchev/otel-swissknife/internal/config"
	"github.com/eenchev/otel-swissknife/internal/flow"
	"github.com/eenchev/otel-swissknife/internal/model"
)

func TestKafkaSender(t *testing.T) {
	cfg := config.Destination{
		Name: "k", Type: config.TypeKafka, Timeout: config.Duration(200 * time.Millisecond),
		Kafka: &config.Kafka{Brokers: []string{"127.0.0.1:1"}, Topics: config.KafkaTopics{Traces: "spans"}},
	}
	if err := cfg.Normalize(); err != nil {
		t.Fatal(err)
	}
	s, err := newKafkaSender(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.close() }()
	// No topic for logs: nothing is sent.
	if out := s.send(t.Context(), &Payload{Signal: model.Logs, Msg: model.NewRequest(model.Logs)}); out.State != flow.StateOK {
		t.Errorf("logs: %+v", out)
	}
	out := s.send(t.Context(), &Payload{Signal: model.Traces, Msg: model.NewRequest(model.Traces)})
	if out.State != flow.StateError || !out.Retryable || out.GRPCCode != int(codes.Unavailable) {
		t.Errorf("unreachable broker: %+v", out)
	}
}

func TestKafkaFailure(t *testing.T) {
	fail := func(err error) Outcome { return kafkaFailure(err, kafkaRetryable(err)) }
	if out := fail(kerr.MessageTooLarge); out.Retryable || out.GRPCCode != int(codes.InvalidArgument) {
		t.Errorf("too large: %+v", out)
	}
	if out := fail(errors.Join(kerr.NotLeaderForPartition)); !out.Retryable {
		t.Errorf("not leader: %+v", out)
	}
	// A destination that stops cancels the send: the client must retry.
	for _, err := range []error{context.Canceled, kgo.ErrClientClosed, io.EOF} {
		if out := fail(err); !out.Retryable || out.GRPCCode != int(codes.Unavailable) {
			t.Errorf("%v: %+v", err, out)
		}
	}
}
