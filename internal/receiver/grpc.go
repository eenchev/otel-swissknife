package receiver

import (
	"context"
	"errors"
	"log/slog"
	"runtime/debug"
	"strings"

	"google.golang.org/genproto/googleapis/rpc/errdetails"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/peer"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/durationpb"

	_ "github.com/eenchev/otel-swissknife/internal/compression" // accept gzip, zstd and snappy
	"github.com/eenchev/otel-swissknife/internal/flow"
	"github.com/eenchev/otel-swissknife/internal/forwarder"
	"github.com/eenchev/otel-swissknife/internal/ingest"
	"github.com/eenchev/otel-swissknife/internal/model"
	"github.com/eenchev/otel-swissknife/internal/otlpgrpc"
	"github.com/eenchev/otel-swissknife/internal/pipeline"
	"github.com/eenchev/otel-swissknife/internal/stats"
)

func (r *Receivers) serviceDesc(sig model.Signal) *grpc.ServiceDesc {
	method := "/" + otlpgrpc.ServiceName(sig) + "/Export"
	return &grpc.ServiceDesc{
		ServiceName: otlpgrpc.ServiceName(sig),
		HandlerType: (*any)(nil),
		Methods: []grpc.MethodDesc{{
			MethodName: "Export",
			Handler: safeUnary(method, func(ctx context.Context, dec func(any) error) (any, error) {
				return r.grpcExport(ctx, sig, dec)
			}),
		}},
	}
}

// unaryHandler is the handler of a gRPC method.
type unaryHandler = func(any, context.Context, func(any) error, grpc.UnaryServerInterceptor) (any, error)

// safeUnary makes the gRPC handler of the method fullMethod. It runs the
// server interceptors (the token check) first: a hand-written handler
// must call them itself. It turns a panic into an Internal error, as
// net/http does for an HTTP request: gRPC does not recover a panic, and
// one bad request would stop the proxy.
func safeUnary(fullMethod string, h func(context.Context, func(any) error) (any, error)) unaryHandler {
	return func(srv any, ctx context.Context, dec func(any) error, ic grpc.UnaryServerInterceptor) (out any, err error) {
		defer func() {
			if p := recover(); p != nil {
				err = panicErr(p)
			}
		}()
		if ic == nil {
			return h(ctx, dec)
		}
		// The request is decoded in h, after the interceptors.
		info := &grpc.UnaryServerInfo{Server: srv, FullMethod: fullMethod}
		return ic(ctx, nil, info, func(ctx context.Context, _ any) (any, error) { return h(ctx, dec) })
	}
}

// recoverStream is the stream interceptor that turns a panic into an
// Internal error.
func recoverStream(srv any, ss grpc.ServerStream, _ *grpc.StreamServerInfo, h grpc.StreamHandler) (err error) {
	defer func() {
		if p := recover(); p != nil {
			err = panicErr(p)
		}
	}()
	return h(srv, ss)
}

// panicErr logs a panic with its stack and returns the error for the
// client.
func panicErr(p any) error {
	slog.Error("receiver: panic in a request", "panic", p, "stack", string(debug.Stack()))
	return status.Error(codes.Internal, "internal error")
}

// logPanic logs a panic with its stack. Defer it in the loops that read
// messages (UDP, Kafka).
func logPanic(what string, from any) {
	if p := recover(); p != nil {
		slog.Error("receiver: panic in "+what, "from", from, "panic", p, "stack", string(debug.Stack()))
	}
}

func (r *Receivers) grpcExport(ctx context.Context, sig model.Signal, dec func(any) error) (any, error) {
	frame := &otlpgrpc.Frame{}
	if err := dec(frame); err != nil {
		r.p.Rejected(sig, "grpc", decodeReason(err))
		return nil, err
	}
	msg := model.NewRequest(sig)
	if err := model.Unmarshal(frame.Data, msg); err != nil {
		r.p.Rejected(sig, "grpc", stats.ReasonDecode)
		return nil, status.Errorf(codes.InvalidArgument, "decode %s: %v", sig, err)
	}
	in := &intake{sig: sig, msg: msg, raw: frame.Data, meta: grpcMeta(ctx, "grpc", len(frame.Data))}
	in.ev = ingest.Event{
		Protocol: ingest.ProtocolOTLP, Transport: ingest.TransportGRPC, Encoding: ingest.EncodingProtobuf,
		Raw: grpcRaw(frame.Data, in.meta.Headers),
	}
	return r.handleGRPC(ctx, in)
}

// grpcRaw is the raw payload of a gRPC message: the bytes after gRPC
// removed its framing and compression.
func grpcRaw(data []byte, md map[string][]string) *ingest.Raw {
	raw := &ingest.Raw{Data: data, ContentType: "application/grpc", Decoded: true, Boundary: ingest.BoundaryGRPCMessage}
	if ce := md["grpc-encoding"]; len(ce) > 0 {
		raw.ContentEncoding = ce[0]
	}
	if ct := md["content-type"]; len(ct) > 0 {
		raw.ContentType = ct[0]
	}
	return raw
}

// grpcMeta reads the peer and the metadata of a gRPC request.
func grpcMeta(ctx context.Context, transport string, size int) pipeline.Meta {
	meta := pipeline.Meta{Transport: transport, Size: size}
	if p, ok := peer.FromContext(ctx); ok {
		meta.Peer = p.Addr.String()
	}
	if md, ok := metadata.FromIncomingContext(ctx); ok {
		meta.Headers = map[string][]string{}
		for k, v := range md {
			meta.Headers[strings.ToLower(k)] = v
		}
		if ua := md.Get("user-agent"); len(ua) > 0 {
			meta.UserAgent = ua[0]
		}
	}
	return meta
}

// handleGRPC sends a decoded request through the ingestion boundary into
// the pipeline and returns the answer of the primary destination.
func (r *Receivers) handleGRPC(ctx context.Context, in *intake) (proto.Message, error) {
	marker, marked := in.meta.Headers[forwarder.MarkerHeader]
	in.meta.NoCapture = marked
	in.meta.SelfTelemetry = marked && len(marker) > 0 && marker[0] == "self"
	reply, err := r.ingest(ctx, in)
	if err != nil {
		return nil, ingestError(err)
	}
	out, err := wait(ctx, reply)
	if err != nil && !errors.Is(err, errNoPrimary) {
		return nil, status.FromContextError(err).Err()
	}
	if out == nil || out.State == flow.StateOK || out.State == flow.StatePartial {
		return newResponse(in.sig, out), nil
	}
	return nil, grpcError(out)
}

// grpcError turns a failed primary outcome into the status the client
// gets: the backend's own code for gRPC backends, mapped for HTTP ones.
// The backend's retry delay goes to the client as RetryInfo.
func grpcError(o *forwarder.Outcome) error {
	code, msg := grpcStatus(o)
	st := status.New(code, msg)
	if o.RetryAfter > 0 {
		if d, err := st.WithDetails(&errdetails.RetryInfo{RetryDelay: durationpb.New(o.RetryAfter)}); err == nil {
			st = d
		}
	}
	return st.Err()
}

func grpcStatus(o *forwarder.Outcome) (code codes.Code, msg string) {
	if o.GRPCCode > 0 {
		return grpcCode(o.GRPCCode), o.ErrorMessage
	}
	code = codes.Unavailable // network errors, dropped requests
	switch o.HTTPStatus {
	case 0:
	case 400:
		code = codes.InvalidArgument
	case 401:
		code = codes.Unauthenticated
	case 403:
		code = codes.PermissionDenied
	case 404:
		code = codes.Unimplemented
	case 413:
		code = codes.InvalidArgument
	case 429:
		code = codes.ResourceExhausted
	case 502, 503, 504:
		code = codes.Unavailable
	default:
		code = codes.Unknown
	}
	msg = o.ErrorMessage
	if msg == "" {
		msg = o.Error
	}
	return code, msg
}
