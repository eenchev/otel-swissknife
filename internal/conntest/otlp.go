package conntest

import (
	"context"
	"fmt"
	"time"

	"google.golang.org/grpc/codes"

	"github.com/eenchev/otel-swissknife/internal/config"
	"github.com/eenchev/otel-swissknife/internal/flow"
	"github.com/eenchev/otel-swissknife/internal/forwarder"
	"github.com/eenchev/otel-swissknife/internal/model"
)

func testOTLP(ctx context.Context, cfg config.Destination) []Step {
	tg, err := otlpTarget(cfg)
	if err != nil {
		return []Step{{
			Name: "dns", Target: cfg.Endpoint, Status: Fail, Detail: err.Error(), Hint: "The endpoint is not a valid URL.",
		}}
	}
	steps, ok := network(ctx, tg.addr)
	if !ok {
		return steps
	}
	alpn := []string{"h2", "http/1.1"}
	if cfg.Protocol == config.ProtocolGRPC || cfg.Protocol == config.TypeArrow {
		alpn = []string{"h2"}
	}
	st := tlsStep(ctx, tg, cfg.TLS, alpn)
	steps = append(steps, st)
	if st.Status == Fail {
		return steps
	}
	return append(steps, otlpStep(ctx, cfg))
}

// otlpStep sends an empty export request with the destination's headers.
func otlpStep(ctx context.Context, cfg config.Destination) Step {
	sig := model.Traces
	if len(cfg.Signals) > 0 {
		sig = cfg.Signals[0]
	}
	t0 := time.Now()
	out := forwarder.Probe(ctx, cfg, sig)
	s := Step{Name: "otlp", Target: cfg.Endpoint, Ms: since(t0)}
	if out.State == flow.StateOK || out.State == flow.StatePartial {
		s.Status = OK
		s.Detail = fmt.Sprintf("The backend accepted an empty %s export over %s:"+
			" the protocol, the path and the credentials work.", sig, cfg.Protocol)
		return s
	}
	s.Status, s.Detail = Fail, describe(out)
	s.Hint = answerHint(out, sig)
	if s.Hint == "" {
		s.Hint = Explain(out.Error)
	}
	return s
}

func describe(o forwarder.Outcome) string {
	switch {
	case o.HTTPStatus > 0:
		return fmt.Sprintf("HTTP %d: %s", o.HTTPStatus, o.ErrorMessage)
	case o.GRPCCode > 0:
		return fmt.Sprintf("gRPC %s: %s", grpcCode(o.GRPCCode), o.ErrorMessage)
	}
	return o.Error
}

// answerHint explains the backend's answer: an HTTP status or gRPC code.
func answerHint(o forwarder.Outcome, sig model.Signal) string {
	code := grpcCode(o.GRPCCode)
	switch {
	case o.HTTPStatus == 401 || code == codes.Unauthenticated:
		return "The backend did not accept the credentials. Check the authorization or API-key header in headers" +
			" (or forward_headers), its name, and its value, for example \"Bearer <token>\"."
	case o.HTTPStatus == 403 || code == codes.PermissionDenied:
		return "The credentials are valid, but they do not give access. Check the scope or the tenant of the token."
	case o.HTTPStatus == 404 || o.HTTPStatus == 405:
		return fmt.Sprintf("The path does not exist. OTLP/HTTP sends to <endpoint>/v1/%s;"+
			" check the base path of the endpoint, or if this port is OTLP/gRPC (usually 4317).", sig)
	case o.HTTPStatus == 415:
		return "The backend does not accept this content type. Try the other protocol: http/protobuf or http/json."
	case o.HTTPStatus == 429 || code == codes.ResourceExhausted:
		return "The backend limits the rate. The connection and the credentials work."
	case code == codes.Unimplemented:
		return fmt.Sprintf("The server does not have the OTLP %s service. The port can be wrong (OTLP/gRPC is usually 4317),"+
			" or the backend does not take %s.", sig, sig)
	case o.HTTPStatus >= 500 || code == codes.Unavailable || code == codes.Internal:
		return "The backend has a problem or is not ready. Look at the logs of the backend."
	}
	return ""
}

// grpcCode is o.GRPCCode as a code; OK for none (-1).
func grpcCode(c int) codes.Code {
	if c < 0 || c > int(codes.Unauthenticated) {
		return codes.OK
	}
	return codes.Code(c)
}
