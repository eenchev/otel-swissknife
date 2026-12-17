package forwarder

import (
	"context"
	"fmt"
	"strings"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/protobuf/proto"

	"github.com/eenchev/otel-swissknife/internal/arrow"
	"github.com/eenchev/otel-swissknife/internal/config"
	"github.com/eenchev/otel-swissknife/internal/flow"
)

// arrowSender sends each request as one batch on the OTel Arrow stream of
// its signal. The configured headers are the metadata of the streams; the
// forwarded headers go in the headers of each batch.
type arrowSender struct {
	cfg  config.Destination
	conn *grpc.ClientConn
	exp  *arrow.Exporter
}

func newArrowSender(cfg config.Destination) (*arrowSender, error) {
	conn, err := dialGRPC(cfg)
	if err != nil {
		return nil, err
	}
	md := metadata.MD{}
	for k, v := range cfg.Headers {
		md[strings.ToLower(k)] = []string{v}
	}
	return &arrowSender{cfg: cfg, conn: conn, exp: arrow.NewExporter(conn, cfg.Name, md, compressOpts(cfg)...)}, nil
}

func (a *arrowSender) send(ctx context.Context, p *Payload) Outcome {
	raw := p.Raw
	if raw == nil {
		var err error
		if raw, err = proto.Marshal(p.Msg); err != nil {
			return grpcFailure(fmt.Errorf("encode: %w", err))
		}
	}
	h := outgoingHeaders(config.Destination{ForwardHeaders: a.cfg.ForwardHeaders}, p.Headers)
	if err := a.exp.Send(ctx, p.Signal, raw, h); err != nil {
		return grpcFailure(err)
	}
	return Outcome{Result: flow.Result{State: flow.StateOK, Code: codes.OK.String()}, GRPCCode: int(codes.OK)}
}

func (a *arrowSender) close() error {
	a.exp.Close()
	return a.conn.Close()
}
