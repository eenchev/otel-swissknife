# Distributed ingestion

All receivers of the proxy use one ingestion boundary. In the `ingestor` role, the boundary publishes each request to an internal Kafka as one **ingress event**. The proxy accepts the request only after the broker acknowledges the event. A `worker` consumes the events, archives them, and inspects and captures them. The `standalone` role (the default) does not use Kafka and works as before.

```mermaid
flowchart LR
  G["OTLP/gRPC"] --> A
  H["OTLP/HTTP protobuf and JSON"] --> A
  AR["OTel Arrow"] --> A
  K["Kafka OTLP source"] --> A
  B["Zipkin, Jaeger, Prometheus remote write"] --> A
  A["Adapter: one IngressEvent"] --> BD["Ingestion boundary"]
  BD -->|"publish, wait for acks"| IK[("Internal Kafka<br/>otel-swissknife.ingress.v1.&lt;signal&gt;")]
  BD -->|"after the ack"| P["Pipeline of the ingestor<br/>forward, inspect, capture"]
  IK --> W["Worker"]
  W --> AV[("Archive<br/>S3 or folder")]
  W --> WP["Pipeline of the worker<br/>inspect, capture, no forward"]
```

## Roles

| Role | Receivers | Publishes | Forwards | Consumes |
|---|---|---|---|---|
| `standalone` (default) | yes | no | yes | no |
| `ingestor` | yes | yes, before it accepts a request | yes | no |
| `worker` | no (always off) | no | no | yes, archives and then inspects |

- The **ingestor** receives, publishes the event and does the production forwarding. The broker acknowledgement is necessary for a successful answer, but it does not replace the answer of the primary destination. After the acknowledgement, the ingestor forwards as before. In the `primary` response mode, the client gets the answer of the primary destination. If Kafka accepts the event but the primary destination fails, the client gets the error of the destination. A retry of the client then makes a second event with a new id.
- The **worker** takes data only from the internal Kafka. Its receivers stay off, so no data can go around the boundary. It never forwards and never publishes.
- A role change needs a restart.

## Configuration

```yaml
storage:
  instance_id: ingestor-a       # the source identity in each event
  data_dir: /var/lib/otel-swissknife
ingest:
  role: ingestor                # standalone | ingestor | worker
  kafka:                        # brokers, client_id, tls, sasl of the internal Kafka
    brokers: [kafka-1:9093, kafka-2:9093, kafka-3:9093]
  topic_prefix: otel-swissknife.ingress.v1
  acks: all                     # all (default) | leader
  timeout: 10s                  # the longest wait for one acknowledgement
  max_event_size: 8MiB
  raw: true                     # keep the original payloads
  payload_store: { type: file, max_age: 168h }
```

The worker settings:

```yaml
ingest:
  role: worker
  kafka: { brokers: [kafka-1:9093] }
  group_id: otel-swissknife-workers   # default
  initial_offset: earliest            # default; or latest
  dedup: 100000                       # event ids to remember
  archive:                            # required for the worker role
    type: s3                          # file | s3
    max_age: 2160h                    # 0 keeps all objects
    s3: { bucket: osk-ingress, region: eu-west-1 }
```

The `tls` and `sasl` settings are the same as for the [Kafka receiver](kafka.md). The `s3` settings are the same as for the [capture store](storage.md). A `file` store uses `dir`, or `<data_dir>/ingress` (archive) and `<data_dir>/ingress-payloads` (payload store). The examples are in [examples/distributed-ingest](../examples/distributed-ingest/config.yaml).

The proxy refuses an internal topic that is also a topic of the Kafka receiver or of a Kafka destination. The audit stream never uses the OTLP topics.

## Durable acknowledgement

An acknowledgement is only as durable as the producer, broker and topic settings. With `acks: all`, the proxy uses these producer settings:

| Setting | Value |
|---|---|
| Acknowledgements | `acks=all`: all in-sync replicas |
| Idempotence | On: the broker writes a retried batch one time only |
| Retries | Until `ingest.timeout` (the delivery timeout of the record), then the request fails |
| Linger | 0: each request is sent at once |
| Compression | lz4 batches |
| TLS and SASL | From `ingest.kafka` (PLAIN, SCRAM-SHA-256, SCRAM-SHA-512) |

Make the internal topics with these settings:

| Topic setting | Value |
|---|---|
| Replication factor | 3 or more |
| `min.insync.replicas` | 2 or more |
| `max.message.bytes` | More than `max_event_size` (default 8 MiB) |
| `retention.ms` | The time that a worker can be down, and more |

At start, the ingestor reads the replication of the internal topics. It logs a warning for each topic that does not exist (replication 0), and for each topic with replication under 3 or `min.insync.replicas` under 2. When the brokers do not answer, it tries again, with a wait that increases to 1 minute. The ingest status (`GET /api/v1/ingest`) shows the values, and `otel_swissknife_ingest_weak_topics` counts the weak topics.

`acks: leader` waits for the partition leader only, without idempotence. An acknowledged event is lost if the leader fails before the replicas copy it. Do not use it for an audit.

## Acknowledgements of each input

| Input | Success | Kafka fails |
|---|---|---|
| OTLP/gRPC, Jaeger gRPC | After the broker ack and the pipeline answer | `UNAVAILABLE` (retryable) |
| OTLP/HTTP, Zipkin, Jaeger HTTP, remote write | After the broker ack and the pipeline answer | `503` with `Retry-After: 1` |
| OTel Arrow | The batch status, after the ack of the event of the batch | Batch status `UNAVAILABLE` |
| Kafka source | The source offset is committed after the ack | The record is published again, with a backoff (200 ms to 10 s), until it works. The consumer does not commit |
| Jaeger agent UDP | No answer is possible | The datagram is lost (see below) |

An event that is too large, also without its payloads, gets `INVALID_ARGUMENT` (gRPC and Arrow) or `413` (HTTP): a retry cannot help. The ingestor counts it in `otel_swissknife_ingest_too_large_total` and logs it.

### Jaeger agent UDP

UDP has no answer to the sender. A datagram that the boundary cannot publish is lost. The ingestor logs each loss, counts it in `otel_swissknife_ingest_publish_failures_total{protocol="jaeger_udp"}`, and shows it in the ingest status. UDP ingestion cannot guarantee durable acceptance. Use Jaeger gRPC or HTTP, or OTLP, when you need it. The UDP receiver publishes one datagram at a time, thus the publish wait limits its rate.

## Delivery guarantee

The guarantee is **at least once**. It is not exactly once. These cases make duplicate events:

- The producer sends a batch again after a timeout, and the first batch arrived. The idempotent producer removes most of these duplicates.
- The wait for an acknowledgement ends (timeout, or the client goes away), but the event arrives later. The client gets an error and sends the request again.
- The primary destination fails after the ack. The client sends the request again.
- A Kafka source publishes a record and stops before the commit. The record comes again after the restart.
- A worker stops after the archive write and before the commit.

At a normal stop, the ingestor waits at most 5 s for the events in flight. A Kafka source commits the records that crossed the boundary, and a worker handles and commits a fetch that it archived. This decreases the duplicates after a restart.

Each event has a stable id. The worker drops an event when it saw the same id in its last `dedup` events. A source Kafka record gets the same id each time: a hash of the source cluster id, topic, partition and offset. An OTLP request gets a new id for each request, thus the retry of a client is a new event.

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
| `raw_ref`, `otlp_payload_ref` | References to the payload store, for large events |

The raw payload and the canonical data are separate fields. The forwarding payload of the proxy does not change.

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
| Prometheus remote write | `prometheus_remote_write` | `http` | `prometheus_remote_write_v1` or `_v2` |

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

The Arrow receiver makes one event for each batch, at the batch boundary that the client gets a status for. It keeps the batch before the decode. The decoded OTLP requests of the batch are merged into `otlp_payload`. `arrow.stream_id` is new for each stream, and `arrow.seq` counts the batches of the stream from 1. A batch can need the schemas and dictionaries of the batches before it. All events of a stream have the stream id as their partition key, thus they stay in order in one partition. To decode a raw batch again, read all batches of its stream from `seq` 1.

## Event size

`max_event_size` (default 8 MiB) is the largest encoded event. The producer compresses batches with lz4; the limit applies before compression. When an event is larger:

1. With a `payload_store`, the ingestor writes the raw payload to the store. The event keeps `raw_ref` (store, key, size, sha256). If the event is still too large, the canonical payload goes to the store too (`otlp_payload_ref`).
2. The ingestor writes the payloads before it publishes the event. An event never points to a payload that is not in the store.
3. Without a store, or when the event is too large without its payloads, the request is refused (see above). The proxy never drops an event in silence.

The worker reads `otlp_payload_ref` from the same store and checks its sha256. It does not read `raw_ref`: the raw payload stays in the store. Thus the ingestor and the workers need the same store: an S3 bucket when they run on more than one host. Set the `max_age` of the payload store longer than the retention of the topics.

## Internal topics

| Item | Value |
|---|---|
| Topics | `<topic_prefix>.traces`, `.metrics`, `.logs`, `.profiles` |
| Version | The prefix has the major version (`v1`). A new major version uses new topics |
| Envelope | The same event for all protocols |
| Record headers | `osk-event-version`, `osk-event-id`, `osk-ingestor-id` |
| Partition key | Arrow: the stream id. Kafka source: the source topic and partition. All other inputs: the event id |

**Ordering.** The events of one Arrow stream, and of one source partition, keep their order. The events of other inputs spread over the partitions and have no order. No partition key keeps the spans of one trace together: the proxy does not guarantee trace affinity. A worker that needs complete traces must collect them across partitions.

**Retention and replay.** Kafka keeps the events for the topic retention. A new worker group with `initial_offset: earliest` reads all events that Kafka still has. Kafka is the replayable transport, not the long-term archive: the archive keeps the events after the topic retention.

**Schema compatibility.** A reader takes events of its own major version. It skips the fields that it does not know. A worker counts an event of another version in `otel_swissknife_ingest_invalid_events_total`, logs it, and commits past it.

## Worker

For each fetch of up to 1000 records, the worker does these steps in this order:

1. It writes the records to the archive. If the write fails, it tries again each second and does not continue. It never commits records that the archive does not have.
2. For each record, it decodes the event and drops a duplicate id. It reads a payload reference, then gives the canonical data to its pipeline. The pipeline waits for room in its inspection queue; it does not drop requests.
3. It commits the offsets of the fetch.

The worker does not commit because an event is in a memory queue: the archive write is the durable step. Captures with `persist: true` go to the capture store later, at each save.

### Archive

The archive keeps the records as they are in Kafka, one object for each topic partition of a fetch:

```text
v1/<topic>/<yyyy>/<mm>/<dd>/<partition>/<first offset>-<last offset>.events
```

The date is the time stamp of the first record. An object starts with `OSKINGRESS1` and a new line. Then, for each record, there is the length (a protobuf varint) and the event. The key has only the topic, partition and offsets. Thus a worker that archives the same records again writes the same object. In S3 the objects are under `<prefix>ingress/`.

The worker removes objects older than `archive.max_age` once an hour, in the background. With `max_age: 0` it keeps them. An S3 lifecycle rule of the bucket can do the same.

The archive keeps the original input representation (`raw`), not only the OTLP data. The capture store stays separate: it keeps only the items that the captures select.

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

When worker B stores an item that ingestor A received, `request.source` has the identity of A. The partition of the item in the capture store ([storage](storage.md#partitions)) has the identity of B: B is only the storage writer. The worker uses the receive time of the event as the receive time of the request.

## Status and metrics

- `GET /api/v1/ingest` and the MCP tool `get_ingest_status` show the role, the counters and the topic replication.
- The `ingest` group of the [self-metrics](self-metrics.md) has the counters. The `ingest` row of the [dashboard](dashboards.md) shows them.
- The rejected requests of the receivers have the reason `ingest` when the boundary refused them.

| Metric | Labels |
|---|---|
| `otel_swissknife_ingest_published_events_total` | `protocol` (`otlp_grpc`, `otlp_http`, `otel_arrow`, `kafka_otlp`, `zipkin_http`, `jaeger_http`, `jaeger_grpc`, `jaeger_udp`, `prometheus_remote_write`) |
| `otel_swissknife_ingest_publish_failures_total` | `protocol` |
| `otel_swissknife_ingest_commits_total` | `stream` (`internal`, `source`) |
| `otel_swissknife_ingest_consumed_events_total`, `_duplicate_events_total`, `_invalid_events_total`, `_handle_failures_total` | |
| `otel_swissknife_ingest_archived_objects_total`, `_archived_bytes_total`, `_archive_failures_total` | |
| `otel_swissknife_ingest_too_large_total`, `_offloaded_payloads_total`, `_published_bytes_total`, `_publish_seconds_total` | |
| `otel_swissknife_ingest_role`, `otel_swissknife_ingest_weak_topics` | `role` |

## Limits

- Jaeger agent UDP cannot guarantee durable acceptance (see above).
- The Kafka source skips a record that is too large or that it cannot decode. It counts and logs the record, and commits past it. The original record stays in the source topic.
- A Kafka source in the ingestor role blocks group rebalances while it retries a publish.
- The dedup window is in memory: after a restart, a worker can handle an event again.
- One Helm release still runs one replica (see [operations](operations.md)). Run the ingestor and the worker roles as separate processes or releases.
