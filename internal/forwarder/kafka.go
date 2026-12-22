package forwarder

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/twmb/franz-go/pkg/kerr"
	"github.com/twmb/franz-go/pkg/kgo"
	"google.golang.org/grpc/codes"

	"github.com/eenchev/otel-swissknife/internal/config"
	"github.com/eenchev/otel-swissknife/internal/flow"
	"github.com/eenchev/otel-swissknife/internal/kafkaotlp"
)

// kafkaSender produces each request as one message to the signal's topic
// and waits for the brokers' acknowledgement.
type kafkaSender struct {
	cfg    config.Destination
	client *kgo.Client
}

func newKafkaSender(cfg config.Destination) (*kafkaSender, error) {
	opts, err := kafkaotlp.Options(cfg.Kafka)
	if err != nil {
		return nil, err
	}
	// Retries are the destination's job; do not retry inside the client
	// longer than one send.
	opts = append(opts, kgo.RecordDeliveryTimeout(max(cfg.Timeout.D(), time.Second)), kgo.ProducerLinger(0),
		// The broker decides (auto.create.topics.enable), as with the Collector.
		kgo.AllowAutoTopicCreation())
	cl, err := kgo.NewClient(opts...)
	if err != nil {
		return nil, err
	}
	return &kafkaSender{cfg: cfg, client: cl}, nil
}

func (k *kafkaSender) send(ctx context.Context, p *Payload) Outcome {
	topic := k.cfg.Kafka.Topics.For(p.Signal)
	if topic == "" {
		return Outcome{Result: flow.Result{State: flow.StateOK, Code: "OK"}}
	}
	value, err := k.encode(p)
	if err != nil {
		return kafkaFailure(fmt.Errorf("encoding: %w", err), false)
	}
	rec := &kgo.Record{Topic: topic, Value: value}
	for name, vals := range outgoingHeaders(k.cfg, p.Headers) {
		for _, v := range vals {
			rec.Headers = append(rec.Headers, kgo.RecordHeader{Key: name, Value: []byte(v)})
		}
	}
	if err := k.client.ProduceSync(ctx, rec).FirstErr(); err != nil {
		return kafkaFailure(err, kafkaRetryable(err))
	}
	return Outcome{Result: flow.Result{State: flow.StateOK, Code: "OK"}}
}

// kafkaRetryable is false only for an answer of the brokers that stays the
// same. Other errors come from the connection, a timeout or a destination
// that stops.
func kafkaRetryable(err error) bool {
	var ke *kerr.Error
	return !errors.As(err, &ke) || ke.Retriable
}

// kafkaFailure answers clients as unavailable (retryable) or, for errors
// that a retry cannot fix such as a message that is too large, invalid
// argument.
func kafkaFailure(err error, retry bool) Outcome {
	code := codes.InvalidArgument
	if retry {
		code = codes.Unavailable
	}
	return Outcome{
		Result:       flow.Result{State: flow.StateError, Error: err.Error(), Code: code.String()},
		GRPCCode:     int(code),
		ErrorMessage: err.Error(),
		Retryable:    retry,
	}
}

func (k *kafkaSender) close() error {
	k.client.Close()
	return nil
}

func (k *kafkaSender) encode(p *Payload) ([]byte, error) {
	if k.cfg.Kafka.Encoding == config.EncodingJSON {
		return kafkaotlp.Encode(config.EncodingJSON, p.message())
	}
	return p.protobuf()
}
