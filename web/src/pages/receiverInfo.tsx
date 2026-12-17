// The titles of the receivers and the paths of the OTLP/HTTP receiver.
import type { JSX } from "preact";

export function HTTPPaths(): JSX.Element {
  return (
    <div class="hint" style={{ marginTop: "8px" }}>
      Paths: /v1/traces, /v1/metrics, /v1/logs, /v1development/profiles · protobuf or JSON · gzip
      <br />
      Bridges to OTLP: Zipkin v2 JSON /api/v2/spans · Jaeger Thrift /api/traces · Prometheus remote
      write /api/v1/write
    </div>
  );
}

export const RECEIVERS: Record<string, { title: string; placeholder: string }> = {
  grpc: { title: "OTLP/gRPC receiver (also Jaeger gRPC)", placeholder: "0.0.0.0:4317" },
  http: { title: "OTLP/HTTP receiver", placeholder: "0.0.0.0:4318" },
  arrow: { title: "OTel Arrow receiver (also OTLP/gRPC)", placeholder: "0.0.0.0:4319" },
  jaeger_compact: { title: "Jaeger agent UDP, compact Thrift", placeholder: "0.0.0.0:6831" },
  jaeger_binary: { title: "Jaeger agent UDP, binary Thrift", placeholder: "0.0.0.0:6832" },
};
