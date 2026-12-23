# Forwarding, fan-out and load balancing

The proxy sends each received request to all destinations that accept its signal (fan-out).

## Destination

```yaml
destinations:
  - name: prod-collector
    endpoint: collector.prod:4317
    protocol: grpc          # grpc | http/protobuf | http/json
    signals: [traces, metrics, logs]   # empty: traces, metrics and logs (add profiles to send them)
    primary: true
    tls: { insecure: false, ca_file: "", cert_file: "", key_file: "", insecure_skip_verify: false }
    headers: { "x-api-key": "${env:API_KEY}" }
    forward_headers: [authorization]   # copy these inbound headers through
    compression: none       # none (default) | gzip | zstd | snappy
    timeout: 10s
    queue: { size: 1000, workers: 4 }
    retry: { enabled: true, initial_interval: 500ms, max_interval: 30s, max_elapsed_time: 2m }
    batch: { enabled: false, max_items: 8192, max_size: 4MiB, timeout: 500ms }
```

- **Compression and batching**: Both are optional and off by default. See [Compression and batching](batching.md).

- **Byte-exact forwarding**: The proxy sends the protobuf body as it received it. It encodes the request again only when it must: when a transform or a sampling step changed the request, when the protocol out is JSON, or when a load balancer splits the request.
- Each destination has its own queue and workers. Thus a slow or stopped backend has no effect on the other destinations. When the queue is full, the proxy drops the request for that destination and counts it in `dropped_requests`.
- The proxy retries the failures that the OTLP specification permits to retry: gRPC `UNAVAILABLE`, `DEADLINE_EXCEEDED`, `ABORTED`, `CANCELLED`, `OUT_OF_RANGE` and `DATA_LOSS`, and HTTP 429, 502, 503 and 504. It retries gRPC `RESOURCE_EXHAUSTED` only when the answer has a `RetryInfo` delay: without it, the backend cannot accept the request later (for example, the request is too large). It obeys the HTTP `Retry-After` header and the gRPC `RetryInfo` delay. The back-off starts at `initial`, increases to `max`, and stops after `max_elapsed_time`. You can change these times on the destination form in the UI.
- When you stop or change a destination, a retry stops at once. The proxy sends no new request after the stop. Each request in the queue gets the answer `dropped` ("destination stopped"), thus a client does not wait.
- When you do not set `retry.enabled`, the proxy does not retry the primary destination, and it retries the other destinations. The client gets the answer of the primary and does its own retries. Thus each attempt and each error is visible, and there is no duplicate data.
- Health of each destination: `ok`, `failing`, `idle` (nothing sent yet) or `disabled`, with the sent, failed and dropped counts, the retries, the queue depth and the last error. To see the last error, put the pointer on the health badge. See also [destination stats](destination-stats.md) and the [connection test](connection-test.md).

## Answer to the client

`response_mode` sets the answer that the client gets:

- `primary` (default): The proxy waits for the **primary** destination (`primary: true`, or the first destination when no destination has `primary: true`). It gives the answer of the backend to the client: success, partial success (the rejected count and the message), the gRPC status or the HTTP code, and the retry delay. An HTTP client gets the delay as `Retry-After` in whole seconds, rounded up. A gRPC client gets it as `RetryInfo`. The other destinations get their copies in the background.
- `async`: The proxy answers OK when the request is in the queue of all destinations. Use this mode when the proxy must not add latency.

When no destination accepts the signal, the proxy answers OK and forwards nothing.

To change the mode in the UI, use the **Response** switch in the header of the **Destinations** card. The card is on the **Overview** page and on the **Destinations** stage of the **Pipeline** page. Click the ⓘ button to see what each mode does. The change applies at once. To keep it, save the config file.

## Black hole destination

A black hole destination sends no data and always answers OK.

```yaml
destinations:
  - name: blackhole
    type: blackhole        # no endpoint, protocol, TLS or queue settings
    primary: true
    signals: [traces, metrics, logs]
```

- As the primary, it makes exporters always get OK. Use it to test or debug an exporter without a backend, or to drain a flow.
- The data goes through the stats, the request records and the captures, as for all other destinations.
- You can add a black hole destination in the UI. It is the only destination that you can add at runtime. See [config reload and endpoint lock](config-reload.md). You can select it as the target of a resend or of the Composer.

## Load balancing

A destination can have more than one endpoint. The proxy divides the data between the endpoints, as the `loadbalancing` exporter of the Collector does. Related data goes to the same endpoint. For example, a tail sampling Collector must see all spans of a trace.

```yaml
destinations:
  - name: tail-samplers
    protocol: grpc
    load_balance:
      endpoints: [sampler-0:4317, sampler-1:4317, sampler-2:4317]
      # or: dns: samplers-headless.observability.svc:4317
      dns_interval: 30s     # how often the proxy resolves the DNS name again
      routing: trace_id     # trace_id | service | round_robin
```

- **Endpoints**: a static list (`endpoints`), or a DNS name (`dns`, as `host:port`) that the proxy resolves again each `dns_interval`, for example a Kubernetes headless Service.
- **Routing**:
  - `trace_id` (default): All spans of a trace, and the logs with that trace ID, go to the same endpoint. Metrics and items with no trace ID use `service.name`.
  - `service`: The key is `service.name`, for all signals.
  - `round_robin`: Full requests go to the endpoints in turn. The proxy does not split them.
- **Hashing**: The proxy uses rendezvous hashing. When you add or remove an endpoint, only the keys of that endpoint move.
- **Splitting**: With `trace_id` or `service`, the proxy can split one request into one sub-request for each endpoint, and sends them at the same time. When all items go to one endpoint, the proxy sends the original bytes.
- **As primary**: The answer to the client combines the answers of the sub-requests. A failure of one sub-request fails the request. Rejected items make it a partial success.
- **Retries of a split request**: When some sub-requests go through and others fail, a retry of the proxy sends only the items of the failed sub-requests. The endpoints that accepted their items do not get them again. When the client retries (primary without proxy retries), the client sends the full request again: OTLP has no way to tell it which items went through.
- **DNS changes**: When a DNS refresh removes an endpoint, new requests stop to use it at once. The proxy closes the connection after the requests that use it are complete.
- You can change the routing in the UI. The endpoints come only from the configuration file.
