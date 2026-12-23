## app

### What changed for you

- The default of `ingest.segment.max_age` is now `50ms`, not `200ms`. The ingestors answer faster and write more objects. To write fewer objects, set a larger value ([docs/performance.md](docs/performance.md#latency-and-cost)).

### New

- Ingestors answer about 3 times faster and take 2 to 4 times more requests in our load test, with the same durability: a request gets its answer only after the commit ([docs/performance.md](docs/performance.md#ingestion-before-and-after)).
- The metric `otel_swissknife_ingest_archive_stage_duration_seconds` and a dashboard panel show where the time of a segment write goes ([docs/ingest.md](docs/ingest.md#status-and-metrics)).
- An event with OTLP protobuf data keeps its payload one time, not two times. Thus events and payload objects are smaller.

### Fixed

- Full segments of an ingestor go to all partitions, not to one. Before, a burst of large requests got `503` answers although the storage was fast.
- Ingestors no longer look for problems in the requests. The analyzers already do this, and only their results were shown.
