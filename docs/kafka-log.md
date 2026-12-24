# Kafka log

A distributed setup needs a durable log between the [ingestors](ingest.md) and the [analyzers](analyzer.md). By default, this log is the ingress archive in the shared storage. With `kafka_log`, it is one Kafka topic, and the shared storage keeps the archive. Use it when you already have Kafka and need faster answers or more throughput of the ingestors. The analyzers then use 20 to 50% more CPU for each span, data point and log record, because they also write the archive. The `standalone` role does not use it.

| | Shared storage as the log (default) | Kafka as the log |
|---|---|---|
| Infrastructure | S3 | S3 and Kafka |
| The ingestor accepts a request | After two storage writes, one after the other | After all in-sync replicas of the broker have the record |
| The analyzer gets new events | At each `analyzer.poll_interval` | At once |
| Storage writes | Some for each ingestor each second | About two for each partition each minute |
| When the shared storage fails | The clients get errors after `ingest.timeout` | The clients see no errors. The analyzers go on when the storage is back |
| When Kafka fails | - | The clients get retryable errors |

The numbers are in [Performance](performance.md#kafka-log).

## One processing path

```mermaid
flowchart LR
  C["Clients"] --> I["Ingestor"]
  I -->|"1. write, acks=all"| K[("Kafka topic<br/>durable log")]
  I -->|"2. forward, then answer"| D["Destinations"]
  K --> A["Analyzer<br/>inspect, capture"]
  A -->|"archive segments"| S[("Shared storage<br/>archive, captures, findings,<br/>leases, checkpoints")]
  S --> M["Main"]
```

The analyzers read the topic one time, and do all the work: they inspect, capture and archive each event. There is no second consumer for the archive, thus there is only one position, one owner and one recovery procedure for each partition. All four signals use the same topic and the same path.

## Configuration

All distributed roles need the same section:

```yaml
role: ingestor
shared_storage:
  type: s3
  partitions: 32
  s3: { bucket: osk-shared }
kafka_log:
  brokers: [kafka-1:9093, kafka-2:9093, kafka-3:9093]
  topic: otel-swissknife.events   # the default
  # client_id: otel-swissknife
  tls: { ca_file: /secrets/kafka/ca.crt }
  sasl: { mechanism: SCRAM-SHA-512, username: osk, password: "${KAFKA_PASSWORD}" }
```

`tls` and `sasl` are the same as for the [Kafka receiver](kafka.md). The example with the chart is [values-kafka.yaml](../examples/distributed/values-kafka.yaml).

### The topic

Make the topic before you start the roles. SwissKnife does not make it, because its replicas and its retention are your decisions:

```sh
kafka-topics.sh --bootstrap-server kafka-1:9092 --create \
  --topic otel-swissknife.events --partitions 32 --replication-factor 3 \
  --config min.insync.replicas=2 --config retention.ms=86400000 \
  --config max.message.bytes=4194304
```

| Setting | Rule |
|---|---|
| Partitions | Equal to `shared_storage.partitions`. A process with a different number does not start. Do not add partitions later |
| Replicas | 3, with `min.insync.replicas=2`. With less, the loss of one broker can lose accepted data: SwissKnife logs a warning at start |
| `unclean.leader.election.enable` | `false` (the default of Kafka) |
| `cleanup.policy` | `delete` (the default). Never `compact`: the records have no key |
| `retention.ms`, `retention.bytes` | Longer than the longest time that all analyzers can be stopped or behind. Kafka removes old records also when nobody processed them |
| `max.message.bytes` | The largest record. The payloads of a larger event go to the shared storage. 1 MiB (the default) is sufficient, 4 MiB puts fewer payloads there. More than 8 MiB has no effect |

The Kafka user needs these rights on the topic: `Describe`, `DescribeConfigs`, `Write` (ingestors) and `Read` (analyzers). Before Kafka 3.0, the ingestors also need `IdempotentWrite` on the cluster. SwissKnife uses no consumer group. The brokers must be Kafka 2.8 or later, or compatible with it and give topic ids.

## Write

1. The ingestor makes one record from each request, with the same [ingress event](ingest.md#ingress-event) as in the archive.
2. The Kafka client puts the records of about 5 ms into one compressed batch for each partition, and sends it with `acks=all`.
3. When all in-sync replicas have the batch, the ingestor forwards the request and answers the client.

- The client library is idempotent: when the answer of the broker is lost, it sends the batch again, and Kafka keeps it one time.
- The events of one Arrow stream or one source partition go to one partition, in order. All other events fill one partition with 256 KiB, then the next one. When a partition does not answer for 1 s, these events go to the other partitions.
- `ingest.timeout`, `ingest.max_pending`, `ingest.max_event_size`, `ingest.raw` and `ingest.results_interval` apply as before. `ingest.segment` has no effect.

## Read, process and archive

The analyzers own the partitions with the same [leases](analyzer.md#many-analyzers) in the shared storage as before. The owner of a partition reads it from the last checkpoint. The sequence number of an event is its Kafka offset plus one.

1. The analyzer inspects and captures each event, and adds it to the open archive segment of the partition.
2. After each `analyzer.checkpoint_interval`, it saves the captures, then the findings, then the checkpoint. This order does not change: a checkpoint never moves before the results of its events are saved.
3. When the open segment has `analyzer.compaction.max_size`, or is older than `analyzer.compaction.interval`, the analyzer writes it to the archive. The segments are as large as compacted segments, thus no compaction is necessary. `analyzer.retention.max_age` removes them as before.

The archive has its own position. A crash can leave it before or after the checkpoint. The next owner starts at the earlier one of the two: it only archives the events that were processed before, and only processes the events that were archived before.

| Failure | Result |
|---|---|
| An analyzer stops after it saved the captures, but not the checkpoint | The next owner reads the events again. The findings have a mark and count no event two times. Main shows each captured item one time |
| An analyzer hangs and loses its lease | Its writes to the checkpoint and to the archive fail, because the new owner has a higher epoch |
| The answer of a broker is lost | The client library sends the batch again. No duplicate |
| The client of an ingestor goes away before the commit | The event can be in the log. A retry of the client makes a second event, as [before](ingest.md#delivery-guarantee) |
| Kafka removed records that nobody processed | The analyzer continues with the oldest record. It counts the loss in `otel_swissknife_analyzer_missed_records_total` and logs an error. Make an alert for this metric |
| Somebody deletes the topic and makes it again | Restart all roles. The new topic has a new id, and the analyzers start at its first record. The archive keeps the old events |

The delivery guarantee does not change: at least once ([analyzer](analyzer.md#delivery-guarantee)).

## Replay

Replay does not use Kafka, and it is not a second processing path.

- **After a crash,** the next owner reads the events after the checkpoint from Kafka. This occurs without your action.
- **For old data,** the archive in the shared storage has all events, in the same format as before, for `analyzer.retention.max_age`. Kafka needs only the retention for the longest stop of the analyzers.
- **For one capture,** use the [replay](replay.md) of Main. It sends the captured items through an ingestor.

A replay of a time range of the archive through the analyzers is not available yet.

## Change the log of a setup

The roles write the topic name to the shared storage (`ingress/v1/<tenant>/log.json`). A role with a different log stops at the start with an error. Without this check, the analyzers could wait for segments while the ingestors write to Kafka.

**From the shared storage to Kafka:** add `kafka_log` to all roles and restart them. The analyzers process the segments that are left in the shared storage, then only Kafka.

**From Kafka to the shared storage, or to another topic:**

1. Stop the ingestors.
2. Wait until **Pending events** on the [Cluster page](cluster.md) of Main is 0.
3. Stop the other roles.
4. Remove the object `ingress/v1/<tenant>/log.json`.
5. Change `kafka_log` in all roles and start them.

## Watch it

- The Cluster page of Main, `GET /api/v1/cluster/partitions` and the MCP tools show the backlog of each partition: the records after the checkpoint and the time of the oldest one. Main reads them from Kafka. The size in bytes is not known.
- `otel_swissknife_ingest_archive_stage_duration_seconds{stage="kafka"}` is the time of one commit.
- `otel_swissknife_analyzer_lag_seconds` grows when the analyzers are too slow. The backlog must become empty before the end of the topic retention.
- `otel_swissknife_analyzer_archived_segments_total` counts the segments that the analyzers wrote.

## Security

- `shared_storage.encryption.key` also encrypts the value of each record. Then SwissKnife compresses each event alone, before it encrypts it, and the records are larger.
- Without this key, Kafka has the telemetry in clear text. Use TLS, and give only SwissKnife access to the topic.
- The UI, the API and the logs show the SASL password as `<redacted>`.
