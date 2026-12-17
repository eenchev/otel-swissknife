package arrow

import (
	"context"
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

// Register adds the OTel Arrow services of the three signals to srv.
func Register(srv grpc.ServiceRegistrar, h Handler) {
	s := &server{h: h}
	arrowpb.RegisterArrowTracesServiceServer(srv, s)
	arrowpb.RegisterArrowMetricsServiceServer(srv, s)
	arrowpb.RegisterArrowLogsServiceServer(srv, s)
}

type server struct {
	arrowpb.UnimplementedArrowTracesServiceServer
	arrowpb.UnimplementedArrowMetricsServiceServer
	arrowpb.UnimplementedArrowLogsServiceServer
	h Handler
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
	c := arrow_record.NewConsumer()
	defer func() { _ = c.Close() }()
	dec := hpack.NewDecoder(4096, nil)
	for {
		bar, err := st.Recv()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
		if err := st.Send(s.batch(st.Context(), c, dec, sig, bar)); err != nil {
			return err
		}
	}
}

func (s *server) batch(
	ctx context.Context, c *arrow_record.Consumer, dec *hpack.Decoder, sig model.Signal, bar *arrowpb.BatchArrowRecords,
) *arrowpb.BatchStatus {
	out := &arrowpb.BatchStatus{BatchId: bar.GetBatchId()}
	hdrs, err := decodeHeaders(dec, bar.GetHeaders())
	var reqs [][]byte
	if err == nil {
		reqs, err = fromArrow(c, sig, bar)
	}
	if err != nil {
		out.StatusCode, out.StatusMessage = arrowpb.StatusCode_INVALID_ARGUMENT, err.Error()
		return out
	}
	Sizes.Add(SideReceiver, "", sig, proto.Size(bar), reqs...)
	for _, r := range reqs {
		if err := s.h(ctx, sig, r, hdrs); err != nil {
			st := status.Convert(err)
			out.StatusCode, out.StatusMessage = toArrowCode(st.Code()), st.Message()
			return out
		}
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
