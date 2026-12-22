# Protocol bridges

The OTLP receivers also accept other protocols:

- On the HTTP port (4318 by default): Zipkin, Jaeger Thrift and Prometheus remote write.
- On the gRPC port (4317): the gRPC collector API of Jaeger.
- On the two UDP ports of the Jaeger agent, when you give them an address.

The proxy changes these protocols to OTLP. Thus the proxy counts, checks, captures and forwards them as OTLP requests. The bridges are always on. The signal pages show them with their own transport name: `zipkin`, `jaeger`, `jaeger-grpc`, `jaeger-udp-compact`, `jaeger-udp-binary` or `prometheus`.

| Protocol | Path | Content | Answer | Client setting |
|---|---|---|---|---|
| Zipkin v2 | `POST /api/v2/spans` | JSON span list (gzip is permitted) | 202 | `http://<proxy>:4318/api/v2/spans` |
| Jaeger | `POST /api/traces` | Thrift binary `jaeger.Batch`, as the HTTP sender of Jaeger clients sends it | 202 | `http://<proxy>:4318/api/traces` |
| Jaeger gRPC | `jaeger.api_v2.CollectorService/PostSpans` on the OTLP/gRPC port | protobuf `PostSpansRequest` | OK | `<proxy>:4317` (in place of port 14250 of the collector) |
| Jaeger agent, compact | UDP, `receivers.jaeger_compact.listen` (for example `:6831`) | Thrift compact `emitBatch` | none (UDP) | `<proxy>:6831` |
| Jaeger agent, binary | UDP, `receivers.jaeger_binary.listen` (for example `:6832`) | Thrift binary `emitBatch` | none (UDP) | `<proxy>:6832` |
| Prometheus remote write 1.0 and 2.0 | `POST /api/v1/write` | snappy-compressed `WriteRequest` | 204 | `remote_write: [{url: http://<proxy>:4318/api/v1/write}]` |

In primary answer mode, when the primary fails, the client gets an HTTP error with the status of the backend, as for OTLP/HTTP. For Jaeger gRPC, the client gets a gRPC status. UDP has no answer. Thus agent datagrams never wait for the primary.

The UDP receivers are off by default. Turn them on in the configuration file, then reload it. On the **Pipeline** page (**Receivers** stage), you can then stop and start them:

```yaml
receivers:
  jaeger_compact: {listen: "0.0.0.0:6831"}
  jaeger_binary: {listen: "0.0.0.0:6832"}
```

For a full config, see [examples/protocol-bridges](../examples/protocol-bridges/config.yaml).

In the Helm chart, set `jaeger.enabled: true`. The chart then opens the two UDP ports on the pod and on the Service, and sets the listen addresses.

## Data mapping

**Zipkin:** Each `localEndpoint.serviceName` becomes a resource. The mapping is:
- IDs: The proxy adds zeros to the left of 64-bit trace IDs to make 128 bits.
- `kind` becomes the span kind.
- The `error` tag sets an error status. The value of the tag becomes the message.
- Other tags become string attributes.
- Annotations become span events.
- `remoteEndpoint` becomes `peer.service`, `network.peer.address` and `network.peer.port`.

**Jaeger** (Thrift and gRPC): The service name and the tags of the process become the resource. The mapping is:
- IDs: The proxy joins the high and low halves of the trace ID into one 128-bit ID.
- The parent is the `parentSpanId`, or the first `CHILD_OF` reference.
- `FOLLOWS_FROM` references become links.
- The `span.kind` and `error` tags set the kind and the status.
- Logs become events. The name of the event is the value of the `event` field or the `message` field.

**Prometheus:** `job` becomes `service.name`, and `instance` becomes `service.instance.id`. Each sample becomes a data point. The other labels become attributes. Series with a name that ends in `_total` become cumulative monotonic sums. The other series become gauges. Classic histogram and summary series (`_bucket`, `_sum`, `_count`) arrive as separate series. Native histograms become exponential histograms. Native histograms with custom buckets (schema -53) become histograms with explicit bounds. A staleness marker becomes a data point without a value, with the flag "no recorded value". Exemplars stay on the last data point of their series. The `trace_id` and `span_id` exemplar labels become the trace context of the exemplar.

**Prometheus remote write 2.0:** The proxy reads the request as 2.0 when the `Content-Type` has `proto=io.prometheus.write.v2.Request`. If not, it reads the request as 1.0. For 2.0, the metadata type sets the metric kind: a counter becomes a cumulative monotonic sum. The metadata help and unit become the description and the unit of the metric. The answer has the `X-Prometheus-Remote-Write-Samples-Written`, `-Histograms-Written` and `-Exemplars-Written` headers. To send 2.0, set `protobuf_message: io.prometheus.write.v2.Request` in the `remote_write` block of Prometheus.

The `emitZipkinBatch` call of the agent is not supported. Current Jaeger and Zipkin collectors accept OTLP directly. Thus these bridges are mainly for older clients.

## Distributed ingestion

Each bridge is an adapter of the common ingestion boundary. In the `ingestor` role of the [distributed ingestion](ingest.md), a bridge request is written to the shared storage before the proxy accepts it, with its original body and the converted OTLP data. No bridge goes around the boundary. The Jaeger agent UDP ports have no answer: a datagram that the proxy cannot write is lost, logged and counted (`protocol="jaeger_udp"`).
