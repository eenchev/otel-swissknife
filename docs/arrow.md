# OTel Arrow

OpenTelemetry Protocol with Apache Arrow (OTel Arrow) sends telemetry as Arrow columns on a gRPC stream. It is usually smaller than OTLP. The `otelarrow` exporter and the `otelarrow` receiver of the OpenTelemetry Collector use it.

The proxy has two optional parts for OTel Arrow:

- An **Arrow receiver**. It accepts OTel Arrow streams from an `otelarrow` exporter.
- An **Arrow destination** (`type: arrow`). It sends the data to an `otelarrow` receiver.

Both parts are off by default. For each Arrow batch, the proxy counts the Arrow bytes and the bytes of the same data as plain OTLP. The UI shows the two sizes side by side.

## How it works

The proxy uses OTLP protobuf bytes in all its other parts. The Arrow code is only in the package `internal/arrow`. Only this package uses the Collector `pdata` types, because the OTel Arrow library needs them.

- The receiver decodes each Arrow batch into OTLP export requests. Each request goes through the usual path: stats, checks, captures, transforms and the destinations. The **Requests** view shows the transport `arrow`.
- The destination changes each OTLP export request into one Arrow batch. It sends the batch on the stream of the signal and waits for the batch status.
- Each stream has its own Arrow dictionaries. The first batches of a stream also carry the schemas and the dictionaries. Thus the size ratio gets better on a long stream.

The data that the receiver decodes is encoded again as OTLP. The data is the same, but the bytes can be different from the bytes that the client had before Arrow.

## Arrow receiver

Set a listen address to start the receiver. The usual port is 4319.

```yaml
receivers:
  grpc: { listen: 0.0.0.0:4317 }
  arrow: { listen: 0.0.0.0:4319, max_request_size: 16MiB, max_streams: 32 }
```

- The receiver serves the OTel Arrow services of traces, metrics and logs. It also serves plain OTLP/gRPC. Thus an `otelarrow` exporter that falls back to OTLP still works.
- The receiver accepts the gRPC compression of the `otelarrow` exporter of the Collector: `zstdarrow1` to `zstdarrow10` (zstd at the levels 1 to 10), and also `zstd`, `gzip` and `snappy`. We tested it with the Collector 0.167.0.
- The headers of each Arrow batch are added to the gRPC metadata of the stream. Destinations can forward them with `forward_headers`.
- The answer of the primary destination goes back to the client in the batch status. An OTLP error code becomes the same Arrow status code. A code that OTel Arrow does not have becomes `INTERNAL`.
- A batch that does not decode gets the status `INVALID_ARGUMENT`. The stream stays open.
- `max_streams` is the limit of open streams of all signals (default 32, `-1`: no limit). Each stream can use up to 70 MiB of memory. A new stream over the limit gets the status `RESOURCE_EXHAUSTED` after 1 second. The wait stops a client that tries again at once from a busy loop. A Collector opens `arrow.num_streams` streams for each signal of its `otelarrow` exporter. Set `max_streams` to at least the sum of the streams of all your clients. Over the limit, the exporter retries its exports, and a signal can get no stream for some time.

The listen address comes from the configuration file or from the flag `--arrow-listen`. The flag `--arrow-max-streams` sets `max_streams`. In the UI (**Pipeline**, **Receivers** stage), you can enable and disable the receiver and change the maximum request size and the stream limit. The OTel Arrow tab shows the open streams, the limit and the refused streams.

In Kubernetes, set `arrow.enabled: true` in the values of the Helm chart (and `arrow.maxStreams` for the stream limit). The chart then opens port 4319 in the pod and in the Service (`ports.arrow`, `service.arrowPort`).

A Collector sends to the receiver with this exporter:

```yaml
exporters:
  otelarrow:
    endpoint: otel-swissknife:4319
    tls: { insecure: true }
```

### Distributed ingestion

In the `ingestor` role of the [distributed ingestion](ingest.md), each batch is one ingress event. The event keeps the `BatchArrowRecords` message before the decode, the stream id, the batch sequence and the decoded OTLP requests. The client gets the status of a batch only after its event is committed in the shared storage.

## Arrow destination

```yaml
destinations:
  - name: arrow-backend
    type: arrow
    endpoint: collector:4317      # host:port, or https://host:port
    tls: { insecure: true }
    headers: { x-api-key: "${env:API_KEY}" }
    forward_headers: [tenant]
    compression: zstd             # gRPC compression of the stream; none by default
    primary: true
```

- The endpoint is a gRPC address, as for a gRPC destination. Load balancing is not available for an Arrow destination.
- The proxy opens one stream for each signal. The sends of one signal wait for each other, because a stream answers its batches in order.
- `headers` are the metadata of each stream. The forwarded headers go in the headers of each batch.
- When a stream fails, the send fails. The next send opens a new stream with new dictionaries. A backend that closes old streams (for example with `max_connection_age`) can thus make one send fail. Retries on a mirror destination send the data again.
- If the backend does not have the OTel Arrow services, the send fails with `Unimplemented`.
- We tested the destination with the `otelarrow` receiver of the Collector 0.167.0, with and without zstd.

OTel Arrow has no [profiles](profiles.md). The default signals of an Arrow destination are traces, metrics and logs. The proxy refuses `profiles` in its `signals`. The endpoint, the TLS settings and the headers come only from the configuration file. In the UI, you can change the signals, the primary, the timeout, the queue, the retries, the compression, the batching, the forwarded headers and the fault injection. You cannot add an Arrow destination in the UI. The connection test and the Composer work with an Arrow destination. The Composer shows no command to reproduce a send, because no usual command-line tool speaks OTel Arrow.

## Payload sizes

Open **Insights** on a signal page and select the **OTel Arrow** lens. The table shows one row for the receiver and one row for each Arrow destination:

| Column | Meaning |
|---|---|
| Batches | The number of Arrow batches |
| OTLP bytes | The size of the same data as OTLP protobuf export requests |
| OTLP zstd | The size of the same OTLP requests after zstd compression |
| Arrow bytes | The size of the Arrow batches (`BatchArrowRecords` messages) |
| OTLP / Arrow | How many times smaller the Arrow data is than plain OTLP |
| zstd / Arrow | How many times smaller the Arrow data is than OTLP with zstd |
| Saved | The part of the OTLP zstd bytes that Arrow does not send. When Arrow sends more bytes, the cell is orange and shows how much more (for example `150.0% more`) |

The sizes are before the gRPC compression of the stream. The Arrow library compresses the Arrow records with zstd by default. Thus the fair comparison is Arrow against OTLP with zstd: **zstd / Arrow** and **Saved** use it. The proxy compresses each OTLP request alone, as an OTLP exporter with `compression: zstd` does. **Clear** sets all counts to zero.

Small batches and short streams can make Arrow larger than OTLP zstd: each stream sends the Arrow schemas and dictionaries first. The table then shows a note. On a phone, the table shows only the side, the name, Arrow bytes and Saved.

## Metrics

| Metric | Labels | Meaning |
|---|---|---|
| `otel_swissknife_arrow_batches_total` | `side` (`receiver` or `destination`), `destination`, `signal` | Arrow batches |
| `otel_swissknife_arrow_bytes_total` | `side`, `destination`, `signal`, `encoding` (`arrow`, `otlp` or `otlp_zstd`) | Arrow bytes, and the OTLP bytes of the same data, plain and with zstd |
| `otel_swissknife_arrow_streams` | | Open streams of the receiver |
| `otel_swissknife_arrow_streams_refused_total` | | Streams that the receiver refused at the limit |

The Grafana dashboard has the row **OTel Arrow**. It shows the bytes, the ratio, the batches and the receiver streams. See [Grafana dashboards](dashboards.md).

## API and MCP

- `GET /api/v1/arrow` gives the size rows and `streams` (`open`, `max`, `refused`; `max` 0 is no limit). `?signal=traces` gives the rows of one signal.
- `DELETE /api/v1/arrow` sets the counts and the refused streams to zero.

The [MCP server](mcp.md) has the read tool `get_arrow_sizes` and the write tool `reset_arrow_sizes`.

## Example

[`examples/arrow/config.yaml`](../examples/arrow/config.yaml) receives OTel Arrow from a Collector, and sends a copy to a backend over OTel Arrow.
