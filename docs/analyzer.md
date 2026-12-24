# Analyzer processing

The `analyzer` [role](roles.md) reads the ingress archive that the ingestors write to the shared storage ([shared storage](shared-storage.md)). It inspects each event (stats, checks, PII, clock skew, duplicates, cardinality, pipeline map) and captures it, as the standalone app does with a request that it receives. It does not forward: the ingestor did. With the optional [Kafka log](kafka-log.md), it reads the events from Kafka and also writes the archive.

## Steps

At each `poll_interval`, the analyzer does these steps. When a stream has more segments than one step reads, the next step starts at once:

1. **Leases.** It renews the leases that it holds after a third of `lease_ttl`. It takes the lease of each free or expired partition, up to its share (see [Many analyzers](#many-analyzers)).
2. **Read.** For each stream (`<ingestor>.<boot>`) of a held partition, it reads at most `batch_segments` committed segments after its position. It finds the next segment by its key and lists the streams only each 5 to 10 polls ([number of storage calls](shared-storage.md#number-of-storage-calls)). Thus the first event of a new ingestor, or of a stream that was quiet for 5 minutes, can wait up to 10 polls. It reads at most `read_parallelism` streams and `read_parallelism` segments at the same time, in a random order of the streams, and at most 32 MiB (before compression) of each stream (always one segment or more). This part has a time limit (half of `lease_ttl`). When the storage is too slow for a full batch, the step uses the segments that it read. At start, the position is the checkpoint.
3. **Handle.** It decodes, inspects and captures the events, at most one event for each CPU at the same time, and waits until all of them are complete. An event with [delivery results](ingest.md#delivery-results) has no telemetry: the analyzer puts the results on the captured items.
4. **Commit.** This part has its own time limit (half of `lease_ttl`), and the analyzer renews its leases first. Thus slow reads or a long backlog do not stop the checkpoints. After each `checkpoint_interval`, the analyzer saves the captures (the capture store, [storage](storage.md)), then it commits the findings of each partition ([durable findings](#durable-findings)), then it moves the checkpoint of each stream. A failed save moves no checkpoint; the next commit tries again. A save can take longer than a lease: the analyzer renews its leases while it saves.
5. **Maintenance.** After each `compaction.interval`, it compacts the processed segments of each held stream with new checkpoints. It removes the processed segments that are older than `retention.max_age`, at most 100 times in this age. It works beside the steps, on `compaction.parallelism` partitions at the same time (default 2), thus it does not delay the captures.

When it stops, the analyzer commits, then it releases its leases. Another analyzer can take them at once.

## Configuration

Only the `analyzer` role accepts the `analyzer` section. All fields are optional:

```yaml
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
  read_parallelism: 8       # most segment reads at the same time
  max_partitions: 0         # most leases of this analyzer (0: no limit)
  checkpoint_interval: 5s   # time between two saves and checkpoint moves
  dedup_window: 100000      # recent event ids that drop duplicates
  compaction:
    interval: 1m
    max_size: 64MiB         # largest compacted segment, before compression
    max_segments: 100       # most segments in one compacted segment
    parallelism: 2          # partitions at the same time (also for the retention)
    # enabled: false        # the retention still runs, each interval
  retention:
    max_age: 24h            # processed segments go after this age
  tail:                     # sample of the newest items, for Main
    max_items: 200          # for each signal
    max_size: 1MiB          # for each signal
    # enabled: false
```

`lease_ttl` must be at least 3 times `poll_interval`. Keep it much longer than the latency of the storage and the clock skew between the analyzers: the expiry uses the clocks of the analyzers.

When the storage is slow, `read_parallelism` divided by the time of one read is the most segments that one analyzer can read in one second. For example, 8 reads of 100 ms each give at most 80 segments in one second. If `otel_swissknife_analyzer_lag_seconds` grows and the analyzer uses little CPU, set a higher `read_parallelism` or add analyzers. A higher value uses more memory.

An analyzer uses at most a third of a step to look for free partitions, and a step at most half of `lease_ttl`. When a look at all leases takes longer, the next step continues it. Thus the analyzer always processes the partitions that it holds. With calls of 300 ms or more, do not set `lease_ttl` below the default of 30 s: a short step ends before its reads.

`compaction.parallelism` is how many partitions the compaction and the retention work on at the same time. The default is enough for most setups. One run looks at each stream with new checkpoints, and each stream needs some storage calls one after the other. Thus a run takes longer when the storage is slow and when one analyzer holds many partitions of many ingestors. In a test with 20 ingestors, 32 partitions for each analyzer and calls of 20 to 40 ms, the two analyzers compacted 72 segments in the first minute with 2, and 2,018 with 8. A slow run loses nothing and delays no captures: the small segments and the expired segments only stay longer in the storage. Each partition can use two times `compaction.max_size` of memory.

`tail` is the sample that fills the [live tails on Main](cluster.md#live-tails-on-main). An analyzer writes it each `cluster.status_interval`.

The retention never removes a segment after the checkpoint, also when it is old: the analyzers did not process it yet.

## Delivery guarantee

The delivery is at least once. The analyzer moves a checkpoint only after the results of all events before it are saved. After a crash or a lease takeover, the next holder of the partition processes the events after the checkpoint again, and both holders can save the items of such an event, each in its own partition. Each captured item has the `event_id` of its ingress event. When Main (or any reader) loads a capture, it keeps the items of each event from one partition only (the lowest partition key), thus such duplicates do not show. The capture counters (matched, stored) can still count such an event two times. In one process, the dedup window drops the events that it saw before, by their event id. When an analyzer loses its lease and takes it again, the detectors get the events after the last commit again, but the captures do not.

A segment that cannot be read stops only its stream: the other streams of the partition go on, and the analyzer tries the segment again at each step.

The captures come from Main ([capture definitions](cluster.md#capture-definitions)). The analyzer saves all of them, also without `persist: true`, in `shared_storage` ([capture store](roles.md#capture-store)) before it moves a checkpoint. A failed save moves no checkpoint. The findings are durable too: see [Durable findings](#durable-findings).

## Durable findings

The findings (checks, PII, duplicates, clock skew, cardinality) of each partition are in `shared_storage`. A restart, a lease takeover or a new analyzer keeps them, and counts no event two times.

- **One detector set for each partition.** The analyzer has one set of the detectors for each partition that it holds. The events of a partition go only to its set.
- **Caps.** Each set keeps a share of the rows of the standalone detectors: the row cap divided by `shared_storage.partitions`, rounded up. Example: with 4 partitions, each set keeps at most 125 checks issues, 125 PII findings, 125 duplicate and clock-skew sources and 500 metrics. Thus all sets together use at most the memory of one standalone set plus one row for each partition, also when one analyzer holds all partitions. The series cap of one metric (10000) and the attribute caps do not change. A set does not take free rows of another set: a hot partition stops at its share and counts the rest as overflow, also when the other partitions are idle.
- **Commit.** At each checkpoint interval, after the captures are saved, the analyzer writes a snapshot of each set with new events: the detector rows and the position (seq) of each stream. Then it writes the commit record of the partition, which points to the snapshot. Only then does it move the checkpoints. A failed snapshot or commit moves no checkpoint.
- **Claim.** A new lease holder reads the commit record, loads the snapshot into a new set, and writes the commit record again with its lease epoch. After that, an older holder cannot commit: it gets "the lease is lost".
- **Lost answer.** When the storage does a write but its answer is lost (for example a timeout), the holder finds its own record and goes on. This applies to the claim, the commit, the lease renewal and the checkpoint move. A claim with a lost answer counts as one claim.
- **Replay.** After a crash between a commit and the checkpoint moves, the next holder processes the segments after the checkpoint again. The captures get them again (see above). The detectors skip a segment that the committed snapshot has (its seq is at or before the stream position of the snapshot). A stream position of the findings never moves back, also when the replay takes many commits.
- **Lost snapshot.** The analyzer checks the checksum, the version and the partition of a snapshot. When the snapshot of a commit is gone or damaged (also after a second read), the partition starts with empty findings. The positions of the commit stay, so its events are not counted again. See [Lost findings](#lost-findings).
- **Clean-up.** A commit removes the snapshot before it. A claim removes the snapshots that no commit points to and that are older than 1 hour. A damaged snapshot stays for 7 days.

Keys, under `findings/v1/<tenant>/p<NNN>/`: `commit.json` (the commit record, written with a compare-and-swap) and `snap/<epoch>-<time>.json.gz` (the snapshots). The [encryption](shared-storage.md) of `shared_storage` applies to them.

### Lost findings

The analyzer never writes over findings that it can read later. It starts a partition with empty findings only when the committed snapshot is gone or damaged. A loss is visible in these places:

- The commit record keeps the last loss in `lost`: the time, the key of the snapshot, its commit time, the reason and the count of the losses. The note stays after the next commits.
- Main shows the loss in `GET /api/v1/cluster/findings` and, for 24 hours, on the findings pages.
- The counter `otel_swissknife_analyzer_findings_lost_total` and `findings_lost` in the analyzer status count it. The analyzer writes a warning to its log.

| Problem | What the analyzer does | What to do |
|---|---|---|
| The snapshot is gone | It starts empty and notes the loss. | Find what removed the object, for example a lifecycle rule of the bucket. |
| The snapshot is damaged | It starts empty, notes the loss and keeps the damaged object for 7 days. | Look at the object with the key in `lost.snapshot`. |
| The commit record does not decode | It does not process the partition, and tries again at each step. Main shows `bad`. | Delete `commit.json` of the partition. The analyzer then uses the newest snapshot, with the positions of that snapshot. |
| The commit record is gone | It uses the newest snapshot. Without a good snapshot, it starts empty. When a checkpoint is after the position of the findings, it counts a loss: the findings miss the events between them. | Find what removed the object. |
| A record is from a newer version | It does not process the partition and does not change the record. Main shows `bad`. | Update the analyzer (and Main). |
| The storage fails, or the encryption key is wrong | It does not process the partition, and tries again at each step. | Correct the storage or the key. |

Do not delete the lease records in `ingress/v1/<tenant>/leases/`: the epochs start again at 1, and the findings refuse the older epoch.

### On Main

Main shows only committed findings: the Insights pages (checks, PII, duplicates, clock skew, cardinality) merge the committed snapshots of all partitions. A snapshot is complete when Main reads it: the analyzer saved the captures of its events before the commit. Main reads the commit records each 5 s and decodes a snapshot only when its key changes. **Cluster** > **Partitions** tells the age of the oldest snapshot, and each partition with a problem (a red dot on the **Cluster** tab shows it on all pages):

| State | Meaning |
|---|---|
| `ok` | Main has the committed snapshot, and no event waits longer than the stale time without progress. |
| `empty` | No analyzer committed findings for the partition yet. |
| `stale` | Events of a stream wait, and the mark of that stream did not move for the stale time: `max(2m, 3 × cluster.status_interval)`. The time starts when the oldest waiting event arrived, if that is later. Commits of other streams do not hide a stream that stands still. Main still shows the old findings, with this warning. |
| `missing` | The commit points to a snapshot that is gone, or the storage cannot be read. The partition has no findings on Main. It does not count as zero. |
| `bad` | The snapshot or the commit record does not decode, or is from a newer version. The partition has no findings on Main ([Lost findings](#lost-findings)). |

`GET /api/v1/cluster/findings` (MCP `list_finding_snapshots`) lists each partition: the state, the snapshot time, the writer (analyzer, boot, epoch), the mark and the checkpoint of each stream, the start of the wait (`waiting_since`), the last loss (`lost`), and the rows, the cap and the overflow of each detector. A mark can be ahead of the checkpoint for a short time, because the analyzer commits the findings before it moves the checkpoints. The live records of the analyzers give only the backend limits to Main.

### Duplicate window

All partitions of one analyzer use one window: the detector finds a duplicate also when its two items are in different partitions.

The copies of an item can also go to different analyzers, or arrive before and after a restart or a takeover. For this, the analyzers exchange the hashes of their recent items through the shared storage:

1. In each sixth part of the [window](duplicates.md) (10 seconds for the default window of 1 minute, at most 30 seconds), each analyzer writes the hashes of its new items to one file, with the receive time and the partition of each item. It writes no file when it has no new items. The files are in `findings/v1/<tenant>/window/`.
2. It reads the new files of the other analyzers. An item that arrived after a copy in another analyzer now counts as a duplicate, and the analyzer commits the changed findings. The first copy never counts.
3. It removes the files that are 2 minutes older than the window.

Thus such a duplicate shows after approximately two exchanges. All copies after the first one count one time, also when an analyzer processes events again.

The detector does not find a duplicate pair in these conditions:

- An analyzer processed the second item more than one window before the other analyzer wrote the first one, for example because the other analyzer has a backlog.
- More than `max_items` items arrive between two exchanges. The hashes that the detector forgot early show in **Duplicates**. Increase `max_items`.
- An analyzer stops with a crash. The items since its last exchange that nobody processes again are not known to the others.

A snapshot keeps the duplicate counts of each source, not the hashes. The counts never go back or up because of a claim. The counter `otel_swissknife_analyzer_duplicate_window_resets_total` counts the claims.

### Cost

A snapshot holds all rows of a set. Its size grows mostly with the metric series: 8 bytes for each series. The benchmark `BenchmarkCommit` (internal/findstore) commits a set with 500 metrics of 2000 series each (1 million series): about 0.25 s of CPU and a 5.4 MiB snapshot on one core. Small sets take a few milliseconds. Increase `checkpoint_interval` to write fewer snapshots.

In each exchange of the [duplicate window](#duplicate-window), an analyzer makes one list call, at most one write, and one read for each other analyzer. With 3 analyzers and the default window, this is approximately 1 request each second. A file with 200000 hashes has a size of approximately 2 MiB.

## Many analyzers

Each partition has one lease holder at a time. Each new holder has a higher epoch. A holder checks its lease before each checkpoint move, compaction and retention step. An old holder whose lease expired gets "the lease is lost": it stops the work on the partition and forgets its position.

- The analyzers share the partitions by themselves. Each analyzer counts the live analyzers in the [status registry](cluster.md) once per `lease_ttl`, itself included. Its share is `partitions / live analyzers`, rounded up.
- When an analyzer joins, the busy analyzers give the leases over their share back after their next commit, and the new analyzer takes them. When an analyzer stops or crashes, its status goes stale. Then the other analyzers take its partitions when its leases expire.
- A new count of live analyzers counts only after it stays for `cluster.settle_time` (default 1m). Thus an analyzer that flaps up and down (a crash loop, late heartbeats) moves no leases. The partitions of a crashed analyzer wait for its leases to expire and for the settle time.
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
| `otel_swissknife_analyzer_archived_segments_total` | counter | Archive segments that the analyzer wrote from the [Kafka log](kafka-log.md). |
| `otel_swissknife_analyzer_missed_records_total` | counter | Records that Kafka removed before an analyzer processed them: accepted data that is lost. Make an alert for it. |
| `otel_swissknife_analyzer_leases` | gauge | Leases held now. |
| `otel_swissknife_analyzer_lag_seconds` | gauge | Age of the oldest event in the last step. It grows when the analyzers are slower than the ingestors. |
| `otel_swissknife_analyzer_findings_commits_total` | counter | Findings snapshots committed ([durable findings](#durable-findings)). |
| `otel_swissknife_analyzer_duplicate_window_resets_total` | counter | Partition claims. Each claim starts the duplicate window of the partition empty. |
| `otel_swissknife_analyzer_findings_lost_total` | counter | Losses of committed findings ([Lost findings](#lost-findings)). |
| `otel_swissknife_analyzer_delivery_results_total` | counter | [Delivery results](ingest.md#delivery-results) by `result`: `joined` with captured items, `orphan` (another analyzer captured the event), or `lost` (more than 50,000 events waited). |
| `otel_swissknife_analyzer_delivery_waiting_events` | gauge | Events with captured items that wait for their delivery result. |
| `otel_swissknife_analyzer_replayed_segments_total` | counter | Segments processed again that the committed findings had. Only the captures processed them. |

## Limits

- The findings on Main are as old as the last commit of each partition: at most `checkpoint_interval` plus the read time (5 s) when the analyzers keep up.
- A duplicate whose copies are in different analyzers shows later, and some are not found ([Duplicate window](#duplicate-window)).
