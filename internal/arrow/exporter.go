package arrow

import (
	"context"
	"errors"
	"io"
	"sync"

	arrowpb "github.com/open-telemetry/otel-arrow/go/api/experimental/arrow/v1"
	"github.com/open-telemetry/otel-arrow/go/pkg/otel/arrow_record"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"

	"github.com/eenchev/otel-swissknife/internal/model"
)

// Exporter sends OTLP export requests over OTel Arrow streams, one stream
// per signal. The sends of one signal wait for each other, because the
// stream answers the batches in order. A failed stream is opened again on
// the next send, with new dictionaries.
type Exporter struct {
	conn    grpc.ClientConnInterface
	name    string
	md      metadata.MD
	opts    []grpc.CallOption
	streams map[model.Signal]*stream
}

// batchClient is the client side of the stream of one signal.
type batchClient interface {
	Send(bar *arrowpb.BatchArrowRecords) error
	Recv() (*arrowpb.BatchStatus, error)
}

type stream struct {
	mu     sync.Mutex
	cli    batchClient
	cancel context.CancelFunc
	prod   *arrow_record.Producer
	hdr    *headerEncoder
	next   int64
}

// NewExporter sends over conn. name is the destination name of the size
// stats; md is the metadata of each stream (the static headers).
func NewExporter(conn grpc.ClientConnInterface, name string, md metadata.MD, opts ...grpc.CallOption) *Exporter {
	e := &Exporter{conn: conn, name: name, md: md, opts: opts, streams: map[model.Signal]*stream{}}
	for _, s := range Signals {
		e.streams[s] = &stream{}
	}
	return e
}

// Send sends one OTLP export request (protobuf) as one Arrow batch with
// these batch headers, and waits for its status. It returns nil or a gRPC
// status error.
func (e *Exporter) Send(ctx context.Context, sig model.Signal, otlp []byte, headers map[string][]string) error {
	s, ok := e.streams[sig]
	if !ok {
		return status.Errorf(codes.InvalidArgument, "unknown signal %q", sig)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if ctx.Err() != nil { // the wait for the other sends took all the time
		return status.FromContextError(ctx.Err()).Err()
	}
	if s.cli == nil {
		if err := e.open(ctx, s, sig); err != nil {
			return err
		}
	}
	bar, err := toArrow(s.prod, sig, otlp)
	if err == nil {
		bar.Headers, err = s.hdr.encode(headers)
	}
	if err != nil {
		s.reset()
		return status.Errorf(codes.InvalidArgument, "arrow encoding: %v", err)
	}
	s.next++
	bar.BatchId = s.next
	Sizes.Add(SideDestination, e.name, sig, proto.Size(bar), otlp)
	st, err := s.roundTrip(ctx, bar)
	if err != nil {
		s.reset()
		return err
	}
	if st.GetStatusCode() != arrowpb.StatusCode_OK {
		return status.Error(fromArrowCode(st.GetStatusCode()), st.GetStatusMessage())
	}
	return nil
}

// open starts the stream of sig. The stream does not end with ctx: it
// lives until it fails or the exporter closes.
func (e *Exporter) open(ctx context.Context, s *stream, sig model.Signal) error {
	sctx, cancel := context.WithCancel(context.WithoutCancel(ctx))
	// The connection can block, but not longer than ctx.
	defer context.AfterFunc(ctx, cancel)()
	if len(e.md) > 0 {
		sctx = metadata.NewOutgoingContext(sctx, e.md)
	}
	var cli batchClient
	var err error
	switch sig {
	case model.Traces:
		cli, err = arrowpb.NewArrowTracesServiceClient(e.conn).ArrowTraces(sctx, e.opts...)
	case model.Metrics:
		cli, err = arrowpb.NewArrowMetricsServiceClient(e.conn).ArrowMetrics(sctx, e.opts...)
	default:
		cli, err = arrowpb.NewArrowLogsServiceClient(e.conn).ArrowLogs(sctx, e.opts...)
	}
	if err != nil || ctx.Err() != nil {
		cancel()
		if ctx.Err() != nil {
			err = status.FromContextError(ctx.Err()).Err()
		}
		return err
	}
	s.cli, s.cancel, s.prod, s.hdr, s.next = cli, cancel, arrow_record.NewProducer(), newHeaderEncoder(), 0
	return nil
}

// roundTrip sends one batch and waits for its status, or for ctx.
func (s *stream) roundTrip(ctx context.Context, bar *arrowpb.BatchArrowRecords) (*arrowpb.BatchStatus, error) {
	// Send blocks when the server does not read: ctx ends it with the
	// stream.
	stop := context.AfterFunc(ctx, s.cancel)
	err := s.cli.Send(bar)
	if !stop() {
		return nil, status.FromContextError(ctx.Err()).Err()
	}
	if err != nil {
		if errors.Is(err, io.EOF) { // the stream ended: Recv has the reason
			_, err = s.cli.Recv()
		}
		return nil, streamError(err)
	}
	type answer struct {
		st  *arrowpb.BatchStatus
		err error
	}
	ch := make(chan answer, 1)
	cli := s.cli
	go func() {
		st, err := cli.Recv()
		ch <- answer{st, err}
	}()
	select {
	case a := <-ch:
		if a.err != nil {
			return nil, streamError(a.err)
		}
		if a.st.GetBatchId() != bar.GetBatchId() {
			return nil, status.Errorf(codes.Internal, "arrow: status of batch %d, want %d",
				a.st.GetBatchId(), bar.GetBatchId())
		}
		return a.st, nil
	case <-ctx.Done():
		return nil, status.FromContextError(ctx.Err()).Err()
	}
}

// streamError is a gRPC status error; a stream that the server closed
// without an error is unavailable.
func streamError(err error) error {
	if err == nil || errors.Is(err, io.EOF) {
		return status.Error(codes.Unavailable, "arrow: the server closed the stream")
	}
	return err
}

// reset closes the stream; the next send opens a new one.
func (s *stream) reset() {
	if s.cancel != nil {
		s.cancel()
	}
	if s.prod != nil {
		_ = s.prod.Close()
	}
	s.cli, s.cancel, s.prod = nil, nil, nil
}

// Close closes the streams.
func (e *Exporter) Close() {
	for _, s := range e.streams {
		s.mu.Lock()
		s.reset()
		s.mu.Unlock()
	}
}
