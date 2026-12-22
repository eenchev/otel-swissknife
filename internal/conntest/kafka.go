package conntest

import (
	"context"
	"fmt"
	"net"
	"strings"
	"time"

	"github.com/twmb/franz-go/pkg/kerr"
	"github.com/twmb/franz-go/pkg/kgo"
	"github.com/twmb/franz-go/pkg/kmsg"

	"github.com/eenchev/otel-swissknife/internal/config"
	"github.com/eenchev/otel-swissknife/internal/kafkaotlp"
)

// testKafka checks the brokers, TLS, SASL and the topics.
func testKafka(ctx context.Context, cfg config.Destination) []Step {
	k := cfg.Kafka
	var steps []Step
	for _, b := range k.Brokers[:min(len(k.Brokers), maxBackends)] {
		ns, ok := network(ctx, b)
		steps = append(steps, ns...)
		if !ok {
			return steps
		}
		if k.TLS != nil {
			host, _, _ := net.SplitHostPort(b)
			st := tlsStep(ctx, target{addr: b, host: host, tls: true}, *k.TLS, nil)
			if steps = append(steps, st); st.Status == Fail {
				return steps
			}
		}
	}
	return append(steps, kafkaStep(ctx, k))
}

func kafkaStep(ctx context.Context, k *config.Kafka) Step {
	t0 := time.Now()
	s := Step{Name: "kafka", Target: strings.Join(k.Brokers, ",")}
	opts, err := kafkaotlp.Options(k)
	if err == nil {
		opts = append(opts, kgo.Dialer((&net.Dialer{Timeout: 5 * time.Second}).DialContext))
	}
	cl, err := kgoClient(opts, err)
	if err != nil {
		s.Status, s.Detail, s.Hint, s.Ms = Fail, err.Error(), Explain(err.Error()), since(t0)
		return s
	}
	defer cl.Close()
	req := kmsg.NewPtrMetadataRequest()
	topics := k.Topics.Signals()
	for _, sig := range topics {
		t := kmsg.NewMetadataRequestTopic()
		name := k.Topics.For(sig)
		t.Topic = &name
		req.Topics = append(req.Topics, t)
	}
	resp, err := req.RequestWith(ctx, cl)
	s.Ms = since(t0)
	if err != nil {
		s.Status, s.Detail, s.Hint = Fail, err.Error(), Explain(err.Error())
		return s
	}
	s.Status = OK
	var missing []string
	for _, t := range resp.Topics {
		if e := kerr.ErrorForCode(t.ErrorCode); e != nil {
			missing = append(missing, fmt.Sprintf("%s: %v", *t.Topic, e))
		}
	}
	s.Detail = fmt.Sprintf("Connected to %d brokers.", len(resp.Brokers))
	if len(missing) > 0 {
		s.Status = Warn
		s.Detail += " Topics: " + strings.Join(missing, "; ")
		s.Hint = Explain(missing[0])
	}
	return s
}

func kgoClient(opts []kgo.Opt, err error) (*kgo.Client, error) {
	if err != nil {
		return nil, err
	}
	return kgo.NewClient(opts...)
}
