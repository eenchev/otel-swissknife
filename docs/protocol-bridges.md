# Protocol bridges

The OTLP receivers also accept other protocols: on the HTTP port (4318 by default) Zipkin, Jaeger Thrift and Prometheus remote write; on the gRPC port (4317) Jaeger's gRPC collector API; and, when you give them an address, the Jaeger agent's two UDP ports. It converts them to OTLP, so they are counted, checked, captured and forwarded like any OTLP request. They are always on. The signal pages show them under their own transport name: `zipkin`, `jaeger`, `jaeger-grpc`, `jaeger-udp-compact`, `jaeger-udp-binary` or `prometheus`.

| Protocol | Path | Content | Answer | Point the client at |
|---|---|---|---|---|
| Zipkin v2 | `POST /api/v2/spans` | JSON span list (gzip allowed) | 202 | `http://<proxy>:4318/api/v2/spans` |
| Jaeger | `POST /api/traces` | Thrift binary `jaeger.Batch`, as Jaeger clients' HTTP sender posts it | 202 | `http://<proxy>:4318/api/traces` |
| Jaeger gRPC | `jaeger.api_v2.CollectorService/PostSpans` on the OTLP/gRPC port | protobuf `PostSpansRequest` | OK | `<proxy>:4317` (instead of the collector's 14250) |
| Jaeger agent, compact | UDP, `receivers.jaeger_compact.listen` (e.g. `:6831`) | Thrift compact `emitBatch` | none (UDP) | `<proxy>:6831` |
| Jaeger agent, binary | UDP, `receivers.jaeger_binary.listen` (e.g. `:6832`) | Thrift binary `emitBatch` | none (UDP) | `<proxy>:6832` |
| Prometheus remote write 1.0 and 2.0 | `POST /api/v1/write` | snappy-compressed `WriteRequest` | 204 | `remote_write: [{url: http://<proxy>:4318/api/v1/write}]` |

In primary response mode, a failed primary answer is passed back as an HTTP error with the backend's status, just as for OTLP/HTTP, or as a gRPC status for Jaeger gRPC. UDP has no answer, so agent datagrams never wait for the primary.

The UDP receivers are off by default. Turn them on in the config file or under **Receivers & settings**:

```yaml
receivers:
  jaeger_compact: {listen: "0.0.0.0:6831"}
  jaeger_binary: {listen: "0.0.0.0:6832"}
```

## How the data is mapped

**Zipkin:** each `localEndpoint.serviceName` becomes a resource. The mapping is:
- ids: 64-bit trace ids are left-padded to 128 bits
- `kind` becomes the span kind
- the `error` tag sets an error status, with the tag's value as the message
- other tags become string attributes
- annotations become span events
- `remoteEndpoint` becomes `peer.service`, `network.peer.address` and `network.peer.port`

**Jaeger** (Thrift and gRPC alike): the process's service name and tags become the resource. The mapping is:
- ids: the high and low halves of the trace id are joined into one 128-bit id
- the parent is the `parentSpanId`, or the first `CHILD_OF` reference
- `FOLLOWS_FROM` references become links
- the `span.kind` and `error` tags set the kind and status
- logs become events, named by their `event` or `message` field

**Prometheus:** `job` becomes `service.name` and `instance` becomes `service.instance.id`. Each sample becomes a data point with the other labels as attributes. Series whose name ends in `_total` become cumulative monotonic sums, and the rest become gauges. Classic histogram and summary series (`_bucket`, `_sum`, `_count`) arrive as separate series. Native histograms become exponential histograms. Native histograms with custom buckets (schema -53) become histograms with explicit bounds. Exemplars stay on the last data point of their series. The `trace_id` and `span_id` exemplar labels become the trace context of the exemplar.

**Prometheus remote write 2.0:** the proxy reads the request as 2.0 when the `Content-Type` has `proto=io.prometheus.write.v2.Request`. Otherwise it reads the request as 1.0. For 2.0, the metadata type sets the metric kind: a counter becomes a cumulative monotonic sum. The metadata help and unit become the metric description and unit. The answer has the `X-Prometheus-Remote-Write-Samples-Written`, `-Histograms-Written` and `-Exemplars-Written` headers. Set `protobuf_message: io.prometheus.write.v2.Request` in the `remote_write` block of Prometheus to send 2.0.

The agent's `emitZipkinBatch` call is not supported. Current Jaeger and Zipkin collectors accept OTLP directly, so these bridges are mainly for older clients.
