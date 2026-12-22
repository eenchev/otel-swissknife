package receiver

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"net"
	"sync"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/peer"
	"google.golang.org/grpc/status"

	"github.com/eenchev/otel-swissknife/internal/bridge"
	"github.com/eenchev/otel-swissknife/internal/flow"
	"github.com/eenchev/otel-swissknife/internal/ingest"
	"github.com/eenchev/otel-swissknife/internal/model"
	"github.com/eenchev/otel-swissknife/internal/otlpgrpc"
	"github.com/eenchev/otel-swissknife/internal/pipeline"
	"github.com/eenchev/otel-swissknife/internal/stats"
)

// jaegerService is Jaeger's gRPC collector API (jaeger.api_v2), served on
// the OTLP/gRPC port next to the OTLP services.
func (r *Receivers) jaegerService() *grpc.ServiceDesc {
	return &grpc.ServiceDesc{
		ServiceName: "jaeger.api_v2.CollectorService",
		HandlerType: (*any)(nil),
		Methods: []grpc.MethodDesc{{
			MethodName: "PostSpans",
			Handler:    safeUnary("/jaeger.api_v2.CollectorService/PostSpans", r.jaegerPostSpans),
		}},
	}
}

func (r *Receivers) jaegerPostSpans(ctx context.Context, dec func(any) error) (any, error) {
	const transport = "jaeger-grpc"
	frame := &otlpgrpc.Frame{}
	if err := dec(frame); err != nil {
		r.p.Rejected(model.Traces, transport, decodeReason(err))
		return nil, err
	}
	msg, err := bridge.JaegerProto(frame.Data)
	if err != nil {
		r.p.Rejected(model.Traces, transport, stats.ReasonDecode)
		return nil, status.Error(codes.InvalidArgument, err.Error())
	}
	meta := pipeline.Meta{Transport: transport, Size: len(frame.Data)}
	if p, ok := peer.FromContext(ctx); ok {
		meta.Peer = p.Addr.String()
	}
	in := &intake{sig: model.Traces, msg: msg, meta: meta}
	in.ev = ingest.Event{
		Protocol: ingest.ProtocolJaeger, Transport: ingest.TransportGRPC, Encoding: ingest.EncodingProtobuf,
		Raw: grpcRaw(frame.Data, nil),
	}
	reply, err := r.ingest(ctx, in)
	if err != nil {
		return nil, ingestError(err)
	}
	out, err := wait(ctx, reply)
	if err != nil && !errors.Is(err, errNoPrimary) {
		return nil, status.FromContextError(err).Err()
	}
	if out == nil || out.State == flow.StateOK || out.State == flow.StatePartial {
		return &otlpgrpc.Frame{}, nil // an empty PostSpansResponse
	}
	return nil, grpcError(out)
}

// serveUDP reads Jaeger agent datagrams (emitBatch, compact or binary
// Thrift). UDP has no answer, so nothing waits for the primary. In the
// ingestor role, the datagrams wait for their commit in the background and
// share it; serveUDP returns after the last one.
func (r *Receivers) serveUDP(kind string, conn net.PacketConn, compact bool) {
	sem := make(chan struct{}, maxWaiting)
	var wg sync.WaitGroup
	defer wg.Wait()
	transport := map[bool]string{true: "jaeger-udp-compact", false: "jaeger-udp-binary"}[compact]
	buf := make([]byte, 65536)
	for {
		n, addr, err := conn.ReadFrom(buf)
		if err != nil {
			if !errors.Is(err, net.ErrClosed) {
				slog.Error("receiver stopped", "kind", kind, "err", err)
				r.setErr(kind, err)
			}
			return
		}
		if !r.boundary.Active() {
			r.datagram(transport, buf[:n], addr, compact)
			continue
		}
		b := bytes.Clone(buf[:n]) // the next read uses buf again
		sem <- struct{}{}
		wg.Go(func() {
			defer func() { <-sem }()
			r.datagram(transport, b, addr, compact)
		})
	}
}

// datagram handles one Jaeger agent datagram. A panic is logged: it must
// not stop the proxy.
func (r *Receivers) datagram(transport string, b []byte, addr net.Addr, compact bool) {
	defer logPanic("a Jaeger datagram", addr)
	msg, err := bridge.JaegerAgent(b, compact)
	if err != nil {
		r.p.Rejected(model.Traces, transport, stats.ReasonDecode)
		slog.Debug("bad Jaeger agent datagram", "from", addr, "err", err)
		return
	}
	enc := map[bool]string{true: ingest.EncodingThriftCompact, false: ingest.EncodingThriftBinary}[compact]
	meta := pipeline.Meta{Transport: transport, Peer: addr.String(), Size: len(b)}
	in := &intake{sig: model.Traces, msg: msg, meta: meta}
	in.ev = ingest.Event{Protocol: ingest.ProtocolJaeger, Transport: ingest.TransportUDP, Encoding: enc}
	if r.boundary.KeepsRaw() {
		in.ev.Raw = &ingest.Raw{Data: b, Boundary: ingest.BoundaryUDPDatagram}
	}
	// UDP has no answer: a datagram that the boundary refuses is lost. The
	// boundary counts it (protocol jaeger_udp) and logs it.
	_, _ = r.ingest(context.Background(), in)
}

func (r *Receivers) setErr(kind string, err error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.ls[kind].err = err.Error()
	r.ls[kind].running = false
}

func (r *Receivers) startUDP(kind, listen string) (stop func(context.Context) error, addr string, err error) {
	conn, err := (&net.ListenConfig{}).ListenPacket(context.Background(), "udp", listen)
	if err != nil {
		return nil, "", err
	}
	done := make(chan struct{})
	go func() { defer close(done); r.serveUDP(kind, conn, kind == JaegerCompact) }()
	return func(ctx context.Context) error {
		err := conn.Close()
		select {
		case <-done:
		case <-ctx.Done():
		}
		return err
	}, conn.LocalAddr().String(), nil
}
