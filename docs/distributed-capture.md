# Distributed capture: design note

> **Future, not supported.** OTEL SwissKnife runs as one replica only. This note tells how the split of capture definitions from sessions prepares a possible later version with more than one ingestor. Do not run more than one replica.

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
4. A later step adds a store that more than one ingestor can write. Then each item must also have the ID of its ingestor, because each manager numbers its items separately.

## Not done in this step

- No new binary, mode, dependency or infrastructure.
- No registration of ingestors, no leader election, no query across ingestors.
- The definition catalog is a concrete type. An interface for a remote catalog comes when a second implementation exists.

## Benchmarks of the split

Before and after the split, on the same machine, with alternating runs (`benchstat`, n=8 to 10):

| Benchmark | Before | After | Change |
|---|---|---|---|
| `capture` `BenchmarkOffer` (1 span, live tail and 3 captures, 4 goroutines) | 1.19 µs, 6 allocs | 1.19 µs, 6 allocs | none (p=0.99) |
| `e2e` `BenchmarkHandle` (one request with 100 spans) | 112 µs | 107 µs | none (p=0.23) |
| `capture` `BenchmarkFind` (newest, text, errors) | 4.8 / 15.8 / 24.6 µs | 4.9 / 16.0 / 26.1 µs | none (p≥0.1) |
