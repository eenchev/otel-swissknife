# Compression and batching

Each destination can compress the requests that it sends, and it can put many requests into one batch. Both are optional, and both are off by default. You can change them in the UI (Destinations > Edit) and with the API and MCP.

## Compression

```yaml
destinations:
  - name: prod-collector
    endpoint: collector.prod:4317
    protocol: grpc
    compression: zstd       # none (default) | gzip | zstd | snappy
```

- `none` or no value: The proxy does not compress the requests.
- `gzip`, `zstd` and `snappy` work for gRPC and for HTTP (`http/protobuf` and `http/json`).
- Over HTTP, the proxy sets `Content-Encoding`. For `snappy`, the body uses the snappy block format, as in the Collector.
- Over gRPC, the proxy sets `grpc-encoding`. For `snappy`, the message uses the snappy framed format, as in the Collector.
- The backend must accept the compression. The Collector OTLP receiver accepts all of them.

The receivers of the proxy also accept all of them: the gRPC receiver accepts `gzip`, `zstd` and `snappy`. The HTTP receiver accepts `Content-Encoding` `gzip`, `zstd`, `snappy` (block format) and `x-snappy-framed`. The size limit of the request applies after decompression.

## Batching

```yaml
destinations:
  - name: prod-collector
    endpoint: collector.prod:4317
    protocol: grpc
    batch:
      enabled: true
      max_items: 8192       # default 8192, at most 1000000
      max_bytes: 4MiB       # default 4MiB, from 1KiB to 64MiB
      timeout: 500ms        # default 500ms, from 1ms to 1m
```

- With batching, the proxy keeps the requests for a destination and sends them together as one request.
- The proxy sends a batch when it has `max_items` items (spans, data points or log records), or `max_bytes` bytes, or `timeout` after its first request.
- When a request makes a batch larger than `max_items` or `max_bytes`, the proxy sends the batch first. The request starts a new batch. Thus a batch is never larger than the limits, except a batch of one large request.
- The proxy does not split or drop a large request. A request that is larger than `max_items` or `max_bytes` goes alone in its batch, at once and without changes. If the backend refuses it (for example gRPC `RESOURCE_EXHAUSTED` or HTTP 413), the request fails as without batching. The recent batches show it as a batch with one request.
- A batch has requests of one signal only.
- A batch has only requests with the same values of the `forward_headers`. Thus the data of each tenant or token goes with its own headers.
- The proxy joins the original protobuf bytes of the requests. It encodes the batch again only when a request has no original bytes (for example, after a transform).
- Retries and fault injection apply to the full batch.
- When you change or stop a destination, the proxy drops the batches that it did not send. The request records show them as `dropped`.

### Batching and the primary destination

In `primary` mode, the client waits for the answer of the primary destination. When the primary batches, the client waits until the proxy sends the batch: at most `timeout`. Each client in the batch gets the answer to the full batch. For example, the rejected count of a partial success is for the full batch.

## The answer of each backend for each batch

The proxy keeps the answer of each backend for the batch that each request went into:

- **Request records** (the **Requests** view of each signal, `GET /api/v1/requests/{signal}`, MCP `list_requests`): The answer of each destination has a `batch` field with the batch ID, the number of requests, the items and the bytes of the batch.
- **Captured items** (item details, `GET /api/v1/captures/{id}/items`, MCP `get_capture_items`): Each item has its request, with the answer of each destination and its batch.
- **Trace view** (`#/trace`, `GET /api/v1/traces/{traceId}`, MCP `get_trace`): Select a span to see the answer of each backend and the batch of its request.
- **Recent batches** (Destinations > ⋯ > Batches, `GET /api/v1/destinations/{name}/batches`, MCP `get_destination_batches`): The last 100 batches of a destination, newest first. Each batch shows its ID, the signal, the number of requests and items, the bytes, the IDs of the requests in it, and the answer of the backend.

## Metrics

- `otel_swissknife_destination_batches_total{destination}`: The batches that the proxy sent.
- `otel_swissknife_destination_sent_requests_total` counts the requests that the backend got. With batching, it counts each batch one time.
- The [destination stats](destination-stats.md) histogram `batch_items` shows the items in each request that the proxy sent. With batching, this is the size of each batch.

The Destinations row of the [Grafana dashboard](dashboards.md) has the panel "Batches sent".
