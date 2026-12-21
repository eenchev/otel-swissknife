# Kafka

The proxy can read OTLP data from Kafka topics and write OTLP data to Kafka topics. Use this when your pipeline sends telemetry through Kafka, for example with the Kafka exporter and the Kafka receiver of the OpenTelemetry Collector.

Each Kafka message contains one OTLP export request. The message format is the same as the format of the Collector:

| Encoding | Message value |
|---|---|
| `otlp_proto` (default) | The export request as protobuf |
| `otlp_json` | The export request as OTLP/JSON |

The default topics are the topics of the Collector: `otlp_spans`, `otlp_metrics`, `otlp_logs` and `otlp_profiles`. If you set `topics`, a signal without a topic is not read or written.

## Kafka receiver

```yaml
receivers:
  kafka:
    brokers: [kafka-1:9092]
    group_id: otel-swissknife    # default
    initial_offset: latest       # default; or earliest
    encoding: otlp_proto
    topics: { traces: otlp_spans, metrics: otlp_metrics, logs: otlp_logs }
```

### Topic patterns

On the receiver, a topic that starts with `^` is a regular expression (Go syntax), as in the Collector. The receiver reads all topics that match. It also reads a topic that is made after it starts, at the next metadata refresh. The receiver uses the signal of the pattern that matches. A topic without `^` must match exactly.

```yaml
receivers:
  kafka:
    brokers: [kafka-1:9092]
    topics: { traces: "^otlp_spans(_.+)?$", metrics: otlp_metrics, logs: "^logs-.*" }
```

### One topic or pattern for all signals

On the receiver, `topics.all` is a topic or a pattern for all signals. The receiver reads all topics that match, and finds the signal of each message from its content:

- `otlp_json`: the top-level key, for example `resourceSpans`.
- `otlp_proto`: the signal whose export request decodes without unknown fields and with correct items (spans with a 16-byte trace ID and an 8-byte span ID, metrics with a name and data).

```yaml
receivers:
  kafka:
    brokers: [kafka-1:9092]
    topics: { all: "^otel-.*" }
```

When a topic matches more than one setting, the receiver uses the first in this order: a per-signal topic, a per-signal pattern, `all`. A message that is not an OTLP export request is counted as rejected (in traces when its signal is not known).

Destination topics cannot be patterns or `all`. A destination writes each signal to one topic.

### Consumer group

The receiver reads in its own consumer group. Thus, it gets a copy of all messages and does not take messages from the other consumers. `initial_offset` is used only when the group has no committed offset:

- `latest`: read only new messages.
- `earliest`: read all messages that Kafka keeps.

In the standalone role, the receiver commits the offsets automatically. In the `ingestor` role of the [distributed ingestion](ingest.md), it commits the records of a fetch only after each record is committed in the shared storage. It writes a record again until that works. Each record gets an event id from the source cluster id, topic, partition and offset, thus a record that comes again after a restart has the same id. A message that the proxy cannot decode is counted as rejected and the proxy goes to the next message. A message of more than 16 MiB is counted as rejected with the reason `too_large`, and the proxy does not decode it.

The proxy forwards each message as a request with the transport `kafka`. The peer is `<topic>/<partition>`. The Kafka record headers become the request headers. Kafka has no answer to the producer. Thus, the receiver does not wait for the primary destination, also in `primary` mode.

In the UI, open **Pipeline** from the ⚙ menu (**Receivers** stage) to start, stop or change the Kafka consumer.

## Kafka destination

```yaml
destinations:
  - name: kafka-copy
    type: kafka
    kafka:
      brokers: [kafka-1:9092]
      encoding: otlp_json
      topics: { traces: debug_spans }
    forward_headers: [x-tenant]
```

The destination writes each request as one message to the topic of its signal, and waits for the acknowledgement of the brokers. The `headers` and `forward_headers` of the destination become Kafka record headers. The queue, the timeout, the retries, the primary setting, the faults and the stats are the same as for other destinations. If you do not set `signals`, the destination gets the signals that have a topic.

If the broker allows it (`auto.create.topics.enable`), the broker makes a topic that does not exist.

The proxy answers the exporters with these codes:

- A Kafka error that can go away, or a timeout: `UNAVAILABLE` (HTTP 503). The proxy retries when retries are on.
- Other errors, for example a message that is too large: `INVALID_ARGUMENT` (HTTP 400).

Kafka destinations come from the configuration file. In the UI, you can change the topics, the encoding and the other settings. The brokers, TLS and SASL come only from the file.

**Warning:** Do not write to the topics that the Kafka receiver reads. This makes a loop.

## TLS and SASL

The receiver and the destination use the same settings:

```yaml
kafka:
  brokers: [kafka-1:9093]
  client_id: otel-swissknife                 # default
  tls: { ca_file: /etc/kafka/ca.pem, cert_file: client.pem, key_file: client-key.pem }
  sasl: { mechanism: SCRAM-SHA-512, username: u, password: "${KAFKA_PASSWORD}" }
```

- `tls`: when it is set, the proxy uses TLS. Without `tls`, the proxy uses plaintext. `ca_file`, `cert_file`, `key_file` and `insecure_skip_verify` are the same as for other destinations.
- `sasl.mechanism`: `PLAIN`, `SCRAM-SHA-256` or `SCRAM-SHA-512`.

The UI and the config export show `<redacted>` in place of the SASL password. When you save in the UI, the password does not change. TLS and SASL are set only in the config file.

See [examples/kafka](../examples/kafka/config.yaml).
