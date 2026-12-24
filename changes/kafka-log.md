## app

### New

- **Kafka log** ([docs/kafka-log.md](docs/kafka-log.md)): with `kafka_log`, a distributed setup uses a Kafka topic as the durable log between the ingestors and the analyzers. An ingestor accepts a request after all in-sync replicas have it. The analyzers read the topic one time, and inspect, capture and archive all four signals. S3 keeps the archive and the state. Without `kafka_log`, nothing changes.
- The Cluster page, the API and the MCP tools show the backlog of the Kafka topic for each partition. The diagram and `GET /api/v1/cluster` (`kafka_topic`) have the topic.
- New metrics of the analyzers: `otel_swissknife_analyzer_archived_segments_total` and `otel_swissknife_analyzer_missed_records_total`. `otel_swissknife_ingest_archive_stage_duration_seconds` has the stage `kafka`.

### Fixed

- The export of a capture (`GET /api/v1/captures/{id}/export`), the sampling simulator and the pipeline test left out items when the capture changed while they read it, for example after an analyzer took over a partition.

## chart

### New

- An example for a distributed setup with a Kafka log: [values-kafka.yaml](examples/distributed/values-kafka.yaml).
