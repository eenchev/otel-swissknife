package e2e

import (
	"context"
	"encoding/binary"
	"net"
	"strings"
	"testing"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/protobuf/encoding/protowire"

	"github.com/eenchev/otel-swissknife/internal/config"
	"github.com/eenchev/otel-swissknife/internal/model"
	"github.com/eenchev/otel-swissknife/internal/otlpgrpc"
	"github.com/eenchev/otel-swissknife/internal/receiver"
)

func pbBytes(b []byte, n protowire.Number, v []byte) []byte {
	return protowire.AppendBytes(protowire.AppendTag(b, n, protowire.BytesType), v)
}

// Jaeger's gRPC PostSpans is served on the OTLP/gRPC port.
func TestJaegerGRPC(t *testing.T) {
	backend := start(t, "async")
	proxy := start(t, "primary", grpcDest("main", backend.grpcAddr))
	span := pbBytes(nil, 1, make([]byte, 16))
	span = pbBytes(span, 2, []byte{0, 0, 0, 0, 0, 0, 0, 1})
	span = pbBytes(span, 3, []byte("GET /"))
	batch := pbBytes(pbBytes(nil, 1, span), 2, pbBytes(nil, 1, []byte("web")))
	conn, err := grpc.NewClient(proxy.grpcAddr, grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	err = conn.Invoke(ctx, "/jaeger.api_v2.CollectorService/PostSpans",
		&otlpgrpc.Frame{Data: pbBytes(nil, 1, batch)}, &otlpgrpc.Frame{}, grpc.ForceCodec(otlpgrpc.Codec{}))
	if err != nil {
		t.Fatalf("PostSpans: %v", err)
	}
	eventually(t, "backend got the span", func() bool { return backend.p.Stats.Get(model.Traces).Summary().Items == 1 })
	if req := proxy.p.Requests[model.Traces].Recent(1)[0]; !strings.HasPrefix(req.UserAgent, "grpc-go/") {
		t.Errorf("user agent %q", req.UserAgent)
	}
}

func TestJaegerAgentUDP(t *testing.T) {
	backend := start(t, "async")
	proxy := start(t, "async", grpcDest("main", backend.grpcAddr))
	if err := proxy.recv.Apply(receiver.JaegerBinary, config.Listener{Listen: "127.0.0.1:0"}); err != nil {
		t.Fatal(err)
	}
	var addr string
	for _, s := range proxy.recv.Status() {
		if s.Kind == receiver.JaegerBinary {
			addr = s.Address
		}
	}
	// emitBatch(Batch{process{"svc"}, spans[{traceIdLow 1, spanId 2, "op"}]}) in strict binary Thrift.
	be := binary.BigEndian
	str := func(b []byte, s string) []byte { return append(be.AppendUint32(b, uint32(len(s))), s...) }
	field := func(b []byte, typ byte, id uint16) []byte { return be.AppendUint16(append(b, typ), id) }
	d := str(be.AppendUint32(nil, 0x80010004), "emitBatch")
	d = be.AppendUint32(d, 1)
	d = field(d, 12, 1)                                      // args.batch
	d = append(str(field(field(d, 12, 1), 11, 1), "svc"), 0) // process
	d = be.AppendUint32(append(field(d, 15, 2), 12), 1)      // spans: 1 struct
	d = be.AppendUint64(field(d, 10, 1), 1)
	d = be.AppendUint64(field(d, 10, 3), 2)
	d = append(str(field(d, 11, 5), "op"), 0, 0, 0) // end span, batch, args
	c, err := net.Dial("udp", addr)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if _, err := c.Write(d); err != nil {
		t.Fatal(err)
	}
	eventually(t, "backend got the span", func() bool { return backend.p.Stats.Get(model.Traces).Summary().Items == 1 })
	eventually(t, "counted by transport", func() bool {
		return proxy.p.Stats.Get(model.Traces).Detail(1).ByTransport["jaeger-udp-binary"] == 1
	})
}
