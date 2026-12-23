// Command demofeed feeds the demo (docs/demo.md) with the data that the
// load generator of the proxy cannot make. It runs an in-process Kafka
// broker and writes OTLP messages to it, so the Kafka receiver of the
// proxy has data. It sends Zipkin spans, Prometheus remote-write metrics
// and OTel Arrow batches to the receivers of the proxy. It also connects
// fake OpAMP agents to the OpAMP server of the proxy, and it runs an
// in-memory S3 server, the shared storage of the distributed demo. All data
// is made up.
//
//	go run ./cmd/demofeed -http http://127.0.0.1:4318 -arrow 127.0.0.1:4319
package main

import (
	"context"
	"errors"
	"flag"
	"log"
	"os"
	"os/signal"
	"syscall"
	"time"
)

func main() {
	if err := run(context.Background(), os.Args[1:]); err != nil {
		log.Fatal(err)
	}
}

// options are the flags of the command.
type options struct {
	kafkaPort int     // the port of the Kafka broker; -1: no Kafka
	s3Port    int     // the port of the S3 server; -1: no S3
	opamp     string  // the OpAMP URL of the proxy; empty: no agents
	http      string  // the OTLP/HTTP address of the proxy for Zipkin and Prometheus; empty: none
	arrow     string  // the OTel Arrow receiver of the proxy; empty: none
	rate      float64 // the mean Kafka messages per second for each signal
}

func run(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("demofeed", flag.ContinueOnError)
	var o options
	fs.IntVar(&o.kafkaPort, "kafka-port", 9092,
		"port of the in-process Kafka broker on 127.0.0.1 (0: any free port, -1: no Kafka)")
	fs.IntVar(&o.s3Port, "s3-port", 9000,
		"port of the in-memory S3 server on 127.0.0.1 (0: any free port, -1: no S3)")
	fs.StringVar(&o.opamp, "opamp", "ws://127.0.0.1:4320/v1/opamp", "OpAMP URL of the proxy (empty: no agents)")
	fs.StringVar(&o.http, "http", "http://127.0.0.1:4318",
		"HTTP receiver of the proxy, for Zipkin and Prometheus data (empty: none)")
	fs.StringVar(&o.arrow, "arrow", "127.0.0.1:4319", "OTel Arrow receiver of the proxy (empty: none)")
	fs.Float64Var(&o.rate, "rate", 3, "mean Kafka messages per second for each signal")
	duration := fs.Duration("duration", 0, "stop after this time (0: until interrupted)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if o.rate <= 0 {
		return errors.New("-rate must be more than 0")
	}
	ctx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	defer stop()
	if *duration > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, *duration)
		defer cancel()
	}
	return feed(ctx, o)
}

// feed runs the broker, the producers, the S3 server and the agents until ctx ends.
func feed(ctx context.Context, o options) error {
	if o.kafkaPort >= 0 {
		k, err := startKafka(o.kafkaPort)
		if err != nil {
			return err
		}
		defer k.close()
		log.Printf("kafka broker on %s", k.addr)
		go k.produce(ctx, o.rate, time.Now)
	}
	if o.s3Port >= 0 {
		s, err := startS3(ctx, o.s3Port)
		if err != nil {
			return err
		}
		defer s.close()
		log.Printf("s3 server on %s, bucket %s", s.addr, s3Bucket)
	}
	if o.http != "" {
		go every(ctx, zipkinEvery, "zipkin", func(ctx context.Context, n int) error {
			return sendZipkin(ctx, o.http, n)
		})
		go every(ctx, prometheusEvery, "prometheus", func(ctx context.Context, _ int) error {
			return sendPrometheus(ctx, o.http)
		})
	}
	if o.arrow != "" {
		a, err := newArrowSender(o.arrow)
		if err != nil {
			return err
		}
		defer a.close()
		go every(ctx, arrowEvery, "arrow", a.send)
	}
	if o.opamp != "" {
		agents, err := startAgents(ctx, o.opamp)
		if err != nil {
			return err
		}
		defer agents.stop(context.WithoutCancel(ctx))
		log.Printf("%d OpAMP agents connect to %s", len(agents.list), o.opamp)
	}
	<-ctx.Done()
	return nil
}
