package arrow

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"io"
	"time"

	arrowpb "github.com/open-telemetry/otel-arrow/go/api/experimental/arrow/v1"
	"github.com/open-telemetry/otel-arrow/go/pkg/otel/arrow_record"
	"golang.org/x/net/http2/hpack"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"

	"github.com/eenchev/otel-swissknife/internal/model"
)

// Handler takes one OTLP export request (protobuf) that the receiver
// decoded from an Arrow batch, with the headers of the batch. It returns
// nil, or the gRPC status error for the client.
type Handler func(ctx context.Context, sig model.Signal, otlp []byte, headers map[string][]string) error

// Batch is one decoded Arrow batch: its place in the stream, the original
// batch, and the OTLP requests that it holds.
type Batch struct {
	Signal model.Signal
	// StreamID is made by the receiver for each stream.
	StreamID string
	// BatchID is the id that the client gave the batch.
	BatchID int64
	// Seq counts the batches of the stream, from 1. A batch can need the
	// schemas and dictionaries of the batches before it.
	Seq uint64
	// Raw is the BatchArrowRecords message as protobuf, encoded before
	// the Arrow records were decoded; nil unless the server keeps raw
	// batches.
	Raw      []byte
	Headers  map[string][]string
	Requests [][]byte
}

// BatchHandler takes one decoded batch. The client gets the answer to the
// batch only after it returns: nil, or a gRPC status error.
type BatchHandler func(ctx context.Context, b *Batch) error

// Register adds the OTel Arrow services of the three signals to srv. h
// gets each request of each batch.
func Register(srv grpc.ServiceRegistrar, h Handler) {
	RegisterBatches(srv, func(ctx context.Context, b *Batch) error {
		for _, r := range b.Requests {
			if err := h(ctx, b.Signal, r, b.Headers); err != nil {
				return err
			}
		}
		return nil
	}, false)
}

// RegisterBatches adds the OTel Arrow services; h gets each batch. With
// keepRaw, each Batch has its original BatchArrowRecords message.
func RegisterBatches(srv grpc.ServiceRegistrar, h BatchHandler, keepRaw bool) {
	s := &server{h: h, keepRaw: keepRaw}
	arrowpb.RegisterArrowTracesServiceServer(srv, s)
	arrowpb.RegisterArrowMetricsServiceServer(srv, s)
	arrowpb.RegisterArrowLogsServiceServer(srv, s)
}

type server struct {
	arrowpb.UnimplementedArrowTracesServiceServer
	arrowpb.UnimplementedArrowMetricsServiceServer
	arrowpb.UnimplementedArrowLogsServiceServer
	h       BatchHandler
	keepRaw bool
}

// inStream is the state of one received Arrow stream.
type inStream struct {
	id  string
	seq uint64
	c   *arrow_record.Consumer
	dec *hpack.Decoder
}

// batchServer is the stream of one signal.
type batchServer interface {
	Send(st *arrowpb.BatchStatus) error
	Recv() (*arrowpb.BatchArrowRecords, error)
	Context() context.Context
}

func (s *server) ArrowTraces(st arrowpb.ArrowTracesService_ArrowTracesServer) error {
	return s.serve(model.Traces, st)
}

func (s *server) ArrowMetrics(st arrowpb.ArrowMetricsService_ArrowMetricsServer) error {
	return s.serve(model.Metrics, st)
}

func (s *server) ArrowLogs(st arrowpb.ArrowLogsService_ArrowLogsServer) error {
	return s.serve(model.Logs, st)
}

// serve answers each batch of a stream in order. The consumer and the
// HPACK table belong to the stream.
func (s *server) serve(sig model.Signal, st batchServer) error {
	if err := Streams.acquire(); err != nil {
		// The otelarrow exporter opens a new stream at once; the wait
		// keeps a refused client from a busy loop.
		select {
		case <-time.After(refuseDelay):
		case <-st.Context().Done():
		}
		return err
	}
	defer Streams.release()
	str := &inStream{id: newStreamID(), c: arrow_record.NewConsumer(), dec: hpack.NewDecoder(4096, nil)}
	defer func() { _ = str.c.Close() }()
	for {
		bar, err := st.Recv()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
		if err := st.Send(s.batch(st.Context(), str, sig, bar)); err != nil {
			return err
		}
	}
}

func newStreamID() string {
	var b [12]byte
	_, _ = rand.Read(b[:])
	return "as-" + hex.EncodeToString(b[:])
}

func (s *server) batch(
	ctx context.Context, str *inStream, sig model.Signal, bar *arrowpb.BatchArrowRecords,
) *arrowpb.BatchStatus {
	str.seq++
	out := &arrowpb.BatchStatus{BatchId: bar.GetBatchId()}
	b := &Batch{Signal: sig, StreamID: str.id, BatchID: bar.GetBatchId(), Seq: str.seq}
	if s.keepRaw {
		// Before the decode: the consumer must not change what is kept.
		raw, err := proto.Marshal(bar)
		if err != nil {
			out.StatusCode, out.StatusMessage = arrowpb.StatusCode_INTERNAL, err.Error()
			return out
		}
		b.Raw = raw
	}
	hdrs, err := decodeHeaders(str.dec, bar.GetHeaders())
	if err == nil {
		b.Requests, err = fromArrow(str.c, sig, bar)
	}
	if err != nil {
		out.StatusCode, out.StatusMessage = arrowpb.StatusCode_INVALID_ARGUMENT, err.Error()
		return out
	}
	b.Headers = hdrs
	Sizes.Add(SideReceiver, "", sig, proto.Size(bar), b.Requests...)
	if err := s.h(ctx, b); err != nil {
		st := status.Convert(err)
		out.StatusCode, out.StatusMessage = toArrowCode(st.Code()), st.Message()
	}
	return out
}

// The status codes of OTel Arrow, a subset of the gRPC codes.
var arrowCodes = map[codes.Code]arrowpb.StatusCode{
	codes.OK:                arrowpb.StatusCode_OK,
	codes.Canceled:          arrowpb.StatusCode_CANCELED,
	codes.InvalidArgument:   arrowpb.StatusCode_INVALID_ARGUMENT,
	codes.DeadlineExceeded:  arrowpb.StatusCode_DEADLINE_EXCEEDED,
	codes.PermissionDenied:  arrowpb.StatusCode_PERMISSION_DENIED,
	codes.ResourceExhausted: arrowpb.StatusCode_RESOURCE_EXHAUSTED,
	codes.Aborted:           arrowpb.StatusCode_ABORTED,
	codes.Internal:          arrowpb.StatusCode_INTERNAL,
	codes.Unavailable:       arrowpb.StatusCode_UNAVAILABLE,
	codes.Unauthenticated:   arrowpb.StatusCode_UNAUTHENTICATED,
}

// toArrowCode maps a gRPC code; a code that OTel Arrow does not have is
// INTERNAL.
func toArrowCode(c codes.Code) arrowpb.StatusCode {
	if a, ok := arrowCodes[c]; ok {
		return a
	}
	return arrowpb.StatusCode_INTERNAL
}

// fromArrowCode maps a batch status code back to a gRPC code.
func fromArrowCode(a arrowpb.StatusCode) codes.Code {
	for c, x := range arrowCodes {
		if x == a {
			return c
		}
	}
	return codes.Unknown
}
