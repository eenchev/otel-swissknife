# Forwarding, fan-out and load balancing

This document is part of the [OTEL swissknife design](DESIGN.md). The section numbers agree with the design index. The mark **[guess]** shows an assumption that is not yet confirmed.

### 2.3 Fan-out forwarding

Configuration of one destination:

```yaml
destinations:
  - name: prod-collector
    endpoint: collector.prod:4317
    protocol: grpc          # grpc | http/protobuf | http/json
    signals: [traces, metrics, logs]
    tls: { insecure: false, ca_file: "", cert_file: "", key_file: "", insecure_skip_verify: false }
    headers: { "x-api-key": "${env:API_KEY}" }
    forward_headers: [authorization]   # copy these inbound headers through
    compression: gzip
    timeout: 10s
    queue: { size: 1000, on_full: drop }   # drop | block
    retry: { enabled: true, initial: 500ms, max: 30s, max_elapsed: 2m }
```

- **Byte-exact forwarding**: The proxy sends the original request body as it received it. When possible, it uses the same compression. The proxy encodes the request again only when the protocol out is different from the protocol in (gRPC in and HTTP out, or protobuf in and JSON out). It does this one time.
- Each destination has its own queue and workers. Thus a slow or stopped backend has no effect on the other destinations.
- The proxy does a retry for codes that permit a retry: gRPC `UNAVAILABLE`, `RESOURCE_EXHAUSTED` with `RetryInfo`, and HTTP 429, 502, 503 and 504. It obeys `Retry-After`.
- Answer policy for the client (decided: transparent by default, thus the client sees the answer of the backend):
  - `passthrough` (default): The proxy waits for the **primary** destination (`primary: true`, or the only or first destination). It gives the exact answer to the client: success, partial success (`rejected_*` count and message), gRPC status or HTTP code, and `Retry-After`.
    - You can set the retry of the primary for each destination (decided). With `primary_retry: client` (default), the proxy gives the answer of the backend directly to the client, and the exporter of the client does the retries. Thus each attempt and each error is visible, and there is no duplicate data.
    - With `primary_retry: proxy`, the proxy does the retries in the deadline of the client (the gRPC deadline, or a configured time, default 5 s). Then it gives the last answer to the client. The UI shows each attempt of the proxy in the request record. Caution: in this mode, a client timeout can cause duplicate data.
    - The other destinations get their copies in the background, with their own queue and retries.
  - `async`: The proxy answers when the request is in the queue of all destinations. Use this mode when the proxy must never add latency.
  - When the primary has a timeout, the client gets `UNAVAILABLE` or 503, and the request record shows this.
- **Black hole destination (decided)**: This is a built-in destination type. It sends no data and always answers OK (gRPC `OK` or HTTP 200 with an empty export answer, with no partial success).
  ```yaml
  destinations:
    - name: blackhole
      type: blackhole        # no endpoint, protocol, TLS or queue settings
      primary: true
      signals: [traces, metrics, logs]
  ```
  - It can be the primary. Then exporters always get OK. Use this to test or debug an exporter without a backend, or to drain a flow. It can also be a mirror. Then it has no effect, and the proxy only counts the data.
  - The data goes through stats, request records and capture, as for all other destinations. Thus all data is visible in the UI. Its stats show the accepted items and zero latency.
  - You can add it, remove it or make it the primary in the UI (6a). You can select it as the target for resend and the Composer (3b, 3c).
  - When no destination is configured, the proxy operates as with one black hole primary. The UI shows "black hole (implicit)".

#### Load balancing (decided; the behavior is a copy of the `loadbalancing` exporter of the Collector **[assumption]**)

A destination can have more than one endpoint. The proxy divides the requests between the endpoints. When necessary, it sends related data to the same backend instance. For example, a tail sampling collector must see the full trace.

```yaml
destinations:
  - name: tail-samplers
    protocol: grpc
    loadbalancing:
      resolver:
        static: { endpoints: [sampler-0:4317, sampler-1:4317, sampler-2:4317] }
        # or dns: { hostname: samplers-headless.observability.svc, port: 4317, interval: 5s }
        # or k8s: { service: samplers.observability, ports: [4317] }   # [later, needs k8s API access]
      routing_key: traceID     # traceID | service | resource | metric | streamID | roundrobin
```

- **Resolvers**: `static` is a list. `dns` resolves the A and AAAA records again at an interval, for example for a Kubernetes headless Service. A `k8s` endpoint watch is for a later version.
- **Routing keys**:
  - `traceID` (default for traces, and for logs that have a trace ID): All spans of a trace go to the same endpoint.
  - `service`: The key is `service.name`, for all signals.
  - `resource`: The key is a hash of all resource attributes.
  - `metric`: The key is the metric name.
  - `streamID`: The key is the metric name, the resource and the data point attributes. This keeps a series on one backend. Cumulative-to-delta and similar functions need this.
  - `roundrobin`: Full requests go to the endpoints in turn. The proxy does not split them.
- **Consistent hashing** (a hash ring with virtual nodes): When you add or remove an endpoint, only a small part of the keys move.
- **Splitting**: With a key other than `roundrobin`, the proxy can split one request into one sub-request for each endpoint. The proxy encodes split requests again. Byte-exact forwarding applies only to requests that are not split. When all items go to one endpoint, the proxy sends the original bytes. Splitting runs on the goroutine of the request, uses little memory allocation, and has benchmarks.
- **Health**: When an endpoint fails many times, the proxy removes it for a back-off period. Its keys move to the next member of the ring. When a probe is successful, the endpoint comes back. Each endpoint has its own queue, retries and stats. The UI shows them below the destination.
- **As primary**: The answer to the client is the combined result of the sub-requests. It is success if all sub-requests are successful. If not, it is the worst status, with a partial-success count that is the sum of the rejected items. The request record shows the answer of each endpoint.
- **Runtime**: You can change the endpoints and the routing key in the UI, as for all destination settings (6a).
- Stats for each destination: sent, failed, retried, dropped, queue depth, latency histogram, last error.
