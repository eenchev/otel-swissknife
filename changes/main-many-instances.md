## app

### What changed for you

- `GET /api/v1/cluster/partitions` and the MCP tool `list_partitions` give at most 10 streams for each partition, the ones with the most pending events first. `stream_count` is the count of all streams, and `?partition=N` gives one partition with all its streams. Main now gets the backlog from the status of the ingestors, so it can be one `status_interval` old ([docs/cluster.md](docs/cluster.md#api)).

### New

- Main needs much less work for a cluster with many ingestors and analyzers: a refresh of the Cluster page does not grow any more with the partitions times the ingestors. [How many instances](docs/roles.md#how-many-instances) has the limits.
- `analyzer.compaction.parallelism` sets how many partitions the compaction and the retention of one analyzer work on at the same time (default 2, as before; [docs/analyzer.md](docs/analyzer.md#configuration)).

### Fixed

- The Cluster page no longer fails with a timeout when many ingestors and partitions make the read of the backlog longer than 30 seconds.
