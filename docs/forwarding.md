# Forwarding, fan-out and load balancing

Part of the [OTEL swissknife design](DESIGN.md). Section numbers match the design index; **[guess]** marks assumptions still to confirm.

### 2.3 Fan-out forwarding

Each destination:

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

- **Byte-exact forwarding**: the original request body is sent as received (same compression where possible). Only when the outbound protocol differs from the inbound one (gRPC in, HTTP out, or protobuf in, JSON out) is it re-encoded, once.
- Independent queue + worker(s) per destination, so a slow or dead backend never affects others.
- Retry on retryable codes (gRPC `UNAVAILABLE`, `RESOURCE_EXHAUSTED` with `RetryInfo`, HTTP 429/502/503/504, honour `Retry-After`).
- Response policy to the inbound client (decided: transparent by default, so the client sees what the backend says):
  - `passthrough` (default): the proxy waits for the **primary** destination (`primary: true`, or the only/first one) and returns its exact answer to the client: success, partial success (`rejected_*` count + message), gRPC status / HTTP code, `Retry-After`. Retries for the primary are configurable per destination (decided): `primary_retry: client` (default) passes the backend's answer straight back and leaves retrying to the client's exporter, so every attempt and error is visible and nothing is duplicated. `primary_retry: proxy` makes the proxy retry within the client's deadline (gRPC deadline or a configured budget, default 5 s) and return the final answer; the UI shows each proxy attempt in the request record, and the docs warn that client timeouts can then cause duplicates. Other destinations are fire-and-forget with their own queue and retries.
  - `async`: ack once enqueued for all destinations. For when the tool must never add latency.
  - When the primary times out the client gets `UNAVAILABLE` / 503 and the request record says so.
- **Black hole destination (decided)**: a built-in destination type that sends nothing anywhere and always answers OK (gRPC `OK` / HTTP 200 with an empty export response, no partial success).
  ```yaml
  destinations:
    - name: blackhole
      type: blackhole        # no endpoint, protocol, TLS or queue settings
      primary: true
      signals: [traces, metrics, logs]
  ```
  - Can be primary (exporters always get OK, useful to test or debug an exporter with no backend, or to drain a flow) or a mirror (no effect, only counted).
  - Data still goes through stats, request records and capture like any other destination, so everything stays visible in the UI; its stats show accepted items and zero latency.
  - Can be added, removed or made primary from the UI (6a), and picked as the target for resend and Composer (3b, 3c).
  - Zero configured destinations behaves the same as a single black hole primary, and the UI shows it as "black hole (implicit)".

#### Load balancing (decided; behaviour modelled on the Collector's `loadbalancing` exporter **[assumption]**)

A destination can have several endpoints instead of one. The proxy spreads requests across them, keeping related data on the same backend instance when needed (e.g. for tail sampling collectors that must see a whole trace).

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

- **Resolvers**: `static` list; `dns` (re-resolves A/AAAA records periodically, e.g. a Kubernetes headless Service); `k8s` endpoint watch as a later addition.
- **Routing keys**:
  - `traceID` (default for traces, and for logs that carry a trace id): all spans of a trace go to the same endpoint.
  - `service`: by `service.name`, for all signals.
  - `resource`: by hash of all resource attributes.
  - `metric`: by metric name; `streamID`: by metric name + resource + data point attributes (keeps a series on one backend, needed for cumulative-to-delta and similar).
  - `roundrobin`: whole requests alternate across endpoints, no splitting.
- **Consistent hashing** (hash ring with virtual nodes) so that when endpoints are added or removed only a small share of keys move.
- **Splitting**: with a key other than `roundrobin`, one inbound request may be split into one sub-request per endpoint. Split requests are re-encoded (byte-exact forwarding only holds for unsplit requests); when all items map to one endpoint the original bytes are still sent. Splitting runs on the request's goroutine, is allocation-conscious, and is covered by benchmarks.
- **Health**: an endpoint that fails repeatedly is ejected for a back-off period and its keys move to the next ring member; it rejoins when a probe succeeds. Each endpoint has its own queue, retries and stats, shown under the destination in the UI.
- **As primary**: the client's answer is the combined result of the sub-requests: success if all succeed, otherwise the worst status, with a partial-success count summing the rejected items. The request record shows each endpoint's answer separately.
- **Runtime**: endpoints and routing key can be changed from the UI like any destination setting (6a).
- Per-destination stats: sent, failed, retried, dropped, queue depth, latency histogram, last error.
