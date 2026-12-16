# Protocol bridges

The OTLP/HTTP receiver (port 4318 by default) also accepts three other protocols on the same port. It converts them to OTLP, so they are counted, checked, captured and forwarded like any OTLP request. They are always on. The signal pages show them under their own transport name: `zipkin`, `jaeger` or `prometheus`.

| Protocol | Path | Content | Answer | Point the client at |
|---|---|---|---|---|
| Zipkin v2 | `POST /api/v2/spans` | JSON span list (gzip allowed) | 202 | `http://<proxy>:4318/api/v2/spans` |
| Jaeger | `POST /api/traces` | Thrift binary `jaeger.Batch`, as Jaeger clients' HTTP sender posts it | 202 | `http://<proxy>:4318/api/traces` |
| Prometheus remote write 1.0 | `POST /api/v1/write` | snappy-compressed `WriteRequest` | 204 | `remote_write: [{url: http://<proxy>:4318/api/v1/write}]` |

In primary response mode, a failed primary answer is passed back as an HTTP error with the backend's status, just as for OTLP/HTTP.

## How the data is mapped

**Zipkin:** each `localEndpoint.serviceName` becomes a resource. The mapping is:
- ids: 64-bit trace ids are left-padded to 128 bits
- `kind` becomes the span kind
- the `error` tag sets an error status, with the tag's value as the message
- other tags become string attributes
- annotations become span events
- `remoteEndpoint` becomes `peer.service`, `network.peer.address` and `network.peer.port`

**Jaeger:** the process's service name and tags become the resource. The mapping is:
- ids: the high and low halves of the trace id are joined into one 128-bit id
- the parent is the `parentSpanId`, or the first `CHILD_OF` reference
- `FOLLOWS_FROM` references become links
- the `span.kind` and `error` tags set the kind and status
- logs become events, named by their `event` or `message` field

**Prometheus:** `job` becomes `service.name` and `instance` becomes `service.instance.id`. Each sample becomes a data point with the other labels as attributes. Series whose name ends in `_total` become cumulative monotonic sums, and the rest become gauges. Histogram and summary series (`_bucket`, `_sum`, `_count`) arrive as separate series, and native histograms and remote write 2.0 are not supported.

Jaeger's gRPC and UDP agent protocols are not supported. Current Jaeger and Zipkin collectors accept OTLP directly, so these bridges are mainly for older clients.
