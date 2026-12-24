# Distributed ingestion

All receivers of the proxy use one ingestion boundary. In the `ingestor` [role](roles.md), the boundary writes each request to the **ingress archive** in the shared storage as one **ingress event**. The proxy accepts the request only after the event is committed. Analyzers read the archive. With the optional [Kafka log](kafka-log.md), the boundary writes the event to a Kafka topic instead, and the analyzers write the archive; the rest of this page applies to both. The `standalone` role (the default) has no boundary and works as before.

```mermaid
flowchart LR
  G["OTLP/gRPC"] --> A
  H["OTLP/HTTP protobuf and JSON"] --> A
  AR["OTel Arrow"] --> A
  K["Kafka OTLP source"] --> A
  B["Zipkin, Jaeger, Prometheus remote write"] --> A
  A["Adapter: one IngressEvent"] --> BD["Ingestion boundary"]
  BD -->|"append, wait for the commit"| AV[("Ingress archive<br/>shared storage: S3 or folder")]
  BD -->|"after the commit"| P["Pipeline of the ingestor<br/>forward, count"]
  AV --> AN["Analyzer<br/>capture, inspect, no forward"]
```

- The **ingestor** receives, writes the event and does the production forwarding. The commit is necessary for a successful answer, but it does not replace the answer of the primary destination. After the commit, the ingestor forwards as before. In the `primary` response mode, the client gets the answer of the primary destination. If the commit works but the primary destination fails, the client gets the error of the destination. A retry of the client then makes a second event with a new id. The ingestor counts the items, the series and the services of a request. It does not look for problems and does not capture: the analyzers do this work one time.
- The **analyzer** takes data only from the archive. It has no receivers, thus no data can go around the boundary. It never forwards. The analyzer processing is in [shared storage](shared-storage.md).

## Configuration

```yaml
role: ingestor
instance_id: ingestor-a       # the source identity in each event
storage:
  data_dir: /var/lib/otel-swissknife
shared_storage:
  type: s3                      # s3 | file (tests and development)
  partitions: 8                 # the first process writes the layout
  s3: { bucket: osk-shared, region: eu-west-1, prefix: shared/ }
ingest:                         # only for the ingestor role
  timeout: 10s                  # the longest wait for one commit
  max_event_size: 4MiB          # larger payloads go to payload objects
  max_pending: 64MiB            # backpressure limit
  raw: true                     # keep the original payloads
  results_interval: 1s          # the time between two writes of the delivery results
  segment: { max_size: 8MiB, max_events: 10000, max_age: 50ms }   # max_age: see "Latency and cost"
```

The `s3` settings are the same as for the [capture store](storage.md). The examples are in [examples/distributed](../examples/distributed/ingestor.yaml).

## Durable acknowledgement

The ingestor puts the events in open segments, one for each archive partition. A segment is sealed at `segment.max_size` or `segment.max_events`, or when `segment.max_age` passed since the segment before it was sealed. Thus the first request after a quiet time does not wait, and the requests that come during a commit share the next segment. The writer uploads the segment, then writes its manifest. The manifest is the commit marker. The ingestor answers a client only after the manifest of the segment of its event is written. The archive contract is in [shared storage](shared-storage.md).

- Many requests share one segment write (group commit), thus the latency of the storage adds up one time for each segment, not for each request.
- The Kafka source and the Jaeger agent UDP receiver also wait for many commits at the same time (up to 1000), thus their records and datagrams share the segments too.
- `segment.max_age` sets the balance between latency and cost. A smaller value gives a faster answer and more storage writes. See [Latency and cost](performance.md#latency-and-cost).
- When the storage fails, the writer tries again with a wait that increases to 5 s. A client that waits more than `ingest.timeout` gets a retryable error. The event can still be committed later: a retry of the client then makes a duplicate.
- When more than `max_pending` bytes wait, a new request gets a retryable error at once (backpressure). No queue grows without a limit.

## Acknowledgements of each input

| Input | Success | Storage fails |
|---|---|---|
| OTLP/gRPC, Jaeger gRPC | After the commit and the pipeline answer | `UNAVAILABLE` (retryable) |
| OTLP/HTTP, Zipkin, Jaeger HTTP, remote write | After the commit and the pipeline answer | `503` with `Retry-After: 1` |
| OTel Arrow | The batch status, after the commit of the event of the batch | Batch status `UNAVAILABLE` |
| Kafka source | The source offset is committed after the commit of the record and of all records before it | The record is written again, with a backoff (200 ms to 10 s), until it works. The consumer does not commit |
| Jaeger agent UDP | No answer is possible | The datagram is lost (see below) |

An event that is too large, also without its payloads, gets `INVALID_ARGUMENT` (gRPC and Arrow) or `413` (HTTP): a retry cannot help. The ingestor counts it in `otel_swissknife_ingest_too_large_total` and logs it.

### Jaeger agent UDP

UDP has no answer to the sender. A datagram that the boundary cannot write is lost. The ingestor logs each loss and counts it in `otel_swissknife_ingest_failures_total{protocol="jaeger_udp"}`. UDP ingestion cannot guarantee durable acceptance. Use Jaeger gRPC or HTTP, or OTLP, when you need it. At a normal stop, the receiver waits for the commits of the datagrams that it read.

## Delivery guarantee

The guarantee is **at least once**. It is not exactly once. These cases make duplicate events:

- The wait for a commit ends (timeout, or the client goes away), but the event is committed later. The client gets an error and sends the request again.
- The primary destination fails after the commit. The client sends the request again.
- A Kafka source writes a record and stops before the offset commit. The record comes again after the restart.

At a normal stop, the receivers stop first and wait for their requests. Then the writer commits the open segments. A Kafka source commits the records that crossed the boundary. This decreases the duplicates after a restart.

Each event has a stable id. A source Kafka record gets the same id each time: a hash of the source cluster id, topic, partition and offset. An OTLP request gets a new id for each request, thus the retry of a client is a new event.

## Ingress event

The event is protobuf. The schema is [api/ingress/v1/event.proto](../api/ingress/v1/event.proto).

| Field | Contents |
|---|---|
| `version` | The major version of the schema (1) |
| `event_id` | Unique id (see above) |
| `tenant_id`, `source_ingestor_id`, `source_boot_id` | The identity of the ingestor that received the request |
| `request_id` | The Arrow stream and batch, the Kafka position, or the event id |
| `receive_time_unix_nano` | When the ingestor received the request |
| `signal` | traces, metrics, logs or profiles |
| `protocol`, `transport`, `encoding` | The source protocol, transport and wire encoding (`raw_encoding`) |
| `receiver` | The transport label of the receiver stats |
| `raw` | The original payload (`raw_payload`), `content_type`, `content_encoding`, `decoded`, `boundary` |
| `otlp_payload` | The canonical data: one OTLP protobuf export request |
| `kafka`, `arrow` | The source metadata of the protocol |
| `headers`, `peer`, `user_agent` | The request metadata, secret values redacted |
| `raw_ref`, `otlp_payload_ref` | References to payload objects, for large events |
| `deliveries` | The [delivery results](#delivery-results) of earlier events of the partition. An event with this field has no telemetry |

The raw payload and the canonical data are separate fields. When the source sent OTLP protobuf, they are the same bytes. Then the event has them one time, in `otlp_payload`, and `raw_payload.is_otlp_payload` is true. The forwarding payload of the proxy does not change.

| Source | `protocol` | `transport` | `encoding` |
|---|---|---|---|
| OTLP/gRPC | `otlp` | `grpc` | `protobuf` |
| OTLP/HTTP protobuf | `otlp` | `http` | `protobuf` |
| OTLP/HTTP JSON | `otlp` | `http` | `json` |
| OTel Arrow | `otel_arrow` | `grpc` | `arrow` |
| Kafka OTLP | `kafka_otlp` | `kafka` | `protobuf` or `json` |
| Zipkin | `zipkin` | `http` | `json` |
| Jaeger HTTP | `jaeger` | `http` | `thrift_binary` |
| Jaeger gRPC | `jaeger` | `grpc` | `protobuf` |
| Jaeger agent UDP | `jaeger` | `udp` | `thrift_compact` or `thrift_binary` |
| Composer, load generator and replay with the proxy route | `internal` | `internal` | `protobuf` |
| Prometheus remote write | `prometheus_remote_write` | `http` | `prometheus_remote_write_v1` or `_v2` |

### Requests that the ingestor makes

The Composer, the load generator and the replay can send through the proxy pipeline (route `proxy`). On an ingestor, these requests also go to the archive first. Thus the analyzers inspect and capture them, as in the standalone role. A load without `capture`, and each replay, has `no_capture`: only the detectors see it.

- When the archive refuses a request, the send fails with that error, and no destination gets the request.
- Many requests of one load or replay wait for their commit at the same time. Then the ingestor sends them to the destinations in their order, with at most `workers` in flight (a replay: one). At most 256 requests are in this queue: when the destinations are slow, the load or the replay waits.
- All these requests together use at most a quarter of `ingest.max_pending`. When the storage is slow, a load becomes slower and does not take the capacity of the clients.

### Preservation boundaries

An adapter keeps the payload at the first point where its code can read it. These are not always the bytes on the network.

| `boundary` | Input | What `raw.payload` is |
|---|---|---|
| `http_body_decoded` | OTLP/HTTP and the HTTP bridges | The HTTP body after the proxy removed the `Content-Encoding` (gzip, zstd, snappy). `content_encoding` has the header value and `decoded` is true when there was an encoding. The compressed body is not kept. A remote write body stays snappy-compressed: that is its format |
| `grpc_message` | OTLP/gRPC, Jaeger gRPC | One gRPC message after the gRPC framework removed the framing and the `grpc-encoding`. The gRPC framework reads the network bytes; the proxy does not see them |
| `arrow_batch` | OTel Arrow | The complete `BatchArrowRecords` message, encoded again as protobuf before the Arrow records are decoded. It has the Arrow IPC payloads and the HPACK headers as the client sent them |
| `kafka_value` | Kafka source | The value of the record, unchanged. The key, the headers and the position are in `kafka` |
| `udp_datagram` | Jaeger agent | The datagram, unchanged |

### OTel Arrow

The Arrow receiver makes one event for each batch, at the batch boundary that the client gets a status for. It keeps the batch before the decode. The decoded OTLP requests of the batch are merged into `otlp_payload`. `arrow.stream_id` is new for each stream, and `arrow.seq` counts the batches of the stream from 1. A batch can need the schemas and dictionaries of the batches before it. All events of a stream have the stream id as their partition key, thus they stay in order in one archive partition. To decode a raw batch again, read all batches of its stream from `seq` 1.

## Delivery results

The analyzer captures the items, but only the ingestor knows what the destinations answered. Thus the ingestor writes the delivery results to the archive too, and the items on Main show them as in the standalone role:

1. When the last destination of a request answered (or its retries ended), the ingestor makes one result: the event id, the items that were forwarded, and for each destination the state, code, error, attempts, latency and batch.
2. At each `ingest.results_interval` (default 1s), it writes all results of an archive partition as one event, in the partition of their requests. Thus a result always comes after its request. A result does not make a segment at once: it waits up to 500 ms for a segment with requests. Thus the results add almost no storage calls on a busy ingestor.
3. The analyzer puts the result on the captured items. When the items are in the capture store already, it saves the result as one more line in the capture segments. It ignores the results of events that no capture kept.
4. When an other analyzer took the partition over, the new analyzer saves the result for the items of the old one. Main joins them by the event id. When the two analyzers saved the items, Main shows one copy, with the answer of the copy that has it.

A request can be committed after its time limit. The ingestor refused it then, and no destination got it, but its items are in the captures. They have the status `error` with a result of `ingestor` that tells the reason. When the client sends the request again, the retry is a new event with its own items.

The default interval of 1 s is a good value also under load: with 800 requests in one second, an interval of 5 s saved only 1% of the write calls.

The results never delay a client, a forward or a checkpoint. At most 50,000 results wait in memory. The ingestor drops more, and the results of a write that fails, and counts them in `otel_swissknife_ingest_delivery_results_total{result="dropped"}`. At a normal stop, it writes the last results.

The status of an item on Main:

| Status | Meaning |
|---|---|
| `ok`, `partial`, `error`, `none` | As in the standalone role |
| `pending` | The result did not come yet |
| `unknown` | No result came in 5 minutes: the ingestor stopped or dropped it, or a retry takes longer. A result that comes later replaces this status |

## Event size

`max_event_size` (default 4 MiB) is the largest event in a segment. When an event is larger:

1. The ingestor writes the raw payload to a payload object of its own stream (`payloads/<ingestor>.<boot>/`). The event keeps `raw_ref` (store, key, size, sha256). If the event is still too large, the canonical payload goes to a payload object too (`otlp_payload_ref`). When both are the same bytes, there is one payload object, and both references point to it.
2. The ingestor writes the payloads before the event. An event never points to a payload that is not stored.
3. When the event is too large without its payloads, the request is refused (see above). The proxy never drops an event in silence.

An analyzer reads `otlp_payload_ref` and checks its sha256. It does not read `raw_ref`: the raw payload stays in the storage.

## Ordering

The partition of an event comes from its key. The events of one Arrow stream, and of one source Kafka partition, go to one partition and keep their order. There is one exception: when the storage fails, a source Kafka record that is written again can come after the records that follow it. The events of other inputs have no order: the writer moves to the next partition with [each segment](shared-storage.md#partitions). No key keeps the spans of one trace together: the proxy does not guarantee trace affinity in the archive. A load balancer in front of many ingestors can keep a trace on one ingestor ([load balancing](roles.md#load-balancing)).

## Provenance

The source identity of the event goes with each request, and with each item that a capture takes from it, as `request.source`:

```json
{
  "source": {
    "event_id": "0194f3c2a1b04a7e9c1d2e3f4a5b6c7d",
    "tenant_id": "default",
    "ingestor_id": "ingestor-a",
    "boot_id": "20261221T090000Z-1a2b3c",
    "request_id": "0194f3c2a1b04a7e9c1d2e3f4a5b6c7d",
    "protocol": "otlp",
    "transport": "grpc",
    "encoding": "protobuf"
  }
}
```

When analyzer B stores an item that ingestor A received, `request.source` has the identity of A. The partition of the item in the capture store ([storage](storage.md#partitions)) has the identity of B: B is only the storage writer. The analyzer uses the receive time of the event as the receive time of the request.

## Status and metrics

- The `ingest` group of the [self-metrics](self-metrics.md) has the counters of the ingestor. The `ingest` row of the [dashboard](dashboards.md) shows them.
- The rejected requests of the receivers have the reason `ingest` when the boundary refused them.

| Metric | Labels |
|---|---|
| `otel_swissknife_ingest_accepted_events_total` | `protocol` (`otlp_grpc`, `otlp_http`, `otel_arrow`, `kafka_otlp`, `zipkin_http`, `jaeger_http`, `jaeger_grpc`, `jaeger_udp`, `prometheus_remote_write`, `internal`) |
| `otel_swissknife_ingest_failures_total` | `protocol` |
| `otel_swissknife_ingest_archive_events_total`, `_segments_total`, `_bytes_total` (stored), `_raw_bytes_total` (before compression), `_retries_total`, `_backpressure_total`, `_failures_total` | |
| `otel_swissknife_ingest_archive_pending_bytes` | |
| `otel_swissknife_ingest_archive_stage_duration_seconds` | `stage`: `fill` (the open segment waits for more events), `encode` (compression), `upload`, `order` (waits for the segment before it), `manifest`. With a [Kafka log](kafka-log.md): only `kafka` (one commit) |
| `otel_swissknife_ingest_delivery_results_total` | `result` (`written`, `dropped`) |
| `otel_swissknife_ingest_too_large_total`, `_offloaded_payloads_total`, `_source_commits_total`, `_wait_seconds_total` | |

## Limits

- Jaeger agent UDP cannot guarantee durable acceptance (see above).
- The Kafka source skips a record that is too large or that it cannot decode. It counts and logs the record, and commits past it. The original record stays in the source topic.
- A Kafka source in the ingestor role blocks group rebalances while it tries a write again.
- The Helm chart runs all distributed roles in one release with `mode: distributed` ([Kubernetes](roles.md#kubernetes)).
