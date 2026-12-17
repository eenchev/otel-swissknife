package receiver

import (
	"context"
	"maps"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"

	"github.com/eenchev/otel-swissknife/internal/model"
	"github.com/eenchev/otel-swissknife/internal/stats"
)

// arrowExport takes one OTLP request that the Arrow receiver decoded. The
// headers of the batch are added to the metadata of the stream.
func (r *Receivers) arrowExport(ctx context.Context, sig model.Signal, otlp []byte, h map[string][]string) error {
	msg := model.NewRequest(sig)
	if err := proto.Unmarshal(otlp, msg); err != nil {
		r.p.Rejected(sig, Arrow, stats.ReasonDecode)
		return status.Errorf(codes.InvalidArgument, "decode %s: %v", sig, err)
	}
	meta := grpcMeta(ctx, Arrow, len(otlp))
	if len(h) > 0 {
		if meta.Headers == nil {
			meta.Headers = map[string][]string{}
		}
		maps.Copy(meta.Headers, h)
	}
	_, err := r.handleGRPC(ctx, sig, msg, otlp, meta)
	return err
}
