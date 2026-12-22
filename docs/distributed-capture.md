# Distributed capture: design note

> **Design note.** This note tells how the split of capture definitions from sessions (step 1) and the partitioned storage (step 2) prepare more than one ingestor. Step 3, the common [distributed ingestion](ingest.md), is done; the shared storage ([roles](roles.md)) replaced its internal Kafka. The synchronization of the definitions is done too: Main owns them in a catalog, and the analyzers apply them ([capture definitions](cluster.md#capture-definitions)).

## What the split gives

- A **definition** ([capture](capture.md#definitions-and-sessions)) has no runtime state. It goes through JSON with no change. Its `version` tells which copy is newer.
- A **session** has the runtime state of one proxy only. Two sessions of one definition share no data.
- The pipeline uses only the `Sink` interface. The ingest path has no network or disk operations.
- The `persister` writes through the `storage.Store` interface. It does not depend on the ring buffer.

## A possible distributed model

```mermaid
flowchart LR
  TS["Troubleshooter<br/>owns the definitions"] -->|"definitions + version"| I1["Ingestor 1<br/>Manager + sessions"]
  TS -->|"definitions + version"| I2["Ingestor 2<br/>Manager + sessions"]
  I1 -->|items, counters| ST[("Shared capture store")]
  I2 -->|items, counters| ST
  TS -->|query| ST
```

1. One troubleshooter keeps the catalog of definitions. It sends each definition to each ingestor.
2. Each ingestor runs the definitions in its own manager. It applies a definition only when the `version` is newer than the version it has.
3. Each ingestor keeps its own buffers, counters and sampling state. Sampling is per ingestor. The `trace` sampling mode keeps the same traces in all ingestors, because it uses a hash of the trace ID.
4. Each ingestor writes its own [partition](storage.md#partitions) of each capture: `captures/<capture>/<ingestor_id>/<boot_id>/`. Each item has the identity of its ingestor, because each manager numbers its items separately (step 2).
5. Each ingestor can also have its own SQLite database for local persistence and recovery after a restart. The ingestors never share one SQLite file. A later step can copy the partitions of a local database to a central store through an API.

## Step 2: identity and partitions

| What | How |
|---|---|
| Process identity | `storage.instance_id` (or the generated id in `<data_dir>/instance-id`), a new `boot_id` at each start, tenant `default` |
| Global item id | `stored_by` (`tenant_id`, `instance_id`, `boot_id`), capture id, `stored_by.seq` |
| Writer isolation | A store writes only the partition of its writer (`Store.Save`). No writer replaces the manifest of another partition. |
| Logical reads | `Store.Load` and `Store.GetRange` return one `Capture` for each partition. The capture package combines them: the items, the sums of the counters, the definition with the highest version. |
| Partition calls | `Store.Partitions` (metadata and sizes, no items), `Store.ReadPartition` (one partition, a time range), `Store.DeletePartition`, `Store.Delete` (all partitions) |
| Retention | Only on the partitions of the same instance (older boots) and on the data from before partitions |
| SQLite | The same partitions in the `parts` and `items` tables (schema version 2). One database for each process. |

The ingest path did not change: `Offer` sets one pointer to the identity of the manager on each new record. All storage operations stay in the save loop, outside the forwarding path.

## Not done in this step

- No new binary, mode, dependency or infrastructure.
- No registration of ingestors, no leader election, no synchronization of definitions, no central API or UI.
- The definition catalog is a concrete type. An interface for a remote catalog comes when a second implementation exists.

## Benchmarks of step 2

Before and after the partitions, on the same machine, with alternating runs (`benchstat`, n=10):

| Benchmark | Before | After | Change |
|---|---|---|---|
| `capture` `BenchmarkOffer` | 1.37 µs, 640 B, 6 allocs | 1.26 µs, 592 B, 6 allocs | time: none (p=0.15); bytes −7.5% |
| `e2e` `BenchmarkHandle` (one request with 100 spans) | 87.8 µs, 1389 allocs | 86.3 µs, 1389 allocs | none (p=0.68) |
| `capture` `BenchmarkFind` (newest, text, errors) | 4.3 / 12.7 / 19.8 µs | 4.0 / 12.6 / 20.0 µs | none (p≥0.05) |

The record is smaller because the data of a loaded record (its stored request and OTLP JSON) moved behind one pointer. This makes room for the identity pointer.

## Benchmarks of the split

Before and after the split, on the same machine, with alternating runs (`benchstat`, n=8 to 10):

| Benchmark | Before | After | Change |
|---|---|---|---|
| `capture` `BenchmarkOffer` (1 span, live tail and 3 captures, 4 goroutines) | 1.19 µs, 6 allocs | 1.19 µs, 6 allocs | none (p=0.99) |
| `e2e` `BenchmarkHandle` (one request with 100 spans) | 112 µs | 107 µs | none (p=0.23) |
| `capture` `BenchmarkFind` (newest, text, errors) | 4.8 / 15.8 / 24.6 µs | 4.9 / 16.0 / 26.1 µs | none (p≥0.1) |

## Step 3: common ingestion

All receivers feed one versioned ingress event to the shared-storage archive in the `ingestor` role ([distributed ingestion](ingest.md)). An `analyzer` reads the archive and writes the captured items to its own partition. Each item keeps the identity of the ingestor that received it in `request.source`. The partition of the item has the identity of the analyzer, which is only the storage writer.
