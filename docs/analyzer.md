# Analyzer processing

The `analyzer` [role](roles.md) reads the ingress archive that the ingestors write to the shared storage ([shared storage](shared-storage.md)). It inspects each event (stats, checks, PII, clock skew, duplicates, cardinality, pipeline map) and captures it, as the standalone app does with a request that it receives. It does not forward: the ingestor did.

## Steps

At each `poll_interval`, the analyzer does these steps:

1. **Leases.** It renews the leases that it holds after a third of `lease_ttl`. It takes the lease of each free or expired partition, up to its share (see [Many analyzers](#many-analyzers)).
2. **Read.** For each stream (`<ingestor>.<boot>`) of a held partition, it reads at most `batch_segments` committed segments after its position. It reads at most `read_parallelism` segments at the same time. At start, the position is the checkpoint.
3. **Handle.** It gives each event to the pipeline and waits until the inspection and the capture of the event are complete.
4. **Commit.** After each `checkpoint_interval`, it saves the captures (the capture store, [storage](storage.md)), then it moves the checkpoint of each stream. A failed save moves no checkpoint; the next commit tries again.
5. **Maintenance.** After each `compaction.interval`, it compacts the processed segments of each held stream, and removes the processed segments that are older than `retention.max_age`.

When it stops, the analyzer commits, then it releases its leases. Another analyzer can take them at once.

## Configuration

Only the `analyzer` role accepts the `analyzer` section. All fields are optional:

```yaml
runtime:
  role: analyzer
shared_storage:
  type: file
  dir: /tmp/osk-shared
storage:
  raw: { max_age: 24h }     # retention of the captured items
analyzer:
  lease_ttl: 30s            # a lease without renewal expires after this
  poll_interval: 1s         # time between two reads of the archive
  batch_segments: 16        # most segments of one stream in one step
  read_parallelism: 4       # most segment reads at the same time
  max_partitions: 0         # most leases of this analyzer (0: no limit)
  checkpoint_interval: 5s   # time between two saves and checkpoint moves
  dedup_window: 100000      # recent event ids that drop duplicates
  compaction:
    interval: 1m
    max_size: 64MiB         # largest compacted segment
    max_segments: 100       # most segments in one compacted segment
    # disabled: true
  retention:
    max_age: 24h            # processed segments go after this age
```

`lease_ttl` must be at least 3 times `poll_interval`. Keep it much longer than the latency of the storage and the clock skew between the analyzers: the expiry uses the clocks of the analyzers.

The retention never removes a segment after the checkpoint, also when it is old: the analyzers did not process it yet.

## Delivery guarantee

The delivery is at least once. The analyzer moves a checkpoint only after the results of all events before it are saved. After a crash or a lease takeover, the next holder of the partition processes the events after the checkpoint again, and both holders can save the items of such an event, each in its own partition. Each captured item has the `event_id` of its ingress event. When Main (or any reader) loads a capture, it keeps the items of each event from one partition only (the lowest partition key), thus such duplicates do not show. The capture counters (matched, stored) can still count such an event two times. In one process, the dedup window drops the events that it saw before, by their event id.

The captures come from Main ([capture definitions](cluster.md#capture-definitions)). The analyzer saves all of them, also without `persist: true`, in `shared_storage` ([capture store](roles.md#capture-store)) before it moves a checkpoint. A failed save moves no checkpoint. The findings (checks, PII, clock skew, duplicates, cardinality) stay in memory: a restart loses the findings of events before the checkpoint.

## Many analyzers

Each partition has one lease holder at a time. Each new holder has a higher epoch. A holder checks its lease before each checkpoint move, compaction and retention step. An old holder whose lease expired gets "the lease is lost": it stops the work on the partition and forgets its position.

- The analyzers share the partitions by themselves. Each analyzer counts the live analyzers in the [status registry](cluster.md) once per `lease_ttl`, itself included. Its share is `partitions / live analyzers`, rounded up.
- When an analyzer joins, the busy analyzers give the leases over their share back after their next commit, and the new analyzer takes them. When an analyzer stops or crashes, its status goes stale. Then the other analyzers take its partitions when its leases expire.
- A new count of live analyzers counts only after it stays for `shared_storage.settle_time` (default 1m). Thus an analyzer that flaps up and down (a crash loop, late heartbeats) moves no leases. The partitions of a crashed analyzer wait for its leases to expire and for the settle time.
- `max_partitions` is a limit on the leases of one analyzer (0: no limit). When the live analyzers times `max_partitions` is less than the partition count, some partitions wait.
- When the registry cannot be read, the share does not change. Before the first count, the analyzer takes all free partitions up to `max_partitions`.

The partition count (`shared_storage.partitions`) is the most analyzers that can work at the same time.

## Metrics

The `analyzer` [self-metrics group](self-metrics.md) has these metrics, and the dashboard has an `analyzer` row:

| Metric | Type | Meaning |
|---|---|---|
| `otel_swissknife_analyzer_events_total` | counter | Events inspected and captured. |
| `otel_swissknife_analyzer_duplicate_events_total` | counter | Events that the dedup window dropped. |
| `otel_swissknife_analyzer_bad_events_total` | counter | Events that the analyzer could not decode or resolve. It skips them. |
| `otel_swissknife_analyzer_segments_total` | counter | Segments processed. |
| `otel_swissknife_analyzer_errors_total` | counter | Failed steps, for example storage errors or failed saves. The analyzer tries again. |
| `otel_swissknife_analyzer_leases_lost_total` | counter | Leases that expired or that another analyzer took. |
| `otel_swissknife_analyzer_compacted_segments_total` | counter | Segments merged by the compaction. |
| `otel_swissknife_analyzer_expired_segments_total` | counter | Segments removed by the retention. |
| `otel_swissknife_analyzer_leases` | gauge | Leases held now. |
| `otel_swissknife_analyzer_lag_seconds` | gauge | Age of the oldest event in the last step. It grows when the analyzers are slower than the ingestors. |

## Limits

- The findings are not durable: they come again only from new events.
