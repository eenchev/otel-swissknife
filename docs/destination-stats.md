# Destination stats

The proxy can keep three histograms for each destination:

- **Send latency**: the time of each send attempt, in seconds.
- **Payload size**: the protobuf size of each request that the proxy sends, in bytes.
- **Items per request**: the spans, data points or log records in each request that the proxy sends.

Use the histograms to find a slow backend and to tune the batch processor of your exporters. For example, if most requests have only a few items, increase the batch size or the timeout of the exporter.

The histograms are off by default. When they are on, the proxy adds a small quantity of work to each send.

## Configuration

```yaml
telemetry:
  metrics:
    groups:
      destination_histograms: true   # keep the histograms: UI, API, /metrics and OTLP
```

The self-metric group `destination_histograms` is the only switch. See [Self-metrics](self-metrics.md). A change of the group in the UI or the API applies at once, and **Reload from file** applies it too. When you add or edit a destination, its histograms start empty. When you turn the histograms off, the proxy deletes their values.

In a distributed setup, the ingestors always keep the histograms. The group on Main sets if Main shows them (UI, API, MCP) and exports them as self-metrics. Main adds the buckets of all ingestors and calculates the percentiles from the sums.

## The UI

Open **Pipeline** → **Destinations**. The **Latency, payload and batch size** table shows these values for each destination:

- The p50, p95 and p99 percentiles.
- The quantity of values.
- A bar for each bucket. Put the pointer on a bar to see its range and its count.

The percentiles are estimates. The proxy calculates them from the buckets with linear interpolation, as the Prometheus `histogram_quantile` function does. A value above the highest bucket shows as the highest bound.

| Histogram | Bucket bounds |
|---|---|
| Send latency | 0.5 ms, 1 ms, 2.5 ms, 5 ms, 10 ms, 25 ms, 50 ms, 100 ms, 250 ms, 500 ms, 1 s, 2.5 s, 5 s, 10 s, 30 s, 60 s |
| Payload size | 256 B, 1 KiB, 4 KiB, 16 KiB, 64 KiB, 256 KiB, 1 MiB, 4 MiB, 16 MiB, 64 MiB |
| Items per request | 1, 2, 5, 10, 20, 50, 100, 200, 500, 1000, 2000, 5000, 10000 |

## API

`GET /api/v1/destinations` adds a `histograms` object to each destination. It has `latency_seconds`, `payload_bytes` and `batch_items`. Each of them has `bounds`, `counts` (one count for each bucket, and a last count for the values above the highest bound), `count`, `sum`, `p50`, `p95` and `p99`.

## Self-metrics

When the group `destination_histograms` is on, the self-metrics have three histograms with the labels `destination` and `protocol`:

| Prometheus name | OTLP name |
|---|---|
| `otel_swissknife_destination_send_latency_seconds` | `otel.swissknife.destination.send.latency.seconds` |
| `otel_swissknife_destination_payload_bytes` | `otel.swissknife.destination.payload.bytes` |
| `otel_swissknife_destination_batch_items` | `otel.swissknife.destination.batch.items` |

In Prometheus format, each histogram has `_bucket`, `_sum` and `_count` series. In OTLP, each histogram is a cumulative histogram with explicit bounds.
