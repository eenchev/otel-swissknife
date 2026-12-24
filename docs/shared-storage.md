# Shared storage contracts

**Status:** the `ingestor` [role](roles.md) writes the raw ingress archive ([distributed ingestion](ingest.md)). The `analyzer` role processes it ([analyzer processing](analyzer.md)), and each distributed process publishes its status to the registry ([cluster status](cluster.md)). This page describes the storage layer of the distributed architecture: the raw ingress archive and the instance-status registry. The `standalone` role does not use shared storage.

```mermaid
flowchart LR
  I1["Ingestor A"] -->|"segments + manifests"| S[("Shared storage<br/>S3 bucket or folder")]
  I2["Ingestor B"] -->|"segments + manifests"| S
  S -->|"committed segments"| AN["Analyzers<br/>lease per partition"]
  AN -->|"checkpoints, compaction, retention"| S
  I1 & I2 & AN & M["Main"] -->|"own status snapshot"| S
  S -->|"all snapshots"| M
```

The shared storage is the only way that these processes communicate. With the optional [Kafka log](kafka-log.md), the events go through a Kafka topic, and the analyzers write the archive as compacted segments. No process calls another one.

## Packages

| Package | Contents |
|---|---|
| `internal/objstore` | The object store: a folder (`objstore.File`) or an S3-compatible bucket (`objstore.S3`), with two conditional writes. |
| `internal/objstore/objstoretest` | The conformance test of the backends, the in-process S3 server for tests, and a wrapper that injects failures and latency. |
| `internal/archive` | The raw ingress archive: writer, segments, manifests, checksums, payload references, leases, checkpoints, backlog, compaction and retention. |
| `internal/registry` | The instance-status registry: the publisher of each process and the registry that Main reads. |

## Object store

The store is a flat key space. Keys use `/` between their parts. A key part that comes from an id (tenant, instance, boot) must be 1 to 64 letters, digits, `-` or `_`. The store refuses other keys, for example keys with `..`.

| Operation | Use |
|---|---|
| `Put` | Write a key that one process owns (for example its own status). |
| `Create` | Write only if the key is free. S3: `If-None-Match: *`. Folder: a hard link, which is atomic. |
| `Replace` | Write only if the stored object has a given ETag (compare and swap). S3: `If-Match`. Folder: a lock file. |
| `List` | List from a start key, at most a limit. The S3 server does not read the keys before the start key. |
| `Dirs` | List the next key parts (the "folders") under a prefix. |

Each write of S3 sends `Content-MD5`. The server refuses a damaged body. The folder backend writes a temporary file, calls fsync, then links or renames it.

**S3 server requirements:** the server must support conditional writes (`If-None-Match` and `If-Match` on `PutObject`). AWS S3 and current MinIO support them. Without them, two analyzers can hold one lease. Do not use the folder backend on a network file system that does not keep hard links and renames atomic. Use the folder backend for development and tests only.

**SQLite** stays a storage backend of the standalone captures. It is never shared storage.

## Raw ingress archive

### Layout

All keys of a tenant are under `ingress/v1/<tenant>/`. A stream is the events of one ingestor boot in one partition: `<ingestor_id>.<boot_id>`.

| Key | Written by | How |
|---|---|---|
| `layout.json` | The first process | `Create` once. It holds the version and the partition count. All processes must agree. |
| `seg/<partition>/<stream>/<seq>.seg` | The ingestor boot | `Create` once. Immutable. |
| `man/<partition>/<stream>/<seq>.json` | The ingestor boot | `Create` once. The commit marker of the segment. |
| `payloads/<stream>/...` | The ingestor boot | `Create` once. The payloads of events that are too large for a segment. |
| `leases/<partition>.json` | The analyzers | `Create`, then `Replace` (compare and swap). |
| `cp/<partition>/<stream>.json` | The lease holder | `Create`, then `Replace`. The checkpoint. |
| `cmp/<partition>/<stream>/<first>-<last>.seg` and `.json` | The lease holder | `Create` once. A compacted segment and its manifest. |
| `cmpstate/<partition>/<stream>.json` | The lease holder | `Create`, then `Replace`. The commit point of the compaction. |

`<seq>` is 16 hex digits, thus the keys sort in sequence order. No key is written by every process. Each ingestor boot writes only its own streams. Only the holder of a lease writes the checkpoints and the compaction state of its partition.

### Partitions

The archive has a fixed partition count (default 8, at most 1024). The partition of an event comes from its key: all batches of one OTel Arrow stream, and all records of one source Kafka partition, go to one partition, in order. A partition is the unit of an analyzer lease.

Other events have no key and can go to any partition. The writer puts them all in one open segment. When it seals that segment, for its age or because it is full, it moves to the next partition whose commits do not wait. When all wait, it takes the one with the fewest. Thus the load spreads over all partitions, segment by segment, and an ingestor writes few large segments, not a small one for each partition. The first partition comes from the instance id and the boot id, thus the ingestors do not all start at the same one.

### Write and commit

1. The writer adds the event to the open segment of its partition. An event over `MaxEventBytes` keeps a reference: its payloads go to the payload store first (see [event size](ingest.md#event-size)).
2. The writer seals the segment when it has `MaxSegmentBytes` (default 8 MiB) or `MaxSegmentEvents` (default 10000), or when `MaxSegmentAge` (default 50 ms) passed since it sealed the segment before. Thus an event that comes after a quiet time is sealed at once, and a busy writer makes at most one segment in each `MaxSegmentAge`. The segments of the partitions with a key share this rate: with 2, 3, or 4 and more of them open, each one waits 2, 3 or 4 times as long. A segment that has only [delivery results](ingest.md#delivery-results) waits up to 500 ms for a segment with events.
3. The writer compresses the segment with zstd (see [Compression](#compression)) and uploads the segment data with `Create`. The store checks the data (Content-MD5, or fsync). The writer compares the stored size.
4. The writer writes the manifest with `Create`. The manifest has the stored size, the size before compression, the sha256, the event count, the signals and the receive times of the segment. **The segment is committed now.**
5. `Append` returns. Only now can the receiver acknowledge the request.

A segment without a manifest is not committed. No reader sees it. Its client got an error and sends the request again. The retention removes such data.

The manifests of one stream are gap free and in order. The writer does not write the manifest of a segment before the manifest of the segment before it. When a step fails, the writer tries it again with a wait that doubles up to `RetryMax` (default 5 s). When a manifest write has an unclear result (the answer was lost), the next attempt finds the manifest. The writer accepts it if it names the same segment and sha256.

### Store latency

S3 can be slow for some time. The writer has these protections:

- **Parallel uploads.** The writer uploads the data of more than one segment of a partition at the same time. It writes only the manifests in order. Thus the latency of a manifest write and the latency of the next data upload overlap.
- **Group commit.** While two segments of a partition wait for their commit, the age limit does not seal the open segment. The segment grows (to its size limits), and many requests share one commit. When a commit ends, the writer seals the next segment at once if its time passed. With 40 ms of latency for each store call, 300 parallel appends commit in a few segments in a fraction of a second (`TestSlowStore`).
- **Bounded waits.** Each S3 call has a timeout: 15 s, plus 1 s for each MiB of body. A slow call fails, and the writer tries it again. A call does not hang for minutes.
- **Backpressure.** The bytes that wait for a commit are limited (`MaxPendingBytes`, default 64 MiB). Over the limit, `Append` fails at once with a retryable error (gRPC UNAVAILABLE, HTTP 503). Nothing waits in an unbounded queue.
- **Client deadline.** `Append` waits at most until the context of the request ends. The client then gets a retryable error. The event can still commit later. The retry of the client is a duplicate with a new event id.
- **Parallel reads.** The readers fetch up to 8 manifests (the registry: 16 snapshots) at the same time.

The readers have these protections:

- **Parallel reads.** The analyzers, the compaction and Main read manifests, segments, leases and checkpoints in parallel. Thus the latency of one call does not add up over the partitions and the streams.
- **One request for each read.** A read of an S3 object is one `GET`, without a `HEAD` before it.
- **Read one time.** Main keeps the capture items that it read. A refresh reads only the new capture segments.

Set the lease TTL much longer than the slowest store call that you expect (for example 60 s), and renew the lease at a third of its TTL.

### Compression

Each segment, compacted segment and payload object is one zstd frame. The spans, the metrics and the logs of one segment repeat the same attribute keys and values. Thus the frame is often about 10 times smaller than the data (test data of `loadgen`), and the compression uses about 2 ms of CPU for each MiB. The encryption comes after the compression.

The size limits of the writer, of the analyzer steps and of the compaction (`compaction.max_size`) are sizes before compression, because they limit the memory. The backlog shows stored sizes.

### Number of storage calls

A bucket bills each call. A write or a listing costs more than 10 times a read. The processes keep these numbers low:

- **One open segment.** An ingestor collects the events without a key in one segment at a time (see [Partitions](#partitions)). In a test with 600 requests each second and 32 partitions, this makes 12 times fewer writes than a segment for each partition. The analyzers then read and compact fewer segments.
- **One request for each write.** A write of an S3 object is one `PUT`, also for a large object.
- **No refresh without a change.** Main lists the stored captures, and stops there when no object changed. It reads a status snapshot or a live record again only when the object changed.
- **The writer tells its backlog.** Each ingestor reads the checkpoints of its own streams that have a backlog, and puts the result in its status. Thus Main does not read each stream of each partition.
- **The next segment by its key.** The sequence numbers of a stream have no gaps. Thus a reader that is at segment 41 reads the manifest of segment 42. When it is not there, there is no new segment. It does not list the stream.
- **Streams are listed rarely.** A new stream comes only with a start of an ingestor. An analyzer lists the streams of a partition again after 5 to 10 polls, and at once when another partition has a new stream. Main lists them each 5 minutes.
- **Quiet streams.** After 5 minutes without a new segment, an analyzer looks for new segments of the stream only when it lists the streams. Most of these streams are of ingestors that ended.
- **No work without a change.** The compaction skips a stream whose checkpoint did not move. The retention runs 100 times in each `retention.max_age` (at 24h: each 15 minutes). An analyzer that holds less than its share looks for free leases each 10 polls.

### Read

| Function | Result |
|---|---|
| `Streams(p)` | The streams of partition `p` that have committed or compacted segments. |
| `Next(p, s, after, limit)` | The same as `Committed`, for a processed segment `after`. It reads the manifests by their keys, without a listing. |
| `Committed(p, s, after, limit)` | The manifests of stream `s` after sequence number `after`. It lists from `after` only. It does not read the older history. |
| `Read(m)` | The events of a segment. It checks the size, the sha256 and the event count against the manifest (`ErrCorrupt`). |
| `Resolve(ev)` | Reads the canonical payload of an event that has a reference, from the payloads of its ingestor, and checks its sha256. |
| `Backlog(p, s, limit)` | The pending segments, events, bytes and the oldest pending receive time after the checkpoint. |
| `History(p, s, after, limit)` | The compacted and the original segments of a stream, for a replay. Each event is in exactly one of them. |

### Leases

An analyzer must hold the lease of a partition to process it, to move its checkpoints, and to compact and expire its segments.

- `Acquire` takes a free or expired lease. A new holder gets a higher **epoch**. When another analyzer holds a valid lease, the result is `ErrLeased`. When analyzers race for a free lease, the compare-and-swap write lets exactly one win.
- `Renew` extends the lease. When the lease expired or another analyzer took it, the result is `ErrLeaseLost`. Then the analyzer must stop work on the partition.
- `Release` ends the lease at once, for example at a normal stop.
- Before each durable step (checkpoint, compaction commit, deletes), the holder reads the lease again and compares its epoch. This is the fencing check.

The expiry uses the clocks of the analyzers. Keep the clocks in sync (NTP), and keep the TTL much longer than the clock skew.

### Checkpoints

A checkpoint is the progress on one stream of a partition: all segments up to its `seq` are processed, and their results are durable. The analyzer must write its results first, then move the checkpoint (`Advance`).

- A checkpoint never moves back. A repeated step with the same or a lower `seq` changes nothing.
- The checkpoint keeps the **source identity** (`ingestor_id`, `boot_id` of the stream) and the **processing identity** (`analyzer`, with its instance id and boot id, and the lease epoch). They are different fields: an ingestor id is never an analyzer id.
- When an analyzer stops before `Advance`, its segments stay pending. The next holder of the lease processes them again: at least once. The event ids make the duplicates visible.

### Retention

`Expire(lease, maxAge)` removes:

- Processed segments (at or before the checkpoint) that are older than `maxAge`. It removes the data first, then the manifest.
- The payload objects of the events of these segments. The manifest tells if a segment has such events.
- Segment data without a manifest (failed writes) that is older than `maxAge`.
- The checkpoint and the compaction state of a stream that has no segments any more, when the checkpoint is older than `maxAge`.

It never removes a segment after the checkpoint, also when the segment is old. It counts such segments as kept. The segments of a stream are in time order, thus `Expire` reads each stream only up to the first segment that it keeps.

### Compaction

`Compact(lease, stream, limits)` merges the oldest processed segments of a stream into one compacted segment. It never touches a pending segment. Each step is safe to interrupt:

0. It writes its lease epoch into `cmpstate` (compare and swap), when the state has an older epoch. After this claim, the commit of an older holder fails, also when that holder checked its lease a moment before (`TestCompactionOfOldHolderIsFenced`).
1. It removes the compacted segments after the commit point (the rest of an interrupted run), and the originals at or before the commit point.
2. It writes the compacted segment and its manifest. The same range gives the same data, thus a repeated run finds equal objects.
3. It moves the commit point in `cmpstate` (compare and swap). Now the compacted segment is valid, and the originals are not.
4. It removes the originals.

A reader of the history uses the commit point: compacted segments up to it, original segments after it. Thus each event is in the history exactly once, also after an interruption at any step (`TestInterruptedCompaction`).

## Instance-status registry

Each Main, ingestor and analyzer process writes a snapshot of its status to its own key: `status/v1/<tenant>/<role>/<instance_id>/<boot_id>.json`.

| Field | Contents |
|---|---|
| `version` | The schema version (1). A reader refuses another version. |
| `tenant_id`, `instance_id`, `role`, `boot_id` | The identity. It must match the key: a process cannot write the status of another one. |
| `app_version`, `revision` | The build. |
| `started`, `updated`, `interval_ns` | The start, the last write and the heartbeat interval. |
| `live`, `ready`, `state`, `reason` | `starting`, `ready`, `degraded`, `stopping` or `stopped`, and why. |
| `self_metrics` | The on/off state of each self-metrics group. |
| `details` | Role-specific data. Ingestor: receivers, protocols, accepted and rejected requests, items, bytes, destinations, storage writes, retries, backpressure. Analyzer: partitions, leases, checkpoints, backlog, oldest event age, processed, failed, retried and duplicate events, captures, compaction, retention. |

### Publisher

- `Update` never blocks. A new snapshot replaces the one that waits. Many updates in a short time make one write (at most one write each quarter interval, or each second).
- The publisher writes the snapshot again each interval: the heartbeat.
- A failed write is tried again after a wait that doubles from 1 s up to the interval. It never fails the caller. The hot path of the data never waits for it.
- A snapshot is at most 256 KiB. A larger one keeps its heartbeat without its details, with the state `degraded`.
- `Close` writes a last snapshot with the state `stopped`.

### Main

`Registry.Load` lists and reads all snapshots of the tenant, also after a restart of Main. It marks each one:

| Health | When |
|---|---|
| `up` | The last write is at most 3 intervals old. |
| `stale` | The last write is more than 3 intervals old. Show the state as old. |
| `offline` | The last write is more than 10 intervals old, or the state is `stopped`. |

It also marks the older boots of an instance. `Prune` removes snapshots that are offline for a long time. Only Main prunes.

## Security

- **Least privilege.** Give each role its own credentials. An ingestor needs write access to `ingress/v1/<tenant>/seg/`, `man/` and `payloads/`, delete access to `payloads/` (for the payloads of an event that it refuses) and to its own `status/v1/<tenant>/ingestor/<instance_id>/`. An analyzer needs read access to the archive, write access to `leases/`, `cp/`, `cmp/`, `cmpstate/`, delete access for the retention (also to `payloads/`), and write access to its own status prefix. Main needs read access (also to `res/v1/` and `audit/v1/`), delete access to `status/` for `Prune`, and write and delete access to `cmd/v1/<tenant>/` (the commands of [Commands from Main](cluster.md#commands-from-main)), and read and write access to `leader/v1/<tenant>/` with a [leader election](high-availability.md), and to `opamp/v1/<tenant>/` with the [OpAMP client](opamp-client.md). An ingestor that runs commands needs read and delete access to `cmd/v1/<tenant>/<instance_id>/` (it removes the old commands of a Main that stopped), read access to `leader/v1/<tenant>/`, read access to `cmd/v1/<tenant>/replay-lease.json` and write and delete access to `res/v1/<tenant>/<instance_id>/` and `audit/v1/<tenant>/<instance_id>/`. An ingestor and an analyzer need write and delete access to their own `live/v1/<tenant>/<instance_id>.json` ([Traffic on Main](cluster.md#traffic-on-main)), and Main needs read and delete access to `live/v1/<tenant>/` (it removes the records that are older than 24 hours). An analyzer needs write and delete access to its own `recent/v1/<tenant>/<instance_id>.json.zst`, and Main needs read and delete access to `recent/v1/<tenant>/` ([Live tails on Main](cluster.md#live-tails-on-main)). An analyzer needs write and delete access to its own partitions under `captures/v1/<tenant>/` and to `stats/v1/<tenant>/analyzer/<instance_id>/`, and an ingestor to `stats/v1/<tenant>/ingestor/<instance_id>/`; Main needs read access to `captures/v1/` and `stats/v1/`, and write access to its own `stats/v1/<tenant>/main/<instance_id>/` ([capture store](roles.md#capture-store)). Main needs read and write access to `desired/v1/<tenant>/` and delete access to `desired/v1/<tenant>/changes/`; an ingestor needs read access to `desired/v1/<tenant>/cluster.json` and to its own `desired/v1/<tenant>/ingestor/<instance_id>.json` ([Settings from Main](cluster.md#settings-from-main)). Main needs read and write access to `resets/v1/<tenant>/`, and an ingestor and an analyzer need read access to `resets/v1/<tenant>/history.json` ([Remove the stats history](cluster.md#remove-the-stats-history)). An analyzer needs read, write and delete access to `findings/v1/<tenant>/`, and Main needs read access to it ([durable findings](analyzer.md#durable-findings)). With AWS IAM, use a policy for each role with these prefixes.
- **TLS.** Use an `https://` endpoint. Use `insecure` only for a local test server.
- **No secrets in snapshots.** The callers must not put credentials, tokens, headers or telemetry payloads in a snapshot. As a second protection, the publisher removes each field whose name looks like a credential (password, secret, token, authorization, API key, credential, cookie, private key, bearer).
- **Sensitive data.** The archive keeps the original payloads. Treat the bucket as sensitive data and limit who can read it. Encrypt it: `shared_storage.encryption.key` encrypts each object with AES-256-GCM before it leaves the process, and `shared_storage.s3.sse` (`AES256` or `aws:kms`) asks the server to encrypt it at rest ([roles](roles.md#shared-storage)). With client-side encryption, a list or a head shows the size without the 37 bytes of the encryption.
- **Limits.** Reads are capped: 1 MiB for a manifest, lease or checkpoint, 256 KiB for a snapshot, and the manifest size for a segment.
- **Path components.** The tenant, instance and boot ids are checked before they become key parts.

## Tests

`go test ./internal/objstore/... ./internal/archive ./internal/registry` runs each suite on the folder backend and on an in-process S3 server:

- Object store: conditional writes, concurrent `Create` and `Replace` (exactly one winner), listing order, start key and limit, bad keys.
- Archive: write and read, segment order without gaps, incomplete writes (no manifest), a lost manifest answer, changed, longer and shorter segments, payload references, backpressure, concurrent writers, leases (expiry, takeover, fencing, a race for a free lease), checkpoints that never move back, restart recovery, retention that keeps pending segments, compaction interrupted at each step, a compaction of an old holder that overlaps a new holder, and a slow store.
- Registry: publish and load, health over time, prune, a failing store with bounded backoff, refused snapshots (wrong key, version, size).

`go test -bench BenchmarkAppend ./internal/archive` measures durable appends to a folder, with 64 parallel clients.
